package aws

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbtypes "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/organizations"
	orgtypes "github.com/aws/aws-sdk-go-v2/service/organizations/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

const testAccount = "111122223333"

// fakeAWS answers every call with a small fixed inventory in eu-west-1; other regions are empty.
type fakeAWS struct {
	region string
	// denied makes these services answer AccessDenied.
	denied map[string]bool
	// getFunctionCalls counts GetFunction calls, which must only happen for image functions.
	getFunctionCalls *int
}

func apiErr(code string) error { return &smithy.GenericAPIError{Code: code, Message: code} }

func (f fakeAWS) deny(svc string) error {
	if f.denied[svc] {
		return apiErr("AccessDenied")
	}
	return nil
}

func (f fakeAWS) here() bool { return f.region == "eu-west-1" }

// ListAccounts returns two pages, the first one empty with a token as the API may do (https://docs.aws.amazon.com/organizations/latest/APIReference/API_Account.html).
func (f fakeAWS) ListAccounts(_ context.Context, in *organizations.ListAccountsInput, _ ...func(*organizations.Options)) (*organizations.ListAccountsOutput, error) {
	if err := f.deny("organizations"); err != nil {
		return nil, err
	}
	switch aws.ToString(in.NextToken) {
	case "":
		return &organizations.ListAccountsOutput{NextToken: aws.String("p2")}, nil
	case "p2":
		return &organizations.ListAccountsOutput{NextToken: aws.String("p3"), Accounts: []orgtypes.Account{
			{Id: aws.String(testAccount), Name: aws.String("lab"), State: orgtypes.AccountStateActive},
			{Id: aws.String("444455556666"), Name: aws.String("closing"), State: orgtypes.AccountStatePendingClosure},
		}}, nil
	}
	return &organizations.ListAccountsOutput{Accounts: []orgtypes.Account{
		{Id: aws.String("777788889999"), State: orgtypes.AccountStateActive},
		{Id: aws.String("000011112222"), Name: aws.String("old"), State: orgtypes.AccountStateSuspended},
	}}, nil
}

func (f fakeAWS) GetCallerIdentity(context.Context, *sts.GetCallerIdentityInput, ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	if err := f.deny("sts"); err != nil {
		return nil, err
	}
	return &sts.GetCallerIdentityOutput{Account: aws.String(testAccount), Arn: aws.String("arn:aws:sts::" + testAccount + ":assumed-role/CloudminatiReadOnly/cloudminati")}, nil
}

func (f fakeAWS) DescribeRegions(context.Context, *ec2.DescribeRegionsInput, ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error) {
	if err := f.deny("ec2"); err != nil {
		return nil, err
	}
	return &ec2.DescribeRegionsOutput{Regions: []ec2types.Region{{RegionName: aws.String("us-east-1")}, {RegionName: aws.String("eu-west-1")}}}, nil
}

func (f fakeAWS) DescribeInstances(context.Context, *ec2.DescribeInstancesInput, ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if !f.here() {
		return &ec2.DescribeInstancesOutput{}, nil
	}
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{Instances: []ec2types.Instance{
		{
			InstanceId: aws.String("i-0abc"), InstanceType: ec2types.InstanceTypeT3Micro,
			State:            &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
			PrivateIpAddress: aws.String("10.0.1.10"), PublicIpAddress: aws.String("203.0.113.10"),
			PrivateDnsName: aws.String("ip-10-0-1-10.eu-west-1.compute.internal"), PublicDnsName: aws.String("EC2-203-0-113-10.eu-west-1.compute.amazonaws.com"),
			Tags: []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String("web-1")}, {Key: aws.String("env"), Value: aws.String("prod")}},
			NetworkInterfaces: []ec2types.InstanceNetworkInterface{{
				PrivateIpAddresses: []ec2types.InstancePrivateIpAddress{
					{PrivateIpAddress: aws.String("10.0.1.10"), Association: &ec2types.InstanceNetworkInterfaceAssociation{PublicIp: aws.String("203.0.113.10")}},
					{PrivateIpAddress: aws.String("10.0.1.11")},
				},
				Ipv6Addresses: []ec2types.InstanceIpv6Address{{Ipv6Address: aws.String("2001:db8::10")}},
			}},
		},
		{InstanceId: aws.String("i-0dead"), State: &ec2types.InstanceState{Name: ec2types.InstanceStateNameTerminated}},
	}}}}, nil
}

