package worker

import (
	"context"
	"errors"
	"time"

	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/discovery"
	"github.com/nachrivcost/cloudminati/internal/queue"
)

// DiscoveryTimeout bounds one discovery run.
const DiscoveryTimeout = 10 * time.Minute

// DiscoveryArgs is the job that runs one discovery source.
type DiscoveryArgs struct {
	SourceID int64 `json:"source_id" river:"unique"`
}

// Kind implements river.JobArgs.
func (DiscoveryArgs) Kind() string { return "discovery" }

// InsertOpts implements river.JobArgsWithInsertOpts: one run per source at a time.
func (DiscoveryArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: queue.UniqueWhileActive()}
}

// DiscoveryWorker runs DiscoveryArgs jobs.
type DiscoveryWorker struct {
	river.WorkerDefaults[DiscoveryArgs]
	Discovery *discovery.Service
}

// Timeout implements river.Worker.
func (w *DiscoveryWorker) Timeout(*river.Job[DiscoveryArgs]) time.Duration { return DiscoveryTimeout }

// Work implements river.Worker. A provider failure is recorded in the source and the next run
// comes with the schedule, so the job does not retry it.
func (w *DiscoveryWorker) Work(ctx context.Context, job *river.Job[DiscoveryArgs]) error {
	_, err := w.Discovery.Run(ctx, job.Args.SourceID)
	if errors.Is(err, discovery.ErrFailed) {
		return nil
	}
	return err
}
