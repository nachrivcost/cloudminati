package api

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAggCache(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(0, 0)
	c := &aggCache{ttl: time.Minute, now: func() time.Time { return now }}
	var loads atomic.Int32
	load := func(context.Context) (*resourceAggs, error) {
		loads.Add(1)
		return &resourceAggs{}, nil
	}

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := c.get(ctx, load); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := loads.Load(); n != 1 {
		t.Fatalf("20 concurrent calls loaded %d times, want 1", n)
	}
	now = now.Add(59 * time.Second)
	_, _ = c.get(ctx, load)
	if n := loads.Load(); n != 1 {
		t.Fatalf("within the TTL loaded %d times", n)
	}
	now = now.Add(time.Second)
	_, _ = c.get(ctx, load)
	if n := loads.Load(); n != 2 {
		t.Fatalf("after the TTL loaded %d times, want 2", n)
	}

	// Errors are not cached; a zero TTL or no cache always loads.
	failing := &aggCache{ttl: time.Minute, now: time.Now}
	boom := errors.New("boom")
	if _, err := failing.get(ctx, func(context.Context) (*resourceAggs, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := failing.get(ctx, load); err != nil || loads.Load() != 3 {
		t.Fatalf("after an error: err %v, loads %d", err, loads.Load())
	}
	var off *aggCache
	_, _ = off.get(ctx, load)
	_, _ = (&aggCache{now: time.Now}).get(ctx, load)
	if n := loads.Load(); n != 5 {
		t.Fatalf("disabled caches loaded %d times, want 5", n)
	}
}
