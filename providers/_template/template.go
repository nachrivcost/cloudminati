// Package template is the starting point of a new provider (docs/proveedores.md).
//
// Copy this directory to providers/<id>, rename the package and ID, replace every TODO and add
// the provider to providers/all. The test runs the conformance suite against a fake API.
package template

import (
	"context"
	"fmt"
	"slices"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// ID is the provider id. TODO: lowercase letters and digits, e.g. "azure".
const ID = "example"

// Config configures the provider.
type Config struct {
	// api replaces the cloud SDK; only for tests.
	api API
}

// Provider implements provider.Provider.
type Provider struct {
	cfg Config
}

// New returns the provider.
func New(cfg Config) *Provider { return &Provider{cfg: cfg} }

// Native types: "<ID>.<service>.<kind>". TODO: one per type the provider inventories.
const typeMachine = ID + ".compute.machine"

// noReconstruction stands until FetchAuditEvents reads an audit log; then declare Reconstruction
// per type, as providers/aws/reconstruct.go does.
const noReconstruction = "TODO: no audit log is read yet, so there are no creation and deletion events"

// collector is one unit of collection: regional ones run once per region, the rest once.
type collector struct {
	name     string
	regional bool
	run      func(ctx context.Context, api API, account provider.Account, region string, emit func(provider.Resource) error) error
}

var collectors = []collector{
	{name: "compute.machines", regional: true, run: collectMachines},
}

// Descriptor implements provider.Provider. It must not do I/O.
func (p *Provider) Descriptor() provider.Descriptor {
	return provider.Descriptor{
		ID:   ID,
		Name: "Example Cloud", // TODO: name shown in the UI.
		ResourceTypes: []provider.ResourceType{{
			ProviderType:   typeMachine,
			NormalizedType: "vm",
			Placement:      provider.PlacementRegional,
			TrackedFields:  []string{"name", "state", "tags", "ips", "size"},
			FieldChangeKinds: map[string]provider.ChangeKind{
				"name": provider.ChangeRename, "state": provider.ChangeState, "tags": provider.ChangeTags,
				"ips": provider.ChangeNetwork, "size": provider.ChangeSize,
			},
			NoReconstructionReason: noReconstruction,
		}},
	}
}

// ValidateAccess implements provider.Provider: the identity and one cheap read per service.
func (p *Provider) ValidateAccess(ctx context.Context, account provider.Account) (provider.AccessReport, error) {
	api, err := p.client(account)
	if err != nil {
		return provider.AccessReport{}, err
	}
	report := provider.AccessReport{}
	id, err := api.WhoAmI(ctx)
	if err != nil {
		report.Services = append(report.Services, provider.ServiceCheck{Service: "identity", Error: err.Error()})
		return report, nil
	}
	report.Identity = id
	report.Services = append(report.Services, provider.ServiceCheck{Service: "identity", OK: true})
	check := provider.ServiceCheck{Service: "compute", OK: true}
	if _, err := api.Regions(ctx, account); err != nil {
		check.OK, check.Error = false, err.Error()
	}
	report.Services = append(report.Services, check)
	return report, nil
}

// ListScopes implements provider.Provider: enabled regions × regional collectors, plus the global ones.
func (p *Provider) ListScopes(ctx context.Context, account provider.Account) ([]provider.Scope, error) {
	api, err := p.client(account)
	if err != nil {
		return nil, err
	}
	regions, err := api.Regions(ctx, account)
	if err != nil {
		return nil, wrap("regions", err)
	}
	var scopes []provider.Scope
	for _, c := range collectors {
		if !c.regional {
			scopes = append(scopes, provider.Scope{Region: provider.Global, Collector: c.name})
			continue
		}
		for _, r := range regions {
			scopes = append(scopes, provider.Scope{Region: r, Collector: c.name})
		}
	}
	return scopes, nil
}

// Collect implements provider.Provider. Any error marks the scope failed, so its resources are
// kept instead of taken as deleted: never return nil after a partial read.
func (p *Provider) Collect(ctx context.Context, account provider.Account, scope provider.Scope, emit func(provider.Resource) error) error {
	i := slices.IndexFunc(collectors, func(c collector) bool { return c.name == scope.Collector })
	if i < 0 {
		return fmt.Errorf("unknown collector %q", scope.Collector)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	api, err := p.client(account)
	if err != nil {
		return err
	}
	return collectors[i].run(ctx, api, account, scope.Region, emit)
}

// FetchAuditEvents implements provider.Provider. TODO: read the audit log.
func (p *Provider) FetchAuditEvents(context.Context, []provider.Account, []provider.AuditCursor, func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	return nil, provider.ErrNotSupported
}
