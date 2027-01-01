// Package synthetic is a fake provider for load tests and the reference example of the contract.
// It serves any number of accounts with deterministic resources and audit events, and injects
// configurable latency, throttling and partial errors.
package synthetic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/version"
)

// ID is the provider id.
const ID = "synthetic"

// Config sets the size of the fake cloud and the faults injected in every call.
type Config struct {
	Seed uint64
	// Accounts are named syn-000001 … syn-NNNNNN.
	Accounts            int
	ResourcesPerAccount int
	Regions             []string
	// Latency of each call is uniform in [LatencyMin, LatencyMax].
	LatencyMin, LatencyMax time.Duration
	// ThrottleRate and PartialErrorRate are probabilities per call, in [0, 1].
	ThrottleRate     float64
	PartialErrorRate float64
	// AuditEventsPerAccount are spread over the 24 h before Now.
	AuditEventsPerAccount int
	// AggregatedEvery makes every Nth account list all regions in one global scope per
	// collector, as GCP's aggregatedList does; 0 disables it.
	AggregatedEvery int
	Now             func() time.Time
}

// LoadTestConfig is the reference load.
func LoadTestConfig() Config {
	return Config{
		Seed:                  1,
		Accounts:              5000,
		ResourcesPerAccount:   200,
		Regions:               []string{"eu-west-1", "eu-central-1", "us-east-1"},
		LatencyMin:            50 * time.Millisecond,
		LatencyMax:            300 * time.Millisecond,
		ThrottleRate:          0.02,
		PartialErrorRate:      0.01,
		AuditEventsPerAccount: 20,
		AggregatedEvery:       3,
		Now:                   time.Now,
	}
}

// DemoConfig is a small, fault-free inventory for trying the instance without a cloud account.
func DemoConfig() Config {
	return Config{
		Seed: 1, Accounts: 50, ResourcesPerAccount: 60, Regions: []string{"eu-west-1", "us-east-1"},
		LatencyMin: 10 * time.Millisecond, LatencyMax: 50 * time.Millisecond, AuditEventsPerAccount: 5, Now: time.Now,
	}
}

// Provider is the synthetic provider.
type Provider struct {
	cfg Config
	mu  sync.Mutex
	rng *rand.Rand // faults and latency only; data comes from per-scope generators
}

