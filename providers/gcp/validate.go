package gcp

import (
	"context"
	"fmt"
	"slices"

	"cloud.google.com/go/compute/apiv1/computepb"
	"google.golang.org/api/iterator"
	"google.golang.org/protobuf/proto"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// ValidateAccess implements provider.Provider: it obtains the hub identity and makes one cheap
// read per service. A service whose API is not enabled passes, since the project has nothing in it.
func (p *Provider) ValidateAccess(ctx context.Context, account provider.Account) (provider.AccessReport, error) {
	report := provider.AccessReport{Identity: "test"}
	if p.cfg.Endpoint == "" {
		id, err := p.HubIdentity(ctx, account)
		if err != nil {
			return provider.AccessReport{Services: []provider.ServiceCheck{{Service: "iam", Error: "cannot authenticate the hub: " + err.Error()}}}, nil
		}
		report.Identity = id
	}
	report.Services = append(report.Services, provider.ServiceCheck{Service: "iam", OK: true})

	c, err := p.clientsFor(ctx, account)
	if err != nil {
		return provider.AccessReport{}, err
	}
	defer c.Close()
	check := provider.ServiceCheck{Service: "compute", OK: true}
	_, err = c.projects.Get(ctx, &computepb.GetProjectRequest{Project: account.ExternalID})
	if err == nil {
		_, err = c.instances.AggregatedList(ctx, &computepb.AggregatedListInstancesRequest{Project: account.ExternalID, MaxResults: proto.Uint32(1)}).Next()
		if err == iterator.Done {
			err = nil
		}
	}
	if err != nil && !serviceDisabled(err) {
		check.OK, check.Error = false, err.Error()
	}
	report.Services = append(report.Services, check)

	project := account.ExternalID
	for _, ch := range []struct {
		service string
		call    func() error
	}{
		{"container", func() error {
			_, err := c.container.Projects.Locations.Clusters.List("projects/" + project + "/locations/-").Context(ctx).Do()
			return err
		}},
		{"sqladmin", func() error {
			_, err := c.sql.Instances.List(project).MaxResults(1).Context(ctx).Do()
			return err
		}},
		{"storage", func() error {
			_, err := c.storage.Buckets.List(project).MaxResults(1).Context(ctx).Do()
			return err
		}},
		{"cloudfunctions", func() error {
			_, err := c.functions.Projects.Locations.Functions.List("projects/" + project + "/locations/-").PageSize(1).Context(ctx).Do()
			return err
		}},
		{"run", func() error {
			_, err := c.run.Projects.Locations.Services.List("projects/" + project + "/locations/-").PageSize(1).Context(ctx).Do()
			return err
		}},
	} {
		check := provider.ServiceCheck{Service: ch.service, OK: true}
		if err := ch.call(); err != nil && !disabledIn(err, project) {
			check.OK, check.Error = false, err.Error()
		}
		report.Services = append(report.Services, check)
	}
	return report, nil
}

// ListScopes implements provider.Provider: one global scope per collector.
func (p *Provider) ListScopes(context.Context, provider.Account) ([]provider.Scope, error) {
	scopes := make([]provider.Scope, 0, len(collectors))
	for _, c := range collectors {
		scopes = append(scopes, provider.Scope{Region: provider.Global, Collector: c.name})
	}
	return scopes, nil
}

// Collect implements provider.Provider.
func (p *Provider) Collect(ctx context.Context, account provider.Account, scope provider.Scope, emit func(provider.Resource) error) error {
	i := slices.IndexFunc(collectors, func(c collector) bool { return c.name == scope.Collector })
	if i < 0 {
		return fmt.Errorf("unknown collector %q", scope.Collector)
	}
	c, err := p.clientsFor(ctx, account)
	if err != nil {
		return err
	}
	defer c.Close()
	return collectors[i].run(ctx, c, account.ExternalID, emit)
}
