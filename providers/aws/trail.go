package aws

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"golang.org/x/sync/errgroup"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

func trailSource(region string) string { return "cloudtrail-s3:" + region }

// trailKeys are the request and response fields that name resources. The log files carry no
// resource list, unlike LookupEvents; these cover every resource LookupEvents lists for the
// mapped events, except security group names.
var trailKeys = map[string]bool{
	"instanceId": true, "allocationId": true, "networkInterfaceId": true, "associationId": true,
	"vpcId": true, "subnetId": true, "subnetIdentifier": true, "routeTableId": true, "gatewayId": true,
	"resourceId": true, "vpcSecurityGroupId": true, "groupId": true, "imageId": true,
	"bucketName": true, "dBClusterIdentifier": true, "dBInstanceIdentifier": true,
	"dBSubnetGroupName": true, "dBSubnetGroup": true, "dBClusterParameterGroup": true,
	"dBParameterGroupName": true, "optionGroupName": true, "kmsKeyId": true,
	"functionName": true, "functionArn": true, "loadBalancerArn": true, "loadBalancerName": true,
	"resourceArn": true, "resourceArns": true, "resourceName": true, "resource": true,
	"id": true, "arn": true, "certificateArn": true,
}

// trailRecord holds the fields of a log record used to select it (https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-event-reference-record-contents.html).
type trailRecord struct {
	EventID           string          `json:"eventID"`
	EventName         string          `json:"eventName"`
	EventSource       string          `json:"eventSource"`
	EventTime         time.Time       `json:"eventTime"`
	EventCategory     string          `json:"eventCategory"`
	AWSRegion         string          `json:"awsRegion"`
	ReadOnly          bool            `json:"readOnly"`
	RequestParameters json.RawMessage `json:"requestParameters"`
	ResponseElements  json.RawMessage `json:"responseElements"`
	Resources         []struct {
		ARN string `json:"ARN"`
	} `json:"resources"`
}

// trailAccount is the log archive account that owns the bucket, reached with the role of the
// same name and the same external id as the member account.
func trailAccount(a provider.Account) (provider.Account, error) {
	owner := a.Params[connections.ParamTrailOwner]
	role := a.Params[connections.ParamRoleARN]
	parts := strings.SplitN(role, ":", 6)
	if len(parts) != 6 || !accountID.MatchString(owner) {
		return provider.Account{}, fmt.Errorf("trail: cannot derive the role of account %q from %q", owner, role)
	}
	parts[4] = owner
	t := provider.Account{ExternalID: owner, Credential: a.Credential, Params: map[string]string{}}
	for k, v := range a.Params {
		t.Params[k] = v
	}
	t.Params[connections.ParamRoleARN] = strings.Join(parts, ":")
	return t, nil
}

var accountID = regexp.MustCompile(`^\d{12}$`)

// readTrail reads the write events of one account from the log files of the organization trail,
// region by region. Files are taken by upload time, AuditOverlap before each cursor.
func (p *Provider) readTrail(ctx context.Context, a provider.Account, known map[string]time.Time, now time.Time, emit func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	m := connections.TrailURI.FindStringSubmatch(a.Params[connections.ParamTrailURI])
	if m == nil {
		return nil, fmt.Errorf("trail: invalid logs prefix %q", a.Params[connections.ParamTrailURI])
	}
	bucket, base := m[1], m[2]+"/"+a.ExternalID+"/CloudTrail/"
	ta, err := trailAccount(a)
	if err != nil {
		return nil, err
	}
	owner := aws.String(ta.ExternalID)
	c, err := p.clientsFor(ctx, ta, homeRegion)
	if err != nil {
		return nil, err
	}
	loc, err := c.s3For(homeRegion).GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: aws.String(bucket), ExpectedBucketOwner: owner})
	if err != nil {
		return nil, wrap("trail GetBucketLocation", err)
	}
	s3c := c.s3For(bucketRegion(string(loc.LocationConstraint)))

	// The trail writes one prefix per region with activity, so it lists the regions itself.
	var regions []string
	list := s3.NewListObjectsV2Paginator(s3c, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(base), Delimiter: aws.String("/"), ExpectedBucketOwner: owner})
	for list.HasMorePages() {
		page, err := list.NextPage(ctx)
		if err != nil {
			return nil, wrap("trail ListObjectsV2", err)
		}
		for _, cp := range page.CommonPrefixes {
			regions = append(regions, strings.TrimSuffix(strings.TrimPrefix(aws.ToString(cp.Prefix), base), "/"))
		}
	}

	// A region without a trail cursor starts at the oldest trail cursor, or at the oldest cursor
	// of any source when the account moves from LookupEvents.
	fallback, trailFallback := now, time.Time{}
	for s, t := range known {
		fallback = minTime(fallback, t)
		if strings.HasPrefix(s, "cloudtrail-s3:") && (trailFallback.IsZero() || t.Before(trailFallback)) {
			trailFallback = t
		}
	}
	if !trailFallback.IsZero() {
		fallback = trailFallback
	}

	var (
		mu   sync.Mutex
		next []provider.AuditCursor
		errs []error
	)
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(auditRegionConcurrency)
	for _, region := range regions {
		g.Go(func() error {
			from, ok := known[trailSource(region)]
			if !ok {
				from = fallback
			}
			cursor := from
			from = from.Add(-provider.AuditOverlap)
			if oldest := now.Add(-auditWindow); from.Before(oldest) {
				from = oldest
			}
			read, err := p.trailRegion(gctx, s3c, bucket, owner, base+region+"/", a.ExternalID, from, now, emit)
			var ee emitError
			if errors.As(err, &ee) {
				return ee.err
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("account %s: trail %s: %w", a.ExternalID, region, err))
			}
			if err == nil || read.After(cursor) {
				next = append(next, provider.AuditCursor{AccountExternalID: a.ExternalID, Source: trailSource(region), Time: read})
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return next, emitError{err}
	}
	return next, errors.Join(errs...)
}

// trailRegion reads the files of one region uploaded in [from, to] and returns the upload time it
// got to; the folders are the days of upload (https://docs.aws.amazon.com/awscloudtrail/latest/userguide/get-and-view-cloudtrail-log-files.html) and the names start with the time.
func (p *Provider) trailRegion(ctx context.Context, c s3API, bucket string, owner *string, prefix, account string, from, to time.Time, emit func(provider.AuditEvent) error) (time.Time, error) {
	read := from
	for day := from.UTC().Truncate(24 * time.Hour); !day.After(to); day = day.Add(24 * time.Hour) {
		pages := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(prefix + day.Format("2006/01/02/")), ExpectedBucketOwner: owner})
		for pages.HasMorePages() {
			page, err := pages.NextPage(ctx)
			if err != nil {
				return read, wrap("ListObjectsV2", err)
			}
			for _, o := range page.Contents {
				if aws.ToTime(o.LastModified).Before(from) || !strings.HasSuffix(aws.ToString(o.Key), ".json.gz") {
					continue
				}
				if err := p.trailFile(ctx, c, bucket, owner, aws.ToString(o.Key), account, emit); err != nil {
					return read, err
				}
				if t := aws.ToTime(o.LastModified); t.After(read) {
					read = t
				}
			}
		}
	}
	return to, nil
}

