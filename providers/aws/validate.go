package aws

import (
	"context"
	"fmt"
	"slices"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// homeRegion serves the global services and the account-level checks.
const homeRegion = "us-east-1"

// ValidateAccess implements provider.Provider: it assumes the role and makes one cheap read per
// service of the policy.
func (p *Provider) ValidateAccess(ctx context.Context, account provider.Account) (provider.AccessReport, error) {
	c, err := p.clientsFor(ctx, account, homeRegion)
	if err != nil {
		return provider.AccessReport{}, err
	}
	id, err := c.sts.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return provider.AccessReport{Services: []provider.ServiceCheck{{
			Service: "sts", Error: "cannot assume the role " + account.Params["role_arn"] + ": " + err.Error(),
		}}}, nil
	}
	report := provider.AccessReport{Identity: aws.ToString(id.Arn)}
	if got := aws.ToString(id.Account); got != account.ExternalID {
		// Without an identity the first sync stops here: the inventory of another account is not this one's.
		report.Identity = ""
		report.Services = append(report.Services, provider.ServiceCheck{
			Service: "sts", Error: fmt.Sprintf("the role belongs to account %s, not %s", got, account.ExternalID),
		})
		return report, nil
	}
	report.Services = append(report.Services, provider.ServiceCheck{Service: "sts", OK: true})

	checks := []struct {
		service string
		call    func() error
	}{
		{"ec2", func() error {
			_, err := c.ec2.DescribeRegions(ctx, &ec2.DescribeRegionsInput{})
			return err
		}},
		{"eks", func() error {
			_, err := c.eks.ListClusters(ctx, &eks.ListClustersInput{MaxResults: aws.Int32(1)})
			return err
		}},
		{"rds", func() error {
			_, err := c.rds.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{MaxRecords: aws.Int32(20)})
			return err
		}},
		{"elasticloadbalancing", func() error {
			_, err := c.elb.DescribeLoadBalancers(ctx, &elb.DescribeLoadBalancersInput{PageSize: aws.Int32(1)})
			return err
		}},
		{"cloudfront", func() error {
			_, err := c.cloudfront.ListDistributions(ctx, &cloudfront.ListDistributionsInput{MaxItems: aws.Int32(1)})
			return err
		}},
		{"s3", func() error {
			_, err := c.s3For(homeRegion).ListBuckets(ctx, &s3.ListBucketsInput{MaxBuckets: aws.Int32(1)})
			return err
		}},
		{"lambda", func() error {
			_, err := c.lambda.ListFunctions(ctx, &lambda.ListFunctionsInput{MaxItems: aws.Int32(1)})
			return err
		}},
		{"cloudtrail", func() error {
			_, err := c.cloudtrail.LookupEvents(ctx, &cloudtrail.LookupEventsInput{MaxResults: aws.Int32(1)})
			return err
		}},
	}
	for _, ch := range checks {
		check := provider.ServiceCheck{Service: ch.service, OK: true}
		if err := ch.call(); err != nil {
			check.OK, check.Error = false, err.Error()
		}
		report.Services = append(report.Services, check)
	}
	return report, nil
}

// EnabledRegions returns the regions enabled in the account (DescribeRegions without AllRegions).
func (p *Provider) EnabledRegions(ctx context.Context, account provider.Account) ([]string, error) {
	c, err := p.clientsFor(ctx, account, homeRegion)
	if err != nil {
		return nil, err
	}
	out, err := c.ec2.DescribeRegions(ctx, &ec2.DescribeRegionsInput{})
	if err != nil {
		return nil, wrap("DescribeRegions", err)
	}
	var regions []string
	for _, r := range out.Regions {
		regions = append(regions, aws.ToString(r.RegionName))
	}
	sort.Strings(regions)
	return regions, nil
}

// ListScopes implements provider.Provider: every regional collector in each enabled region, plus the global ones.
func (p *Provider) ListScopes(ctx context.Context, account provider.Account) ([]provider.Scope, error) {
	regions, err := p.EnabledRegions(ctx, account)
	if err != nil {
		return nil, err
	}
	var scopes []provider.Scope
	for _, r := range regions {
		for _, c := range collectors {
			if !c.global {
				scopes = append(scopes, provider.Scope{Region: r, Collector: c.name})
			}
		}
	}
	for _, c := range collectors {
		if c.global {
			scopes = append(scopes, provider.Scope{Region: provider.Global, Collector: c.name})
		}
	}
	return scopes, nil
}

// Collect implements provider.Provider.
func (p *Provider) Collect(ctx context.Context, account provider.Account, scope provider.Scope, emit func(provider.Resource) error) error {
	i := slices.IndexFunc(collectors, func(c collector) bool { return c.name == scope.Collector })
	if i < 0 {
		return fmt.Errorf("unknown collector %q", scope.Collector)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	region := scope.Region
	if collectors[i].global {
		region = homeRegion
	}
	c, err := p.clientsFor(ctx, account, region)
	if err != nil {
		return err
	}
	return collectors[i].run(ctx, c, scope, account, emit)
}

func sortStrings(s []string) []string {
	sort.Strings(s)
	return s
}
