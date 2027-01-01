package api

import (
	"context"
	"sync"
	"time"

	"github.com/nachrivcost/cloudminati/internal/store"
)

// resourceAggs are the whole-instance aggregations over active resources, the costly part of the
// global overview.
type resourceAggs struct {
	counts   []store.OverviewTypeCountsRow
	versions []store.OverviewVersionsRow
}

// aggCache keeps resourceAggs for ttl; concurrent callers wait for one computation.
type aggCache struct {
	ttl time.Duration
	now func() time.Time

	mu  sync.Mutex
	val *resourceAggs
	at  time.Time
}

func (c *aggCache) get(ctx context.Context, load func(context.Context) (*resourceAggs, error)) (*resourceAggs, error) {
	if c == nil || c.ttl <= 0 {
		return load(ctx)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.val != nil && c.now().Sub(c.at) < c.ttl {
		return c.val, nil
	}
	v, err := load(ctx)
	if err != nil {
		return nil, err
	}
	c.val, c.at = v, c.now()
	return v, nil
}

func (a *api) loadAggs(f store.OverviewAccountsParams) func(context.Context) (*resourceAggs, error) {
	return func(ctx context.Context) (*resourceAggs, error) {
		counts, err := a.Store.OverviewTypeCounts(ctx, store.OverviewTypeCountsParams(f))
		if err != nil {
			return nil, err
		}
		versions, err := a.Store.OverviewVersions(ctx, store.OverviewVersionsParams{ClientID: f.ClientID, ProjectID: f.ProjectID, AccountID: f.AccountID, Lim: overviewVersions})
		if err != nil {
			return nil, err
		}
		return &resourceAggs{counts: counts, versions: versions}, nil
	}
}

// aggs returns the aggregations of a scope; only the unfiltered ones are cached.
func (a *api) aggs(ctx context.Context, f store.OverviewAccountsParams) (*resourceAggs, error) {
	if f.ClientID != nil || f.ProjectID != nil || f.AccountID != nil {
		return a.loadAggs(f)(ctx)
	}
	return a.globalAggs.get(ctx, a.loadAggs(f))
}
