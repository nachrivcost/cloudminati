package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cttypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"golang.org/x/sync/errgroup"
	"golang.org/x/time/rate"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

const (
	// auditRate stays below the LookupEvents limit of 2 requests per second per account and region (https://docs.aws.amazon.com/awscloudtrail/latest/userguide/view-cloudtrail-events.html).
	auditRate = 1.5
	// auditWindow is the event history LookupEvents keeps, minus a margin (https://docs.aws.amazon.com/awscloudtrail/latest/APIReference/API_LookupEvents.html).
	auditWindow = 90*24*time.Hour - time.Hour
	// auditRegionConcurrency bounds the regions of one account read at once.
	auditRegionConcurrency = 8
	// auditSlicePages is the most requests spent on a slice of time before a shorter one is tried.
	auditSlicePages = 60
	// auditMinSlice is the shortest slice; it is read to the end whatever its size.
	auditMinSlice = time.Minute
)

// auditSources are the event sources of the inventoried services. Other writes, such as the SSM
// agent heartbeat (about 60 % of the volume), are skipped.
var auditSources = map[string]bool{
	"ec2.amazonaws.com": true, "eks.amazonaws.com": true, "rds.amazonaws.com": true,
	"elasticloadbalancing.amazonaws.com": true, "lambda.amazonaws.com": true,
	"cloudfront.amazonaws.com": true, "s3.amazonaws.com": true, "acm.amazonaws.com": true,
	"kms.amazonaws.com": true,
}

// auditable keeps the writes of the inventoried services; of KMS only the mapped key
// management calls, never the cryptographic operations that workloads make by the thousand.
func auditable(source, name string) bool {
	if source == "kms.amazonaws.com" {
		_, ok := eventMap[typeKey][eventName(name)]
		return ok
	}
	return auditSources[source]
}

func auditSource(region string) string { return "cloudtrail:" + region }

// limiter returns the shared LookupEvents limiter of an account and region.
func (p *Provider) limiter(account, region string) *rate.Limiter {
	l, _ := p.limiters.LoadOrStore(account+"/"+region, rate.NewLimiter(auditRate, 1))
	return l.(*rate.Limiter)
}

// FetchAuditEvents implements provider.Provider: write events of every enabled region plus
// us-east-1, where global services log (https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-concepts.html), read in parallel with LookupEvents.
func (p *Provider) FetchAuditEvents(ctx context.Context, accounts []provider.Account, cursors []provider.AuditCursor, emit func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	now := p.now().UTC().Truncate(time.Second)
	byAccount := map[string]map[string]time.Time{}
	for _, c := range cursors {
		if byAccount[c.AccountExternalID] == nil {
			byAccount[c.AccountExternalID] = map[string]time.Time{}
		}
		byAccount[c.AccountExternalID][c.Source] = c.Time
	}
	var emitMu sync.Mutex
	locked := func(e provider.AuditEvent) error {
		emitMu.Lock()
		defer emitMu.Unlock()
		return emit(e)
	}

	var next []provider.AuditCursor
	var errs []error
	for _, a := range accounts {
		if a.Params[connections.ParamTrailURI] != "" {
			got, err := p.readTrail(ctx, a, byAccount[a.ExternalID], now, locked)
			next = append(next, got...)
			var ee emitError
			if errors.As(err, &ee) {
				return next, ee.err
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("account %s: %w", a.ExternalID, err))
			}
			continue
		}
		regions, err := p.EnabledRegions(ctx, a)
		if err != nil {
			errs = append(errs, fmt.Errorf("account %s: %w", a.ExternalID, err))
			continue
		}
		if !slices.Contains(regions, homeRegion) {
			regions = append(regions, homeRegion)
		}
		known := byAccount[a.ExternalID]
		fallback := now
		for _, t := range known {
			fallback = minTime(fallback, t)
		}

		// The regions furthest behind go last: a burst of events in some must not delay the rest.
		slices.SortStableFunc(regions, func(x, y string) int {
			return known[auditSource(y)].Compare(known[auditSource(x)])
		})
		var mu sync.Mutex
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(auditRegionConcurrency)
		for _, region := range regions {
			g.Go(func() error {
				from, ok := known[auditSource(region)]
				if !ok {
					from = fallback
				}
				cursor := from
				from = from.Add(-provider.AuditOverlap)
				if oldest := now.Add(-auditWindow); from.Before(oldest) {
					from = oldest
				}
				read, err := p.lookup(gctx, a, region, from, now, locked)
				var ee emitError
				if errors.As(err, &ee) {
					return ee.err
				}
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					errs = append(errs, fmt.Errorf("account %s: %w", a.ExternalID, err))
				}
				if err == nil || read.After(cursor) {
					next = append(next, provider.AuditCursor{AccountExternalID: a.ExternalID, Source: auditSource(region), Time: read})
				}
				return nil
			})
		}
		if err := g.Wait(); err != nil {
			return next, err
		}
	}
	slices.SortFunc(next, func(x, y provider.AuditCursor) int {
		return strings.Compare(x.AccountExternalID+x.Source, y.AccountExternalID+y.Source)
	})
	return next, errors.Join(errs...)
}

