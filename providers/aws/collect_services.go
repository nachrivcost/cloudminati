package aws

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbtypes "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"golang.org/x/sync/errgroup"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/version"
)

func timePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func collectEKS(ctx context.Context, c *clients, s provider.Scope, _ provider.Account, emit func(provider.Resource) error) error {
	pg := eks.NewListClustersPaginator(c.eks, &eks.ListClustersInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("ListClusters", err)
		}
		for _, name := range out.Clusters {
			d, err := c.eks.DescribeCluster(ctx, &eks.DescribeClusterInput{Name: aws.String(name)})
			if errorCode(err) == "ResourceNotFoundException" {
				continue
			}
			if err != nil {
				return wrap("DescribeCluster", err)
			}
			cl := d.Cluster
			attrs := map[string]any{"platform_version": aws.ToString(cl.PlatformVersion), "role_arn": aws.ToString(cl.RoleArn)}
			if v := cl.ResourcesVpcConfig; v != nil {
				attrs["vpc_id"] = aws.ToString(v.VpcId)
				attrs["endpoint_public_access"] = v.EndpointPublicAccess
				attrs["endpoint_private_access"] = v.EndpointPrivateAccess
			}
			var hosts []string
			if u, err := url.Parse(aws.ToString(cl.Endpoint)); err == nil {
				hosts = fqdns(u.Hostname())
			}
			r := provider.Resource{
				ProviderType: typeEKSCluster, NativeID: aws.ToString(cl.Arn), ARNOrSelfLink: aws.ToString(cl.Arn),
				Name: aws.ToString(cl.Name), Region: s.Region, State: string(cl.Status), FQDNs: hosts,
				Tags: cl.Tags, Attributes: attrs, CreatedAt: timePtr(cl.CreatedAt),
			}
			if v := aws.ToString(cl.Version); v != "" {
				r.Version = version.Managed("kubernetes", v)
			}
			if err := emit(r); err != nil {
				return err
			}
		}
	}
	return nil
}

