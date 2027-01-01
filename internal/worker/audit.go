package worker

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/audit"
	"github.com/nachrivcost/cloudminati/internal/queue"
)

// AuditTimeout bounds one audit read; the worst case measured takes seconds per region.
const AuditTimeout = 10 * time.Minute

// AuditArgs is the job that reads the new audit events of one account, queued after each sync.
type AuditArgs struct {
	AccountID int64 `json:"account_id" river:"unique"`
}

// Kind implements river.JobArgs.
func (AuditArgs) Kind() string { return "audit_account" }

// InsertOpts implements river.JobArgsWithInsertOpts: one read per account at a time.
func (AuditArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: queue.UniqueWhileActive()}
}

// AuditWorker runs AuditArgs jobs.
type AuditWorker struct {
	river.WorkerDefaults[AuditArgs]
	Audit *audit.Service
}

// Timeout implements river.Worker.
func (w *AuditWorker) Timeout(*river.Job[AuditArgs]) time.Duration { return AuditTimeout }

// Work implements river.Worker. Provider failures are recorded in the account; the next sync
// queues the next read.
func (w *AuditWorker) Work(ctx context.Context, job *river.Job[AuditArgs]) error {
	_, err := w.Audit.Run(ctx, job.Args.AccountID)
	return err
}