// emitError marks a failure of the core's emit, which stops the whole read.
type emitError struct{ err error }

func (e emitError) Error() string { return e.err.Error() }

// lookup reads the write events of one region in [from, to] and returns how far it got. LookupEvents
// lists the newest first (https://docs.aws.amazon.com/awscloudtrail/latest/APIReference/API_LookupEvents.html), so a long window is read in slices, oldest first: a burst of events
// delays the read instead of hiding for good what happened before it.
func (p *Provider) lookup(ctx context.Context, a provider.Account, region string, from, to time.Time, emit func(provider.AuditEvent) error) (time.Time, error) {
	c, err := p.clientsFor(ctx, a, region)
	if err != nil {
		return from, err
	}
	lim := p.limiter(a.ExternalID, region)
	done, step := from, to.Sub(from)
	for done.Before(to) {
		maxPages := auditSlicePages
		if step <= auditMinSlice {
			maxPages = math.MaxInt
		}
		end := minTime(done.Add(step), to)
		pages, complete, err := p.lookupSlice(ctx, c, lim, a, region, done, end, maxPages, emit)
		if err != nil {
			return done, err
		}
		if !complete {
			step = max(step/8, auditMinSlice).Truncate(time.Second)
			continue
		}
		done = end
		if pages < auditSlicePages/4 {
			step *= 2
		}
	}
	return done, nil
}

// lookupSlice reads [from, to], or gives up after maxPages requests.
func (p *Provider) lookupSlice(ctx context.Context, c *clients, lim *rate.Limiter, a provider.Account, region string, from, to time.Time, maxPages int, emit func(provider.AuditEvent) error) (pages int, complete bool, err error) {
	in := &cloudtrail.LookupEventsInput{
		StartTime: aws.Time(from), EndTime: aws.Time(to), MaxResults: aws.Int32(50),
		LookupAttributes: []cttypes.LookupAttribute{{AttributeKey: cttypes.LookupAttributeKeyReadOnly, AttributeValue: aws.String("false")}},
	}
	for pages < maxPages {
		if err := lim.Wait(ctx); err != nil {
			return pages, false, err
		}
		out, err := c.cloudtrail.LookupEvents(ctx, in)
		if err != nil {
			return pages, false, wrap("LookupEvents "+region, err)
		}
		pages++
		for _, e := range out.Events {
			if !auditable(aws.ToString(e.EventSource), aws.ToString(e.EventName)) {
				continue
			}
			ev, ok := auditEvent(a.ExternalID, region, e)
			if !ok {
				continue
			}
			if err := emit(ev); err != nil {
				return pages, false, emitError{err}
			}
		}
		if aws.ToString(out.NextToken) == "" {
			return pages, true, nil
		}
		in.NextToken = out.NextToken
	}
	return pages, false, nil
}