// trailFile streams the records of one log file and emits the write events of the inventoried
// services, as LookupEvents with ReadOnly=false would.
func (p *Provider) trailFile(ctx context.Context, c s3API, bucket string, owner *string, key, account string, emit func(provider.AuditEvent) error) error {
	o, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), ExpectedBucketOwner: owner})
	if err != nil {
		return wrap("GetObject", err)
	}
	defer func() { _ = o.Body.Close() }()
	return trailRecords(o.Body, func(raw json.RawMessage) error {
		var r trailRecord
		if err := json.Unmarshal(raw, &r); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if r.ReadOnly || (r.EventCategory != "" && r.EventCategory != "Management") || !auditable(r.EventSource, r.EventName) {
			return nil
		}
		ev, ok := normalizeEvent(account, r.AWSRegion, r.EventID, r.EventName, r.EventTime, string(raw), trailRefs(r))
		if !ok {
			return nil
		}
		if err := emit(ev); err != nil {
			return emitError{err}
		}
		return nil
	})
}

// maxTrailValue bounds one record in memory; CloudTrail events take up to 1 MB.
const maxTrailValue = 16 << 20

type valueLimit struct {
	r io.Reader
	n int
}

func (l *valueLimit) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, fmt.Errorf("log file: a record over %d MiB", maxTrailValue>>20)
	}
	n, err := l.r.Read(p[:min(len(p), l.n)])
	l.n -= n
	return n, err
}

// trailRecords decodes {"Records": [...]} one record at a time: busy accounts write files of
// tens of megabytes.
func trailRecords(body io.Reader, each func(json.RawMessage) error) error {
	zr, err := gzip.NewReader(body)
	if err != nil {
		return err
	}
	lim := &valueLimit{r: zr, n: maxTrailValue}
	dec := json.NewDecoder(lim)
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fmt.Errorf("log file: not a JSON object: %v", err)
	}
	for dec.More() {
		lim.n = maxTrailValue
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if t != "Records" {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return err
			}
			continue
		}
		if t, err := dec.Token(); err != nil || t != json.Delim('[') {
			return fmt.Errorf("log file: Records is not a list: %v", err)
		}
		for dec.More() {
			lim.n = maxTrailValue
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return err
			}
			if err := each(raw); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
	}
	return nil
}

// trailRefs collects the resource names of a record from its request and response.
func trailRefs(r trailRecord) []string {
	var refs []string
	var walk func(v any, key string, depth int)
	walk = func(v any, key string, depth int) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				walk(e, k, depth+1)
			}
		case []any:
			for _, e := range x {
				walk(e, key, depth)
			}
		case string:
			// name is the resource only at the top (EKS, ELB); deeper it is a state, zone or tag.
			if (trailKeys[key] || key == "name" && depth == 1) && x != "" && !slices.Contains(refs, x) {
				refs = append(refs, x)
			}
		}
	}
	for _, part := range []json.RawMessage{r.RequestParameters, r.ResponseElements} {
		var v any
		if len(part) > 0 && json.Unmarshal(part, &v) == nil {
			walk(v, "", 0)
		}
	}
	for _, res := range r.Resources {
		if res.ARN != "" && !slices.Contains(refs, res.ARN) {
			refs = append(refs, res.ARN)
		}
	}
	slices.Sort(refs)
	return refs
}