func (f fakeAWS) DescribeVpcs(context.Context, *ec2.DescribeVpcsInput, ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error) {
	if !f.here() {
		return &ec2.DescribeVpcsOutput{}, nil
	}
	return &ec2.DescribeVpcsOutput{Vpcs: []ec2types.Vpc{{VpcId: aws.String("vpc-1"), State: ec2types.VpcStateAvailable,
		CidrBlockAssociationSet: []ec2types.VpcCidrBlockAssociation{{CidrBlock: aws.String("10.0.0.0/16")}}}}}, nil
}

func (f fakeAWS) DescribeSubnets(context.Context, *ec2.DescribeSubnetsInput, ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error) {
	if !f.here() {
		return &ec2.DescribeSubnetsOutput{}, nil
	}
	return &ec2.DescribeSubnetsOutput{Subnets: []ec2types.Subnet{{SubnetId: aws.String("subnet-1"), CidrBlock: aws.String("10.0.1.0/24"), VpcId: aws.String("vpc-1")}}}, nil
}

func (f fakeAWS) DescribeRouteTables(context.Context, *ec2.DescribeRouteTablesInput, ...func(*ec2.Options)) (*ec2.DescribeRouteTablesOutput, error) {
	if !f.here() {
		return &ec2.DescribeRouteTablesOutput{}, nil
	}
	return &ec2.DescribeRouteTablesOutput{RouteTables: []ec2types.RouteTable{{
		RouteTableId: aws.String("rtb-1"), VpcId: aws.String("vpc-1"),
		Associations: []ec2types.RouteTableAssociation{{SubnetId: aws.String("subnet-1")}},
		Routes: []ec2types.Route{
			{DestinationCidrBlock: aws.String("0.0.0.0/0"), GatewayId: aws.String("igw-1")},
			{DestinationCidrBlock: aws.String("10.0.0.0/16"), GatewayId: aws.String("local")},
		},
	}}}, nil
}

func (f fakeAWS) ListClusters(context.Context, *eks.ListClustersInput, ...func(*eks.Options)) (*eks.ListClustersOutput, error) {
	if err := f.deny("eks"); err != nil {
		return nil, err
	}
	if !f.here() {
		return &eks.ListClustersOutput{}, nil
	}
	return &eks.ListClustersOutput{Clusters: []string{"prod"}}, nil
}

func (f fakeAWS) DescribeCluster(_ context.Context, in *eks.DescribeClusterInput, _ ...func(*eks.Options)) (*eks.DescribeClusterOutput, error) {
	created := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
	return &eks.DescribeClusterOutput{Cluster: &ekstypes.Cluster{
		Name: in.Name, Arn: aws.String("arn:aws:eks:eu-west-1:" + testAccount + ":cluster/prod"), Version: aws.String("1.33"),
		Status: ekstypes.ClusterStatusActive, Endpoint: aws.String("https://ABC123.gr7.eu-west-1.eks.amazonaws.com"),
		CreatedAt: &created, Tags: map[string]string{"env": "prod"},
	}}, nil
}

func (f fakeAWS) DescribeDBInstances(context.Context, *rds.DescribeDBInstancesInput, ...func(*rds.Options)) (*rds.DescribeDBInstancesOutput, error) {
	if !f.here() {
		return &rds.DescribeDBInstancesOutput{}, nil
	}
	return &rds.DescribeDBInstancesOutput{DBInstances: []rdstypes.DBInstance{{
		DbiResourceId: aws.String("db-ABCDEF"), DBInstanceIdentifier: aws.String("orders"), DBInstanceArn: aws.String("arn:aws:rds:eu-west-1:" + testAccount + ":db:orders"),
		Engine: aws.String("postgres"), EngineVersion: aws.String("16.4"), DBInstanceStatus: aws.String("available"),
		Endpoint: &rdstypes.Endpoint{Address: aws.String("orders.abc.eu-west-1.rds.amazonaws.com"), Port: aws.Int32(5432)},
	}}}, nil
}

