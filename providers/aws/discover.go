package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/organizations"
	orgtypes "github.com/aws/aws-sdk-go-v2/service/organizations/types"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// DiscoveryOrganization is the discovery source kind of an AWS organization.
const DiscoveryOrganization = "aws_org"

// Discover implements provider.Discoverer: the accounts of the organization, read from the
// management account or a delegated administrator through its role (https://docs.aws.amazon.com/organizations/latest/APIReference/API_ListAccounts.html). Only ACTIVE accounts
// are returned, so suspended or closing ones count as gone from the organization (https://docs.aws.amazon.com/organizations/latest/APIReference/API_Account.html).
func (p *Provider) Discover(ctx context.Context, source provider.DiscoverySource) ([]provider.DiscoveredAccount, error) {
	if source.Kind != DiscoveryOrganization {
		return nil, fmt.Errorf("unknown discovery source kind %q", source.Kind)
	}
	c, err := p.clientsFor(ctx, source.Account, homeRegion)
	if err != nil {
		return nil, err
	}
	var out []provider.DiscoveredAccount
	pages := organizations.NewListAccountsPaginator(c.org, &organizations.ListAccountsInput{})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, wrap("organizations.ListAccounts", err)
		}
		for _, a := range page.Accounts {
			if a.State != orgtypes.AccountStateActive || a.Id == nil {
				continue
			}
			d := provider.DiscoveredAccount{ExternalID: *a.Id, Name: *a.Id}
			if a.Name != nil && *a.Name != "" {
				d.Name = *a.Name
			}
			out = append(out, d)
		}
	}
	return out, nil
}
