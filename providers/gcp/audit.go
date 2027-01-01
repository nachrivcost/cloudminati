package gcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/time/rate"
	logging "google.golang.org/api/logging/v2"
	"google.golang.org/api/option"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

const (
	// auditSource is the cursor source of the Admin Activity log of a project.
	auditSource = "cloudaudit:activity"
	// auditBatch is the most projects one entries.list request can name (https://docs.cloud.google.com/logging/quotas).
	auditBatch = 100
	// auditInterval keeps entries.list below 60 requests per minute and project (https://docs.cloud.google.com/logging/quotas).
	auditInterval = 1200 * time.Millisecond
	// auditWindow is the retention of the _Required bucket, minus a margin (https://docs.cloud.google.com/logging/quotas).
	auditWindow   = 399 * 24 * time.Hour
	auditPageSize = 1000
)

// auditServices are the services of the inventoried types; the rest, mostly k8s.io from GKE,
// would spend the quota on events that are never used.
var auditServices = []string{
	"compute.googleapis.com", "container.googleapis.com", "cloudsql.googleapis.com",
	"storage.googleapis.com", "run.googleapis.com", "cloudfunctions.googleapis.com", "certificatemanager.googleapis.com",
	"cloudkms.googleapis.com",
}

// auditLimiter returns the shared entries.list limiter of a quota project or credential.
func (p *Provider) auditLimiter(key string) *rate.Limiter {
	l, _ := p.limiters.LoadOrStore(key, rate.NewLimiter(rate.Every(auditInterval), 1))
	return l.(*rate.Limiter)
}

// quotaProject is the quota_project_id of the credential file, the standard way to choose the
// project billed for client-based APIs such as Cloud Logging (https://docs.cloud.google.com/docs/quotas/quota-project).
func (p *Provider) quotaProject(ctx context.Context, a provider.Account) string {
	if p.cfg.Endpoint != "" {
		return ""
	}
	c, err := p.credentials(ctx, a)
	if err != nil || len(c.JSON) == 0 {
		return ""
	}
	var f struct {
		QuotaProjectID string `json:"quota_project_id"`
	}
	_ = json.Unmarshal(c.JSON, &f)
	return f.QuotaProjectID
}

// FetchAuditEvents implements provider.Provider: Admin Activity entries of the inventoried
// services, up to 100 projects per entries.list request.
func (p *Provider) FetchAuditEvents(ctx context.Context, accounts []provider.Account, cursors []provider.AuditCursor, emit func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	now := p.now().UTC().Truncate(time.Second)
	known := map[string]time.Time{}
	for _, c := range cursors {
		if c.Source == auditSource {
			known[c.AccountExternalID] = c.Time
		}
	}
	// Projects of one connection share the credential, so they go in the same requests.
	groups := map[string][]provider.Account{}
	var keys []string
	for _, a := range accounts {
		k := cacheKey(a)
		if groups[k] == nil {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], a)
	}
	var next []provider.AuditCursor
	var errs []error
	for _, k := range keys {
		for batch := range slices.Chunk(groups[k], auditBatch) {
			from := now
			for _, a := range batch {
				if t, ok := known[a.ExternalID]; ok {
					from = minTime(from, t)
				}
			}
			from = from.Add(-provider.AuditOverlap)
			if oldest := now.Add(-auditWindow); from.Before(oldest) {
				from = oldest
			}
			read, err := p.readAudit(ctx, batch, from, now, emit)
			var ee emitError
			if errors.As(err, &ee) {
				return next, ee.err
			}
			if err != nil {
				errs = append(errs, err)
			}
			for _, a := range batch {
				if t, ok := known[a.ExternalID]; err != nil && (!ok || !read.After(t)) {
					continue
				}
				next = append(next, provider.AuditCursor{AccountExternalID: a.ExternalID, Source: auditSource, Time: read})
			}
		}
	}
	return next, errors.Join(errs...)
}

type emitError struct{ err error }

func (e emitError) Error() string { return e.err.Error() }

