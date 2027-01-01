// Package queue wraps River, the PostgreSQL job queue used by the worker role.
package queue

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

// Priorities. River runs 1 first and defaults to 1, so Insert sets PriorityNormal explicitly.
const (
	PriorityHigh   = 1 // manual sync
	PriorityNormal = 2 // scheduled sync, discovery, audit
	PriorityLow    = 3 // image scans
)

// Client is the River client bound to pgx transactions.
type Client = river.Client[pgx.Tx]

// Config sizes the worker side of the client.
type Config struct {
	MaxWorkers  int
	JobTimeout  time.Duration
	MaxAttempts int
	// Queues are extra queues with their own concurrency, e.g. image scans.
	Queues map[string]int
}

// DefaultConfig runs 64 concurrent jobs per worker.
func DefaultConfig() Config {
	return Config{MaxWorkers: 64, JobTimeout: 30 * time.Minute, MaxAttempts: 5}
}

// NewClient builds a client. With nil workers it can only insert jobs.
func NewClient(pool *pgxpool.Pool, workers *river.Workers, cfg Config, log *slog.Logger) (*Client, error) {
	rc := &river.Config{
		Logger:      log,
		JobTimeout:  cfg.JobTimeout,
		MaxAttempts: cfg.MaxAttempts,
	}
	if workers != nil {
		rc.Workers = workers
		rc.Queues = map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: cfg.MaxWorkers}}
		for name, n := range cfg.Queues {
			rc.Queues[name] = river.QueueConfig{MaxWorkers: n}
		}
	}
	return river.NewClient(riverpgxv5.New(pool), rc)
}

// UniqueWhileActive makes a job unique by its arguments while it is pending, queued or running.
// Completed jobs do not count, so the next periodic run can be inserted.
func UniqueWhileActive() river.UniqueOpts {
	return river.UniqueOpts{
		ByArgs: true,
		ByState: []rivertype.JobState{
			rivertype.JobStateAvailable,
			rivertype.JobStatePending,
			rivertype.JobStateRetryable,
			rivertype.JobStateRunning,
			rivertype.JobStateScheduled,
		},
	}
}

// Insert enqueues a job with PriorityNormal unless opts or the job kind sets another priority.
func Insert(ctx context.Context, c *Client, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error) {
	o := river.InsertOpts{}
	if opts != nil {
		o = *opts
	}
	if o.Priority == 0 {
		o.Priority = PriorityNormal
		if a, ok := args.(river.JobArgsWithInsertOpts); ok && a.InsertOpts().Priority != 0 {
			o.Priority = a.InsertOpts().Priority
		}
	}
	return c.Insert(ctx, args, &o)
}
