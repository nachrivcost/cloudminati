// Package syncer runs the sync of one cloud account: it collects every scope, compares with the
// stored inventory and writes only the differences, with their change events.
package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/storable"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// Run statuses (sync_runs.status).
const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusCompleted = "completed"
	StatusPartial   = "partial"
	StatusError     = "error"
	StatusNoAccess  = "no_access"
)

// DefaultScopeConcurrency is the number of scopes of one account collected at once.
const DefaultScopeConcurrency = 8

// Time to collect one scope and all of them, inside the job's own limit: whoever creates
// thousands of resources in an account makes its scope fail, not the whole sync and what follows it.
const (
	defaultScopeTimeout   = 6 * time.Minute
	defaultCollectTimeout = 12 * time.Minute
)

// Syncer syncs accounts.
type Syncer struct {
	pool        *pgxpool.Pool
	q           *store.Queries
	registry    *provider.Registry
	connections *connections.Service
	log         *slog.Logger
	// ScopeConcurrency bounds the scopes collected at once per account.
	ScopeConcurrency int
	now              func() time.Time

	scopeTimeout, collectTimeout time.Duration
}

// New returns a Syncer.
func New(pool *pgxpool.Pool, registry *provider.Registry, conns *connections.Service, log *slog.Logger) *Syncer {
	return &Syncer{
		pool: pool, q: store.New(pool), registry: registry, connections: conns, log: log,
		ScopeConcurrency: DefaultScopeConcurrency, now: time.Now,
		scopeTimeout: defaultScopeTimeout, collectTimeout: defaultCollectTimeout,
	}
}

