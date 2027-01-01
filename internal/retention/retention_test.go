package retention

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/db"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/store"
)

var now = time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

type env struct {
	svc *Service
	q   *store.Queries
	acc int64
	t   *testing.T
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	if _, err := pool.Exec(ctx, "INSERT INTO normalized_types (id, label_es) VALUES ('vm', 'VM') ON CONFLICT DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	acc, err := hierarchy.New(pool, []string{"aws"}).CreateAccount(ctx, hierarchy.NewAccount{Provider: "aws", ExternalID: "111122223333"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []time.Time{time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC), now} {
		if err := db.EnsureChangeEventPartitions(ctx, pool, m, 0); err != nil {
			t.Fatal(err)
		}
	}
	svc := New(pool, slog.New(slog.DiscardHandler))
	svc.now = func() time.Time { return now }
	return &env{svc: svc, q: store.New(pool), acc: acc.ID, t: t}
}

// resource inserts a VM, deleted at deleted unless it is zero.
func (e *env) resource(id string, deleted time.Time) int64 {
	e.t.Helper()
	ctx := context.Background()
	rid, err := e.q.InsertResource(ctx, store.InsertResourceParams{
		AccountID: e.acc, Provider: "aws", ProviderType: "aws.ec2.instance", NormalizedType: "vm", NativeID: id, Name: id,
		Region: "eu-west-1", ScopeRegion: "eu-west-1", Collector: "ec2.instances", Tags: []byte("{}"), Attributes: []byte("{}"),
		ContentHash: []byte{1}, Now: now.AddDate(-2, 0, 0),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if !deleted.IsZero() {
		if _, err := e.svc.pool.Exec(ctx, "UPDATE resources SET deleted_at = $2 WHERE id = $1", rid, deleted); err != nil {
			e.t.Fatal(err)
		}
	}
	return rid
}

func (e *env) change(rid int64, at time.Time) {
	e.t.Helper()
	if _, err := e.svc.pool.Exec(context.Background(), `INSERT INTO change_events (resource_id, account_id, occurred_at, change_kind, source)
		VALUES ($1, $2, $3, 'state', 'diff')`, rid, e.acc, at); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.svc.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestClean(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	expired := e.resource("i-old", now.AddDate(0, 0, -100))
	recent := e.resource("i-recent", now.AddDate(0, 0, -10))
	active := e.resource("i-active", time.Time{})
	e.change(expired, now.AddDate(0, 0, -100))
	e.change(active, time.Date(2025, 6, 10, 0, 0, 0, 0, time.UTC)) // whole partition expired
	e.change(active, now.AddDate(0, 0, -400))                      // default partition
	e.change(active, now.AddDate(0, 0, -10))
	e.change(recent, now.AddDate(0, 0, -10))

	res, err := e.svc.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.DeletedResources != 1 || res.ChangeEvents != 1 || !slices.Equal(res.DroppedPartitions, []string{"change_events_202506"}) ||
		len(res.BusyPartitions) != 0 || res.Policy != DefaultPolicy {
		t.Fatalf("result = %+v", res)
	}
	if n := e.count("SELECT count(*) FROM resources WHERE id = $1", expired); n != 0 {
		t.Error("expired resource kept")
	}
	if n := e.count("SELECT count(*) FROM change_events"); n != 2 {
		t.Errorf("%d change events left, want the 2 recent ones", n)
	}
	last, err := e.svc.LastRun(ctx)
	if err != nil || last == nil || last.DeletedResources != 1 || last.Manual {
		t.Errorf("last run = %+v, %v", last, err)
	}

	// Manual run with shorter days; 0 keeps the events.
	res, err = e.svc.Clean(ctx, Policy{DeletedResourceDays: 5}, true)
	if err != nil || res.DeletedResources != 1 || res.ChangeEvents != 0 || !res.Manual {
		t.Fatalf("manual = %+v, %v", res, err)
	}
	if n := e.count("SELECT count(*) FROM change_events"); n != 1 {
		t.Errorf("%d change events left after the manual run", n)
	}
}

func TestCleanSkipsBusy(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.change(e.resource("i-active", time.Time{}), time.Date(2025, 6, 10, 0, 0, 0, 0, time.UTC))

	// A long search holds a lock on change_events: the partition waits for the next run.
	tx, err := e.svc.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT count(*) FROM change_events"); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Run(ctx)
	if err != nil || len(res.DroppedPartitions) != 0 || !slices.Equal(res.BusyPartitions, []string{"change_events_202506"}) {
		t.Fatalf("busy = %+v, %v", res, err)
	}
	_ = tx.Rollback(ctx)

	// Another worker already running.
	conn, err := e.svc.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockKey); err != nil {
		t.Fatal(err)
	}
	if res, err := e.svc.Run(ctx); err != nil || !res.Skipped {
		t.Errorf("concurrent run = %+v, %v", res, err)
	}
	_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", lockKey)
}

func TestDeleteResource(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	gone := e.resource("i-gone", now.AddDate(0, 0, -1))
	e.change(gone, now.AddDate(0, 0, -1))
	active := e.resource("i-active", time.Time{})
	if err := e.svc.DeleteResource(ctx, active); !errors.Is(err, ErrNotDeleted) {
		t.Errorf("active: %v", err)
	}
	if err := e.svc.DeleteResource(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if err := e.svc.DeleteResource(ctx, gone); err != nil {
		t.Fatal(err)
	}
	if n := e.count("SELECT count(*) FROM change_events WHERE resource_id = $1", gone); n != 0 {
		t.Errorf("%d events of the removed resource left", n)
	}
}

func TestPolicy(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if p, err := e.svc.Policy(ctx); err != nil || p != DefaultPolicy {
		t.Errorf("default = %+v, %v", p, err)
	}
	for _, bad := range []Policy{{DeletedResourceDays: -1}, {ChangeEventDays: MaxDays + 1}} {
		if err := e.svc.SetPolicy(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	want := Policy{DeletedResourceDays: 30, ChangeEventDays: 0}
	if err := e.svc.SetPolicy(ctx, want); err != nil {
		t.Fatal(err)
	}
	if p, err := e.svc.Policy(ctx); err != nil || p != want {
		t.Errorf("stored = %+v, %v", p, err)
	}
}

func TestOrphanCertificates(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	add := func(fp byte, seen time.Time) int64 {
		var id int64
		err := e.svc.pool.QueryRow(ctx, `INSERT INTO certificates (sha256, subject, issuer, serial, not_before, not_after, key_algorithm,
			signature_algorithm, self_signed, last_seen_at) VALUES (repeat($1, 64), 'CN=a', 'CN=a', '01', $2, $2, 'rsa', 'SHA256-RSA', true, $2)
			RETURNING id`, string(rune(fp)), seen).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	old := now.AddDate(0, 0, -3)
	orphan, recent, located := add('a', old), add('b', now.Add(-time.Hour)), add('c', old)
	rid := e.resource("i-1", time.Time{})
	if _, err := e.svc.pool.Exec(ctx, "INSERT INTO certificate_locations (certificate_id, resource_id, source) VALUES ($1, $2, 'provider')", located, rid); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Clean(ctx, Policy{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Certificates != 1 {
		t.Fatalf("deleted certificates = %d, want 1", res.Certificates)
	}
	var left []int64
	rows, _ := e.svc.pool.Query(ctx, "SELECT id FROM certificates ORDER BY id")
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		left = append(left, id)
	}
	if !slices.Equal(left, []int64{recent, located}) || slices.Contains(left, orphan) {
		t.Fatalf("left %v", left)
	}
}

// TestCleanInventory: images that nobody runs or names, and packages in no inventory, do not pile up.
func TestCleanInventory(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.svc.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	host := e.resource("i-1", time.Time{})
	exec(`INSERT INTO images (id, digest, registry, repository, last_seen_at) OVERRIDING SYSTEM VALUE VALUES
		(1, 'sha256:1', 'docker.io', 'a', $1), (2, 'sha256:2', 'docker.io', 'b', $1), (3, 'sha256:3', 'docker.io', 'c', $2)`, now.AddDate(0, 0, -30), now)
	exec("INSERT INTO docker_containers (host_resource_id, container_id, name, image_id, state, last_seen_at) VALUES ($1, 'c', 'c', 2, 'running', $2)", host, now)
	exec(`WITH p AS (INSERT INTO software_packages (ecosystem, name, name_display) VALUES ('npm', 'used', 'used'), ('npm', 'gone', 'gone') RETURNING id, name),
		v AS (INSERT INTO inventories (image_id, source, collected_at) VALUES (2, 'registry', $1) RETURNING id)
		INSERT INTO inventory_items (inventory_id, package_id, kind, version_raw) SELECT v.id, p.id, 'library', '1' FROM p, v WHERE p.name = 'used'`, now)
	res, err := e.svc.Run(ctx)
	if err != nil || res.Images != 1 || res.Packages != 1 {
		t.Fatalf("result = %+v %v", res, err)
	}
	if n := e.count("SELECT count(*) FROM images WHERE id IN (2, 3)") + e.count("SELECT count(*) FROM software_packages WHERE name = 'used'"); n != 3 {
		t.Errorf("%d rows left, want the images in use or recent and the package", n)
	}
}
