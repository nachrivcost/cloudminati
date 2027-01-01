// Package aws is the Amazon Web Services provider.
package aws

import (
	"context"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// ID is the provider id.
const ID = "aws"

// Config configures the provider.
type Config struct {
	// Endpoint overrides every AWS endpoint; only for tests.
	Endpoint string
	// clients replaces the SDK clients; only for tests.
	clients func(a provider.Account, region string) *clients
	// now replaces the clock; only for tests.
	now func() time.Time
}

// Provider implements provider.Provider for AWS.
type Provider struct {
	cfg   Config
	creds credsCache
	// limiters holds a LookupEvents limiter per account and region.
	limiters sync.Map
}

// New returns the AWS provider.
func New(cfg Config) *Provider {
	return &Provider{cfg: cfg, creds: credsCache{m: map[string]aws.CredentialsProvider{}}}
}

func (p *Provider) now() time.Time {
	if p.cfg.now != nil {
		return p.cfg.now()
	}
	return time.Now()
}

// Native types.
const (
	typeInstance     = "aws.ec2.instance"
	typeVPC          = "aws.ec2.vpc"
	typeSubnet       = "aws.ec2.subnet"
	typeRouteTable   = "aws.ec2.route_table"
	typeEKSCluster   = "aws.eks.cluster"
	typeDBInstance   = "aws.rds.instance"
	typeDBCluster    = "aws.rds.cluster"
	typeALB          = "aws.elbv2.alb"
	typeNLB          = "aws.elbv2.nlb"
	typeFunction     = "aws.lambda.function"
	typeDistribution = "aws.cloudfront.distribution"
	typeBucket       = "aws.s3.bucket"
	typeCertificate  = "aws.acm.certificate"
	typeKey          = "aws.kms.key"
)

// collector is one unit of collection and the types it emits.
type collector struct {
	name   string
	global bool
	types  []provider.ResourceType
	run    func(ctx context.Context, c *clients, s provider.Scope, account provider.Account, emit func(provider.Resource) error) error
}

func rt(providerType, normalized string, placement provider.Placement, kinds map[string]provider.ChangeKind) provider.ResourceType {
	tracked := make([]string, 0, len(kinds))
	for f := range kinds {
		tracked = append(tracked, f)
	}
	return provider.ResourceType{
		ProviderType: providerType, NormalizedType: normalized, Placement: placement,
		TrackedFields: sortStrings(tracked), FieldChangeKinds: kinds, Reconstruction: reconstructions[providerType],
		NoReconstructionReason: noReconstruction[providerType],
	}
}

// noReconstruction justifies the types without reconstruction.
var noReconstruction = map[string]string{
	typeKey: "KMS waits at least 7 days before deleting a key, so a sync always sees it",
}

func types(ts ...provider.ResourceType) []provider.ResourceType { return ts }

var lbKinds = map[string]provider.ChangeKind{
	"state": provider.ChangeState, "tags": provider.ChangeTags, "fqdns": provider.ChangeNetwork, "ips": provider.ChangeNetwork,
	"tls": provider.ChangeOther,
}

// certKinds tracks the certificate fields the core adds (certs.TrackedFields) plus ACM's own.
var certKinds = func() map[string]provider.ChangeKind {
	m := map[string]provider.ChangeKind{"state": provider.ChangeState, "tags": provider.ChangeTags, "in_use_by": provider.ChangeOther, "type": provider.ChangeOther}
	for _, f := range certs.TrackedFields {
		m[f] = provider.ChangeOther
	}
	return m
}()

var (
	regional = provider.PlacementRegional
	global   = provider.PlacementGlobal
)

// collectors lists every collector in the order scopes are listed.
var collectors = []collector{
	{name: "ec2.instances", types: types(rt(typeInstance, "vm", regional, map[string]provider.ChangeKind{
		"name": provider.ChangeRename, "state": provider.ChangeState, "tags": provider.ChangeTags,
		"ips": provider.ChangeNetwork, "fqdns": provider.ChangeNetwork, "instance_type": provider.ChangeSize,
		"subnet_id": provider.ChangeNetwork, "image_id": provider.ChangeOther,
	})), run: collectInstances},
	{name: "ec2.vpcs", types: types(rt(typeVPC, "vpc", regional, map[string]provider.ChangeKind{
		"name": provider.ChangeRename, "state": provider.ChangeState, "tags": provider.ChangeTags, "cidr_blocks": provider.ChangeNetwork,
	})), run: collectVPCs},
	{name: "ec2.subnets", types: types(rt(typeSubnet, "subnet", regional, map[string]provider.ChangeKind{
		"name": provider.ChangeRename, "state": provider.ChangeState, "tags": provider.ChangeTags, "cidr_block": provider.ChangeNetwork,
	})), run: collectSubnets},
	{name: "ec2.route_tables", types: types(rt(typeRouteTable, "routes", regional, map[string]provider.ChangeKind{
		"name": provider.ChangeRename, "tags": provider.ChangeTags, "routes": provider.ChangeNetwork, "subnet_ids": provider.ChangeNetwork,
	})), run: collectRouteTables},
	{name: "eks.clusters", types: types(rt(typeEKSCluster, "k8s_cluster", regional, map[string]provider.ChangeKind{
		"state": provider.ChangeState, "tags": provider.ChangeTags, "version": provider.ChangeVersion, "fqdns": provider.ChangeNetwork,
	})), run: collectEKS},
	{name: "rds.instances", types: types(rt(typeDBInstance, "managed_db", regional, map[string]provider.ChangeKind{
		"state": provider.ChangeState, "tags": provider.ChangeTags, "version": provider.ChangeVersion,
		"fqdns": provider.ChangeNetwork, "instance_class": provider.ChangeSize,
	})), run: collectDBInstances},
	{name: "rds.clusters", types: types(rt(typeDBCluster, "managed_db", regional, map[string]provider.ChangeKind{
		"state": provider.ChangeState, "tags": provider.ChangeTags, "version": provider.ChangeVersion, "fqdns": provider.ChangeNetwork,
	})), run: collectDBClusters},
	{name: "elb.load_balancers", types: types(
		rt(typeALB, "load_balancer", regional, lbKinds),
		rt(typeNLB, "load_balancer", regional, lbKinds),
	), run: collectLoadBalancers},
	{name: "lambda.functions", types: types(rt(typeFunction, "serverless_function", regional, map[string]provider.ChangeKind{
		"state": provider.ChangeState, "tags": provider.ChangeTags, "version": provider.ChangeVersion, "image_uri": provider.ChangeVersion,
	})), run: collectFunctions},
	{name: "cloudfront.distributions", global: true, types: types(rt(typeDistribution, "cdn", global, map[string]provider.ChangeKind{
		"state": provider.ChangeState, "tags": provider.ChangeTags, "fqdns": provider.ChangeNetwork, "origins": provider.ChangeOther,
		"tls": provider.ChangeOther,
	})), run: collectDistributions},
	{name: "acm.certificates", types: types(rt(typeCertificate, "certificate", regional, certKinds)), run: collectCertificates},
	{name: "kms.keys", types: types(rt(typeKey, "crypto_key", regional, map[string]provider.ChangeKind{
		"name": provider.ChangeRename, "state": provider.ChangeState, "tags": provider.ChangeTags,
		"aliases": provider.ChangeRename, "description": provider.ChangeOther,
	})), run: collectKeys},
	{name: "s3.buckets", global: true, types: types(rt(typeBucket, "object_storage", global, map[string]provider.ChangeKind{
		"tags": provider.ChangeTags, "bucket_region": provider.ChangeOther,
	})), run: collectBuckets},
}

// Descriptor implements provider.Provider.
func (p *Provider) Descriptor() provider.Descriptor {
	d := provider.Descriptor{ID: ID, Name: "Amazon Web Services", EventMappings: eventMappings()}
	for _, c := range collectors {
		d.ResourceTypes = append(d.ResourceTypes, c.types...)
	}
	return d
}