// ScopeResult is the outcome of one scope, stored in sync_runs.scopes.
type ScopeResult struct {
	Region    string `json:"region"`
	Collector string `json:"collector"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	Seen      int    `json:"seen"`
	Created   int    `json:"created"`
	Updated   int    `json:"updated"`
	Deleted   int    `json:"deleted"`
	// MissingPermission marks a denied scope of a collector the role has no permission for.
	MissingPermission bool `json:"missing_permission,omitempty"`
	noAccess          bool
}

// Stats sums the scope results.
type Stats struct {
	Scopes  int `json:"scopes"`
	Failed  int `json:"failed"`
	Seen    int `json:"seen"`
	Created int `json:"created"`
	Updated int `json:"updated"`
	Deleted int `json:"deleted"`
	// MissingPermission lists the collectors denied in every scope while others worked: an outdated
	// role, not a failed sync. Their stored inventory is kept.
	MissingPermission []string `json:"missing_permission,omitempty"`
}

// Result is the outcome of a sync.
type Result struct {
	Status string
	Scopes []ScopeResult
	Stats  Stats
	Error  string
}

// Run syncs an account and records the outcome in the sync run runID.
func (s *Syncer) Run(ctx context.Context, accountID, runID int64) (Result, error) {
	if err := s.q.StartSyncRun(ctx, store.StartSyncRunParams{ID: runID, Now: s.now()}); err != nil {
		return Result{}, err
	}
	res, err := s.run(ctx, accountID)
	if err != nil {
		// Infrastructure errors (database) leave the run in error so the UI does not wait forever.
		res = Result{Status: StatusError, Error: err.Error()}
	}
	return res, s.finish(context.WithoutCancel(ctx), accountID, runID, res)
}

func (s *Syncer) run(ctx context.Context, accountID int64) (Result, error) {
	acc, err := s.q.GetAccount(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{Status: StatusError, Error: "the account no longer exists"}, nil
	}
	if err != nil {
		return Result{}, err
	}
	if !hierarchy.Schedulable(acc) && acc.Status != hierarchy.StatusNoAccess {
		return Result{Status: StatusError, Error: "the account is " + acc.Status + " and is not synced"}, nil
	}
	p, ok := s.registry.Provider(acc.Provider)
	if !ok {
		return Result{Status: StatusError, Error: "provider " + acc.Provider + " is not compiled in"}, nil
	}
	pa, err := s.connections.Account(ctx, acc)
	if errors.Is(err, connections.ErrNoConnection) || errors.Is(err, connections.ErrInvalid) {
		return Result{Status: StatusError, Error: err.Error()}, nil
	}
	if err != nil {
		return Result{}, err
	}

	var warning string
	if acc.LastSyncAt == nil {
		var stop *Result
		if warning, stop = validate(ctx, p, pa); stop != nil {
			return *stop, nil
		}
	}

	var scopes []provider.Scope
	err = retryThrottled(ctx, func() (err error) {
		scopes, err = p.ListScopes(ctx, pa)
		return err
	})
	if err != nil {
		status := StatusError
		if errors.Is(err, provider.ErrNoAccess) {
			status = StatusNoAccess
		}
		return Result{Status: status, Error: "list scopes: " + err.Error()}, nil
	}

	collectBy := time.Now().Add(s.collectTimeout)
	results := make([]ScopeResult, len(scopes))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(max(1, s.ScopeConcurrency))
	for i, sc := range scopes {
		g.Go(func() error {
			r, err := s.scope(gctx, p, acc, pa, sc, collectBy)
			results[i] = r
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return Result{}, err
	}
	res := summarize(results)
	if warning != "" {
		res.Error = strings.TrimSuffix(warning+"; "+res.Error, "; ")
	}
	return res, nil
}

// validate checks access before the first sync of an account. Without an identity the run
// stops as no_access with the failed checks; failed services alone only go in the summary.
func validate(ctx context.Context, p provider.Provider, pa provider.Account) (warning string, stop *Result) {
	var rep provider.AccessReport
	err := retryThrottled(ctx, func() (err error) {
		rep, err = p.ValidateAccess(ctx, pa)
		return err
	})
	if err != nil {
		status := StatusError
		if errors.Is(err, provider.ErrNoAccess) {
			status = StatusNoAccess
		}
		return "", &Result{Status: status, Error: "access check: " + err.Error()}
	}
	var failed []string
	for _, c := range rep.Services {
		if !c.OK {
			failed = append(failed, c.Service+": "+c.Error)
		}
	}
	if len(failed) == 0 {
		return "", nil
	}
	msg := "access check: " + strings.Join(failed, "; ")
	if rep.Identity == "" {
		return "", &Result{Status: StatusNoAccess, Error: msg}
	}
	return msg, nil
}

func summarize(results []ScopeResult) Result {
	res := Result{Scopes: results, Status: StatusCompleted}
	missing := missingPermission(results)
	for i := range results {
		results[i].MissingPermission = missing[results[i].Collector]
	}
	for c := range missing {
		res.Stats.MissingPermission = append(res.Stats.MissingPermission, c)
	}
	sort.Strings(res.Stats.MissingPermission)
	noAccess, ignored := 0, 0
	for _, r := range results {
		res.Stats.Scopes++
		res.Stats.Seen += r.Seen
		res.Stats.Created += r.Created
		res.Stats.Updated += r.Updated
		res.Stats.Deleted += r.Deleted
		switch {
		case r.MissingPermission:
			ignored++
		case !r.OK:
			res.Stats.Failed++
			if r.noAccess {
				noAccess++
			}
		}
	}
	switch {
	case res.Stats.Scopes > 0 && noAccess == res.Stats.Scopes:
		res.Status, res.Error = StatusNoAccess, "every scope was denied"
	case res.Stats.Failed == res.Stats.Scopes-ignored && res.Stats.Failed > 0:
		res.Status, res.Error = StatusError, "every scope failed"
	case res.Stats.Failed > 0:
		res.Status, res.Error = StatusPartial, fmt.Sprintf("%d of %d scopes failed", res.Stats.Failed, res.Stats.Scopes)
	}
	return res
}

// missingPermission returns the collectors denied in every scope when another collector worked.
func missingPermission(results []ScopeResult) map[string]bool {
	denied := map[string]bool{}
	worked := false
	for _, r := range results {
		d, seen := denied[r.Collector]
		denied[r.Collector] = (d || !seen) && !r.OK && r.noAccess
		worked = worked || r.OK
	}
	out := map[string]bool{}
	for c, d := range denied {
		if d && worked {
			out[c] = true
		}
	}
	return out
}

func (s *Syncer) finish(ctx context.Context, accountID, runID int64, res Result) error {
	sort.Slice(res.Scopes, func(i, j int) bool {
		if res.Scopes[i].Region != res.Scopes[j].Region {
			return res.Scopes[i].Region < res.Scopes[j].Region
		}
		return res.Scopes[i].Collector < res.Scopes[j].Collector
	})
	scopes, _ := json.Marshal(res.Scopes)
	if res.Scopes == nil {
		scopes = []byte("[]")
	}
	scopes = storable.JSON(scopes)
	stats, _ := json.Marshal(res.Stats)
	var summary *string
	if res.Error != "" {
		msg := truncate(res.Error, 10_000)
		summary = &msg
	}
	now := s.now()
	accountStatus := hierarchy.StatusActive
	if res.Status == StatusNoAccess {
		accountStatus = hierarchy.StatusNoAccess
	}
	regions := map[string]bool{}
	for _, sc := range res.Scopes {
		if sc.Region != provider.Global {
			regions[sc.Region] = true
		}
	}
	list := make([]string, 0, len(regions))
	for r := range regions {
		list = append(list, r)
	}
	sort.Strings(list)
	// One transaction: a finished run is never seen before its account is updated.
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.FinishSyncRun(ctx, store.FinishSyncRunParams{
			ID: runID, Status: res.Status, Now: now, Scopes: scopes, ErrorSummary: summary, Stats: stats,
		}); err != nil {
			return err
		}
		return q.SetAccountSyncResult(ctx, store.SetAccountSyncResultParams{
			ID: accountID, Status: &res.Status, Now: now,
			// A partial sync refreshed the scopes that worked; the failed ones keep their error.
			Fresh:         res.Status == StatusCompleted || res.Status == StatusPartial,
			AccountStatus: accountStatus, Regions: list,
		})
	})
}

// scope collects one scope and applies it. Only database errors are returned; provider errors
// are recorded in the result and leave the stored inventory untouched.
func (s *Syncer) scope(ctx context.Context, p provider.Provider, acc store.CloudAccount, pa provider.Account, sc provider.Scope, collectBy time.Time) (ScopeResult, error) {
	res := ScopeResult{Region: sc.Region, Collector: sc.Collector}
	var emitted []provider.Resource
	var mu sync.Mutex
	if by := time.Now().Add(s.scopeTimeout); by.Before(collectBy) {
		collectBy = by
	}
	cctx, cancel := context.WithDeadline(ctx, collectBy)
	defer cancel()
	err := retryThrottled(cctx, func() error {
		emitted = emitted[:0]
		return p.Collect(cctx, pa, sc, func(r provider.Resource) error {
			mu.Lock()
			emitted = append(emitted, clean(r))
			mu.Unlock()
			return nil
		})
	})
	now := s.now()
	if err != nil {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		res.Error, res.noAccess = err.Error(), errors.Is(err, provider.ErrNoAccess)
		if cctx.Err() != nil {
			res.Error, res.noAccess = "not collected in time: "+res.Error, false
		}
		msg := truncate(res.Error, 2000)
		return res, s.q.UpsertAccountScope(ctx, store.UpsertAccountScopeParams{
			AccountID: acc.ID, Region: sc.Region, Collector: sc.Collector, Now: now, LastError: &msg,
		})
	}
	res.Seen = len(emitted)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		a := &applier{q: s.q.WithTx(tx), registry: s.registry, account: acc, scope: sc, now: now}
		last, err := a.q.ScopeLastSuccess(ctx, store.ScopeLastSuccessParams{AccountID: acc.ID, Region: sc.Region, Collector: sc.Collector})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		a.baseline = last == nil
		if err := a.apply(ctx, emitted, &res); err != nil {
			return err
		}
		return a.q.UpsertAccountScope(ctx, store.UpsertAccountScopeParams{
			AccountID: acc.ID, Region: sc.Region, Collector: sc.Collector, Now: now, LastSuccessAt: &now,
		})
	})
	if err != nil {
		var invalid *invalidResourceError
		if errors.As(err, &invalid) || storable.Refused(err) {
			res.Error = err.Error()
			res.Created, res.Updated, res.Deleted = 0, 0, 0
			return res, nil
		}
		return res, fmt.Errorf("apply %s: %w", sc, err)
	}
	res.OK = true
	return res, nil
}

func truncate(s string, n int) string {
	return storable.Clip(s, n)
}

// invalidResourceError is a provider bug (e.g. an undeclared type); it fails the scope, not the job.
type invalidResourceError struct{ msg string }

func (e *invalidResourceError) Error() string { return e.msg }

func invalid(format string, args ...any) error {
	return &invalidResourceError{msg: fmt.Sprintf(format, args...)}
}

// key identifies a resource within an account.
func key(providerType, nativeID string) string { return providerType + "\x00" + nativeID }

// throttleBackoff are the waits before each retry of a throttled call (provider.ErrThrottled);
// after the last one the call counts as failed.
var throttleBackoff = []time.Duration{time.Second, 4 * time.Second, 16 * time.Second}

func retryThrottled(ctx context.Context, f func() error) error {
	err := f()
	for _, d := range throttleBackoff {
		if err == nil || !errors.Is(err, provider.ErrThrottled) {
			return err
		}
		d += time.Duration(rand.Int64N(int64(d)/2 + 1)) //nolint:gosec // jitter
		select {
		case <-ctx.Done():
			return err
		case <-time.After(d):
		}
		err = f()
	}
	return err
}
