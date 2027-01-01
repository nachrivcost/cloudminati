// Package conformance checks that a provider honours the contract in package provider.
//
// Every provider runs it from its own tests:
//
//	func TestConformance(t *testing.T) {
//		conformance.Run(t, myprovider.New(), conformance.Options{Account: &testAccount})
//	}
package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// Options configures the dynamic checks. Without Account only the descriptor is checked.
type Options struct {
	// Account is a test account the provider can reach (fake, recorded or lab).
	Account *provider.Account
	// ReconstructionSamples are audit events per provider type to run each Extract on.
	ReconstructionSamples map[string][]provider.AuditEvent
	// Timeout bounds each provider call. Default 1 minute.
	Timeout time.Duration
}

// Failure is one broken rule, with where it was found.
type Failure struct {
	Check   string
	Message string
}

func (f Failure) String() string { return f.Check + ": " + f.Message }

var (
	providerIDPattern     = regexp.MustCompile(`^[a-z][a-z0-9]*$`)
	normalizedTypePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	fieldPattern          = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// unknownScope is a scope no provider declares; collecting it must fail, never return nothing.
var unknownScope = provider.Scope{Region: provider.Global, Collector: "conformance.unknown"}

// errStop is returned by emit to check that Collect stops and returns it.
var errStop = errors.New("conformance: emit failed")

// Run reports every failure of Check as a test error, grouped by check.
func Run(t *testing.T, p provider.Provider, opts Options) {
	t.Helper()
	failures := Check(t.Context(), p, opts)
	for _, f := range failures {
		t.Errorf("%s", f)
	}
	if opts.Account == nil {
		t.Log("conformance: no test account given, only the descriptor was checked")
	}
}

// Check runs the suite and returns every failure found; nil means the provider conforms.
func Check(ctx context.Context, p provider.Provider, opts Options) []Failure {
	c := &checker{opts: opts}
	if c.opts.Timeout == 0 {
		c.opts.Timeout = time.Minute
	}
	d := p.Descriptor()
	c.descriptor(d)
	c.optional(p)
	c.reconstruction(d)
	if opts.Account != nil {
		c.dynamic(ctx, p, d, *opts.Account)
	}
	return c.failures
}

type checker struct {
	opts     Options
	failures []Failure
	types    map[string]provider.ResourceType
}

func (c *checker) fail(check, format string, args ...any) {
	c.failures = append(c.failures, Failure{Check: check, Message: fmt.Sprintf(format, args...)})
}

func (c *checker) descriptor(d provider.Descriptor) {
	const check = "descriptor"
	if !providerIDPattern.MatchString(d.ID) {
		c.fail(check, "ID %q must be lowercase letters and digits, starting with a letter (e.g. \"aws\")", d.ID)
	}
	if strings.TrimSpace(d.Name) == "" {
		c.fail(check, "Name is empty; it is shown in the UI")
	}
	if len(d.ResourceTypes) == 0 {
		c.fail(check, "declares no ResourceTypes; a provider must inventory at least one type")
	}

	normalized := map[string]bool{}
	for _, nt := range provider.BuiltinNormalizedTypes {
		normalized[nt.ID] = true
	}
	for _, nt := range d.NormalizedTypes {
		check := "normalized type " + nt.ID
		switch {
		case !normalizedTypePattern.MatchString(nt.ID):
			c.fail(check, "ID must be snake_case, e.g. \"message_queue\"")
		case normalized[nt.ID]:
			c.fail(check, "already exists (built-in or declared twice); reuse it instead of registering it")
		}
		if strings.TrimSpace(nt.LabelES) == "" {
			c.fail(check, "LabelES is empty; the UI needs a Spanish label")
		}
		normalized[nt.ID] = true
	}

	seen := map[string]bool{}
	for _, rt := range d.ResourceTypes {
		c.resourceType(d.ID, rt, normalized, seen)
	}

	for _, m := range d.EventMappings {
		check := "event mapping " + m.EventName
		if m.EventName == "" {
			c.fail("event mapping", "EventName is empty (mapping for %q)", m.ProviderType)
		}
		if !seen[m.ProviderType] {
			c.fail(check, "ProviderType %q is not one of the declared ResourceTypes", m.ProviderType)
		}
		if len(m.ChangeKinds) == 0 {
			c.fail(check, "declares no ChangeKinds; correlation needs at least one")
		}
		for _, k := range m.ChangeKinds {
			if !slices.Contains(provider.ChangeKinds, k) {
				c.fail(check, "unknown change kind %q (valid: %v)", k, provider.ChangeKinds)
			}
		}
	}
	for _, rt := range d.ResourceTypes {
		if rt.Reconstruction == nil {
			continue
		}
		for _, ev := range rt.Reconstruction.CreateEvents {
			c.mapped(d, rt.ProviderType, ev, provider.ChangeCreate)
		}
		for _, ev := range rt.Reconstruction.DeleteEvents {
			c.mapped(d, rt.ProviderType, ev, provider.ChangeDelete)
		}
	}
}

func (c *checker) resourceType(providerID string, rt provider.ResourceType, normalized, seen map[string]bool) {
	check := "resource type " + rt.ProviderType
	if !strings.HasPrefix(rt.ProviderType, providerID+".") || strings.Count(rt.ProviderType, ".") < 2 {
		c.fail(check, "ProviderType must be \"%s.<service>.<kind>\", e.g. \"%s.ec2.instance\"", providerID, providerID)
	}
	if seen[rt.ProviderType] {
		c.fail(check, "declared twice")
	}
	seen[rt.ProviderType] = true
	if !normalized[rt.NormalizedType] {
		c.fail(check, "NormalizedType %q is not built-in nor registered in Descriptor.NormalizedTypes", rt.NormalizedType)
	}
	if rt.Placement != provider.PlacementRegional && rt.Placement != provider.PlacementGlobal {
		c.fail(check, "Placement %q must be %q or %q", rt.Placement, provider.PlacementRegional, provider.PlacementGlobal)
	}
	if len(rt.TrackedFields) == 0 {
		c.fail(check, "declares no TrackedFields; changes could not be detected")
	}
	for i, f := range rt.TrackedFields {
		if !fieldPattern.MatchString(f) {
			c.fail(check, "tracked field %q must be snake_case: a resource field (name, state, tags, ips, fqdns, version) or an attributes key", f)
		}
		if slices.Contains(rt.TrackedFields[:i], f) {
			c.fail(check, "tracked field %q listed twice", f)
		}
	}
	for field, kind := range rt.FieldChangeKinds {
		if !slices.Contains(rt.TrackedFields, field) {
			c.fail(check, "FieldChangeKinds has %q, which is not in TrackedFields", field)
		}
		if !slices.Contains(provider.ChangeKinds, kind) || kind == provider.ChangeCreate || kind == provider.ChangeDelete {
			c.fail(check, "field %q has change kind %q; use rename, tags, state, size, version, network or other", field, kind)
		}
	}
	switch r := rt.Reconstruction; {
	case r == nil && strings.TrimSpace(rt.NoReconstructionReason) == "":
		c.fail(check, "declares neither Reconstruction nor NoReconstructionReason; every type must be reconstructible or justify why not")
	case r != nil && rt.NoReconstructionReason != "":
		c.fail(check, "declares both Reconstruction and NoReconstructionReason")
	case r != nil:
		if len(r.CreateEvents) == 0 || len(r.DeleteEvents) == 0 {
			c.fail(check, "Reconstruction needs at least one create and one delete event")
		}
		if r.Extract == nil {
			c.fail(check, "Reconstruction.Extract is nil")
		}
	}
}

func (c *checker) mapped(d provider.Descriptor, providerType, event string, kind provider.ChangeKind) {
	for _, m := range d.EventMappings {
		if m.EventName == event && m.ProviderType == providerType && slices.Contains(m.ChangeKinds, kind) {
			return
		}
	}
	c.fail("resource type "+providerType, "reconstruction event %q has no EventMapping with change kind %q", event, kind)
}

func (c *checker) optional(p provider.Provider) {
	pc, ok := p.(provider.ProductCataloger)
	if !ok {
		return
	}
	seen := map[string]bool{}
	for _, a := range pc.ProductCatalog() {
		check := "product catalog " + a.Match
		if a.Match == "" || a.Product == "" || a.Ecosystem == "" {
			c.fail("product catalog", "alias %+v needs Match, Product and Ecosystem", a)
		}
		if seen[a.Match] {
			c.fail(check, "declared twice")
		}
		seen[a.Match] = true
	}
}

func (c *checker) call(ctx context.Context, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, c.opts.Timeout)
	defer cancel()
	return fn(ctx)
}