func (f fakeAWS) DescribeDBClusters(context.Context, *rds.DescribeDBClustersInput, ...func(*rds.Options)) (*rds.DescribeDBClustersOutput, error) {
	if !f.here() {
		return &rds.DescribeDBClustersOutput{}, nil
	}
	return &rds.DescribeDBClustersOutput{DBClusters: []rdstypes.DBCluster{{
		DbClusterResourceId: aws.String("cluster-XYZ"), DBClusterIdentifier: aws.String("aurora"), Engine: aws.String("aurora-mysql"),
		EngineVersion: aws.String("8.0.mysql_aurora.3.05.2"), Status: aws.String("available"),
		Endpoint: aws.String("aurora.cluster-abc.eu-west-1.rds.amazonaws.com"), ReaderEndpoint: aws.String("aurora.cluster-ro-abc.eu-west-1.rds.amazonaws.com"),
	}}}, nil
}

func (f fakeAWS) DescribeLoadBalancers(context.Context, *elb.DescribeLoadBalancersInput, ...func(*elb.Options)) (*elb.DescribeLoadBalancersOutput, error) {
	if !f.here() {
		return &elb.DescribeLoadBalancersOutput{}, nil
	}
	return &elb.DescribeLoadBalancersOutput{LoadBalancers: []elbtypes.LoadBalancer{{
		LoadBalancerArn:  aws.String("arn:aws:elasticloadbalancing:eu-west-1:" + testAccount + ":loadbalancer/net/edge/50dc6c495c0c9188"),
		LoadBalancerName: aws.String("edge"), DNSName: aws.String("edge-50dc6c495c0c9188.elb.eu-west-1.amazonaws.com"), Type: elbtypes.LoadBalancerTypeEnumNetwork,
		State:             &elbtypes.LoadBalancerState{Code: elbtypes.LoadBalancerStateEnumActive},
		AvailabilityZones: []elbtypes.AvailabilityZone{{LoadBalancerAddresses: []elbtypes.LoadBalancerAddress{{IpAddress: aws.String("198.51.100.7"), PrivateIPv4Address: aws.String("10.0.1.50")}}}},
	}, {
		LoadBalancerArn:  aws.String("arn:aws:elasticloadbalancing:eu-west-1:" + testAccount + ":loadbalancer/app/web/7f3a"),
		LoadBalancerName: aws.String("web"), DNSName: aws.String("web-7f3a.eu-west-1.elb.amazonaws.com"), Type: elbtypes.LoadBalancerTypeEnumApplication,
		AvailabilityZones: []elbtypes.AvailabilityZone{{}},
	}}}, nil
}

// DescribeNetworkInterfaces returns the interfaces of the ALB "web" and one of another ELB, as AWS describes them.
func (f fakeAWS) DescribeNetworkInterfaces(context.Context, *ec2.DescribeNetworkInterfacesInput, ...func(*ec2.Options)) (*ec2.DescribeNetworkInterfacesOutput, error) {
	return &ec2.DescribeNetworkInterfacesOutput{NetworkInterfaces: []ec2types.NetworkInterface{
		{Description: aws.String("ELB app/web/7f3a"), PrivateIpAddresses: []ec2types.NetworkInterfacePrivateIpAddress{
			{PrivateIpAddress: aws.String("10.0.1.60"), Association: &ec2types.NetworkInterfaceAssociation{PublicIp: aws.String("198.51.100.8")}},
		}},
		{Description: aws.String("ELB app/web/7f3a"), PrivateIpAddresses: []ec2types.NetworkInterfacePrivateIpAddress{{PrivateIpAddress: aws.String("10.0.2.60")}}},
		{Description: aws.String("ELB app/other/1"), PrivateIpAddresses: []ec2types.NetworkInterfacePrivateIpAddress{{PrivateIpAddress: aws.String("10.0.9.9")}}},
	}}, nil
}

