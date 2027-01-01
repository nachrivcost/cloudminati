package worker

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/serverless"
)

// ServerlessArgs is the job that links the serverless resources of one account to their
// inventory, queued after each sync.
type ServerlessArgs struct {
	AccountID int64 `json:"account_id" river:"unique"`
}

// Kind implements river.JobArgs.
func (ServerlessArgs) Kind() string { return "serverless_inventory" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (ServerlessArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: queue.UniqueWhileActive()}
}

// ServerlessWorker runs ServerlessArgs jobs.
type ServerlessWorker struct {
	river.WorkerDefaults[ServerlessArgs]
	Serverless *serverless.Service
}

// Timeout implements river.Worker; the job only reads and writes the database.
func (w *ServerlessWorker) Timeout(*river.Job[ServerlessArgs]) time.Duration { return 5 * time.Minute }

// Work implements river.Worker.
func (w *ServerlessWorker) Work(ctx context.Context, job *river.Job[ServerlessArgs]) error {
	_, err := w.Serverless.Run(ctx, job.Args.AccountID)
	return err
}
