// Package gcp is the Google Cloud provider.
package gcp

import (
	"context"
	"net/http"
	"sort"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// ID is the provider id.
const ID = "gcp"

// Config configures the provider.
type Config struct {
	// HTTPClient replaces the transport of the token requests; only for tests.
	HTTPClient *http.Client
	// Endpoint overrides the Compute Engine endpoint and skips authentication; only for tests.
	Endpoint string
	// now replaces the clock; only for tests.
	now func() time.Time
}

// Provider implements provider.Provider for Google Cloud. An account is a project.
type Provider struct {
	cfg    Config
	mu     sync.Mutex
	tokens map[string]oauth2.TokenSource
	// limiters are the entries.list limiters per quota project, shared by every read.
	limiters sync.Map
}

// New returns the GCP provider.
func New(cfg Config) *Provider {
	return &Provider{cfg: cfg, tokens: map[string]oauth2.TokenSource{}}
}

func (p *Provider) now() time.Time {
	if p.cfg.now != nil {
		return p.cfg.now()
	}
	return time.Now()
}

// Native types.
const (
	typeInstance              = "gcp.compute.instance"
	typeNetwork               = "gcp.compute.network"
	typeSubnetwork            = "gcp.compute.subnetwork"
	typeRoute                 = "gcp.compute.route"
	typeCluster               = "gcp.container.cluster"
	typeSQLInstance           = "gcp.sql.instance"
	typeBucket                = "gcp.storage.bucket"
	typeRunService            = "gcp.run.service"
	typeRunFunction           = "gcp.run.function"
	typeFunctionGen1          = "gcp.functions.gen1"
	typeGlobalLB              = "gcp.lb.global"
	typeRegionalLB            = "gcp.lb.regional"
	typeCDNService            = "gcp.compute.backend_service"
	typeCDNBucket             = "gcp.compute.backend_bucket"
	typeCertManagerCert       = "gcp.certificatemanager.certificate"
	typeCertManagerRegionCert = "gcp.certificatemanager.regional_certificate"
	typeSSLCert               = "gcp.compute.ssl_certificate"
	typeRegionSSLCert         = "gcp.compute.region_ssl_certificate"
	typeKey                   = "gcp.kms.crypto_key"
)

// collector is one unit of collection. Every collector reads the whole project with one
// aggregated or global list, so all scopes are global.
type collector struct {
	name  string
	types []provider.ResourceType
	run   func(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error
}

func rt(providerType, normalized string, placement provider.Placement, kinds map[string]provider.ChangeKind) provider.ResourceType {
	tracked := make([]string, 0, len(kinds))
	for f := range kinds {
		tracked = append(tracked, f)
	}
	sort.Strings(tracked)
	return provider.ResourceType{
		ProviderType: providerType, NormalizedType: normalized, Placement: placement,
		TrackedFields: tracked, FieldChangeKinds: kinds, Reconstruction: reconstructions[providerType],
		NoReconstructionReason: noReconstruction[providerType],
	}
}

var collectors = []collector{
	{name: "compute.instances", types: []provider.ResourceType{rt(typeInstance, "vm", provider.PlacementRegional, map[string]provider.ChangeKind{
		"name": provider.ChangeRename, "state": provider.ChangeState, "tags": provider.ChangeTags,
		"ips": provider.ChangeNetwork, "fqdns": provider.ChangeNetwork, "machine_type": provider.ChangeSize,
		"subnetworks": provider.ChangeNetwork, "network_tags": provider.ChangeNetwork,
	})}, run: collectInstances},
	{name: "compute.networks", types: []provider.ResourceType{rt(typeNetwork, "vpc", provider.PlacementGlobal, map[string]provider.ChangeKind{
		"name": provider.ChangeRename, "cidr_blocks": provider.ChangeNetwork, "routing_mode": provider.ChangeOther,
	})}, run: collectNetworks},
	{name: "compute.subnetworks", types: []provider.ResourceType{rt(typeSubnetwork, "subnet", provider.PlacementRegional, map[string]provider.ChangeKind{
		"name": provider.ChangeRename, "state": provider.ChangeState, "cidr_block": provider.ChangeNetwork,
		"secondary_ranges": provider.ChangeNetwork, "ipv6_cidr_block": provider.ChangeNetwork,
	})}, run: collectSubnetworks},
	{name: "compute.routes", types: []provider.ResourceType{rt(typeRoute, "routes", provider.PlacementGlobal, map[string]provider.ChangeKind{
		"dest_range": provider.ChangeNetwork, "next_hop": provider.ChangeNetwork, "priority": provider.ChangeNetwork,
		"network_tags": provider.ChangeNetwork,
	})}, run: collectRoutes},
	{name: "container.clusters", types: []provider.ResourceType{rt(typeCluster, "k8s_cluster", provider.PlacementRegional, map[string]provider.ChangeKind{
		"state": provider.ChangeState, "tags": provider.ChangeTags, "version": provider.ChangeVersion,
		"ips": provider.ChangeNetwork, "fqdns": provider.ChangeNetwork, "node_version": provider.ChangeVersion,
	})}, run: collectClusters},
	{name: "sql.instances", types: []provider.ResourceType{rt(typeSQLInstance, "managed_db", provider.PlacementRegional, map[string]provider.ChangeKind{
		"state": provider.ChangeState, "tags": provider.ChangeTags, "version": provider.ChangeVersion,
		"ips": provider.ChangeNetwork, "fqdns": provider.ChangeNetwork, "tier": provider.ChangeSize,
	})}, run: collectSQLInstances},
	{name: "storage.buckets", types: []provider.ResourceType{rt(typeBucket, "object_storage", provider.PlacementGlobal, map[string]provider.ChangeKind{
		"tags": provider.ChangeTags, "location": provider.ChangeOther, "storage_class": provider.ChangeOther,
	})}, run: collectBuckets},
	{name: "serverless", types: []provider.ResourceType{
		rt(typeRunService, "serverless_container", provider.PlacementRegional, serverlessKinds),
		rt(typeRunFunction, "serverless_function", provider.PlacementRegional, serverlessKinds),
		rt(typeFunctionGen1, "serverless_function", provider.PlacementRegional, map[string]provider.ChangeKind{
			"state": provider.ChangeState, "tags": provider.ChangeTags, "version": provider.ChangeVersion, "fqdns": provider.ChangeNetwork,
		}),
	}, run: collectServerless},
	{name: "compute.load_balancers", types: []provider.ResourceType{
		rt(typeGlobalLB, "load_balancer", provider.PlacementGlobal, lbKinds),
		rt(typeRegionalLB, "load_balancer", provider.PlacementRegional, lbKinds),
		rt(typeCDNService, "cdn", provider.PlacementGlobal, cdnKinds),
		rt(typeCDNBucket, "cdn", provider.PlacementGlobal, cdnKinds),
	}, run: collectLoadBalancers},
	{name: "certificatemanager.certificates", types: []provider.ResourceType{
		rt(typeCertManagerCert, "certificate", provider.PlacementGlobal, certKinds),
		rt(typeCertManagerRegionCert, "certificate", provider.PlacementRegional, certKinds),
	}, run: collectCertManager},
	{name: "compute.ssl_certificates", types: []provider.ResourceType{
		rt(typeSSLCert, "certificate", provider.PlacementGlobal, certKinds),
		rt(typeRegionSSLCert, "certificate", provider.PlacementRegional, certKinds),
	}, run: collectSSLCertificates},
	{name: "kms.keys", types: []provider.ResourceType{rt(typeKey, "crypto_key", provider.PlacementRegional, map[string]provider.ChangeKind{
		"state": provider.ChangeState, "tags": provider.ChangeTags, "algorithm": provider.ChangeOther,
		"rotation_period": provider.ChangeOther, "primary_version": provider.ChangeOther,
	})}, run: collectKeys},
}

// certKinds tracks the certificate fields the core adds (certs.TrackedFields) plus the API's own.
var certKinds = func() map[string]provider.ChangeKind {
	m := map[string]provider.ChangeKind{"state": provider.ChangeState, "tags": provider.ChangeTags, "used_by": provider.ChangeOther}
	for _, f := range certs.TrackedFields {
		m[f] = provider.ChangeOther
	}
	return m
}()

// lbKinds track every piece of a composed load balancer, so a change in any of them is in its history.
var lbKinds = map[string]provider.ChangeKind{
	"tags": provider.ChangeTags, "ips": provider.ChangeNetwork, "fqdns": provider.ChangeNetwork,
	"forwarding_rules": provider.ChangeNetwork, "target_proxies": provider.ChangeOther, "backends": provider.ChangeOther,
	"tls": provider.ChangeOther,
}

var cdnKinds = map[string]provider.ChangeKind{
	"load_balancers": provider.ChangeOther, "cache_mode": provider.ChangeOther,
}

var serverlessKinds = map[string]provider.ChangeKind{
	"state": provider.ChangeState, "tags": provider.ChangeTags, "version": provider.ChangeVersion,
	"fqdns": provider.ChangeNetwork, "image_digests": provider.ChangeVersion,
}

// Descriptor implements provider.Provider.
func (p *Provider) Descriptor() provider.Descriptor {
	d := provider.Descriptor{ID: ID, Name: "Google Cloud", EventMappings: eventMappings()}
	for _, c := range collectors {
		d.ResourceTypes = append(d.ResourceTypes, c.types...)
	}
	return d
}
