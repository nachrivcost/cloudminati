package syncer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/catalog"
	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// fakeProvider serves a mutable inventory with per-scope failures.
type fakeProvider struct {
	mu        sync.Mutex
	resources map[provider.Scope][]provider.Resource
	fail      map[provider.Scope]error
	listErr   error
	report    provider.AccessReport
	checks    int
	// throttles is how many of the next ListScopes and Collect calls are throttled.
	throttles int
	// stuck is a scope that never answers.
	stuck provider.Scope
}

func (f *fakeProvider) throttled() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.throttles > 0 {
		f.throttles--
		return fmt.Errorf("fake: %w", provider.ErrThrottled)
	}
	return nil
}

var (
	scopeVMs   = provider.Scope{Region: "eu-west-1", Collector: "vms"}
	scopeDBs   = provider.Scope{Region: "eu-west-1", Collector: "dbs"}
	scopeFiles = provider.Scope{Region: provider.Global, Collector: "buckets"}
)

func (f *fakeProvider) Descriptor() provider.Descriptor {
	reason := "test"
	return provider.Descriptor{ID: "fake", Name: "Fake", ResourceTypes: []provider.ResourceType{
		{ProviderType: "fake.compute.vm", NormalizedType: "vm", Placement: provider.PlacementRegional,
			TrackedFields:          []string{"name", "state", "tags", "ips", "fqdns", "size"},
			FieldChangeKinds:       map[string]provider.ChangeKind{"name": provider.ChangeRename, "state": provider.ChangeState, "tags": provider.ChangeTags, "ips": provider.ChangeNetwork, "size": provider.ChangeSize},
			NoReconstructionReason: reason},
		{ProviderType: "fake.db.instance", NormalizedType: "managed_db", Placement: provider.PlacementRegional,
			TrackedFields: []string{"version"}, NoReconstructionReason: reason},
		{ProviderType: "fake.storage.bucket", NormalizedType: "object_storage", Placement: provider.PlacementGlobal,
			TrackedFields: []string{"tags"}, NoReconstructionReason: reason},
		{ProviderType: "fake.tls.certificate", NormalizedType: "certificate", Placement: provider.PlacementGlobal,
			TrackedFields: certs.TrackedFields, NoReconstructionReason: reason},
		{ProviderType: "fake.lb.balancer", NormalizedType: "load_balancer", Placement: provider.PlacementGlobal,
			TrackedFields: []string{"tags", "tls"}, NoReconstructionReason: reason},
		{ProviderType: "fake.kms.key", NormalizedType: "crypto_key", Placement: provider.PlacementGlobal,
			TrackedFields: []string{"state", "key_spec"}, NoReconstructionReason: reason},
	}}
}

func (f *fakeProvider) ValidateAccess(context.Context, provider.Account) (provider.AccessReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	return f.report, nil
}

