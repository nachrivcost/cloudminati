// Package worker wires the worker role: the job queue, the jobs and the elected scheduler.
package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/leader"
)

// electionInterval bounds both the takeover time and how long a leader that lost its session keeps acting.
const electionInterval = 5 * time.Second

// Scheduler runs lead on the single elected worker.
func Scheduler(connConfig *pgx.ConnConfig, log *slog.Logger, lead func(ctx context.Context)) func(ctx context.Context) error {
	e := &leader.Elector{ConnConfig: connConfig, LockID: leader.SchedulerLockID, Interval: electionInterval, Log: log}
	return func(ctx context.Context) error {
		return e.Run(ctx, lead)
	}
}
