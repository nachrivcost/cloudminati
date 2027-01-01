package worker

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/queue"
)

// MailboxArgs is the job that reads the agent reports in one account's bucket, queued
// after each sync.
type MailboxArgs struct {
	AccountID int64 `json:"account_id" river:"unique"`
}

// Kind implements river.JobArgs.
func (MailboxArgs) Kind() string { return "agent_mailbox" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (MailboxArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: queue.UniqueWhileActive()}
}

// MailboxWorker runs MailboxArgs jobs.
type MailboxWorker struct {
	river.WorkerDefaults[MailboxArgs]
	Agents *agents.Service
	Source agents.MailboxSource
}

// Timeout implements river.Worker.
func (w *MailboxWorker) Timeout(*river.Job[MailboxArgs]) time.Duration { return 10 * time.Minute }

// Work implements river.Worker.
func (w *MailboxWorker) Work(ctx context.Context, job *river.Job[MailboxArgs]) error {
	_, err := w.Agents.ReadMailbox(ctx, w.Source, job.Args.AccountID)
	return err
}