func (f fakeAWS) DescribeTags(_ context.Context, in *elb.DescribeTagsInput, _ ...func(*elb.Options)) (*elb.DescribeTagsOutput, error) {
	var out elb.DescribeTagsOutput
	for _, a := range in.ResourceArns {
		out.TagDescriptions = append(out.TagDescriptions, elbtypes.TagDescription{ResourceArn: aws.String(a), Tags: []elbtypes.Tag{{Key: aws.String("env"), Value: aws.String("prod")}}})
	}
	return &out, nil
}

func (f fakeAWS) ListDistributions(context.Context, *cloudfront.ListDistributionsInput, ...func(*cloudfront.Options)) (*cloudfront.ListDistributionsOutput, error) {
	return &cloudfront.ListDistributionsOutput{DistributionList: &cftypes.DistributionList{Items: []cftypes.DistributionSummary{{
		Id: aws.String("E123"), ARN: aws.String("arn:aws:cloudfront::" + testAccount + ":distribution/E123"), DomainName: aws.String("d111.cloudfront.net"),
		Aliases: &cftypes.Aliases{Items: []string{"WWW.Example.com"}}, Enabled: aws.Bool(true), Status: aws.String("Deployed"),
		Origins:           &cftypes.Origins{Items: []cftypes.Origin{{DomainName: aws.String("assets.s3.amazonaws.com")}}},
		ViewerCertificate: &cftypes.ViewerCertificate{MinimumProtocolVersion: cftypes.MinimumProtocolVersionTLSv122021, CloudFrontDefaultCertificate: aws.Bool(false)},
	}}}}, nil
}

const pqPolicy = "ELBSecurityPolicy-TLS13-1-2-Res-PQ-2025-09"

// DescribeListeners gives the ALB "web" an HTTPS listener and an HTTP one; the NLB only TCP.
func (f fakeAWS) DescribeListeners(_ context.Context, in *elb.DescribeListenersInput, _ ...func(*elb.Options)) (*elb.DescribeListenersOutput, error) {
	if err := f.deny("elb-tls"); err != nil {
		return nil, err
	}
	if !strings.Contains(aws.ToString(in.LoadBalancerArn), "/app/web/") {
		return &elb.DescribeListenersOutput{Listeners: []elbtypes.Listener{{Protocol: elbtypes.ProtocolEnumTcp, Port: aws.Int32(22)}}}, nil
	}
	return &elb.DescribeListenersOutput{Listeners: []elbtypes.Listener{
		{Protocol: elbtypes.ProtocolEnumHttps, Port: aws.Int32(443), SslPolicy: aws.String(pqPolicy)},
		{Protocol: elbtypes.ProtocolEnumHttp, Port: aws.Int32(80)},
	}}, nil
}

// DescribeSSLPolicies pages the policies, the one in use on the second page and its ciphers out of order.
func (f fakeAWS) DescribeSSLPolicies(_ context.Context, in *elb.DescribeSSLPoliciesInput, _ ...func(*elb.Options)) (*elb.DescribeSSLPoliciesOutput, error) {
	if aws.ToString(in.Marker) == "" {
		return &elb.DescribeSSLPoliciesOutput{NextMarker: aws.String("p2"), SslPolicies: []elbtypes.SslPolicy{
			{Name: aws.String("ELBSecurityPolicy-2016-08"), SslProtocols: []string{"TLSv1", "TLSv1.1", "TLSv1.2"}},
		}}, nil
	}
	return &elb.DescribeSSLPoliciesOutput{SslPolicies: []elbtypes.SslPolicy{{
		Name: aws.String(pqPolicy), SslProtocols: []string{"TLSv1.3", "TLSv1.2"},
		Ciphers: []elbtypes.Cipher{
			{Name: aws.String("ECDHE-RSA-AES128-GCM-SHA256"), Priority: aws.Int32(4)},
			{Name: aws.String("TLS_AES_128_GCM_SHA256"), Priority: aws.Int32(1)},
		},
	}}}, nil
}

// ListKeys returns a customer key, an AWS managed one and one whose key policy denies the hub.
func (f fakeAWS) ListKeys(context.Context, *kms.ListKeysInput, ...func(*kms.Options)) (*kms.ListKeysOutput, error) {
	if err := f.deny("kms"); err != nil {
		return nil, err
	}
	if !f.here() {
		return &kms.ListKeysOutput{}, nil
	}
	var keys []kmstypes.KeyListEntry
	for _, id := range []string{"k-rsa", "k-aws", "k-locked"} {
		keys = append(keys, kmstypes.KeyListEntry{KeyId: aws.String(id), KeyArn: aws.String(keyARN(id))})
	}
	return &kms.ListKeysOutput{Keys: keys}, nil
}

