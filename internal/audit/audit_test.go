package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/catalog"
	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// fakeTrail is an "aws" provider whose audit log is a fixed list; reads overlap like the real one.
type fakeTrail struct {
	events []provider.AuditEvent
	err    error
	// partial returns the cursor of one source even when err is set.
	partial bool
	got     []provider.AuditCursor
	account provider.Account
	now     time.Time
	// behind is how far before now the read got.
	behind time.Duration
}

func (f *fakeTrail) Descriptor() provider.Descriptor {
	return provider.Descriptor{
		ID: "aws", Name: "fake",
		ResourceTypes: []provider.ResourceType{{
			ProviderType: "aws.ec2.instance", NormalizedType: "vm", Placement: provider.PlacementRegional,
			TrackedFields: []string{"state", "tags"}, Reconstruction: fakeReconstruction,
			FieldChangeKinds: map[string]provider.ChangeKind{"state": provider.ChangeState, "tags": provider.ChangeTags},
		}},
		EventMappings: []provider.EventMapping{
			{EventName: "RunInstances", ProviderType: "aws.ec2.instance", ChangeKinds: []provider.ChangeKind{provider.ChangeCreate}},
			{EventName: "StopInstances", ProviderType: "aws.ec2.instance", ChangeKinds: []provider.ChangeKind{provider.ChangeState}},
			{EventName: "StartInstances", ProviderType: "aws.ec2.instance", ChangeKinds: []provider.ChangeKind{provider.ChangeState}},
			{EventName: "CreateTags", ProviderType: "aws.ec2.instance", ChangeKinds: []provider.ChangeKind{provider.ChangeTags}},
			{EventName: "TerminateInstances", ProviderType: "aws.ec2.instance", ChangeKinds: []provider.ChangeKind{provider.ChangeDelete, provider.ChangeState}},
		},
	}
}
func (f *fakeTrail) ValidateAccess(context.Context, provider.Account) (provider.AccessReport, error) {
	return provider.AccessReport{}, nil
}
func (f *fakeTrail) ListScopes(context.Context, provider.Account) ([]provider.Scope, error) {
	return nil, nil
}
func (f *fakeTrail) Collect(context.Context, provider.Account, provider.Scope, func(provider.Resource) error) error {
	return nil
}
func (f *fakeTrail) FetchAuditEvents(_ context.Context, accounts []provider.Account, cursors []provider.AuditCursor, emit func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	f.got, f.account = cursors, accounts[0]
	from := f.now.Add(-provider.AuditOverlap)
	for _, c := range cursors {
		from = c.Time.Add(-provider.AuditOverlap)
	}
	for _, e := range f.events {
		if e.OccurredAt.Before(from) {
			continue
		}
		if err := emit(e); err != nil {
			return nil, err
		}
	}
	next := []provider.AuditCursor{{AccountExternalID: accounts[0].ExternalID, Source: "cloudtrail:eu-west-1", Time: f.now.Add(-f.behind)}}
	if f.err != nil && !f.partial {
		return nil, f.err
	}
	return next, f.err
}