// readAudit reads the entries in [from, to], oldest first, and returns the time it got to.
func (p *Provider) readAudit(ctx context.Context, batch []provider.Account, from, to time.Time, emit func(provider.AuditEvent) error) (time.Time, error) {
	read := from
	opts, err := p.options(ctx, batch[0])
	if err != nil {
		return read, err
	}
	limKey := cacheKey(batch[0])
	if qp := p.quotaProject(ctx, batch[0]); qp != "" {
		opts = append(opts, option.WithQuotaProject(qp))
		limKey = "quota:" + qp
	}
	if p.cfg.Endpoint != "" {
		opts = append(opts, option.WithEndpoint(p.cfg.Endpoint+"/"))
	}
	svc, err := logging.NewService(ctx, opts...)
	if err != nil {
		return read, err
	}
	projects := map[string]bool{}
	names := make([]string, 0, len(batch))
	for _, a := range batch {
		projects[a.ExternalID] = true
		names = append(names, "projects/"+a.ExternalID)
	}
	req := &logging.ListLogEntriesRequest{
		ResourceNames: names, OrderBy: "timestamp asc", PageSize: auditPageSize,
		Filter: fmt.Sprintf(`log_id("cloudaudit.googleapis.com/activity") AND timestamp>="%s" AND timestamp<="%s" AND protoPayload.serviceName=("%s")`,
			from.Format(time.RFC3339), to.Format(time.RFC3339), strings.Join(auditServices, `" OR "`)),
	}
	lim := p.auditLimiter(limKey)
	for {
		if err := lim.Wait(ctx); err != nil {
			return read, err
		}
		out, err := svc.Entries.List(req).Context(ctx).Do()
		if err != nil {
			return read, wrap("entries.list", err)
		}
		for _, e := range out.Entries {
			ev, ok := auditEvent(e)
			if !ok || !projects[ev.AccountExternalID] {
				continue
			}
			if err := emit(ev); err != nil {
				return read, emitError{err}
			}
		}
		if out.NextPageToken == "" {
			return to, nil
		}
		if n := len(out.Entries); n > 0 {
			if t, err := time.Parse(time.RFC3339Nano, out.Entries[n-1].Timestamp); err == nil && t.After(read) {
				read = t.UTC().Truncate(time.Second)
			}
		}
		req.PageToken = out.NextPageToken
	}
}

// auditLog holds the fields read from protoPayload (google.cloud.audit.AuditLog (https://docs.cloud.google.com/logging/docs/audit)).
type auditLog struct {
	ServiceName        string             `json:"serviceName"`
	MethodName         string             `json:"methodName"`
	ResourceName       string             `json:"resourceName"`
	AuthenticationInfo authenticationInfo `json:"authenticationInfo"`
	Status             struct {
		Code int `json:"code"`
	} `json:"status"`
	Response struct {
		TargetID string `json:"targetId"`
	} `json:"response"`
}

type authenticationInfo struct {
	PrincipalEmail   string `json:"principalEmail"`
	PrincipalSubject string `json:"principalSubject"`
	// Delegation is the impersonation chain, original caller first (https://docs.cloud.google.com/logging/docs/audit).
	Delegation []struct {
		FirstPartyPrincipal struct {
			PrincipalEmail string `json:"principalEmail"`
		} `json:"firstPartyPrincipal"`
		ThirdPartyPrincipal json.RawMessage `json:"thirdPartyPrincipal"`
	} `json:"serviceAccountDelegationInfo"`
}

// auditEvent normalizes one entry. Failed calls and the closing entry of a long-running
// operation, which repeats its first one, are skipped, and so is an unreadable entry, which
// would stop the read for good.
func auditEvent(e *logging.LogEntry) (provider.AuditEvent, bool) {
	if e.Operation != nil && e.Operation.Last && !e.Operation.First {
		return provider.AuditEvent{}, false
	}
	var pl auditLog
	// A field of another type is left empty: the caller of the API chooses the request.
	var wrongType *json.UnmarshalTypeError
	if err := json.Unmarshal(e.ProtoPayload, &pl); err != nil && !errors.As(err, &wrongType) {
		return provider.AuditEvent{}, false
	}
	if pl.Status.Code != 0 {
		return provider.AuditEvent{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, e.Timestamp)
	if err != nil {
		return provider.AuditEvent{}, false
	}
	project := projectOf(e.LogName)
	raw, _ := json.Marshal(e)
	return provider.AuditEvent{
		EventID:           project + "/" + e.InsertId,
		AccountExternalID: project,
		OccurredAt:        at.UTC(),
		EventName:         methodName(pl.MethodName),
		Region:            auditRegion(e, pl.ResourceName),
		ResourceRefs:      auditRefs(e, pl),
		Author:            author(pl.AuthenticationInfo),
		Raw:               raw,
	}, true
}

// projectOf is P in projects/P/logs/...
func projectOf(logName string) string {
	parts := strings.Split(logName, "/")
	if len(parts) > 1 && parts[0] == "projects" {
		return parts[1]
	}
	return ""
}

var versionPart = regexp.MustCompile(`^(v\d+((alpha|beta)\d*)?|alpha|beta)$`)

// methodName drops the API version, so v1.compute.instances.insert and beta.compute.instances.insert,
// or the v1 and v2 of a Google API, map alike: compute.instances.insert, google.cloud.run.Services.CreateService.
func methodName(m string) string {
	parts := strings.Split(m, ".")
	return strings.Join(slices.DeleteFunc(parts, versionPart.MatchString), ".")
}

// auditRegion is the region of the affected resource, or empty for global ones.
func auditRegion(e *logging.LogEntry, resourceName string) string {
	var l map[string]string
	if e.Resource != nil {
		l = e.Resource.Labels
	}
	for _, v := range []string{l["zone"], l["region"], l["location"], segmentAfter(resourceName, "zones"), segmentAfter(resourceName, "regions"), segmentAfter(resourceName, "locations")} {
		switch {
		case v == "" || v == "global" || v == "-":
			continue
		case zonePattern.MatchString(v):
			return regionOfZone(v)
		case regionPattern.MatchString(v):
			return v
		}
	}
	return ""
}

var (
	zonePattern   = regexp.MustCompile(`^[a-z]+-[a-z]+\d+-[a-z]$`)
	regionPattern = regexp.MustCompile(`^[a-z]+-[a-z]+\d+$`)
)

// segmentAfter returns the path segment after key, e.g. "zones" in projects/p/zones/z/instances/i.
func segmentAfter(path, key string) string {
	parts := strings.Split(path, "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == key {
			return parts[i+1]
		}
	}
	return ""
}