func rdsTags(ts []rdstypes.Tag) map[string]string {
	m := make(map[string]string, len(ts))
	for _, t := range ts {
		m[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return m
}

// dbProduct maps an RDS engine to the product searched by users; the catalog refines it.
func dbProduct(engine string) string {
	switch {
	case engine == "mysql" || engine == "aurora-mysql" || engine == "aurora":
		return "mysql"
	case engine == "postgres" || engine == "aurora-postgresql":
		return "postgresql"
	case strings.HasPrefix(engine, "oracle"):
		return "oracle"
	case strings.HasPrefix(engine, "sqlserver"):
		return "sqlserver"
	default:
		return engine
	}
}

func dbVersion(engine, raw string) *provider.Version {
	if raw == "" {
		return nil
	}
	return version.Managed(dbProduct(engine), raw)
}

func collectDBInstances(ctx context.Context, c *clients, s provider.Scope, _ provider.Account, emit func(provider.Resource) error) error {
	pg := rds.NewDescribeDBInstancesPaginator(c.rds, &rds.DescribeDBInstancesInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("DescribeDBInstances", err)
		}
		for _, db := range out.DBInstances {
			engine := aws.ToString(db.Engine)
			attrs := map[string]any{
				"engine": engine, "instance_class": aws.ToString(db.DBInstanceClass),
				"cluster_identifier": aws.ToString(db.DBClusterIdentifier), "multi_az": aws.ToBool(db.MultiAZ),
				"publicly_accessible": aws.ToBool(db.PubliclyAccessible), "storage_type": aws.ToString(db.StorageType),
			}
			var host []string
			if db.Endpoint != nil {
				host = fqdns(aws.ToString(db.Endpoint.Address))
				attrs["port"] = aws.ToInt32(db.Endpoint.Port)
			}
			if db.DBSubnetGroup != nil {
				attrs["vpc_id"] = aws.ToString(db.DBSubnetGroup.VpcId)
			}
			// The resource id survives renames of the identifier.
			if err := emit(provider.Resource{
				ProviderType: typeDBInstance, NativeID: aws.ToString(db.DbiResourceId), ARNOrSelfLink: aws.ToString(db.DBInstanceArn),
				Name: aws.ToString(db.DBInstanceIdentifier), Region: s.Region, State: aws.ToString(db.DBInstanceStatus),
				Version: dbVersion(engine, aws.ToString(db.EngineVersion)), FQDNs: host, Tags: rdsTags(db.TagList),
				Attributes: attrs, CreatedAt: timePtr(db.InstanceCreateTime),
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func collectDBClusters(ctx context.Context, c *clients, s provider.Scope, _ provider.Account, emit func(provider.Resource) error) error {
	pg := rds.NewDescribeDBClustersPaginator(c.rds, &rds.DescribeDBClustersInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("DescribeDBClusters", err)
		}
		for _, cl := range out.DBClusters {
			engine := aws.ToString(cl.Engine)
			var members []string
			for _, m := range cl.DBClusterMembers {
				members = append(members, aws.ToString(m.DBInstanceIdentifier))
			}
			sort.Strings(members)
			if err := emit(provider.Resource{
				ProviderType: typeDBCluster, NativeID: aws.ToString(cl.DbClusterResourceId), ARNOrSelfLink: aws.ToString(cl.DBClusterArn),
				Name: aws.ToString(cl.DBClusterIdentifier), Region: s.Region, State: aws.ToString(cl.Status),
				Version: dbVersion(engine, aws.ToString(cl.EngineVersion)),
				FQDNs:   fqdns(aws.ToString(cl.Endpoint), aws.ToString(cl.ReaderEndpoint)),
				Tags:    rdsTags(cl.TagList), CreatedAt: timePtr(cl.ClusterCreateTime),
				Attributes: map[string]any{
					"engine": engine, "engine_mode": aws.ToString(cl.EngineMode), "members": members, "port": aws.ToInt32(cl.Port),
				},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// elbTagBatch is the maximum number of ARNs per DescribeTags call.
const elbTagBatch = 20

func collectLoadBalancers(ctx context.Context, c *clients, s provider.Scope, _ provider.Account, emit func(provider.Resource) error) error {
	var all []provider.Resource
	pg := elb.NewDescribeLoadBalancersPaginator(c.elb, &elb.DescribeLoadBalancersInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("DescribeLoadBalancers", err)
		}
		for _, lb := range out.LoadBalancers {
			lbARN := aws.ToString(lb.LoadBalancerArn)
			var ips ipSet
			for _, az := range lb.AvailabilityZones {
				for _, addr := range az.LoadBalancerAddresses {
					ips.add(aws.ToString(addr.IpAddress), provider.IPPublic)
					ips.add(aws.ToString(addr.PrivateIPv4Address), provider.IPPrivate)
					ips.addV6(aws.ToString(addr.IPv6Address))
				}
			}
			state := ""
			if lb.State != nil {
				state = string(lb.State.Code)
			}
			var lbType string
			switch lb.Type {
			case elbtypes.LoadBalancerTypeEnumApplication:
				lbType = typeALB
			case elbtypes.LoadBalancerTypeEnumNetwork:
				lbType = typeNLB
			default:
				// Gateway Load Balancers expose no endpoint to search for.
				continue
			}
			// The ARN suffix "app/<name>/<id>" is unique and stable.
			id := lbARN
			if i := strings.Index(lbARN, ":loadbalancer/"); i >= 0 {
				id = lbARN[i+len(":loadbalancer/"):]
			}
			all = append(all, provider.Resource{
				ProviderType: lbType, NativeID: id, ARNOrSelfLink: lbARN, Name: aws.ToString(lb.LoadBalancerName),
				Region: s.Region, State: state, FQDNs: fqdns(aws.ToString(lb.DNSName)), IPs: ips.ips,
				CreatedAt: timePtr(lb.CreatedTime), Tags: map[string]string{},
				Attributes: map[string]any{
					"scheme": string(lb.Scheme), "vpc_id": aws.ToString(lb.VpcId),
					"ip_address_type": string(lb.IpAddressType),
				},
			})
		}
	}
	if len(all) > 0 {
		if err := addLoadBalancerENIIPs(ctx, c, all); err != nil {
			return err
		}
		if err := addLoadBalancerTLS(ctx, c, all); err != nil {
			return err
		}
	}
	for i := 0; i < len(all); i += elbTagBatch {
		batch := all[i:min(i+elbTagBatch, len(all))]
		arns := make([]string, len(batch))
		byARN := map[string]*provider.Resource{}
		for j := range batch {
			arns[j] = batch[j].ARNOrSelfLink
			byARN[arns[j]] = &batch[j]
		}
		out, err := c.elb.DescribeTags(ctx, &elb.DescribeTagsInput{ResourceArns: arns})
		if err != nil {
			return wrap("DescribeTags", err)
		}
		for _, td := range out.TagDescriptions {
			if r := byARN[aws.ToString(td.ResourceArn)]; r != nil {
				for _, t := range td.Tags {
					r.Tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
				}
			}
		}
	}
	for _, r := range all {
		if err := emit(r); err != nil {
			return err
		}
	}
	return nil
}

// addLoadBalancerENIIPs adds the IPs of the load balancers' network interfaces: LoadBalancerAddresses
// is empty unless the IPs are static, while each node's interface has "ELB <type>/<name>/<id>" as description.
func addLoadBalancerENIIPs(ctx context.Context, c *clients, all []provider.Resource) error {
	byID := map[string]*ipSet{}
	for i := range all {
		set := &ipSet{}
		for _, ip := range all[i].IPs {
			set.add(ip.Addr.String(), ip.Kind)
		}
		byID[all[i].NativeID] = set
	}
	pg := ec2.NewDescribeNetworkInterfacesPaginator(c.ec2, &ec2.DescribeNetworkInterfacesInput{
		Filters: []ec2types.Filter{{Name: aws.String("description"), Values: []string{"ELB *"}}},
	})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("DescribeNetworkInterfaces", err)
		}
		for _, ni := range out.NetworkInterfaces {
			set := byID[strings.TrimPrefix(aws.ToString(ni.Description), "ELB ")]
			if set == nil {
				continue
			}
			for _, p := range ni.PrivateIpAddresses {
				set.add(aws.ToString(p.PrivateIpAddress), provider.IPPrivate)
				if p.Association != nil {
					set.add(aws.ToString(p.Association.PublicIp), provider.IPPublic)
				}
			}
			for _, v6 := range ni.Ipv6Addresses {
				set.addV6(aws.ToString(v6.Ipv6Address))
			}
		}
	}
	for i := range all {
		all[i].IPs = byID[all[i].NativeID].ips
	}
	return nil
}

func collectFunctions(ctx context.Context, c *clients, s provider.Scope, _ provider.Account, emit func(provider.Resource) error) error {
	pg := lambda.NewListFunctionsPaginator(c.lambda, &lambda.ListFunctionsInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("ListFunctions", err)
		}
		for _, f := range out.Functions {
			r, err := function(ctx, c, s, f)
			if err != nil {
				return err
			}
			if err := emit(r); err != nil {
				return err
			}
		}
	}
	return nil
}

func function(ctx context.Context, c *clients, s provider.Scope, f lambdatypes.FunctionConfiguration) (provider.Resource, error) {
	fnARN := aws.ToString(f.FunctionArn)
	var archs []string
	for _, a := range f.Architectures {
		archs = append(archs, string(a))
	}
	attrs := map[string]any{
		"runtime": string(f.Runtime), "package_type": string(f.PackageType), "handler": aws.ToString(f.Handler),
		"memory_size": aws.ToInt32(f.MemorySize), "architectures": archs, "last_modified": aws.ToString(f.LastModified),
		"role": aws.ToString(f.Role),
	}
	if f.VpcConfig != nil {
		attrs["vpc_id"] = aws.ToString(f.VpcConfig.VpcId)
	}
	tags, err := c.lambda.ListTags(ctx, &lambda.ListTagsInput{Resource: aws.String(fnARN)})
	if err != nil {
		return provider.Resource{}, wrap("ListTags", err)
	}
	if f.PackageType == lambdatypes.PackageTypeImage {
		// GetFunction also returns a presigned URL of the package (Code.Location); it is never used.
		g, err := c.lambda.GetFunction(ctx, &lambda.GetFunctionInput{FunctionName: aws.String(fnARN)})
		if err != nil {
			return provider.Resource{}, wrap("GetFunction", err)
		}
		if g.Code != nil {
			attrs["image_uri"] = aws.ToString(g.Code.ResolvedImageUri)
		}
	}
	r := provider.Resource{
		ProviderType: typeFunction, NativeID: fnARN, ARNOrSelfLink: fnARN, Name: aws.ToString(f.FunctionName),
		Region: s.Region, State: string(f.State), Tags: tags.Tags, Attributes: attrs,
	}
	r.Version = version.Runtime(string(f.Runtime))
	return r, nil
}

func collectDistributions(ctx context.Context, c *clients, _ provider.Scope, _ provider.Account, emit func(provider.Resource) error) error {
	pg := cloudfront.NewListDistributionsPaginator(c.cloudfront, &cloudfront.ListDistributionsInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("ListDistributions", err)
		}
		if out.DistributionList == nil {
			continue
		}
		for _, d := range out.DistributionList.Items {
			dARN := aws.ToString(d.ARN)
			names := []string{aws.ToString(d.DomainName)}
			if d.Aliases != nil {
				names = append(names, d.Aliases.Items...)
			}
			var origins []string
			if d.Origins != nil {
				for _, o := range d.Origins.Items {
					origins = append(origins, fqdn(aws.ToString(o.DomainName)))
				}
			}
			sort.Strings(origins)
			tags := map[string]string{}
			t, err := c.cloudfront.ListTagsForResource(ctx, &cloudfront.ListTagsForResourceInput{Resource: aws.String(dARN)})
			if err != nil {
				return wrap("ListTagsForResource", err)
			}
			if t.Tags != nil {
				for _, tag := range t.Tags.Items {
					tags[aws.ToString(tag.Key)] = aws.ToString(tag.Value)
				}
			}
			state := "disabled"
			if aws.ToBool(d.Enabled) {
				state = "enabled"
			}
			r := provider.Resource{
				ProviderType: typeDistribution, NativeID: aws.ToString(d.Id), ARNOrSelfLink: dARN,
				Name: aws.ToString(d.Comment), Region: provider.Global, State: state, FQDNs: fqdns(names...), Tags: tags,
				Attributes: map[string]any{"status": aws.ToString(d.Status), "origins": origins, "price_class": string(d.PriceClass)},
			}
			if vc := d.ViewerCertificate; vc != nil {
				setTLS(&r, []provider.Crypto{cloudFrontTLS(string(vc.MinimumProtocolVersion), aws.ToBool(vc.CloudFrontDefaultCertificate))})
			}
			if err := emit(r); err != nil {
				return err
			}
		}
	}
	return nil
}

// bucketRegion turns a GetBucketLocation constraint into a region: empty is us-east-1 and "EU" is eu-west-1.
func bucketRegion(constraint string) string {
	switch constraint {
	case "":
		return "us-east-1"
	case "EU":
		return "eu-west-1"
	default:
		return constraint
	}
}

// bucketConcurrency bounds the buckets read at once.
const bucketConcurrency = 8

func collectBuckets(ctx context.Context, c *clients, _ provider.Scope, a provider.Account, emit func(provider.Resource) error) error {
	home := c.s3For(homeRegion)
	// With a parameter, ListBuckets includes BucketRegion.
	pg := s3.NewListBucketsPaginator(home, &s3.ListBucketsInput{MaxBuckets: aws.Int32(10000)})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("ListBuckets", err)
		}
		// One call per bucket, and an account may have thousands.
		found := make([]provider.Resource, len(out.Buckets))
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(bucketConcurrency)
		for i, b := range out.Buckets {
			g.Go(func() (err error) {
				found[i], err = bucket(gctx, c, home, a, b)
				return err
			})
		}
		if err := g.Wait(); err != nil {
			return err
		}
		for _, r := range found {
			if err := emit(r); err != nil {
				return err
			}
		}
	}
	return nil
}

func bucket(ctx context.Context, c *clients, home s3API, a provider.Account, b s3types.Bucket) (provider.Resource, error) {
	name := aws.ToString(b.Name)
	region := aws.ToString(b.BucketRegion)
	if region == "" {
		loc, err := home.GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: aws.String(name)})
		if err != nil {
			return provider.Resource{}, wrap("GetBucketLocation", err)
		}
		region = bucketRegion(string(loc.LocationConstraint))
	}
	attrs := map[string]any{"bucket_region": region}
	var tags map[string]string
	t, err := c.s3For(region).GetBucketTagging(ctx, &s3.GetBucketTaggingInput{Bucket: aws.String(name)})
	switch {
	case err == nil:
		tags = make(map[string]string, len(t.TagSet))
		for _, tag := range t.TagSet {
			tags[aws.ToString(tag.Key)] = aws.ToString(tag.Value)
		}
	case errorCode(err) == "NoSuchTagSet":
		tags = map[string]string{}
	default:
		// A bucket policy can deny tag reads; the sync engine then keeps the stored tags.
		attrs[provider.AttrTagsUnavailable] = errorCode(err)
	}
	return provider.Resource{
		ProviderType: typeBucket, NativeID: name, ARNOrSelfLink: "arn:" + partition(a) + ":s3:::" + name,
		Name: name, Region: provider.Global, Tags: tags, Attributes: attrs,
		FQDNs: fqdns(name + ".s3." + region + ".amazonaws.com"),
	}, nil
}
