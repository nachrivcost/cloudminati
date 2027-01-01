package leader_test

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/leader"
	"github.com/nachrivcost/cloudminati/internal/pgtest"
)

const interval = 200 * time.Millisecond

type node struct {
	leading atomic.Bool
	elected atomic.Int32
	cancel  context.CancelFunc
	done    chan struct{}
}

func startNodes(t *testing.T, url string, n int) []*node {
	t.Helper()
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	nodes := make([]*node, n)
	for i := range nodes {
		nd := &node{done: make(chan struct{})}
		ctx, cancel := context.WithCancel(t.Context())
		nd.cancel = cancel
		e := &leader.Elector{ConnConfig: cfg.Copy(), LockID: leader.SchedulerLockID, Interval: interval, Log: slog.New(slog.DiscardHandler)}
		go func() {
			defer close(nd.done)
			_ = e.Run(ctx, func(ctx context.Context) {
				nd.elected.Add(1)
				nd.leading.Store(true)
				<-ctx.Done()
				nd.leading.Store(false)
			})
		}()
		nodes[i] = nd
		t.Cleanup(func() { cancel(); <-nd.done })
	}
	return nodes
}

// waitSingleLeader waits until exactly one of the alive nodes leads and returns it.
func waitSingleLeader(t *testing.T, nodes []*node) *node {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var leaders []*node
		for _, n := range nodes {
			if n.leading.Load() {
				leaders = append(leaders, n)
			}
		}
		if len(leaders) == 1 {
			// Stable for a few intervals: nobody else acquires the lock meanwhile.
			time.Sleep(3 * interval)
			count := 0
			for _, n := range nodes {
				if n.leading.Load() {
					count++
				}
			}
			if count == 1 && leaders[0].leading.Load() {
				return leaders[0]
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no single leader elected")
	return nil
}

func without(nodes []*node, drop *node) []*node {
	var out []*node
	for _, n := range nodes {
		if n != drop {
			out = append(out, n)
		}
	}
	return out
}

func TestFailoverWhenLeaderStops(t *testing.T) {
	t.Parallel()
	nodes := startNodes(t, pgtest.URL(t), 3)

	first := waitSingleLeader(t, nodes)
	first.cancel()
	<-first.done

	second := waitSingleLeader(t, without(nodes, first))
	if second == first {
		t.Fatal("the stopped node is still the leader")
	}
}

func TestFailoverWhenLeaderSessionDies(t *testing.T) {
	t.Parallel()
	url := pgtest.URL(t)
	nodes := startNodes(t, url, 3)
	first := waitSingleLeader(t, nodes)

	// Kill the leader's backend, as if its process or network died without unlocking.
	admin, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(context.Background()) }()
	var killed int
	err = admin.QueryRow(t.Context(), `
		SELECT count(pg_terminate_backend(pid)) FROM pg_locks
		WHERE locktype = 'advisory' AND granted
		  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		  AND ((classid::bigint << 32) | objid::bigint) = $1`, leader.SchedulerLockID).Scan(&killed)
	if err != nil || killed != 1 {
		t.Fatalf("terminate leader backend: killed %d, err %v", killed, err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for first.leading.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if first.leading.Load() {
		t.Fatal("old leader did not step down after losing its session")
	}
	waitSingleLeader(t, nodes)
}

func TestOnlyOneLeaderOverTime(t *testing.T) {
	t.Parallel()
	nodes := startNodes(t, pgtest.URL(t), 3)
	waitSingleLeader(t, nodes)

	var mu sync.Mutex
	maxLeaders := 0
	for range 50 {
		count := 0
		for _, n := range nodes {
			if n.leading.Load() {
				count++
			}
		}
		mu.Lock()
		maxLeaders = max(maxLeaders, count)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	if maxLeaders != 1 {
		t.Fatalf("max simultaneous leaders = %d", maxLeaders)
	}
	total := 0
	for _, n := range nodes {
		total += int(n.elected.Load())
	}
	if total != 1 {
		t.Fatalf("leadership changed hands %d times without failures", total)
	}
}