// cloudTrailEvent holds the fields read from the CloudTrailEvent document (https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-event-reference-user-identity.html).
type cloudTrailEvent struct {
	ErrorCode         string       `json:"errorCode"`
	UserIdentity      userIdentity `json:"userIdentity"`
	RequestParameters struct {
		ID              string `json:"id"`
		CertificateArn  string `json:"certificateArn"`
		LoadBalancerArn string `json:"loadBalancerArn"`
		ListenerArn     string `json:"listenerArn"`
		KeyID           string `json:"keyId"`
	} `json:"requestParameters"`
	ResponseElements struct {
		CertificateArn string `json:"certificateArn"`
		KeyMetadata    struct {
			Arn string `json:"arn"`
		} `json:"keyMetadata"`
	} `json:"responseElements"`
}

type userIdentity struct {
	Type           string `json:"type"`
	PrincipalID    string `json:"principalId"`
	ARN            string `json:"arn"`
	AccountID      string `json:"accountId"`
	UserName       string `json:"userName"`
	InvokedBy      string `json:"invokedBy"`
	SessionContext struct {
		SessionIssuer struct {
			Type     string `json:"type"`
			UserName string `json:"userName"`
			ARN      string `json:"arn"`
		} `json:"sessionIssuer"`
		SourceIdentity string `json:"sourceIdentity"`
	} `json:"sessionContext"`
	OnBehalfOf struct {
		UserID string `json:"userId"`
	} `json:"onBehalfOf"`
}

// auditEvent normalizes one LookupEvents entry.
func auditEvent(account, region string, e cttypes.Event) (provider.AuditEvent, bool) {
	var refs []string
	for _, r := range e.Resources {
		if n := aws.ToString(r.ResourceName); n != "" && !slices.Contains(refs, n) {
			refs = append(refs, n)
		}
	}
	return normalizeEvent(account, region, aws.ToString(e.EventId), aws.ToString(e.EventName), aws.ToTime(e.EventTime), aws.ToString(e.CloudTrailEvent), refs)
}

// normalizeEvent builds the event from a CloudTrail document; failed calls changed nothing and
// are skipped, and so is an unreadable document, which would stop the read of the region for good.
func normalizeEvent(account, region, id, name string, at time.Time, raw string, refs []string) (provider.AuditEvent, bool) {
	var ct cloudTrailEvent
	// A field of another type is left empty: the caller of the API chooses the request.
	var wrongType *json.UnmarshalTypeError
	if err := json.Unmarshal([]byte(raw), &ct); err != nil && !errors.As(err, &wrongType) {
		return provider.AuditEvent{}, false
	}
	if ct.ErrorCode != "" {
		return provider.AuditEvent{}, false
	}
	// LookupEvents lists no resources for some services, e.g. CloudFront, whose calls name it in id.
	if len(refs) == 0 && ct.RequestParameters.ID != "" {
		refs = append(refs, ct.RequestParameters.ID)
	}
	// ACM calls name the certificate in the request or, when created, in the response.
	if len(refs) == 0 {
		if arn := first(ct.RequestParameters.CertificateArn, ct.ResponseElements.CertificateArn); arn != "" {
			refs = append(refs, arn)
		}
	}
	refs = withListenerAndKeyRefs(refs, account, region, ct)
	return provider.AuditEvent{
		EventID:           id,
		AccountExternalID: account,
		OccurredAt:        at.UTC(),
		EventName:         eventName(name),
		Region:            region,
		ResourceRefs:      refs,
		Author:            author(ct.UserIdentity),
		Raw:               []byte(raw),
	}, true
}

