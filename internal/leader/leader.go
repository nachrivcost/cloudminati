// Package leader elects a single process among the workers with a PostgreSQL session advisory lock.
package leader

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// SchedulerLockID identifies the scheduler leadership; goose uses a different id.
const SchedulerLockID int64 = 0x636d5f73636864 // "cm_schd"

// Elector runs a function only while this process holds the lock. The lock lives in a dedicated
// session, so PostgreSQL releases it as soon as the leader dies or loses its connection.
type Elector struct {
	ConnConfig *pgx.ConnConfig
	LockID     int64
	// Interval between lock attempts and leader health checks. A leader that lost its session
	// keeps running for at most one interval.
	Interval time.Duration
	Log      *slog.Logger
}

// Run blocks until ctx is cancelled. lead gets a context cancelled when leadership is lost.
func (e *Elector) Run(ctx context.Context, lead func(ctx context.Context)) error {
	for {
		err := e.session(ctx, lead)
		if ctx.Err() != nil {
			return nil
		}
		e.Log.Warn("leader election session ended, retrying", "lock_id", e.LockID, "err", err)
		if !sleep(ctx, e.Interval) {
			return nil
		}
	}
}

// session holds one connection: it waits for the lock, leads, and returns when the connection fails.
func (e *Elector) session(ctx context.Context, lead func(ctx context.Context)) error {
	conn, err := pgx.ConnectConfig(ctx, e.ConnConfig)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	for {
		var ok bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", e.LockID).Scan(&ok); err != nil {
			return err
		}
		if ok {
			break
		}
		if !sleep(ctx, e.Interval) {
			return ctx.Err()
		}
	}

	e.Log.Info("elected leader", "lock_id", e.LockID)
	leadCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { lead(leadCtx) })
	defer func() {
		cancel()
		wg.Wait()
		e.Log.Info("leadership released", "lock_id", e.LockID)
	}()

	for {
		if !sleep(ctx, e.Interval) {
			// Unlock explicitly so another worker takes over without waiting for the session to close.
			_, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", e.LockID)
			return ctx.Err()
		}
		if err := conn.Ping(ctx); err != nil {
			return errors.Join(errors.New("leader lost its database session"), err)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
