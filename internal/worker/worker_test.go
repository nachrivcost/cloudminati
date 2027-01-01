package worker

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/audit"
	"github.com/nachrivcost/cloudminati/internal/catalog"
	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/discovery"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/store"
	"github.com/nachrivcost/cloudminati/internal/syncer"
	"github.com/nachrivcost/cloudminati/providers/synthetic"
)

func TestOffsetsAreUniform(t *testing.T) {
	const accounts, buckets = 5000, 10
	interval := DefaultSyncInterval
	var hist [buckets]int
	for id := int64(1); id <= accounts; id++ {
		o := offset(id, interval)
		if o < 0 || o >= interval {
			t.Fatalf("offset %v outside the interval", o)
		}
		hist[int(o*buckets/interval)]++
	}
	// Each tenth of the interval should get about 500 starts.
	for i, n := range hist {
		if n < 400 || n > 600 {
			t.Errorf("bucket %d has %d starts: %v", i, n, hist)
		}
	}
}

func TestNextKeepsPhase(t *testing.T) {
	prev := time.Date(2026, 1, 1, 10, 7, 0, 0, time.UTC)
	i := 50 * time.Minute
	if got := next(prev, prev.Add(time.Second), i); !got.Equal(prev.Add(i)) {
		t.Errorf("on time: %v", got)
	}
	// Three intervals late: the next start keeps the minute phase and is in the future.
	now := prev.Add(3*i + time.Minute)
	if got := next(prev, now, i); !got.Equal(prev.Add(4 * i)) {
		t.Errorf("late: %v", got)
	}
}

type env struct {
	pool    *pgxpool.Pool
	q       *store.Queries
	h       *hierarchy.Service
	project store.Project
	reg     *provider.Registry
	conns   *connections.Service
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	reg, err := provider.NewRegistry(synthetic.New(synthetic.Config{Accounts: 3, ResourcesPerAccount: 20, Regions: []string{"eu-west-1"}, AuditEventsPerAccount: 5}))
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Sync(ctx, pool, reg); err != nil {
		t.Fatal(err)
	}
	vault, _ := secrets.Open(ctx, pool, secrets.StaticKeys{})
	conns := connections.New(pool, vault)
	if _, err := conns.Create(ctx, connections.NewConnection{Provider: "synthetic", Name: "synthetic", CredentialMode: connections.ModeAmbient}); err != nil {
		t.Fatal(err)
	}
	h := hierarchy.New(pool, reg.IDs())
	c, _ := h.CreateClient(ctx, "ACME")
	p, _ := h.CreateProject(ctx, c.ID, "web")
	return &env{pool: pool, q: store.New(pool), h: h, project: p, reg: reg, conns: conns}
}