// auditRefs are the identifiers the resource may be stored under: the full resource name, its
// last segment (the name), the numeric id of Compute and the id in the resource labels.
func auditRefs(e *logging.LogEntry, pl auditLog) []string {
	refs := []string{}
	add := func(s string) {
		if s != "" && !slices.Contains(refs, s) {
			refs = append(refs, s)
		}
	}
	add(pl.ResourceName)
	if pl.ResourceName != "" {
		add(lastSegment(pl.ResourceName))
	}
	// Version calls name the version; the inventoried resource is its key.
	if key, _, ok := strings.Cut(pl.ResourceName, "/cryptoKeyVersions/"); ok {
		add(key)
	}
	add(pl.Response.TargetID)
	if e.Resource != nil {
		for _, k := range []string{"instance_id", "cluster_name", "database_id", "bucket_name", "service_name", "function_name"} {
			add(e.Resource.Labels[k])
		}
	}
	return refs
}

// author maps authenticationInfo to the author types, without heuristics. With
// impersonation the original caller is the author and the service account its role.
func author(ai authenticationInfo) provider.Author {
	a := provider.Author{RawType: subjectType(ai.PrincipalSubject, ai.PrincipalEmail)}
	email := ai.PrincipalEmail
	if len(ai.Delegation) > 0 {
		a.RawType += "+delegation"
		a.Role = email
		email = ai.Delegation[0].FirstPartyPrincipal.PrincipalEmail
		a.Session = email
	}
	a.Type, a.ID = principalType(email), email
	if a.Type == provider.AuthorUnknown {
		a.ID, a.UnknownReason = "", provider.UnknownProviderUnknown
	}
	return a
}

// subjectType is the kind in principalSubject (user:, serviceAccount:, …) (https://docs.cloud.google.com/logging/docs/audit).
func subjectType(subject, email string) string {
	if k, _, ok := strings.Cut(subject, ":"); ok && k != "" {
		return k
	}
	if email == "" {
		return "missing"
	}
	return "email"
}

// serviceAgent is the name of a service agent: service-<project number> (https://docs.cloud.google.com/iam/docs/service-agents). Anyone may name a
// service account service-deploy.
var serviceAgent = regexp.MustCompile(`^service-\d+$`)

// principalType classifies an email: Google service agents (https://docs.cloud.google.com/iam/docs/service-agents) are the provider's service,
// other service accounts are machines and the rest are people.
func principalType(email string) provider.AuthorType {
	local, domain, ok := strings.Cut(email, "@")
	switch {
	case !ok || local == "":
		return provider.AuthorUnknown
	case domain == "cloudservices.gserviceaccount.com",
		strings.HasPrefix(domain, "gcp-sa-") && strings.HasSuffix(domain, ".iam.gserviceaccount.com"),
		serviceAgent.MatchString(local) && strings.HasSuffix(domain, ".iam.gserviceaccount.com"):
		return provider.AuthorProviderService
	case strings.HasSuffix(domain, ".gserviceaccount.com"):
		return provider.AuthorMachine
	}
	return provider.AuthorPerson
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
