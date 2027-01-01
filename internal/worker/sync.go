package worker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/store"
	"github.com/nachrivcost/cloudminati/internal/syncer"
)

// Sync triggers (sync_runs.trigger).
const (
	TriggerScheduled = "scheduled"
	TriggerManual    = "manual"
	TriggerFirst     = "first"
)

// SyncTimeout is the maximum duration of an account sync.
const SyncTimeout = 15 * time.Minute

// SyncArgs is the job that syncs one account. Only the account counts for uniqueness.
type SyncArgs struct {
	AccountID int64  `json:"account_id" river:"unique"`
	Trigger   string `json:"trigger"`
}

// Kind implements river.JobArgs.
func (SyncArgs) Kind() string { return "sync_account" }

// InsertOpts implements river.JobArgsWithInsertOpts: one sync per account at a time.
func (SyncArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: queue.UniqueWhileActive()}
}

// SyncWorker runs SyncArgs jobs.
type SyncWorker struct {
	river.WorkerDefaults[SyncArgs]
	Pool   *pgxpool.Pool
	Syncer *syncer.Syncer
}

// Timeout implements river.Worker.
func (w *SyncWorker) Timeout(*river.Job[SyncArgs]) time.Duration { return SyncTimeout }

// Work implements river.Worker. Provider failures are part of the run result, not job errors;
// only database errors are retried.
func (w *SyncWorker) Work(ctx context.Context, job *river.Job[SyncArgs]) error {
	q := store.New(w.Pool)
	jobID := job.ID
	run, err := q.SyncRunByJob(ctx, &jobID)
	if errors.Is(err, pgx.ErrNoRows) {
		run, err = q.CreateSyncRun(ctx, store.CreateSyncRunParams{AccountID: job.Args.AccountID, Trigger: job.Args.Trigger, JobID: &jobID})
	}
	if err != nil {
		return err
	}
	res, err := w.Syncer.Run(ctx, job.Args.AccountID, run.ID)
	if err != nil {
		return err
	}
	if res.Status != syncer.StatusCompleted && res.Status != syncer.StatusPartial {
		return nil
	}
	// A failed insert is not retried: the next sync queues the read again.
	if client, err := river.ClientFromContextSafely[pgx.Tx](ctx); err == nil {
		_, _ = queue.Insert(ctx, client, AuditArgs{AccountID: job.Args.AccountID}, nil)
		_, _ = queue.Insert(ctx, client, ServerlessArgs{AccountID: job.Args.AccountID}, nil)
		_, _ = queue.Insert(ctx, client, MailboxArgs{AccountID: job.Args.AccountID}, nil)
	}
	return nil
}

// Enqueued is the outcome of EnqueueSync.
type Enqueued struct {
	Run store.SyncRun
	// Duplicate means a sync of the account was already pending or running; Run is that one.
	Duplicate bool
}

// EnqueueSync queues a sync of the account with its sync run, in one transaction. If one is
// already active it returns it instead.
func EnqueueSync(ctx context.Context, pool *pgxpool.Pool, client *queue.Client, accountID int64, trigger string, priority int) (Enqueued, error) {
	var out Enqueued
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		res, err := client.InsertTx(ctx, tx, SyncArgs{AccountID: accountID, Trigger: trigger}, &river.InsertOpts{Priority: priority})
		if err != nil {
			return err
		}
		q := store.New(tx)
		jobID := res.Job.ID
		if res.UniqueSkippedAsDuplicate {
			out.Duplicate = true
			out.Run, err = q.SyncRunByJob(ctx, &jobID)
			if errors.Is(err, pgx.ErrNoRows) {
				out.Run, err = q.CreateSyncRun(ctx, store.CreateSyncRunParams{AccountID: accountID, Trigger: trigger, JobID: &jobID})
			}
			return err
		}
		out.Run, err = q.CreateSyncRun(ctx, store.CreateSyncRunParams{AccountID: accountID, Trigger: trigger, JobID: &jobID})
		return err
	})
	if err != nil {
		return out, fmt.Errorf("enqueue sync of account %d: %w", accountID, err)
	}
	return out, nil
}

// Prioritize raises the priority of a sync job that has not started yet.
func Prioritize(ctx context.Context, pool *pgxpool.Pool, jobID int64, priority int) error {
	_, err := pool.Exec(ctx, `UPDATE river_job SET priority = $2
		WHERE id = $1 AND priority > $2 AND state IN ('available', 'scheduled', 'retryable', 'pending')`, jobID, priority)
	return err
}