func (e *env) account(t *testing.T, n int) store.CloudAccount {
	t.Helper()
	a, err := e.h.CreateAccount(context.Background(), hierarchy.NewAccount{Provider: "synthetic", ExternalID: synthetic.AccountID(n), ProjectID: &e.project.ID})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func insertOnly(t *testing.T, pool *pgxpool.Pool) *queue.Client {
	t.Helper()
	c, err := queue.NewClient(pool, nil, queue.DefaultConfig(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPlannerQueuesDueAccounts(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	a1, a2 := e.account(t, 1), e.account(t, 2)
	if _, err := e.h.CreateAccount(ctx, hierarchy.NewAccount{Provider: "synthetic", ExternalID: "pending-1"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	p := &Planner{Pool: e.pool, Client: insertOnly(t, e.pool), Interval: DefaultSyncInterval, Log: slog.New(slog.DiscardHandler), now: func() time.Time { return now }}

	// First pass only spreads the start times.
	if n, err := p.Pass(ctx); err != nil || n != 0 {
		t.Fatalf("first pass: %d %v", n, err)
	}
	for _, id := range []int64{a1.ID, a2.ID} {
		a, _ := e.q.GetAccount(ctx, id)
		if a.NextSyncAt == nil || a.NextSyncAt.Before(now) || a.NextSyncAt.After(now.Add(DefaultSyncInterval)) {
			t.Errorf("account %d next sync %v", id, a.NextSyncAt)
		}
	}

	// An hour later both are due once; a second pass in the same minute queues nothing new.
	now = now.Add(time.Hour)
	if n, err := p.Pass(ctx); err != nil || n != 2 {
		t.Fatalf("due pass: %d %v", n, err)
	}
	if n, _ := p.Pass(ctx); n != 0 {
		t.Errorf("repeated pass queued %d", n)
	}
	var jobs int
	_ = e.pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE kind = 'sync_account'").Scan(&jobs)
	if jobs != 2 {
		t.Errorf("jobs = %d, want 2 (pending accounts are never scheduled)", jobs)
	}
}

func TestEnqueueIsUniqueAndPrioritized(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	a := e.account(t, 1)
	client := insertOnly(t, e.pool)
	first, err := EnqueueSync(ctx, e.pool, client, a.ID, TriggerScheduled, queue.PriorityNormal)
	if err != nil || first.Duplicate {
		t.Fatalf("first: %+v %v", first, err)
	}
	second, err := EnqueueSync(ctx, e.pool, client, a.ID, TriggerManual, queue.PriorityHigh)
	if err != nil || !second.Duplicate || second.Run.ID != first.Run.ID {
		t.Fatalf("second: %+v %v", second, err)
	}
	if err := Prioritize(ctx, e.pool, *first.Run.JobID, queue.PriorityHigh); err != nil {
		t.Fatal(err)
	}
	var prio int
	_ = e.pool.QueryRow(ctx, "SELECT priority FROM river_job WHERE id = $1", *first.Run.JobID).Scan(&prio)
	if prio != queue.PriorityHigh {
		t.Errorf("priority = %d", prio)
	}
}

// TestSyncJobEndToEnd runs a real River worker: queued → running → completed with resources.
func TestSyncJobEndToEnd(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	a := e.account(t, 1)
	workers := river.NewWorkers()
	river.AddWorker(workers, &SyncWorker{Pool: e.pool, Syncer: syncer.New(e.pool, e.reg, e.conns, slog.New(slog.DiscardHandler))})
	river.AddWorker(workers, &AuditWorker{Audit: audit.New(e.pool, e.reg, e.conns, slog.New(slog.DiscardHandler))})
	client, err := queue.NewClient(e.pool, workers, queue.DefaultConfig(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Stop(ctx) }()

	res, err := EnqueueSync(ctx, e.pool, client, a.ID, TriggerManual, queue.PriorityHigh)
	if err != nil {
		t.Fatal(err)
	}
	if res.Run.Status != syncer.StatusQueued {
		t.Errorf("initial status %s", res.Run.Status)
	}
	deadline := time.Now().Add(30 * time.Second)
	var run store.SyncRun
	for time.Now().Before(deadline) {
		run, _ = e.q.GetSyncRun(ctx, res.Run.ID)
		if run.FinishedAt != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if run.Status != syncer.StatusCompleted {
		t.Fatalf("run = %s %v %s", run.Status, run.ErrorSummary, run.Scopes)
	}
	var n int
	_ = e.pool.QueryRow(ctx, "SELECT count(*) FROM resources WHERE account_id = $1", a.ID).Scan(&n)
	if n == 0 {
		t.Error("no resources stored")
	}
	acc, _ := e.q.GetAccount(ctx, a.ID)
	if acc.LastSyncAt == nil || len(acc.EnabledRegions) != 1 {
		t.Errorf("account after sync: last %v regions %v", acc.LastSyncAt, acc.EnabledRegions)
	}

	// The sync queues the audit read of the account.
	for time.Now().Before(deadline) {
		if acc, _ = e.q.GetAccount(ctx, a.ID); acc.AuditStatus != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE account_id = $1", a.ID).Scan(&n)
	if acc.AuditStatus == nil || *acc.AuditStatus != audit.StatusOK || n == 0 {
		t.Errorf("audit after sync: status %v, %d events", acc.AuditStatus, n)
	}
}

func TestPlannerQueuesDueDiscoveries(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	conns, _ := e.conns.List(ctx)
	src, err := discovery.New(e.pool, e.reg, e.conns).Create(ctx, discovery.NewSource{Kind: "synthetic_org", ExternalID: "org", ConnectionID: conns[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Minute)
	p := &Planner{Pool: e.pool, Client: insertOnly(t, e.pool), Interval: DefaultSyncInterval, Log: slog.New(slog.DiscardHandler), now: func() time.Time { return now }}
	for range 2 {
		if _, err := p.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var jobs int
	_ = e.pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE kind = 'discovery'").Scan(&jobs)
	if jobs != 1 {
		t.Errorf("discovery jobs = %d, want 1", jobs)
	}
	got, _ := e.q.GetDiscoverySource(ctx, src.ID)
	if want := src.NextRunAt.Add(6 * time.Hour); got.NextRunAt == nil || !got.NextRunAt.Equal(want) {
		t.Errorf("next run %v, want %v", got.NextRunAt, want)
	}
}

func TestDiscoveryJobAddsPendingAccounts(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	conns, _ := e.conns.List(ctx)
	svc := discovery.New(e.pool, e.reg, e.conns)
	src, err := svc.Create(ctx, discovery.NewSource{Kind: "synthetic_org", ExternalID: "org", ConnectionID: conns[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	w := &DiscoveryWorker{Discovery: svc}
	if err := w.Work(ctx, &river.Job[DiscoveryArgs]{Args: DiscoveryArgs{SourceID: src.ID}}); err != nil {
		t.Fatal(err)
	}
	pending := "pending"
	as, _ := e.q.ListAccounts(ctx, store.ListAccountsParams{Status: &pending})
	if len(as) != 3 {
		t.Fatalf("pending accounts = %d, want the 3 of the synthetic organization", len(as))
	}
}