// New returns a provider with cfg; zero fields take the LoadTestConfig values except faults.
func New(cfg Config) *Provider {
	def := LoadTestConfig()
	if cfg.Accounts == 0 {
		cfg.Accounts = def.Accounts
	}
	if cfg.ResourcesPerAccount == 0 {
		cfg.ResourcesPerAccount = def.ResourcesPerAccount
	}
	if len(cfg.Regions) == 0 {
		cfg.Regions = def.Regions
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Provider{cfg: cfg, rng: rand.New(rand.NewPCG(cfg.Seed, 0x5eed))}
}

const (
	typeInstance = "synthetic.compute.instance"
	typeNetwork  = "synthetic.network.vpc"
	typeDatabase = "synthetic.db.instance"
	typeBucket   = "synthetic.storage.bucket"

	collectorCompute = "compute"
	collectorNetwork = "network"
	collectorDB      = "db"
	collectorStorage = "storage"
)

// Descriptor implements provider.Provider.
func (p *Provider) Descriptor() provider.Descriptor {
	return provider.Descriptor{
		ID:   ID,
		Name: "Synthetic Cloud",
		ResourceTypes: []provider.ResourceType{
			{
				ProviderType:     typeInstance,
				NormalizedType:   "vm",
				Placement:        provider.PlacementRegional,
				TrackedFields:    []string{"name", "state", "size", "tags", "ips"},
				FieldChangeKinds: map[string]provider.ChangeKind{"name": provider.ChangeRename, "state": provider.ChangeState, "size": provider.ChangeSize, "tags": provider.ChangeTags, "ips": provider.ChangeNetwork},
				Reconstruction:   reconstruction(typeInstance, "RunInstance", "TerminateInstance"),
			},
			{
				ProviderType:     typeNetwork,
				NormalizedType:   "vpc",
				Placement:        provider.PlacementRegional,
				TrackedFields:    []string{"name", "cidr", "tags"},
				FieldChangeKinds: map[string]provider.ChangeKind{"name": provider.ChangeRename, "cidr": provider.ChangeNetwork, "tags": provider.ChangeTags},
				// Example of a justified exception: a provider must explain why.
				NoReconstructionReason: "synthetic networks are created with the account and never deleted",
			},
			{
				ProviderType:     typeDatabase,
				NormalizedType:   "managed_db",
				Placement:        provider.PlacementRegional,
				TrackedFields:    []string{"name", "state", "version", "tags", "fqdns"},
				FieldChangeKinds: map[string]provider.ChangeKind{"name": provider.ChangeRename, "state": provider.ChangeState, "version": provider.ChangeVersion, "tags": provider.ChangeTags, "fqdns": provider.ChangeNetwork},
				Reconstruction:   reconstruction(typeDatabase, "CreateDatabase", "DeleteDatabase"),
			},
			{
				ProviderType:     typeBucket,
				NormalizedType:   "object_storage",
				Placement:        provider.PlacementGlobal,
				TrackedFields:    []string{"tags"},
				FieldChangeKinds: map[string]provider.ChangeKind{"tags": provider.ChangeTags},
				Reconstruction:   reconstruction(typeBucket, "CreateBucket", "DeleteBucket"),
			},
		},
		EventMappings: []provider.EventMapping{
			{EventName: "RunInstance", ProviderType: typeInstance, ChangeKinds: []provider.ChangeKind{provider.ChangeCreate}},
			{EventName: "TerminateInstance", ProviderType: typeInstance, ChangeKinds: []provider.ChangeKind{provider.ChangeDelete}},
			{EventName: "StopInstance", ProviderType: typeInstance, ChangeKinds: []provider.ChangeKind{provider.ChangeState}},
			{EventName: "StartInstance", ProviderType: typeInstance, ChangeKinds: []provider.ChangeKind{provider.ChangeState}},
			{EventName: "TagResource", ProviderType: typeInstance, ChangeKinds: []provider.ChangeKind{provider.ChangeTags}},
			{EventName: "CreateDatabase", ProviderType: typeDatabase, ChangeKinds: []provider.ChangeKind{provider.ChangeCreate}},
			{EventName: "DeleteDatabase", ProviderType: typeDatabase, ChangeKinds: []provider.ChangeKind{provider.ChangeDelete}},
			{EventName: "UpgradeDatabase", ProviderType: typeDatabase, ChangeKinds: []provider.ChangeKind{provider.ChangeVersion}},
			{EventName: "CreateBucket", ProviderType: typeBucket, ChangeKinds: []provider.ChangeKind{provider.ChangeCreate}},
			{EventName: "DeleteBucket", ProviderType: typeBucket, ChangeKinds: []provider.ChangeKind{provider.ChangeDelete}},
		},
	}
}

// eventDetail is the Raw payload of synthetic audit events, read by the reconstruction extractor.
type eventDetail struct {
	Name   string `json:"name"`
	Region string `json:"region"`
}

func reconstruction(providerType, create, del string) *provider.Reconstruction {
	return &provider.Reconstruction{
		CreateEvents: []string{create},
		DeleteEvents: []string{del},
		Extract: func(e provider.AuditEvent) ([]provider.Resource, error) {
			if len(e.ResourceRefs) == 0 {
				return nil, errors.New("event has no resource reference")
			}
			var d eventDetail
			if len(e.Raw) > 0 {
				if err := json.Unmarshal(e.Raw, &d); err != nil {
					return nil, fmt.Errorf("decode event: %w", err)
				}
			}
			return []provider.Resource{{ProviderType: providerType, NativeID: e.ResourceRefs[0], Name: d.Name, Region: d.Region}}, nil
		},
	}
}

// ProductCatalog implements provider.ProductCataloger.
func (p *Provider) ProductCatalog() []provider.ProductAlias {
	return []provider.ProductAlias{
		{Match: "synthpg", Product: "postgresql", Ecosystem: "postgresql"},
		{Match: "synthmysql", Product: "mysql", Ecosystem: "mysql"},
	}
}

// Discover implements provider.Discoverer: the organization holds every configured account.
func (p *Provider) Discover(ctx context.Context, _ provider.DiscoverySource) ([]provider.DiscoveredAccount, error) {
	if err := p.fault(ctx, false); err != nil {
		return nil, err
	}
	out := make([]provider.DiscoveredAccount, p.cfg.Accounts)
	for i := range out {
		id := accountID(i + 1)
		out[i] = provider.DiscoveredAccount{ExternalID: id, Name: "account " + id}
	}
	return out, nil
}

// ValidateAccess implements provider.Provider.
func (p *Provider) ValidateAccess(ctx context.Context, account provider.Account) (provider.AccessReport, error) {
	if err := p.fault(ctx, false); err != nil {
		return provider.AccessReport{}, err
	}
	if _, ok := p.accountIndex(account.ExternalID); !ok {
		return provider.AccessReport{Identity: "synthetic-reader", Services: []provider.ServiceCheck{
			{Service: "identity", OK: false, Error: "account " + account.ExternalID + " does not exist"},
		}}, nil
	}
	report := provider.AccessReport{Identity: "synthetic-reader"}
	for _, svc := range []string{"identity", collectorCompute, collectorNetwork, collectorDB, collectorStorage, "audit"} {
		report.Services = append(report.Services, provider.ServiceCheck{Service: svc, OK: true})
	}
	return report, nil
}

// ListScopes implements provider.Provider.
func (p *Provider) ListScopes(ctx context.Context, account provider.Account) ([]provider.Scope, error) {
	if err := p.fault(ctx, false); err != nil {
		return nil, err
	}
	idx, ok := p.accountIndex(account.ExternalID)
	if !ok {
		return nil, fmt.Errorf("unknown account %s", account.ExternalID)
	}
	var scopes []provider.Scope
	if p.aggregated(idx) {
		for _, c := range []string{collectorCompute, collectorNetwork, collectorDB, collectorStorage} {
			scopes = append(scopes, provider.Scope{Region: provider.Global, Collector: c})
		}
		return scopes, nil
	}
	for _, r := range p.cfg.Regions {
		for _, c := range []string{collectorCompute, collectorNetwork, collectorDB} {
			scopes = append(scopes, provider.Scope{Region: r, Collector: c})
		}
	}
	return append(scopes, provider.Scope{Region: provider.Global, Collector: collectorStorage}), nil
}

// Collect implements provider.Provider. The same account and scope always yield the same resources.
func (p *Provider) Collect(ctx context.Context, account provider.Account, scope provider.Scope, emit func(provider.Resource) error) error {
	switch scope.Collector {
	case collectorCompute, collectorNetwork, collectorDB, collectorStorage:
	default:
		return fmt.Errorf("unknown collector %q", scope.Collector)
	}
	if err := p.fault(ctx, true); err != nil {
		return err
	}
	idx, ok := p.accountIndex(account.ExternalID)
	if !ok {
		return fmt.Errorf("unknown account %s", account.ExternalID)
	}
	subs := []provider.Scope{scope}
	if scope.Region == provider.Global && scope.Collector != collectorStorage {
		// An aggregated scope yields the same resources as the regional ones.
		subs = subs[:0]
		for _, r := range p.cfg.Regions {
			subs = append(subs, provider.Scope{Region: r, Collector: scope.Collector})
		}
	}
	for _, sub := range subs {
		rng := p.dataRand(account.ExternalID, sub.String())
		for i := range p.countFor(sub) {
			if err := emit(p.resource(rng, idx, sub, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *Provider) aggregated(idx int) bool {
	return p.cfg.AggregatedEvery > 0 && idx%p.cfg.AggregatedEvery == 0
}

// countFor splits ResourcesPerAccount: 60 % instances, 10 % networks, 20 % databases (over the
// regions) and 10 % buckets.
func (p *Provider) countFor(s provider.Scope) int {
	n, regions := p.cfg.ResourcesPerAccount, len(p.cfg.Regions)
	switch s.Collector {
	case collectorCompute:
		return max(1, n*6/10/regions)
	case collectorNetwork:
		return max(1, n/10/regions)
	case collectorDB:
		return max(1, n*2/10/regions)
	default:
		return max(1, n/10)
	}
}

func (p *Provider) resource(rng *rand.Rand, account int, s provider.Scope, i int) provider.Resource {
	env := []string{"prod", "staging", "dev"}[rng.IntN(3)]
	tags := map[string]string{"env": env, "team": "team-" + strconv.Itoa(rng.IntN(20))}
	created := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(rng.IntN(365*24)) * time.Hour)
	switch s.Collector {
	case collectorCompute:
		id := fmt.Sprintf("i-%06d%s%04d", account, regionCode(s.Region), i)
		r := provider.Resource{
			ProviderType: typeInstance, NativeID: id, Name: fmt.Sprintf("%s-app-%d", env, i),
			Region: s.Region, State: []string{"running", "running", "running", "stopped"}[rng.IntN(4)],
			Tags: tags, CreatedAt: &created,
			IPs:        []provider.IP{{Addr: privateIP(account, s.Region, i), Kind: provider.IPPrivate}},
			Attributes: map[string]any{"size": []string{"small", "medium", "large"}[rng.IntN(3)]},
		}
		if rng.IntN(10) < 3 {
			r.IPs = append(r.IPs, provider.IP{Addr: publicIP(rng), Kind: provider.IPPublic})
		}
		return r
	case collectorNetwork:
		return provider.Resource{
			ProviderType: typeNetwork, NativeID: fmt.Sprintf("vpc-%06d%s%02d", account, regionCode(s.Region), i),
			Name: fmt.Sprintf("%s-net-%d", env, i), Region: s.Region, Tags: tags, CreatedAt: &created,
			Attributes: map[string]any{"cidr": fmt.Sprintf("10.%d.0.0/16", i%256)},
		}
	case collectorDB:
		engine, major := "synthpg", 13+rng.IntN(5)
		product := "postgresql"
		if rng.IntN(3) == 0 {
			engine, major, product = "synthmysql", 8, "mysql"
		}
		name := fmt.Sprintf("%s-db-%d", env, i)
		raw := fmt.Sprintf("%d.%d", major, rng.IntN(10))
		return provider.Resource{
			ProviderType: typeDatabase, NativeID: fmt.Sprintf("db-%06d%s%04d", account, regionCode(s.Region), i),
			Name: name, Region: s.Region, State: "available", Tags: tags, CreatedAt: &created,
			Version:    version.Managed(product, raw),
			FQDNs:      []string{fmt.Sprintf("%s.%s.%s.db.synthetic.example", name, accountID(account), s.Region)},
			IPs:        []provider.IP{{Addr: privateIP(account, s.Region, 5000+i), Kind: provider.IPPrivate}},
			Attributes: map[string]any{"engine": engine},
		}
	default:
		return provider.Resource{
			ProviderType: typeBucket, NativeID: fmt.Sprintf("bucket-%06d-%04d", account, i),
			Name: fmt.Sprintf("%s-bucket-%d", env, i), Region: provider.Global, Tags: tags, CreatedAt: &created,
		}
	}
}

// FetchAuditEvents implements provider.Provider: events are spread over the day before Now and
// returned after each account's cursor.
func (p *Provider) FetchAuditEvents(ctx context.Context, accounts []provider.Account, cursors []provider.AuditCursor, emit func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	if err := p.fault(ctx, false); err != nil {
		return nil, err
	}
	since := map[string]time.Time{}
	for _, c := range cursors {
		since[c.AccountExternalID] = c.Time
	}
	now := p.cfg.Now().UTC().Truncate(time.Second)
	var next []provider.AuditCursor
	for _, a := range accounts {
		idx, ok := p.accountIndex(a.ExternalID)
		if !ok {
			return nil, fmt.Errorf("unknown account %s", a.ExternalID)
		}
		last := since[a.ExternalID]
		for i := range p.cfg.AuditEventsPerAccount {
			e := p.event(a.ExternalID, idx, i, now)
			if !e.OccurredAt.After(last) {
				continue
			}
			if err := emit(e); err != nil {
				return nil, err
			}
		}
		next = append(next, provider.AuditCursor{AccountExternalID: a.ExternalID, Source: "synthetic-audit", Time: now})
	}
	return next, nil
}

func (p *Provider) event(account string, idx, i int, now time.Time) provider.AuditEvent {
	rng := p.dataRand(account, "audit/"+strconv.Itoa(i))
	region := p.cfg.Regions[rng.IntN(len(p.cfg.Regions))]
	names := []string{"StopInstance", "StartInstance", "TagResource", "UpgradeDatabase", "RunInstance", "TerminateInstance"}
	name := names[rng.IntN(len(names))]
	ref := fmt.Sprintf("i-%06d%s%04d", idx, regionCode(region), rng.IntN(100))
	if name == "UpgradeDatabase" {
		ref = fmt.Sprintf("db-%06d%s%04d", idx, regionCode(region), rng.IntN(10))
	}
	raw, _ := json.Marshal(eventDetail{Name: "ephemeral-" + strconv.Itoa(i), Region: region})
	return provider.AuditEvent{
		EventID:           fmt.Sprintf("%s-ev-%d", account, i),
		AccountExternalID: account,
		OccurredAt:        now.Add(-time.Duration(rng.IntN(24*3600)+1) * time.Second),
		EventName:         name,
		ResourceRefs:      []string{ref},
		Author:            author(rng),
		Raw:               raw,
	}
}

func author(rng *rand.Rand) provider.Author {
	switch rng.IntN(5) {
	case 0:
		return provider.Author{Type: provider.AuthorPerson, ID: "user" + strconv.Itoa(rng.IntN(50)), RawType: "User"}
	case 1:
		return provider.Author{Type: provider.AuthorPerson, ID: "sso-user" + strconv.Itoa(rng.IntN(50)), Role: "AdminSSO", Session: "sso-user" + strconv.Itoa(rng.IntN(50)) + "@example.com", RawType: "AssumedRole"}
	case 2:
		return provider.Author{Type: provider.AuthorMachine, ID: "ci-deployer", Role: "deployer", Session: "pipeline-" + strconv.Itoa(rng.IntN(1000)), RawType: "AssumedRole"}
	case 3:
		return provider.Author{Type: provider.AuthorProviderService, ID: "autoscaling.synthetic", RawType: "Service"}
	default:
		return provider.Author{Type: provider.AuthorUnknown, RawType: "Unknown", UnknownReason: provider.UnknownProviderUnknown}
	}
}

// fault waits the configured latency and may fail. Partial errors only apply to Collect.
func (p *Provider) fault(ctx context.Context, partial bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	wait := p.cfg.LatencyMin
	if span := p.cfg.LatencyMax - p.cfg.LatencyMin; span > 0 {
		wait += time.Duration(p.rng.Int64N(int64(span)))
	}
	throttled := p.rng.Float64() < p.cfg.ThrottleRate
	failed := partial && p.rng.Float64() < p.cfg.PartialErrorRate
	p.mu.Unlock()

	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	switch {
	case throttled:
		return fmt.Errorf("synthetic: rate exceeded: %w", provider.ErrThrottled)
	case failed:
		return errors.New("synthetic: internal error in scope")
	}
	return nil
}

func (p *Provider) dataRand(parts ...string) *rand.Rand {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.Join(parts, "|")))
	return rand.New(rand.NewPCG(p.cfg.Seed, h.Sum64()))
}

func (p *Provider) accountIndex(id string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "syn-"))
	if err != nil || !strings.HasPrefix(id, "syn-") || n < 1 || n > p.cfg.Accounts {
		return 0, false
	}
	return n, true
}

func accountID(n int) string { return fmt.Sprintf("syn-%06d", n) }

// AccountID returns the external id of the n-th account (1-based).
func AccountID(n int) string { return accountID(n) }

func regionCode(region string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(region))
	return fmt.Sprintf("%02x", h.Sum32()%256)
}

// privateIP is unique per account, region and index within 10.0.0.0/8.
func privateIP(account int, region string, i int) netip.Addr {
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "%d|%s|%d", account, region, i)
	v := h.Sum32() & 0x00ffffff
	return netip.AddrFrom4([4]byte{10, byte(v >> 16), byte(v >> 8), byte(v)})
}

// publicIP is drawn from 100.64.0.0/10, reserved space that stands in for public addresses.
func publicIP(rng *rand.Rand) netip.Addr {
	v := rng.Uint32() & 0x003fffff
	return netip.AddrFrom4([4]byte{100, 64 | byte(v>>16), byte(v >> 8), byte(v)})
}