func keyARN(id string) string { return "arn:aws:kms:eu-west-1:" + testAccount + ":key/" + id }

func (f fakeAWS) ListAliases(context.Context, *kms.ListAliasesInput, ...func(*kms.Options)) (*kms.ListAliasesOutput, error) {
	return &kms.ListAliasesOutput{Aliases: []kmstypes.AliasListEntry{
		{AliasName: aws.String("alias/signing"), TargetKeyId: aws.String("k-rsa")},
		{AliasName: aws.String("alias/aws/s3"), TargetKeyId: aws.String("k-aws")},
		{AliasName: aws.String("alias/aws/ebs")},
	}}, nil
}

func (f fakeAWS) DescribeKey(_ context.Context, in *kms.DescribeKeyInput, _ ...func(*kms.Options)) (*kms.DescribeKeyOutput, error) {
	describeKeyCalls.Add(1)
	md := kmstypes.KeyMetadata{Arn: in.KeyId, KeyState: kmstypes.KeyStateEnabled, CreationDate: aws.Time(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))}
	switch aws.ToString(in.KeyId) {
	case keyARN("k-rsa"):
		md.KeySpec, md.KeyUsage, md.KeyManager, md.Origin = kmstypes.KeySpecRsa2048, kmstypes.KeyUsageTypeSignVerify, kmstypes.KeyManagerTypeCustomer, kmstypes.OriginTypeAwsKms
	case keyARN("k-aws"):
		md.KeySpec, md.KeyUsage, md.KeyManager, md.Origin = kmstypes.KeySpecSymmetricDefault, kmstypes.KeyUsageTypeEncryptDecrypt, kmstypes.KeyManagerTypeAws, kmstypes.OriginTypeAwsKms
	default:
		return nil, apiErr("AccessDeniedException")
	}
	return &kms.DescribeKeyOutput{KeyMetadata: &md}, nil
}

func (f fakeAWS) ListResourceTags(_ context.Context, in *kms.ListResourceTagsInput, _ ...func(*kms.Options)) (*kms.ListResourceTagsOutput, error) {
	if aws.ToString(in.KeyId) != keyARN("k-rsa") {
		return nil, apiErr("AccessDeniedException")
	}
	return &kms.ListResourceTagsOutput{Tags: []kmstypes.Tag{{TagKey: aws.String("team"), TagValue: aws.String("payments")}}}, nil
}

func (f fakeAWS) ListTagsForResource(context.Context, *cloudfront.ListTagsForResourceInput, ...func(*cloudfront.Options)) (*cloudfront.ListTagsForResourceOutput, error) {
	return &cloudfront.ListTagsForResourceOutput{Tags: &cftypes.Tags{Items: []cftypes.Tag{{Key: aws.String("team"), Value: aws.String("web")}}}}, nil
}

func (f fakeAWS) ListBuckets(context.Context, *s3.ListBucketsInput, ...func(*s3.Options)) (*s3.ListBucketsOutput, error) {
	return &s3.ListBucketsOutput{Buckets: []s3types.Bucket{
		{Name: aws.String("assets"), BucketRegion: aws.String("eu-west-1")},
		{Name: aws.String("legacy")},
		{Name: aws.String("locked"), BucketRegion: aws.String("us-east-1")},
	}}, nil
}

// mailboxOwner owns every bucket of the fake; a request expecting another owner gets AccessDenied.
const mailboxOwner = "111111111111"

func ownerErr(owner *string) error {
	if owner != nil && *owner != mailboxOwner {
		return apiErr("AccessDenied")
	}
	return nil
}

func (f fakeAWS) GetBucketLocation(_ context.Context, in *s3.GetBucketLocationInput, _ ...func(*s3.Options)) (*s3.GetBucketLocationOutput, error) {
	if err := ownerErr(in.ExpectedBucketOwner); err != nil {
		return nil, err
	}
	return &s3.GetBucketLocationOutput{LocationConstraint: "EU"}, nil
}

