package synthetic_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/core/provider/conformance"
	"github.com/nachrivcost/cloudminati/providers/synthetic"
)

var fixedNow = func() time.Time { return time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC) }

func quiet(accounts int) synthetic.Config {
	return synthetic.Config{Seed: 7, Accounts: accounts, AuditEventsPerAccount: 30, Now: fixedNow}
}

func TestConformance(t *testing.T) {
	p := synthetic.New(quiet(10))
	account := provider.Account{ExternalID: synthetic.AccountID(3)}

	var samples []provider.AuditEvent
	if _, err := p.FetchAuditEvents(t.Context(), []provider.Account{account}, nil, func(e provider.AuditEvent) error {
		if e.EventName == "RunInstance" || e.EventName == "TerminateInstance" {
			samples = append(samples, e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(samples) == 0 {
		t.Fatal("seed produced no instance lifecycle events to test reconstruction")
	}

	conformance.Run(t, p, conformance.Options{
		Account:               &account,
		ReconstructionSamples: map[string][]provider.AuditEvent{"synthetic.compute.instance": samples},
	})
}

func collectAll(t *testing.T, p *synthetic.Provider, account provider.Account) []provider.Resource {
	t.Helper()
	scopes, err := p.ListScopes(t.Context(), account)
	if err != nil {
		t.Fatal(err)
	}
	var out []provider.Resource
	for _, s := range scopes {
		if err := p.Collect(t.Context(), account, s, func(r provider.Resource) error {
			out = append(out, r)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestDeterministic(t *testing.T) {
	account := provider.Account{ExternalID: synthetic.AccountID(42)}
	a := collectAll(t, synthetic.New(quiet(100)), account)
	b := collectAll(t, synthetic.New(quiet(100)), account)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same seed and account produced different resources")
	}
	if n := len(a); n < 180 || n > 220 {
		t.Errorf("resources per account = %d, want about 200", n)
	}

	other := quiet(100)
	other.Seed = 8
	if reflect.DeepEqual(a, collectAll(t, synthetic.New(other), account)) {
		t.Error("a different seed produced the same resources")
	}
}

func TestUnknownAccount(t *testing.T) {
	p := synthetic.New(quiet(5))
	r, err := p.ValidateAccess(t.Context(), provider.Account{ExternalID: synthetic.AccountID(6)})
	if err != nil || r.OK() {
		t.Fatalf("account outside the configured range must fail validation: %+v %v", r, err)
	}
}

func TestDiscover(t *testing.T) {
	got, err := synthetic.New(quiet(25)).Discover(t.Context(), provider.DiscoverySource{})
	if err != nil || len(got) != 25 || got[24].ExternalID != "syn-000025" {
		t.Fatalf("discover: %d accounts, err %v", len(got), err)
	}
}

func TestFaultRates(t *testing.T) {
	cfg := quiet(10)
	cfg.ThrottleRate, cfg.PartialErrorRate = 0.02, 0.01
	p := synthetic.New(cfg)
	account := provider.Account{ExternalID: synthetic.AccountID(1)}
	scope := provider.Scope{Region: "eu-west-1", Collector: "network"}

	const calls = 20000
	var throttled, failed int
	for range calls {
		err := p.Collect(context.Background(), account, scope, func(provider.Resource) error { return nil })
		switch {
		case errors.Is(err, provider.ErrThrottled):
			throttled++
		case err != nil:
			failed++
		}
	}
	// Binomial with n = 20000: these bounds are more than 4 standard deviations wide.
	if throttled < 310 || throttled > 490 {
		t.Errorf("throttled %d of %d, want about 2 %%", throttled, calls)
	}
	if failed < 120 || failed > 280 {
		t.Errorf("partial errors %d of %d, want about 1 %%", failed, calls)
	}
}

func TestLatency(t *testing.T) {
	cfg := quiet(1)
	cfg.LatencyMin, cfg.LatencyMax = 20*time.Millisecond, 40*time.Millisecond
	p := synthetic.New(cfg)
	start := time.Now()
	if _, err := p.ListScopes(t.Context(), provider.Account{ExternalID: synthetic.AccountID(1)}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 20*time.Millisecond || d > 200*time.Millisecond {
		t.Errorf("call took %s, want between 20 and 40 ms", d)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer cancel()
	if _, err := p.ListScopes(ctx, provider.Account{ExternalID: synthetic.AccountID(1)}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("latency must honour the context: %v", err)
	}
}

func TestAuditCursor(t *testing.T) {
	p := synthetic.New(quiet(3))
	accounts := []provider.Account{{ExternalID: synthetic.AccountID(1)}, {ExternalID: synthetic.AccountID(2)}}
	var first int
	cursors, err := p.FetchAuditEvents(t.Context(), accounts, nil, func(provider.AuditEvent) error { first++; return nil })
	if err != nil || first != 60 || len(cursors) != 2 {
		t.Fatalf("first read: %d events, %d cursors, %v", first, len(cursors), err)
	}
	var again int
	if _, err := p.FetchAuditEvents(t.Context(), accounts, cursors, func(provider.AuditEvent) error { again++; return nil }); err != nil || again != 0 {
		t.Fatalf("read after the cursor returned %d events, %v", again, err)
	}
}

// TestAggregated checks that an account listed like GCP (one global scope per collector) has the
// same resources as if it were listed per region.
func TestAggregated(t *testing.T) {
	cfg := quiet(10)
	regional := synthetic.New(cfg)
	cfg.AggregatedEvery = 3
	agg := synthetic.New(cfg)
	account := provider.Account{ExternalID: synthetic.AccountID(3)}
	scopes, err := agg.ListScopes(t.Context(), account)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range scopes {
		if s.Region != provider.Global {
			t.Fatalf("aggregated account has regional scope %s", s)
		}
	}
	byID := func(rs []provider.Resource) []provider.Resource {
		slices.SortFunc(rs, func(x, y provider.Resource) int { return strings.Compare(x.NativeID, y.NativeID) })
		return rs
	}
	if a, b := byID(collectAll(t, regional, account)), byID(collectAll(t, agg, account)); !reflect.DeepEqual(a, b) {
		t.Errorf("aggregated listing differs: %d vs %d resources", len(a), len(b))
	}
	conformance.Run(t, agg, conformance.Options{Account: &account})
}
