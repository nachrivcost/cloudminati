package worker

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"github.com/nachrivcost/cloudminati/internal/scanner"
)

// ScanWorker runs scanner.ScanArgs jobs in the scan queue.
type ScanWorker struct {
	river.WorkerDefaults[scanner.ScanArgs]
	Scanner *scanner.Service
	Limit   time.Duration
}

// Timeout implements river.Worker; the scanner applies its own limit inside.
func (w *ScanWorker) Timeout(*river.Job[scanner.ScanArgs]) time.Duration {
	return w.Limit + time.Minute
}

// Work implements river.Worker.
func (w *ScanWorker) Work(ctx context.Context, job *river.Job[scanner.ScanArgs]) error {
	err := w.Scanner.Scan(ctx, job.Args.ImageID, job.Attempt >= job.MaxAttempts)
	// The turn that ended goes to the next image of the same agent; the periodic run retries a failure.
	_, _ = w.Scanner.QueueWaiting(ctx)
	return err
}