func (f *fakeProvider) ListScopes(context.Context, provider.Account) ([]provider.Scope, error) {
	if err := f.throttled(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	return []provider.Scope{scopeVMs, scopeDBs, scopeFiles}, nil
}

func (f *fakeProvider) Collect(ctx context.Context, _ provider.Account, s provider.Scope, emit func(provider.Resource) error) error {
	if s == f.stuck {
		<-ctx.Done()
		return ctx.Err()
	}
	if err := f.throttled(); err != nil {
		return err
	}
	f.mu.Lock()
	rs, err := f.resources[s], f.fail[s]
	f.mu.Unlock()
	if err != nil {
		return err
	}
	for _, r := range rs {
		if err := emit(r); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeProvider) FetchAuditEvents(context.Context, []provider.Account, []provider.AuditCursor, func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	return nil, provider.ErrNotSupported
}

func (f *fakeProvider) set(s provider.Scope, rs ...provider.Resource) {
	f.mu.Lock()
	f.resources[s] = rs
	f.mu.Unlock()
}

func vm(id, name, ip, size string) provider.Resource {
	return provider.Resource{
		ProviderType: "fake.compute.vm", NativeID: id, Name: name, Region: "eu-west-1", State: "running",
		IPs:   []provider.IP{{Addr: netip.MustParseAddr(ip), Kind: provider.IPPrivate}},
		FQDNs: []string{name + ".internal"}, Tags: map[string]string{"env": "prod"},
		Attributes: map[string]any{"size": size, "noise": "untracked"},
	}
}

type env struct {
	pool    *pgxpool.Pool
	q       *store.Queries
	syncer  *Syncer
	fake    *fakeProvider
	account store.CloudAccount
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	fake := &fakeProvider{resources: map[provider.Scope][]provider.Resource{}, fail: map[provider.Scope]error{}}
	reg, err := provider.NewRegistry(fake)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Sync(ctx, pool, reg); err != nil {
		t.Fatal(err)
	}
	vault, _ := secrets.Open(ctx, pool, secrets.StaticKeys{})
	conns := connections.New(pool, vault)
	if _, err := pool.Exec(ctx, "INSERT INTO cloud_connections (provider, name, credential_mode) VALUES ('fake', 'fake', 'ambient')"); err != nil {
		t.Fatal(err)
	}
	h := hierarchy.New(pool, []string{"fake"})
	c, _ := h.CreateClient(ctx, "ACME")
	p, _ := h.CreateProject(ctx, c.ID, "web")
	acc, err := h.CreateAccount(ctx, hierarchy.NewAccount{Provider: "fake", ExternalID: "acct-1", ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	return &env{pool: pool, q: store.New(pool), syncer: New(pool, reg, conns, slog.New(slog.DiscardHandler)), fake: fake, account: acc}
}

func (e *env) sync(t *testing.T) Result {
	t.Helper()
	ctx := context.Background()
	run, err := e.q.CreateSyncRun(ctx, store.CreateSyncRunParams{AccountID: e.account.ID, Trigger: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.syncer.Run(ctx, e.account.ID, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (e *env) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateUpdateDelete(t *testing.T) {
	e := setup(t)
	e.fake.set(scopeVMs, vm("i-1", "web-1", "10.0.0.1", "small"), vm("i-2", "web-2", "10.0.0.2", "small"))
	e.fake.set(scopeFiles, provider.Resource{ProviderType: "fake.storage.bucket", NativeID: "b-1", Region: provider.Global})

	res := e.sync(t)
	if res.Status != StatusCompleted || res.Stats.Created != 3 {
		t.Fatalf("first sync: %+v", res)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE change_kind = 'create'"); n != 3 {
		t.Errorf("create events = %d", n)
	}

	// Rename + resize i-1, move i-2 to another IP, delete b-1.
	e.fake.set(scopeVMs, vm("i-1", "web-1b", "10.0.0.1", "large"), vm("i-2", "web-2", "10.0.0.9", "small"))
	e.fake.set(scopeFiles)
	res = e.sync(t)
	if res.Stats.Updated != 2 || res.Stats.Deleted != 1 || res.Stats.Created != 0 {
		t.Fatalf("second sync: %+v", res.Stats)
	}
	kinds := map[string]int{}
	rows, _ := e.pool.Query(context.Background(), "SELECT change_kind FROM change_events")
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		kinds[k]++
	}
	// fqdns has no declared kind: "other".
	want := map[string]int{"create": 3, "rename": 1, "size": 1, "network": 1, "other": 1, "delete": 1}
	for k, n := range want {
		if kinds[k] != n {
			t.Errorf("%s events = %d, want %d (all: %v)", k, kinds[k], n, kinds)
		}
	}

	var old, cur json.RawMessage
	_ = e.pool.QueryRow(context.Background(), "SELECT old_value, new_value FROM change_events WHERE change_kind = 'rename'").Scan(&old, &cur)
	if string(old) != `"web-1"` || string(cur) != `"web-1b"` {
		t.Errorf("rename event %s → %s", old, cur)
	}
	// Resources of the first collection are not attributed; later changes wait for their audit event.
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE change_kind = 'create' AND attribution = 'none'"); n != 3 {
		t.Errorf("baseline creates = %d, want 3", n)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE change_kind <> 'create' AND attribution = 'pending'"); n != 5 {
		t.Errorf("pending changes = %d, want 5", n)
	}

	// The old IP keeps its closed period and the new one is open.
	if n := e.count(t, "SELECT count(*) FROM resource_ips WHERE ip = '10.0.0.2' AND valid_to IS NOT NULL AND NOT active"); n != 1 {
		t.Error("old IP period not closed")
	}
	if n := e.count(t, "SELECT count(*) FROM resource_ips WHERE ip = '10.0.0.9' AND active"); n != 1 {
		t.Error("new IP period not open")
	}
	if n := e.count(t, "SELECT count(*) FROM resources WHERE native_id = 'b-1' AND deleted_at IS NOT NULL"); n != 1 {
		t.Error("bucket not marked deleted")
	}
	if n := e.count(t, "SELECT count(*) FROM resource_tags rt JOIN resources r ON r.id = rt.resource_id WHERE r.deleted_at IS NOT NULL"); n != 0 {
		t.Error("deleted resource still has resource_tags rows")
	}

	// A resource recreated with the same id is another "life".
	e.fake.set(scopeFiles, provider.Resource{ProviderType: "fake.storage.bucket", NativeID: "b-1", Region: provider.Global})
	e.sync(t)
	if n := e.count(t, "SELECT count(*) FROM resources WHERE native_id = 'b-1'"); n != 2 {
		t.Errorf("rows for recreated bucket = %d, want 2", n)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE change_kind = 'create' AND attribution = 'pending'"); n != 1 {
		t.Errorf("a later create must wait for attribution: %d", n)
	}
}

func TestFailedScopeDeletesNothing(t *testing.T) {
	e := setup(t)
	e.fake.set(scopeVMs, vm("i-1", "web-1", "10.0.0.1", "small"))
	e.fake.set(scopeDBs, provider.Resource{ProviderType: "fake.db.instance", NativeID: "db-1", Region: "eu-west-1"})
	e.sync(t)

	e.fake.set(scopeVMs)
	e.fake.fail[scopeVMs] = errors.New("ec2: internal error")
	before, _ := e.q.GetAccount(context.Background(), e.account.ID)
	res := e.sync(t)
	if res.Status != StatusPartial {
		t.Fatalf("status = %s", res.Status)
	}
	if n := e.count(t, "SELECT count(*) FROM resources WHERE deleted_at IS NOT NULL"); n != 0 {
		t.Errorf("a failed scope marked %d resources deleted", n)
	}
	var lastErr *string
	_ = e.pool.QueryRow(context.Background(), "SELECT last_error FROM account_scopes WHERE collector = 'vms'").Scan(&lastErr)
	if lastErr == nil || *lastErr == "" {
		t.Error("scope error not recorded")
	}
	acc, _ := e.q.GetAccount(context.Background(), e.account.ID)
	if acc.LastSyncStatus == nil || *acc.LastSyncStatus != StatusPartial {
		t.Errorf("account last status = %v", acc.LastSyncStatus)
	}
	if acc.LastSyncAt == nil || !acc.LastSyncAt.After(*before.LastSyncAt) {
		t.Errorf("a partial sync must refresh last_sync_at: %v", acc.LastSyncAt)
	}
}

func TestNoAccessKeepsData(t *testing.T) {
	e := setup(t)
	e.fake.set(scopeVMs, vm("i-1", "web-1", "10.0.0.1", "small"))
	first := e.sync(t)
	if first.Status != StatusCompleted {
		t.Fatal(first)
	}
	before, _ := e.q.GetAccount(context.Background(), e.account.ID)

	e.fake.listErr = errors.Join(provider.ErrNoAccess, errors.New("AssumeRole denied"))
	res := e.sync(t)
	if res.Status != StatusNoAccess {
		t.Fatalf("status = %s", res.Status)
	}
	after, _ := e.q.GetAccount(context.Background(), e.account.ID)
	if after.Status != hierarchy.StatusNoAccess {
		t.Errorf("account status = %s", after.Status)
	}
	if !after.LastSyncAt.Equal(*before.LastSyncAt) {
		t.Error("last sync time changed on no_access")
	}
	if n := e.count(t, "SELECT count(*) FROM resources WHERE deleted_at IS NULL"); n != 1 {
		t.Errorf("active resources after no_access = %d", n)
	}

	// Access comes back: the account is active again.
	e.fake.listErr = nil
	e.sync(t)
	again, _ := e.q.GetAccount(context.Background(), e.account.ID)
	if again.Status != hierarchy.StatusActive {
		t.Errorf("status after recovery = %s", again.Status)
	}
}

func TestUnchangedSyncWritesNothing(t *testing.T) {
	e := setup(t)
	e.fake.set(scopeVMs, vm("i-1", "web-1", "10.0.0.1", "small"), vm("i-2", "web-2", "10.0.0.2", "small"))
	e.sync(t)
	snapshot := func() string {
		var s string
		_ = e.pool.QueryRow(context.Background(),
			"SELECT string_agg(xmin::text, ',' ORDER BY id) FROM resources").Scan(&s)
		var ips, tags string
		_ = e.pool.QueryRow(context.Background(), "SELECT string_agg(xmin::text, ',' ORDER BY id) FROM resource_ips").Scan(&ips)
		_ = e.pool.QueryRow(context.Background(), "SELECT string_agg(xmin::text, ',' ORDER BY resource_id) FROM resource_tags").Scan(&tags)
		return s + "|" + ips + "|" + tags
	}
	before := snapshot()
	events := e.count(t, "SELECT count(*) FROM change_events")

	// Untracked attributes may change without causing writes.
	r := vm("i-1", "web-1", "10.0.0.1", "small")
	r.Attributes["noise"] = "changed"
	e.fake.set(scopeVMs, r, vm("i-2", "web-2", "10.0.0.2", "small"))
	res := e.sync(t)
	if res.Stats.Updated != 0 || res.Stats.Created != 0 {
		t.Fatalf("stats = %+v", res.Stats)
	}
	if after := snapshot(); after != before {
		t.Errorf("rows rewritten:\n%s\n%s", before, after)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events"); n != events {
		t.Errorf("events written: %d → %d", events, n)
	}
}

func TestTagsUnavailableKeepsStoredTags(t *testing.T) {
	e := setup(t)
	b := provider.Resource{ProviderType: "fake.storage.bucket", NativeID: "b-1", Region: provider.Global, Tags: map[string]string{"env": "prod"}}
	e.fake.set(scopeFiles, b)
	e.sync(t)
	b.Tags = nil
	b.Attributes = map[string]any{provider.AttrTagsUnavailable: "AccessDenied"}
	e.fake.set(scopeFiles, b)
	e.sync(t)
	var tags string
	_ = e.pool.QueryRow(context.Background(), "SELECT tags::text FROM resources WHERE native_id = 'b-1'").Scan(&tags)
	if tags != `{"env": "prod"}` {
		t.Errorf("tags = %s", tags)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE change_kind = 'tags'"); n != 0 {
		t.Errorf("unreadable tags produced %d tag events", n)
	}
}

func TestGlobalScopeKeepsResourceRegion(t *testing.T) {
	e := setup(t)
	e.fake.set(scopeFiles, vm("i-1", "web-1", "10.0.0.1", "small"))
	e.sync(t)
	if n := e.count(t, "SELECT count(*) FROM resources WHERE region = 'eu-west-1' AND scope_region = 'global' AND deleted_at IS NULL"); n != 1 {
		t.Fatalf("want the VM in eu-west-1 owned by the global scope, got %d", n)
	}

	e.fake.set(scopeFiles)
	if res := e.sync(t); res.Status != StatusCompleted {
		t.Fatalf("status = %s", res.Status)
	}
	if n := e.count(t, "SELECT count(*) FROM resources WHERE deleted_at IS NOT NULL"); n != 1 {
		t.Errorf("the global scope should delete its regional resource, deleted %d", n)
	}

	r := vm("i-2", "web-2", "10.0.0.2", "small")
	r.Region = ""
	e.fake.set(scopeFiles, r)
	if res := e.sync(t); res.Status == StatusCompleted {
		t.Error("a regional resource without region from a global scope must fail the scope")
	}
}

func TestFirstSyncValidatesAccess(t *testing.T) {
	e := setup(t)
	e.fake.set(scopeVMs, vm("i-1", "web-1", "10.0.0.1", "small"))
	e.fake.report = provider.AccessReport{Services: []provider.ServiceCheck{{Service: "sts", Error: "cannot assume the role"}}}
	res := e.sync(t)
	if res.Status != StatusNoAccess || !strings.Contains(res.Error, "sts: cannot assume the role") || len(res.Scopes) != 0 {
		t.Fatalf("without the role: %+v", res)
	}
	if acc, _ := e.q.GetAccount(context.Background(), e.account.ID); acc.Status != hierarchy.StatusNoAccess {
		t.Errorf("account status = %s", acc.Status)
	}

	// The role exists but one service is denied: the sync runs and the summary names the service.
	e.fake.report = provider.AccessReport{Identity: "role", Services: []provider.ServiceCheck{
		{Service: "sts", OK: true}, {Service: "rds", Error: "AccessDenied"},
	}}
	res = e.sync(t)
	if res.Status != StatusCompleted || res.Error != "access check: rds: AccessDenied" || res.Stats.Seen != 1 {
		t.Fatalf("with the role: %+v", res)
	}

	// Later syncs do not repeat the check.
	checks := e.fake.checks
	e.sync(t)
	if e.fake.checks != checks {
		t.Error("access checked again after the first sync")
	}
}

// A version normalized differently rewrites the row quietly: no event, same last change.
func TestRenormalizedVersionIsNotAChange(t *testing.T) {
	e := setup(t)
	r := vm("i-1", "web-1", "10.0.0.1", "small")
	r.Version = &provider.Version{Raw: "python3.12", Ecosystem: "aws-lambda-runtime"}
	e.fake.set(scopeVMs, r)
	e.sync(t)
	var changed time.Time
	_ = e.pool.QueryRow(context.Background(), "SELECT last_changed_at FROM resources").Scan(&changed)
	events := e.count(t, "SELECT count(*) FROM change_events")

	r.Version = &provider.Version{Product: "python", Raw: "python3.12", Ecosystem: "python", Precision: 2, Norm: []int{3, 12}}
	e.fake.set(scopeVMs, r)
	e.sync(t)
	var product, eco string
	var norm []int32
	var after time.Time
	if err := e.pool.QueryRow(context.Background(), "SELECT version_product, version_ecosystem, version_norm, last_changed_at FROM resources").
		Scan(&product, &eco, &norm, &after); err != nil {
		t.Fatal(err)
	}
	if product != "python" || eco != "python" || len(norm) != 2 || norm[1] != 12 {
		t.Errorf("version not rewritten: %s %s %v", product, eco, norm)
	}
	if !after.Equal(changed) {
		t.Errorf("last change moved: %v → %v", changed, after)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events"); n != events {
		t.Errorf("events written: %d → %d", events, n)
	}
}

// TestThrottledCallsAreRetried: a throttled list or scope is retried with backoff instead of
// failing the sync (found by the load test).
func TestThrottledCallsAreRetried(t *testing.T) {
	prev := throttleBackoff
	throttleBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { throttleBackoff = prev })
	e := setup(t)
	e.fake.set(scopeVMs, vm("i-1", "web-1", "10.0.0.1", "small"))
	e.fake.throttles = 2
	if res := e.sync(t); res.Status != StatusCompleted || res.Stats.Seen != 1 {
		t.Fatalf("status = %s, seen = %d", res.Status, res.Stats.Seen)
	}
	e.fake.throttles = 10
	if res := e.sync(t); res.Status != StatusError || !strings.Contains(res.Error, "throttled") {
		t.Errorf("persistent throttling: %s %q", res.Status, res.Error)
	}
}

// TestHostileStrings: whoever names a cloud resource can use bytes that PostgreSQL refuses; the sync
// keeps the resource, and data that cannot be stored fails its scope only.
func TestHostileStrings(t *testing.T) {
	e := setup(t)
	bad := vm("i-1", "web\x00-1\xff", "10.0.0.1", "small\x00")
	bad.Tags = map[string]string{"owner\x00": "x\x00"}
	bad.FQDNs = []string{"a.example.com", strings.Repeat("a", 5000)}
	e.fake.set(scopeVMs, bad)
	if res := e.sync(t); res.Status != StatusCompleted || res.Stats.Created != 1 {
		t.Fatalf("sync: %+v", res)
	}
	if n := e.count(t, "SELECT count(*) FROM resources WHERE name = $1 AND tags = '{\"owner\": \"x\"}'", "web-1"+string(utf8.RuneError)); n != 1 {
		t.Error("the resource was not stored with clean strings")
	}
	if n := e.count(t, "SELECT count(*) FROM resource_fqdns"); n != 1 {
		t.Errorf("%d fqdns, want only the valid one", n)
	}
	if res := e.sync(t); res.Stats.Updated != 0 {
		t.Errorf("a second sync sees changes: %+v", res.Stats)
	}
	// A name over what an index row holds.
	e.fake.set(scopeFiles, provider.Resource{ProviderType: "fake.storage.bucket", NativeID: randomText(20_000), Region: provider.Global})
	res := e.sync(t)
	if res.Status != StatusPartial || res.Stats.Failed != 1 {
		t.Errorf("a value PostgreSQL refuses: %+v", res)
	}
}

// An account with thousands of buckets makes that scope fail, not the sync.
func TestSlowScopeFailsAlone(t *testing.T) {
	e := setup(t)
	e.syncer.scopeTimeout = 300 * time.Millisecond
	e.fake.stuck = scopeFiles
	e.fake.set(scopeVMs, vm("i-1", "web-1", "10.0.0.1", "small"))
	res := e.sync(t)
	if res.Status != StatusPartial || res.Stats.Failed != 1 || res.Stats.Created != 1 {
		t.Fatalf("sync = %+v", res)
	}
}

// randomText does not compress, so PostgreSQL sees its real size.
func randomText(n int) string {
	b := make([]byte, n/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
