package worker

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/retention"
)

// RetentionTimeout bounds one run; deletions go in short batches, so a cut run resumes the next day.
const RetentionTimeout = time.Hour

// RetentionArgs is the daily retention run, or a manual one with its own policy.
type RetentionArgs struct {
	Policy *retention.Policy `json:"policy,omitempty"`
}

// Kind implements river.JobArgs.
func (RetentionArgs) Kind() string { return "retention" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (RetentionArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: queue.UniqueWhileActive(), MaxAttempts: 3}
}

// RetentionWorker runs RetentionArgs jobs.
type RetentionWorker struct {
	river.WorkerDefaults[RetentionArgs]
	Retention *retention.Service
}

// Timeout implements river.Worker.
func (w *RetentionWorker) Timeout(*river.Job[RetentionArgs]) time.Duration { return RetentionTimeout }

// Work implements river.Worker.
func (w *RetentionWorker) Work(ctx context.Context, job *river.Job[RetentionArgs]) error {
	if p := job.Args.Policy; p != nil {
		_, err := w.Retention.Clean(ctx, *p, true)
		return err
	}
	_, err := w.Retention.Run(ctx)
	return err
}