type env struct {
	svc   *Service
	trail *fakeTrail
	q     *store.Queries
	acc   store.CloudAccount
	now   time.Time
	pool  *pgxpool.Pool
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	trail := &fakeTrail{}
	reg, err := provider.NewRegistry(trail)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Sync(ctx, pool, reg); err != nil {
		t.Fatal(err)
	}
	vault, _ := secrets.Open(ctx, pool, secrets.StaticKeys{})
	if _, err := pool.Exec(ctx, "INSERT INTO cloud_connections (provider, name, credential_mode, default_role_name) VALUES ('aws', 'hub', 'ambient', 'CloudminatiReadOnly')"); err != nil {
		t.Fatal(err)
	}
	h := hierarchy.New(pool, []string{"aws"})
	c, _ := h.CreateClient(ctx, "ACME")
	p, _ := h.CreateProject(ctx, c.ID, "web")
	acc, err := h.CreateAccount(ctx, hierarchy.NewAccount{Provider: "aws", ExternalID: "111122223333", ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{svc: New(pool, reg, connections.New(pool, vault), slog.New(slog.DiscardHandler)), trail: trail, q: store.New(pool), acc: acc,
		now: time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)}
	e.svc.now = func() time.Time { return e.now }
	e.pool = pool
	return e
}

func event(i int, at time.Time) provider.AuditEvent {
	return provider.AuditEvent{
		EventID: fmt.Sprintf("ev-%d", i), AccountExternalID: "111122223333", OccurredAt: at, EventName: "RunInstances",
		ResourceRefs: []string{fmt.Sprintf("i-%d", i)}, Raw: []byte(`{"eventName":"RunInstances"}`),
		Author: provider.Author{Type: provider.AuthorMachine, ID: "Terraform", Role: "Terraform", Session: "s", RawType: "AssumedRole"},
	}
}

func (e *env) run(t *testing.T) Result {
	t.Helper()
	e.trail.now = e.now
	res, err := e.svc.Run(context.Background(), e.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestRunStoresEventsOnceAndMovesCursor(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.trail.events = []provider.AuditEvent{event(1, e.now.Add(-time.Minute)), event(2, e.now.Add(-2*time.Minute))}
	if res := e.run(t); res.Status != StatusOK || res.Read != 2 || res.New != 2 {
		t.Fatalf("first read = %+v", res)
	}

	// 10 min later the overlap repeats both events; only the new one is stored.
	e.now = e.now.Add(10 * time.Minute)
	e.trail.events = append(e.trail.events, event(3, e.now.Add(-time.Minute)))
	if res := e.run(t); res.Read != 3 || res.New != 1 {
		t.Fatalf("second read = %+v", res)
	}
	if len(e.trail.got) != 1 || !e.trail.got[0].Time.Equal(e.now.Add(-10*time.Minute)) || e.trail.got[0].Source != "cloudtrail:eu-west-1" {
		t.Errorf("cursors passed = %+v", e.trail.got)
	}

	var n int
	var principal []byte
	if err := e.svc.pool.QueryRow(ctx, "SELECT count(*), max(principal::text) FROM audit_events WHERE account_id = $1", e.acc.ID).Scan(&n, &principal); err != nil {
		t.Fatal(err)
	}
	var p map[string]string
	_ = json.Unmarshal(principal, &p)
	if n != 3 || p["type"] != "machine" || p["id"] != "Terraform" || p["raw_type"] != "AssumedRole" {
		t.Errorf("stored %d events, principal %s", n, principal)
	}
	acc, _ := e.q.GetAccount(ctx, e.acc.ID)
	if acc.AuditStatus == nil || *acc.AuditStatus != StatusOK || acc.AuditCheckedAt == nil {
		t.Errorf("account audit = %v %v", acc.AuditStatus, acc.AuditCheckedAt)
	}

	// Purge removes what is older than the retention.
	e.now = e.now.Add(Retention + time.Hour)
	if deleted, err := e.svc.Purge(ctx); err != nil || deleted != 3 {
		t.Errorf("purged %d %v", deleted, err)
	}
}

func TestRunStatuses(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		err     error
		partial bool
		want    string
		cursor  bool
	}{
		{"denied", fmt.Errorf("LookupEvents: %w", provider.ErrNoAccess), false, StatusUnavailable, false},
		{"one region denied", fmt.Errorf("LookupEvents: %w", provider.ErrNoAccess), true, StatusPartial, true},
		{"not supported", provider.ErrNotSupported, false, StatusNotSupported, false},
		{"other", errors.New("boom"), false, StatusError, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := setup(t)
			e.trail.err, e.trail.partial = c.err, c.partial
			if res := e.run(t); res.Status != c.want {
				t.Errorf("status = %s, want %s", res.Status, c.want)
			}
			rows, _ := e.q.AuditCursors(ctx, e.acc.ID)
			if (len(rows) > 0) != c.cursor {
				t.Errorf("cursors = %+v", rows)
			}
			acc, _ := e.q.GetAccount(ctx, e.acc.ID)
			if acc.AuditStatus == nil || *acc.AuditStatus != c.want {
				t.Errorf("account audit status = %v", acc.AuditStatus)
			}
		})
	}
}

// syncAt records a finished sync that started at t.
func (e *env) syncAt(t *testing.T, at time.Time) {
	t.Helper()
	ctx := context.Background()
	run, err := e.q.CreateSyncRun(ctx, store.CreateSyncRunParams{AccountID: e.acc.ID, Trigger: "scheduled"})
	if err != nil {
		t.Fatal(err)
	}
	_ = e.q.StartSyncRun(ctx, store.StartSyncRunParams{ID: run.ID, Now: at})
	_ = e.q.FinishSyncRun(ctx, store.FinishSyncRunParams{ID: run.ID, Status: "completed", Now: at.Add(time.Minute), Scopes: []byte("[]"), Stats: []byte("{}")})
}

func (e *env) instance(t *testing.T, id string, seen time.Time) int64 {
	t.Helper()
	rid, err := e.q.InsertResource(context.Background(), store.InsertResourceParams{
		AccountID: e.acc.ID, Provider: "aws", ProviderType: "aws.ec2.instance", NormalizedType: "vm", NativeID: id,
		ArnOrSelfLink: "arn:aws:ec2:eu-west-1:111122223333:instance/" + id, Name: "web", Region: "eu-west-1",
		ScopeRegion: "eu-west-1", Collector: "ec2.instances", Tags: []byte("{}"), Attributes: []byte("{}"), ContentHash: []byte{1}, Now: seen,
	})
	if err != nil {
		t.Fatal(err)
	}
	return rid
}

func (e *env) change(t *testing.T, rid int64, kind string, at time.Time) {
	t.Helper()
	if err := e.q.InsertChangeEvent(context.Background(), store.InsertChangeEventParams{
		ResourceID: rid, AccountID: e.acc.ID, Now: at, ChangeKind: kind, Attribution: "pending",
	}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) auditEvent(t *testing.T, id, name, ref string, at time.Time) {
	t.Helper()
	if _, err := e.q.InsertAuditEvent(context.Background(), store.InsertAuditEventParams{
		AccountID: e.acc.ID, Provider: "aws", EventID: id, OccurredAt: at, EventName: name, Region: "eu-west-1",
		ResourceRefs: []string{ref}, Principal: []byte(`{"type":"person","id":"user@example.com","role":"AWSReservedSSO_Admin","session":"user@example.com","raw_type":"AssumedRole"}`), Now: at,
	}); err != nil {
		t.Fatal(err)
	}
}

type changeRow struct {
	kind, source, attribution string
	occurred                  time.Time
	authorType, authorID      *string
	reason, ref               *string
}

func (e *env) changes(t *testing.T, rid int64) []changeRow {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT change_kind, source, attribution, occurred_at, author_type, author_id, unknown_reason, audit_event_ref
		FROM change_events WHERE resource_id = $1 ORDER BY occurred_at, id`, rid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []changeRow
	for rows.Next() {
		var c changeRow
		if err := rows.Scan(&c.kind, &c.source, &c.attribution, &c.occurred, &c.authorType, &c.authorID, &c.reason, &c.ref); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func TestCorrelation(t *testing.T) {
	e := setup(t)
	t0 := e.now
	e.syncAt(t, t0.Add(-50*time.Minute))
	stopped := e.instance(t, "i-1", t0.Add(-24*time.Hour))
	tagged := e.instance(t, "i-2", t0.Add(-24*time.Hour))
	e.change(t, stopped, "state", t0)
	e.change(t, tagged, "tags", t0)
	// The ARN is the reference; the name alone in another region would not match.
	e.auditEvent(t, "stop", "StopInstances", "arn:aws:ec2:eu-west-1:111122223333:instance/i-1", t0.Add(-10*time.Minute))
	e.auditEvent(t, "older-stop", "StopInstances", "i-1", t0.Add(-40*time.Minute))
	// Before the previous sync: it cannot explain this change.
	e.auditEvent(t, "too-old", "CreateTags", "i-2", t0.Add(-55*time.Minute))
	e.auditEvent(t, "volume", "AttachVolume", "i-1", t0.Add(-20*time.Minute))

	res := e.run(t)
	if res.Correlation.Attributed != 1 || res.Correlation.Unknown != 0 {
		t.Fatalf("first pass = %+v", res.Correlation)
	}
	c := e.changes(t, stopped)[0]
	if c.source != "diff+audit" || c.attribution != "done" || !c.occurred.Equal(t0.Add(-10*time.Minute)) ||
		str(c.authorType) != "person" || str(c.authorID) != "user@example.com" || str(c.ref) != "stop" {
		t.Errorf("stopped = %+v", c)
	}
	if c := e.changes(t, tagged)[0]; c.attribution != "pending" {
		t.Errorf("tags change should wait for the grace period: %+v", c)
	}

	// After the grace period: the tags change is unknown, the extra stop and the old tag event are
	// recorded on their own, and the unmapped event is set aside.
	e.now = t0.Add(3 * time.Hour)
	res = e.run(t)
	if res.Correlation.Unknown != 1 || res.Correlation.AuditOnly != 2 {
		t.Fatalf("second pass = %+v", res.Correlation)
	}
	cs := e.changes(t, tagged)
	if len(cs) != 2 || cs[0].source != "audit" || cs[0].kind != "tags" || str(cs[0].ref) != "too-old" {
		t.Errorf("tagged changes = %+v", cs)
	}
	if u := cs[1]; u.source != "diff" || str(u.authorType) != "unknown" || str(u.reason) != "no_matching_event" {
		t.Errorf("unknown change = %+v", u)
	}
	cs = e.changes(t, stopped)
	if len(cs) != 2 || cs[0].source != "audit" || str(cs[0].ref) != "older-stop" {
		t.Errorf("stopped changes = %+v", cs)
	}
	var left int
	_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE NOT correlated").Scan(&left)
	if left != 0 {
		t.Errorf("%d audit events left uncorrelated", left)
	}
}

// The Name tag of an instance can hold the id of another one, whose events must not explain its changes.
func TestNameTagIsNotAnIdentifier(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	t0 := e.now
	e.syncAt(t, t0.Add(-50*time.Minute))
	mallory := e.instance(t, "i-1", t0.Add(-24*time.Hour))
	if _, err := e.pool.Exec(ctx, "UPDATE resources SET name = 'i-2' WHERE id = $1", mallory); err != nil {
		t.Fatal(err)
	}
	e.change(t, mallory, "state", t0)
	e.auditEvent(t, "bob", "StopInstances", "i-2", t0.Add(-5*time.Minute))
	if res := e.run(t); res.Correlation.Attributed != 0 {
		t.Fatalf("correlation = %+v", res.Correlation)
	}
	e.now = t0.Add(3 * time.Hour)
	e.run(t)
	if cs := e.changes(t, mallory); len(cs) != 1 || str(cs[0].authorType) != "unknown" {
		t.Errorf("changes = %+v", cs)
	}
}

// While the read is behind, a change waits for its event instead of ending as unknown.
func TestCorrelationWaitsForALateRead(t *testing.T) {
	e := setup(t)
	t0 := e.now
	e.syncAt(t, t0.Add(-50*time.Minute))
	rid := e.instance(t, "i-1", t0.Add(-24*time.Hour))
	e.change(t, rid, "state", t0)
	e.now, e.trail.behind = t0.Add(3*time.Hour), 4*time.Hour
	if res := e.run(t); res.Correlation.Unknown != 0 || e.changes(t, rid)[0].attribution != "pending" {
		t.Fatalf("a change ahead of the read was closed: %+v", res.Correlation)
	}
	e.trail.behind = 0
	e.auditEvent(t, "stop", "StopInstances", "i-1", t0.Add(-5*time.Minute))
	if res := e.run(t); res.Correlation.Attributed != 1 {
		t.Errorf("correlation = %+v", res.Correlation)
	}
}

func TestCorrelationWithoutAudit(t *testing.T) {
	e := setup(t)
	e.trail.err = fmt.Errorf("LookupEvents: %w", provider.ErrNoAccess)
	e.syncAt(t, e.now.Add(-50*time.Minute))
	rid := e.instance(t, "i-1", e.now.Add(-24*time.Hour))
	e.change(t, rid, "state", e.now)
	if res := e.run(t); res.Correlation.Unknown != 1 {
		t.Fatalf("correlation = %+v", res.Correlation)
	}
	if c := e.changes(t, rid)[0]; str(c.reason) != "audit_unavailable" || c.attribution != "done" {
		t.Errorf("change = %+v", c)
	}
}

// An account of an organization with a trail in S3 reads it instead of LookupEvents.
func TestRunPassesTheOrganizationTrail(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	if e.run(t); e.trail.account.Params[connections.ParamTrailURI] != "" {
		t.Fatalf("an account without a source has no trail: %+v", e.trail.account.Params)
	}
	var src int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO discovery_sources (provider, kind, external_id, name, connection_id, trail_uri, trail_account_id)
		SELECT 'aws', 'aws_org', '999999999999', 'Org', id, 's3://org-logs/AWSLogs/o-abcdefghij', '222233334444' FROM cloud_connections RETURNING id`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE cloud_accounts SET discovery_source_id = $1 WHERE id = $2", src, e.acc.ID); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if p := e.trail.account.Params; p[connections.ParamTrailURI] != "s3://org-logs/AWSLogs/o-abcdefghij" || p[connections.ParamTrailOwner] != "222233334444" ||
		p[connections.ParamRoleARN] != "arn:aws:iam::111122223333:role/CloudminatiReadOnly" {
		t.Errorf("params = %+v", p)
	}
}