func (c *checker) dynamic(ctx context.Context, p provider.Provider, d provider.Descriptor, account provider.Account) {
	var report provider.AccessReport
	err := c.call(ctx, func(ctx context.Context) (err error) {
		report, err = p.ValidateAccess(ctx, account)
		return err
	})
	switch {
	case err != nil:
		c.fail("ValidateAccess", "returned an error: %v", err)
	case len(report.Services) == 0:
		c.fail("ValidateAccess", "the report has no service checks")
	case !report.OK():
		c.fail("ValidateAccess", "the test account should pass every check: %+v", report.Services)
	}

	var scopes []provider.Scope
	err = c.call(ctx, func(ctx context.Context) (err error) {
		scopes, err = p.ListScopes(ctx, account)
		return err
	})
	if err != nil {
		c.fail("ListScopes", "returned an error: %v", err)
	} else if len(scopes) == 0 {
		c.fail("ListScopes", "returned no scopes")
	}
	seenScopes := map[provider.Scope]bool{}
	for _, s := range scopes {
		if s.Region == "" || s.Collector == "" {
			c.fail("ListScopes", "scope %+v needs Region (or provider.Global) and Collector", s)
		}
		if seenScopes[s] {
			c.fail("ListScopes", "scope %s returned twice", s)
		}
		seenScopes[s] = true
	}

	types := map[string]provider.ResourceType{}
	for _, rt := range d.ResourceTypes {
		types[rt.ProviderType] = rt
	}
	c.types = types
	ids := map[string]bool{}
	first := c.collect(ctx, p, account, scopes, func(check string, s provider.Scope, r provider.Resource) {
		c.resource(check, s, r, types, ids)
	})
	c.stable(ctx, p, account, scopes, first)
	c.contract(ctx, p, account, scopes)
	c.audit(ctx, p, d, account)
}