// withListenerAndKeyRefs adds the balancer of a listener event, whose ARN only names the listener,
// and the ARN of a KMS key named by id.
func withListenerAndKeyRefs(refs []string, account, region string, ct cloudTrailEvent) []string {
	add := func(s string) {
		if s != "" && !slices.Contains(refs, s) {
			refs = append(refs, s)
		}
	}
	add(ct.RequestParameters.LoadBalancerArn)
	for _, r := range append([]string{ct.RequestParameters.ListenerArn}, refs...) {
		if before, rest, ok := strings.Cut(r, ":listener/"); ok {
			if i := strings.LastIndex(rest, "/"); i > 0 {
				add(before + ":loadbalancer/" + rest[:i])
			}
		}
	}
	add(ct.ResponseElements.KeyMetadata.Arn)
	if k := ct.RequestParameters.KeyID; k != "" && !strings.Contains(k, ":") && !strings.HasPrefix(k, "alias/") {
		add("arn:" + ctPartition(region) + ":kms:" + region + ":" + account + ":key/" + k)
	} else if strings.Contains(k, ":key/") {
		add(k)
	}
	return refs
}

// apiVersion is the date and version some services append to the event name, e.g.
// DeleteFunction20150331 or UpdateFunctionConfiguration20150331v2 (https://docs.aws.amazon.com/lambda/latest/dg/logging-using-cloudtrail.html).
var apiVersion = regexp.MustCompile(`\d{8}(v\d+)?$`)

// eventName is the API operation without its version suffix, as the mappings name it.
func eventName(name string) string { return apiVersion.ReplaceAllString(name, "") }

// identityCenterRole is a permission set role: only IAM Identity Center creates roles in that path,
// while anyone may name one AWSReservedSSO_.
var identityCenterRole = regexp.MustCompile(`^arn:[a-z-]+:iam::\d{12}:role/aws-reserved/sso\.amazonaws\.com/`)

// author maps userIdentity to the author types, without heuristics.
func author(u userIdentity) provider.Author {
	a := provider.Author{RawType: u.Type}
	if a.RawType == "" {
		a.RawType = "missing"
	}
	if u.Type == "AssumedRole" {
		a.Role = u.SessionContext.SessionIssuer.UserName
		a.Session = arnSession(u.ARN)
		if s := u.SessionContext.SourceIdentity; s != "" {
			a.Session = s
		}
	}
	switch {
	case u.InvokedBy != "" || u.Type == "AWSService":
		a.Type, a.ID = provider.AuthorProviderService, u.InvokedBy
	case u.Type == "Root":
		a.Type, a.ID = provider.AuthorPerson, "root"
		if u.UserName != "" {
			a.ID = "root (" + u.UserName + ")"
		}
	case u.Type == "IAMUser":
		a.Type, a.ID = provider.AuthorPerson, u.UserName
	case u.Type == "AssumedRole" && identityCenterRole.MatchString(u.SessionContext.SessionIssuer.ARN):
		a.Type, a.ID = provider.AuthorPerson, a.Session
	case u.Type == "AssumedRole":
		a.Type, a.ID = provider.AuthorMachine, a.Role
	case u.Type == "IdentityCenterUser", u.Type == "BuilderIdUser":
		a.Type, a.ID = provider.AuthorPerson, u.OnBehalfOf.UserID
	case u.Type == "FederatedUser":
		// Whoever calls GetFederationToken chooses the name in the ARN; the issuer is who called it.
		is := u.SessionContext.SessionIssuer
		a.Type, a.ID, a.Session = provider.AuthorPerson, is.UserName, arnSession(u.ARN)
		if is.Type == "Root" {
			a.ID = "root"
		}
	case u.Type == "AWSAccount":
		a.Type, a.ID = provider.AuthorMachine, u.AccountID
	}
	if a.Type == "" || a.ID == "" {
		a.Type, a.ID, a.UnknownReason = provider.AuthorUnknown, "", provider.UnknownProviderUnknown
	}
	return a
}

// arnSession is the part after the role or user in arn:aws:sts::<acct>:assumed-role/<role>/<session>
// or arn:aws:sts::<acct>:federated-user/<name>.
func arnSession(arn string) string {
	_, res, ok := strings.Cut(arn, ":assumed-role/")
	if ok {
		_, s, _ := strings.Cut(res, "/")
		return s
	}
	_, s, _ := strings.Cut(arn, ":federated-user/")
	return s
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
