package queue_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/nachrivcost/cloudminati/internal/db"
	"github.com/nachrivcost/cloudminati/internal/pgtest"
	"github.com/nachrivcost/cloudminati/internal/queue"
)

var discard = slog.New(slog.DiscardHandler)

func migratedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := pgtest.URL(t)
	conn, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := db.Migrate(t.Context(), conn, discard); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// startWorkers starts n clients, as n worker processes would, all running w.
func startWorkers[T river.JobArgs](t *testing.T, pool *pgxpool.Pool, n int, cfg queue.Config, w river.Worker[T]) []*queue.Client {
	t.Helper()
	var clients []*queue.Client
	for range n {
		workers := river.NewWorkers()
		river.AddWorker(workers, w)
		c, err := queue.NewClient(pool, workers, cfg, discard)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = c.StopAndCancel(ctx)
		})
		clients = append(clients, c)
	}
	return clients
}

func waitJob(t *testing.T, c *queue.Client, id int64, want rivertype.JobState) *rivertype.JobRow {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		j, err := c.JobGet(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == want {
			return j
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("job %d did not reach %s", id, want)
	return nil
}

type syncArgs struct {
	AccountID int `json:"account_id"`
}

func (syncArgs) Kind() string { return "test_sync" }
func (syncArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: queue.UniqueWhileActive()}
}

type syncWorker struct {
	river.WorkerDefaults[syncArgs]
	runs    atomic.Int32
	release chan struct{}
}

func (w *syncWorker) Work(ctx context.Context, _ *river.Job[syncArgs]) error {
	w.runs.Add(1)
	select {
	case <-w.release:
	case <-ctx.Done():
	}
	return nil
}

func TestUniqueJobRunsOnce(t *testing.T) {
	t.Parallel()
	pool := migratedPool(t)
	w := &syncWorker{release: make(chan struct{})}
	clients := startWorkers(t, pool, 3, queue.DefaultConfig(), w)

	first, err := queue.Insert(t.Context(), clients[0], syncArgs{AccountID: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, clients[0], first.Job.ID, rivertype.JobStateRunning)

	// While it runs, every worker tries to enqueue the same sync again.
	var wg sync.WaitGroup
	for _, c := range clients {
		for range 5 {
			wg.Go(func() {
				res, err := queue.Insert(t.Context(), c, syncArgs{AccountID: 1}, nil)
				if err != nil {
					t.Error(err)
					return
				}
				if !res.UniqueSkippedAsDuplicate || res.Job.ID != first.Job.ID {
					t.Errorf("duplicate inserted: id %d, skipped %v", res.Job.ID, res.UniqueSkippedAsDuplicate)
				}
			})
		}
	}
	wg.Wait()

	other, err := queue.Insert(t.Context(), clients[1], syncArgs{AccountID: 2}, nil)
	if err != nil || other.UniqueSkippedAsDuplicate {
		t.Fatalf("another account must be enqueued: %v %v", err, other.UniqueSkippedAsDuplicate)
	}

	close(w.release)
	waitJob(t, clients[0], first.Job.ID, rivertype.JobStateCompleted)
	waitJob(t, clients[0], other.Job.ID, rivertype.JobStateCompleted)
	if got := w.runs.Load(); got != 2 {
		t.Fatalf("runs = %d, want 2 (account 1 once, account 2 once)", got)
	}

	// Once completed, the next periodic sync of the same account is accepted.
	next, err := queue.Insert(t.Context(), clients[2], syncArgs{AccountID: 1}, nil)
	if err != nil || next.UniqueSkippedAsDuplicate {
		t.Fatalf("sync after completion must be enqueued: %v %v", err, next.UniqueSkippedAsDuplicate)
	}
	waitJob(t, clients[2], next.Job.ID, rivertype.JobStateCompleted)
}

type orderArgs struct {
	N int `json:"n"`
}

func (orderArgs) Kind() string { return "test_order" }

type orderWorker struct {
	river.WorkerDefaults[orderArgs]
	mu    sync.Mutex
	order []int
}

func (w *orderWorker) Work(ctx context.Context, j *river.Job[orderArgs]) error {
	w.mu.Lock()
	w.order = append(w.order, j.Args.N)
	w.mu.Unlock()
	select {
	case <-time.After(time.Second):
	case <-ctx.Done():
	}
	return nil
}

func TestHighPriorityOvertakes(t *testing.T) {
	t.Parallel()
	pool := migratedPool(t)
	w := &orderWorker{}
	cfg := queue.DefaultConfig()
	cfg.MaxWorkers = 1
	clients := startWorkers(t, pool, 3, cfg, w)

	// One round trip: one insert per job takes longer than a job against a remote database.
	var batch []river.InsertManyParams
	for i := 1; i <= 9; i++ {
		batch = append(batch, river.InsertManyParams{Args: orderArgs{N: i}, InsertOpts: &river.InsertOpts{Priority: queue.PriorityNormal}})
	}
	if _, err := clients[0].InsertMany(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	// Wait until the three workers are busy with normal jobs; a fixed sleep flakes under load.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		started := len(w.order)
		w.mu.Unlock()
		if started >= 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	high, err := queue.Insert(t.Context(), clients[0], orderArgs{N: 0}, &river.InsertOpts{Priority: queue.PriorityHigh})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, clients[0], high.Job.ID, rivertype.JobStateCompleted)

	w.mu.Lock()
	defer w.mu.Unlock()
	pos := -1
	for i, n := range w.order {
		if n == 0 {
			pos = i
		}
	}
	// Three normal jobs were already running; the high one must be the next to start.
	if pos != 3 {
		t.Fatalf("high priority job started at position %d of %v, want 3", pos, w.order)
	}
}

type flakyArgs struct{}

func (flakyArgs) Kind() string { return "test_flaky" }

type flakyWorker struct {
	river.WorkerDefaults[flakyArgs]
	attempts atomic.Int32
}

func (w *flakyWorker) Work(context.Context, *river.Job[flakyArgs]) error {
	if w.attempts.Add(1) == 1 {
		return errors.New("transient error")
	}
	return nil
}

// NextRetry shortens River's exponential backoff for the test.
func (w *flakyWorker) NextRetry(*river.Job[flakyArgs]) time.Time {
	return time.Now().Add(100 * time.Millisecond)
}

func TestRetry(t *testing.T) {
	t.Parallel()
	pool := migratedPool(t)
	w := &flakyWorker{}
	clients := startWorkers(t, pool, 1, queue.DefaultConfig(), w)

	res, err := queue.Insert(t.Context(), clients[0], flakyArgs{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, clients[0], res.Job.ID, rivertype.JobStateCompleted)
	if j.Attempt != 2 || len(j.Errors) != 1 || j.Errors[0].Error != "transient error" {
		t.Fatalf("attempt %d, errors %+v", j.Attempt, j.Errors)
	}
	if j.Priority != queue.PriorityNormal {
		t.Errorf("priority = %d, want PriorityNormal", j.Priority)
	}
}

type slowArgs struct{}

func (slowArgs) Kind() string { return "test_slow" }
func (slowArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 1, Priority: queue.PriorityLow}
}

type slowWorker struct{ river.WorkerDefaults[slowArgs] }

func (slowWorker) Timeout(*river.Job[slowArgs]) time.Duration { return 100 * time.Millisecond }
func (slowWorker) Work(ctx context.Context, _ *river.Job[slowArgs]) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestTimeout(t *testing.T) {
	t.Parallel()
	pool := migratedPool(t)
	clients := startWorkers(t, pool, 1, queue.DefaultConfig(), slowWorker{})

	res, err := queue.Insert(t.Context(), clients[0], slowArgs{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Job.Priority != queue.PriorityLow {
		t.Errorf("priority = %d, want the job kind's PriorityLow", res.Job.Priority)
	}
	j := waitJob(t, clients[0], res.Job.ID, rivertype.JobStateDiscarded)
	if len(j.Errors) != 1 {
		t.Fatalf("errors = %+v", j.Errors)
	}
}