// collect runs every scope and returns the tracked content of each resource by type and id.
func (c *checker) collect(ctx context.Context, p provider.Provider, account provider.Account, scopes []provider.Scope, each func(string, provider.Scope, provider.Resource)) map[string]string {
	out := map[string]string{}
	for _, s := range scopes {
		check := "Collect " + s.String()
		err := c.call(ctx, func(ctx context.Context) error {
			return p.Collect(ctx, account, s, func(r provider.Resource) error {
				if each != nil {
					each(check, s, r)
				}
				out[r.ProviderType+"/"+r.NativeID] = string(c.tracked(r))
				return nil
			})
		})
		if err != nil {
			c.fail(check, "returned an error: %v", err)
		}
	}
	return out
}

// stable collects again: an unchanged account must give the same resources and tracked fields,
// or every sync would record changes and deletions that did not happen.
func (c *checker) stable(ctx context.Context, p provider.Provider, account provider.Account, scopes []provider.Scope, first map[string]string) {
	const check = "stable"
	second := c.collect(ctx, p, account, scopes, nil)
	keys := make([]string, 0, len(first)+len(second))
	for k := range first {
		keys = append(keys, k)
	}
	for k := range second {
		if _, ok := first[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		a, inFirst := first[k]
		b, inSecond := second[k]
		switch {
		case !inSecond:
			c.fail(check, "%s missing from a second collection of the same account", k)
		case !inFirst:
			c.fail(check, "%s only in the second collection; NativeID must not change between runs", k)
		case a != b:
			c.fail(check, "%s tracked fields changed between two collections: %s -> %s", k, a, b)
		}
	}
}

// contract checks the rules the syncer relies on to never take a failed scope as empty.
func (c *checker) contract(ctx context.Context, p provider.Provider, account provider.Account, scopes []provider.Scope) {
	err := c.call(ctx, func(ctx context.Context) error {
		return p.Collect(ctx, account, unknownScope, func(provider.Resource) error { return nil })
	})
	if err == nil {
		c.fail("Collect "+unknownScope.String(), "an unknown collector must return an error, not an empty scope")
	}

	if len(scopes) > 0 {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if err := p.Collect(cancelled, account, scopes[0], func(provider.Resource) error { return nil }); err == nil {
			c.fail("Collect "+scopes[0].String(), "returned nil with a cancelled context; an empty result would delete the scope's resources")
		}
	}

	for _, s := range scopes {
		calls := 0
		err := c.call(ctx, func(ctx context.Context) error {
			return p.Collect(ctx, account, s, func(provider.Resource) error { calls++; return errStop })
		})
		if calls == 0 {
			continue
		}
		check := "Collect " + s.String()
		if !errors.Is(err, errStop) {
			c.fail(check, "must return the error of emit (wrapped with %%w), got %v", err)
		}
		if calls > 1 {
			c.fail(check, "called emit %d times after it failed; stop at the first error", calls-1)
		}
		return
	}
}

// tracked is the content the syncer hashes: the tracked fields, with IPs and FQDNs sorted and
// attributes as JSON.
func (c *checker) tracked(r provider.Resource) []byte {
	rt, ok := c.types[r.ProviderType]
	if !ok {
		return nil
	}
	attrs, _ := json.Marshal(r.Attributes)
	var attrMap map[string]json.RawMessage
	_ = json.Unmarshal(attrs, &attrMap)
	out := map[string]any{}
	for _, f := range rt.TrackedFields {
		switch f {
		case "name":
			out[f] = r.Name
		case "state":
			out[f] = r.State
		case "tags":
			out[f] = r.Tags
		case "version":
			if r.Version != nil {
				out[f] = r.Version.Raw
			}
		case "ips":
			ips := make([]string, 0, len(r.IPs))
			for _, ip := range r.IPs {
				ips = append(ips, ip.Addr.String()+"/"+string(ip.Kind))
			}
			sort.Strings(ips)
			out[f] = slices.Compact(ips)
		case "fqdns":
			fs := slices.Clone(r.FQDNs)
			sort.Strings(fs)
			out[f] = slices.Compact(fs)
		default:
			out[f] = attrMap[f]
		}
	}
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(out)
	return bytes.TrimSpace(b.Bytes())
}

func (c *checker) resource(check string, s provider.Scope, r provider.Resource, types map[string]provider.ResourceType, ids map[string]bool) {
	rt, ok := types[r.ProviderType]
	if !ok {
		c.fail(check, "emitted type %q, which the descriptor does not declare", r.ProviderType)
		return
	}
	check += " " + r.ProviderType + " " + r.NativeID
	if r.NativeID == "" {
		c.fail(check, "NativeID is empty")
	}
	if key := r.ProviderType + "/" + r.NativeID; ids[key] {
		c.fail(check, "emitted twice in the same account")
	} else {
		ids[key] = true
	}
	switch {
	case rt.Placement == provider.PlacementGlobal && r.Region != provider.Global:
		c.fail(check, "global type must have Region %q, got %q", provider.Global, r.Region)
	case rt.Placement == provider.PlacementRegional && s.Region == provider.Global && (r.Region == "" || r.Region == provider.Global):
		c.fail(check, "regional type from a global scope must carry its own Region")
	case rt.Placement == provider.PlacementRegional && s.Region != provider.Global && r.Region != s.Region:
		c.fail(check, "Region %q differs from the scope region %q", r.Region, s.Region)
	}
	if v := r.Version; v != nil {
		if v.Raw == "" || v.Ecosystem == "" {
			c.fail(check, "Version needs Raw and Ecosystem: %+v", *v)
		}
		if v.Precision < 0 {
			c.fail(check, "Version.Precision is negative")
		}
	}
	for _, ip := range r.IPs {
		if !ip.Addr.IsValid() {
			c.fail(check, "has an invalid IP")
		}
		if ip.Kind != provider.IPPublic && ip.Kind != provider.IPPrivate {
			c.fail(check, "IP %s has kind %q; use public or private", ip.Addr, ip.Kind)
		}
	}
	for _, f := range r.FQDNs {
		if f == "" || f != strings.ToLower(f) || strings.HasSuffix(f, ".") {
			c.fail(check, "FQDN %q must be lowercase and without a trailing dot", f)
		}
	}
}

func (c *checker) audit(ctx context.Context, p provider.Provider, d provider.Descriptor, account provider.Account) {
	const check = "FetchAuditEvents"
	eventIDs := map[string]bool{}
	_, err := func() ([]provider.AuditCursor, error) {
		ctx, cancel := context.WithTimeout(ctx, c.opts.Timeout)
		defer cancel()
		return p.FetchAuditEvents(ctx, []provider.Account{account}, nil, func(e provider.AuditEvent) error {
			c.event(check, d, account, e, eventIDs)
			return nil
		})
	}()
	if err != nil && !errors.Is(err, provider.ErrNotSupported) {
		c.fail(check, "returned an error (use provider.ErrNotSupported if there is no audit source): %v", err)
	}
}

func (c *checker) event(check string, d provider.Descriptor, account provider.Account, e provider.AuditEvent, ids map[string]bool) {
	check += " " + e.EventID
	if e.EventID == "" {
		c.fail(check, "EventID is empty; it deduplicates overlapping reads")
	} else if ids[e.EventID] {
		c.fail(check, "emitted twice")
	}
	ids[e.EventID] = true
	if e.AccountExternalID != account.ExternalID {
		c.fail(check, "AccountExternalID %q is not the requested account", e.AccountExternalID)
	}
	if e.OccurredAt.IsZero() || e.EventName == "" {
		c.fail(check, "needs OccurredAt and EventName")
	}
	switch e.Author.Type {
	case provider.AuthorPerson, provider.AuthorMachine, provider.AuthorProviderService:
		if e.Author.ID == "" {
			c.fail(check, "author of type %q has no ID", e.Author.Type)
		}
	case provider.AuthorUnknown:
		if e.Author.UnknownReason == "" {
			c.fail(check, "unknown author without UnknownReason")
		}
	default:
		c.fail(check, "author type %q is not person, machine, provider_service or unknown", e.Author.Type)
	}
	if e.Author.RawType == "" {
		c.fail(check, "Author.RawType is empty; the original type is always kept")
	}
	mapped := slices.ContainsFunc(d.EventMappings, func(m provider.EventMapping) bool { return m.EventName == e.EventName })
	if mapped && len(e.ResourceRefs) == 0 {
		c.fail(check, "mapped event %q has no ResourceRefs", e.EventName)
	}
}

func (c *checker) reconstruction(d provider.Descriptor) {
	for _, rt := range d.ResourceTypes {
		samples := c.opts.ReconstructionSamples[rt.ProviderType]
		if rt.Reconstruction == nil || rt.Reconstruction.Extract == nil || len(samples) == 0 {
			continue
		}
		check := "Reconstruction " + rt.ProviderType
		for _, e := range samples {
			rs, err := rt.Reconstruction.Extract(e)
			if err != nil {
				c.fail(check, "Extract(%s) failed: %v", e.EventName, err)
				continue
			}
			if len(rs) == 0 {
				c.fail(check, "Extract(%s) returned no resource", e.EventName)
			}
			for _, r := range rs {
				if r.ProviderType != rt.ProviderType || r.NativeID == "" {
					c.fail(check, "Extract(%s) must return the type %q with a NativeID, got %q %q", e.EventName, rt.ProviderType, r.ProviderType, r.NativeID)
				}
			}
		}
	}
}