func (f fakeAWS) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	if err := ownerErr(in.ExpectedBucketOwner); err != nil {
		return nil, err
	}
	return &s3.ListObjectsV2Output{Contents: []s3types.Object{
		{Key: aws.String("cloudminati/agents/i-0abc/report.json.gz"), ETag: aws.String(`"e1"`), Size: aws.Int64(5)},
		{Key: aws.String("cloudminati/agents/i-0abc/other.txt"), ETag: aws.String(`"e2"`), Size: aws.Int64(1)},
	}}, nil
}

func (f fakeAWS) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if err := ownerErr(in.ExpectedBucketOwner); err != nil {
		return nil, err
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("hello"))}, nil
}

func (f fakeAWS) GetBucketTagging(_ context.Context, in *s3.GetBucketTaggingInput, _ ...func(*s3.Options)) (*s3.GetBucketTaggingOutput, error) {
	switch aws.ToString(in.Bucket) {
	case "legacy":
		return nil, apiErr("NoSuchTagSet")
	case "locked":
		return nil, apiErr("AccessDenied")
	}
	return &s3.GetBucketTaggingOutput{TagSet: []s3types.Tag{{Key: aws.String("env"), Value: aws.String("prod")}}}, nil
}

func (f fakeAWS) ListFunctions(context.Context, *lambda.ListFunctionsInput, ...func(*lambda.Options)) (*lambda.ListFunctionsOutput, error) {
	if !f.here() {
		return &lambda.ListFunctionsOutput{}, nil
	}
	return &lambda.ListFunctionsOutput{Functions: []lambdatypes.FunctionConfiguration{
		{FunctionName: aws.String("zip-fn"), FunctionArn: aws.String("arn:aws:lambda:eu-west-1:" + testAccount + ":function:zip-fn"),
			Runtime: lambdatypes.RuntimePython312, PackageType: lambdatypes.PackageTypeZip},
		{FunctionName: aws.String("image-fn"), FunctionArn: aws.String("arn:aws:lambda:eu-west-1:" + testAccount + ":function:image-fn"),
			PackageType: lambdatypes.PackageTypeImage},
	}}, nil
}

func (f fakeAWS) GetFunction(context.Context, *lambda.GetFunctionInput, ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	*f.getFunctionCalls++
	return &lambda.GetFunctionOutput{Code: &lambdatypes.FunctionCodeLocation{
		ResolvedImageUri: aws.String(testAccount + ".dkr.ecr.eu-west-1.amazonaws.com/app@sha256:abc"),
		Location:         aws.String("https://presigned.example/never-used"),
	}}, nil
}

func (f fakeAWS) ListTags(context.Context, *lambda.ListTagsInput, ...func(*lambda.Options)) (*lambda.ListTagsOutput, error) {
	return &lambda.ListTagsOutput{Tags: map[string]string{"env": "prod"}}, nil
}

func (f fakeAWS) LookupEvents(context.Context, *cloudtrail.LookupEventsInput, ...func(*cloudtrail.Options)) (*cloudtrail.LookupEventsOutput, error) {
	if err := f.deny("cloudtrail"); err != nil {
		return nil, err
	}
	return &cloudtrail.LookupEventsOutput{}, nil
}

func newFake(denied map[string]bool) (*Provider, *int) {
	calls := 0
	p := New(Config{clients: func(_ provider.Account, region string) *clients {
		f := fakeAWS{region: region, denied: denied, getFunctionCalls: &calls}
		return &clients{sts: f, ec2: f, eks: f, rds: f, elb: f, cloudfront: f, cloudtrail: f, lambda: f, acm: f, kms: f, org: f,
			s3For: func(r string) s3API { return fakeAWS{region: r, denied: denied, getFunctionCalls: &calls} }}
	}})
	return p, &calls
}

func testAWSAccount() provider.Account {
	return provider.Account{ExternalID: testAccount, Params: map[string]string{
		"credential_mode": "ambient", "role_arn": "arn:aws:iam::" + testAccount + ":role/CloudminatiReadOnly", "external_id": "x",
	}}
}
