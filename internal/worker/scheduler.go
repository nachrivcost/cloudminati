package worker

import (
	"context"
	"hash/fnv"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// Planner defaults.
const (
	DefaultSyncInterval = 50 * time.Minute
	planEvery           = 30 * time.Second
	// dueBatch bounds the accounts queued per pass; the next pass takes the rest.
	dueBatch = 1000
	// Overdue is the age after which the data of an account counts as late.
	Overdue = time.Hour
)

// Planner queues the periodic syncs. Only the elected scheduler runs it.
type Planner struct {
	Pool     *pgxpool.Pool
	Client   *queue.Client
	Interval time.Duration
	Log      *slog.Logger
	now      func() time.Time
}

// offset spreads first runs over the interval by account id, so the load stays flat.
func offset(accountID int64, interval time.Duration) time.Duration {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strconv.FormatInt(accountID, 10)))
	return time.Duration(h.Sum64() % uint64(interval)) //nolint:gosec // interval is positive and far below MaxInt64
}

// next keeps the phase of an account: previous start plus whole intervals, never in the past.
func next(prev, now time.Time, interval time.Duration) time.Time {
	n := prev.Add(interval)
	if n.After(now) {
		return n
	}
	missed := now.Sub(prev) / interval
	return prev.Add((missed + 1) * interval)
}

// Pass schedules new accounts and queues the due ones. It returns how many syncs were queued.
func (p *Planner) Pass(ctx context.Context) (int, error) {
	nowFn := p.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	q := store.New(p.Pool)
	fresh, err := q.AccountsWithoutSchedule(ctx)
	if err != nil {
		return 0, err
	}
	for _, id := range fresh {
		if err := q.SetNextSync(ctx, store.SetNextSyncParams{ID: id, NextAt: now.Add(offset(id, p.Interval))}); err != nil {
			return 0, err
		}
	}
	due, err := q.DueAccounts(ctx, store.DueAccountsParams{Now: now, Lim: dueBatch})
	if err != nil {
		return 0, err
	}
	queued := 0
	for _, a := range due {
		res, err := EnqueueSync(ctx, p.Pool, p.Client, a.ID, TriggerScheduled, queue.PriorityNormal)
		if err != nil {
			return queued, err
		}
		if !res.Duplicate {
			queued++
		}
		if err := q.SetNextSync(ctx, store.SetNextSyncParams{ID: a.ID, NextAt: next(*a.NextSyncAt, now, p.Interval)}); err != nil {
			return queued, err
		}
	}
	return queued, p.discoveries(ctx, q, now)
}

// discoveries queues the due discovery sources (every 6 h by default).
func (p *Planner) discoveries(ctx context.Context, q *store.Queries, now time.Time) error {
	due, err := q.DueDiscoverySources(ctx, now)
	if err != nil {
		return err
	}
	for _, d := range due {
		if _, err := queue.Insert(ctx, p.Client, DiscoveryArgs{SourceID: d.ID}, nil); err != nil {
			return err
		}
		interval := time.Duration(d.IntervalSeconds) * time.Second
		if err := q.SetDiscoveryNextRun(ctx, store.SetDiscoveryNextRunParams{ID: d.ID, NextAt: next(*d.NextRunAt, now, interval)}); err != nil {
			return err
		}
	}
	return nil
}

// Run plans every 30 s until ctx ends; it is the lead function of the scheduler.
func (p *Planner) Run(ctx context.Context) {
	p.Log.Info("scheduler started", "interval", p.Interval)
	t := time.NewTicker(planEvery)
	defer t.Stop()
	for {
		if n, err := p.Pass(ctx); err != nil && ctx.Err() == nil {
			p.Log.Error("scheduler pass", "err", err)
		} else if n > 0 {
			p.Log.Debug("queued syncs", "count", n)
		}
		select {
		case <-ctx.Done():
			p.Log.Info("scheduler stopped")
			return
		case <-t.C:
		}
	}
}

// Metrics exposes the sync health: queue lag, oldest sync and overdue accounts.
type Metrics struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
}

var (
	descQueueLag = prometheus.NewDesc("cloudminati_queue_lag_seconds", "Age of the oldest job waiting to run.", nil, nil)
	descMaxAge   = prometheus.NewDesc("cloudminati_sync_max_age_seconds", "Time since the oldest last successful sync of an active account.", nil, nil)
	descOverdue  = prometheus.NewDesc("cloudminati_sync_overdue_accounts", "Active accounts not synced in the last hour.", nil, nil)
	descActive   = prometheus.NewDesc("cloudminati_active_accounts", "Accounts that are synced periodically.", nil, nil)
)

// Describe implements prometheus.Collector.
func (m Metrics) Describe(ch chan<- *prometheus.Desc) {
	ch <- descQueueLag
	ch <- descMaxAge
	ch <- descOverdue
	ch <- descActive
}

// Collect implements prometheus.Collector, reading the database at scrape time.
func (m Metrics) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now()
	h, err := store.New(m.Pool).SyncHealth(ctx, store.SyncHealthParams{Now: now, OverdueBefore: now.Add(-Overdue)})
	if err != nil {
		m.Log.Warn("sync metrics", "err", err)
		return
	}
	var oldest *time.Time
	if err := m.Pool.QueryRow(ctx, "SELECT min(scheduled_at) FROM river_job WHERE state = 'available'").Scan(&oldest); err != nil {
		m.Log.Warn("queue metrics", "err", err)
		return
	}
	lag := 0.0
	if oldest != nil && now.After(*oldest) {
		lag = now.Sub(*oldest).Seconds()
	}
	maxAge := 0.0
	if h.ActiveAccounts > 0 {
		maxAge = now.Sub(h.OldestSync).Seconds()
	}
	ch <- prometheus.MustNewConstMetric(descQueueLag, prometheus.GaugeValue, lag)
	ch <- prometheus.MustNewConstMetric(descMaxAge, prometheus.GaugeValue, maxAge)
	ch <- prometheus.MustNewConstMetric(descOverdue, prometheus.GaugeValue, float64(h.OverdueAccounts))
	ch <- prometheus.MustNewConstMetric(descActive, prometheus.GaugeValue, float64(h.ActiveAccounts))
}
