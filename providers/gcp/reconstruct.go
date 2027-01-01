package gcp

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// logEntry is the part of an Admin Activity entry the extractors read.
type logEntry struct {
	Proto struct {
		ResourceName string          `json:"resourceName"`
		Request      json.RawMessage `json:"request"`
		Response     struct {
			TargetID   string `json:"targetId"`
			TargetLink string `json:"targetLink"`
		} `json:"response"`
	} `json:"protoPayload"`
}

func decodeEntry(e provider.AuditEvent) (logEntry, error) {
	var l logEntry
	if len(e.Raw) == 0 {
		return l, errors.New("event has no log entry")
	}
	return l, json.Unmarshal(e.Raw, &l)
}

// computeRequest is the body of a Compute insert; deletions have none.
type computeRequest struct {
	Labels []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"labels"`
	MachineType       string `json:"machineType"`
	IPCidrRange       string `json:"ipCidrRange"`
	DestRange         string `json:"destRange"`
	Network           string `json:"network"`
	NetworkInterfaces []struct {
		Network    string `json:"network"`
		Subnetwork string `json:"subnetwork"`
		NetworkIP  string `json:"networkIP"`
	} `json:"networkInterfaces"`
	Tags struct {
		Tags []string `json:"tags"`
	} `json:"tags"`
}

// computeExtractor reads Compute operations: response.targetId is the resource id of the
// inventory and the entry repeats in insert and delete. nativeID prefixes it for the
// composed load balancers.
func computeExtractor(typ, prefix string, attrs func(computeRequest) map[string]any) func(provider.AuditEvent) ([]provider.Resource, error) {
	return func(e provider.AuditEvent) ([]provider.Resource, error) {
		l, err := decodeEntry(e)
		if err != nil {
			return nil, err
		}
		p := l.Proto
		if p.Response.TargetID == "" {
			return nil, errors.New("operation has no targetId")
		}
		r := provider.Resource{
			ProviderType: typ, NativeID: prefix + p.Response.TargetID, ARNOrSelfLink: p.Response.TargetLink,
			Name: lastSegment(p.ResourceName), Region: e.Region,
		}
		var req computeRequest
		if len(p.Request) > 0 && json.Unmarshal(p.Request, &req) == nil && attrs != nil {
			r.Attributes = attrs(req)
			if len(req.Labels) > 0 {
				r.Tags = map[string]string{}
				for _, lb := range req.Labels {
					r.Tags[lb.Key] = lb.Value
				}
			}
		}
		return []provider.Resource{r}, nil
	}
}

// pathExtractor reads services whose resourceName is the inventory name, e.g.
// projects/p/locations/l/functions/f.
func pathExtractor(typ string, build func(e provider.AuditEvent, name string) provider.Resource) func(provider.AuditEvent) ([]provider.Resource, error) {
	return func(e provider.AuditEvent) ([]provider.Resource, error) {
		l, err := decodeEntry(e)
		if err != nil {
			return nil, err
		}
		if l.Proto.ResourceName == "" {
			return nil, errors.New("entry has no resourceName")
		}
		r := build(e, l.Proto.ResourceName)
		if r.ProviderType == "" {
			r.ProviderType = typ
		}
		if r.NativeID == "" {
			return nil, errors.New("entry names no resource of " + typ)
		}
		return []provider.Resource{r}, nil
	}
}

func instanceAttrs(req computeRequest) map[string]any {
	var networks, subnetworks []string
	for _, ni := range req.NetworkInterfaces {
		if ni.Network != "" {
			networks = append(networks, lastSegment(ni.Network))
		}
		if ni.Subnetwork != "" {
			subnetworks = append(subnetworks, lastSegment(ni.Subnetwork))
		}
	}
	return map[string]any{"machine_type": lastSegment(req.MachineType), "networks": networks, "subnetworks": subnetworks, "network_tags": req.Tags.Tags}
}

func pair(create, del string, extract func(provider.AuditEvent) ([]provider.Resource, error)) *provider.Reconstruction {
	return &provider.Reconstruction{CreateEvents: []string{create}, DeleteEvents: []string{del}, Extract: extract}
}

// reconstructions declares, per type, the events and extractors. Compute comes
// from real entries; the method names of the other services are those of their audit
// pages (https://docs.cloud.google.com/compute/docs/logging/audit-logging).
var reconstructions = map[string]*provider.Reconstruction{
	typeInstance: pair("compute.instances.insert", "compute.instances.delete", computeExtractor(typeInstance, "", instanceAttrs)),
	typeNetwork: pair("compute.networks.insert", "compute.networks.delete", computeExtractor(typeNetwork, "", func(computeRequest) map[string]any {
		return nil
	})),
	typeSubnetwork: pair("compute.subnetworks.insert", "compute.subnetworks.delete", computeExtractor(typeSubnetwork, "", func(r computeRequest) map[string]any {
		return map[string]any{"cidr_block": r.IPCidrRange, "network": lastSegment(r.Network)}
	})),
	typeRoute: pair("compute.routes.insert", "compute.routes.delete", computeExtractor(typeRoute, "", func(r computeRequest) map[string]any {
		return map[string]any{"dest_range": r.DestRange, "network": lastSegment(r.Network)}
	})),
	typeGlobalLB: pair("compute.urlMaps.insert", "compute.urlMaps.delete", computeExtractor(typeGlobalLB, "url_map:", lbAttrs("url_map"))),
	typeRegionalLB: {
		CreateEvents: []string{"compute.regionUrlMaps.insert", "compute.targetPools.insert"},
		DeleteEvents: []string{"compute.regionUrlMaps.delete", "compute.targetPools.delete"},
		Extract: func(e provider.AuditEvent) ([]provider.Resource, error) {
			kind := "url_map"
			if strings.HasPrefix(e.EventName, "compute.targetPools.") {
				kind = "target_pool"
			}
			return computeExtractor(typeRegionalLB, kind+":", lbAttrs(kind))(e)
		},
	},
	typeCluster: pair("google.container.ClusterManager.CreateCluster", "google.container.ClusterManager.DeleteCluster",
		pathExtractor(typeCluster, func(e provider.AuditEvent, name string) provider.Resource {
			// projects/p/locations/l/clusters/c; the inventory id is not in the entry.
			if segmentAfter(name, "clusters") == "" || strings.Contains(name, "/nodePools/") {
				return provider.Resource{}
			}
			return provider.Resource{NativeID: name, ARNOrSelfLink: "https://container.googleapis.com/v1/" + name, Name: lastSegment(name), Region: e.Region}
		})),
	typeSQLInstance: pair("cloudsql.instances.create", "cloudsql.instances.delete", pathExtractor(typeSQLInstance, rebuiltSQLInstance)),
	typeBucket: pair("storage.buckets.create", "storage.buckets.delete",
		pathExtractor(typeBucket, func(_ provider.AuditEvent, name string) provider.Resource {
			n := segmentAfter(name, "buckets")
			return provider.Resource{NativeID: n, Name: n, Region: provider.Global, ARNOrSelfLink: "https://www.googleapis.com/storage/v1/b/" + n}
		})),
	typeRunService: pair("google.cloud.run.Services.CreateService", "google.cloud.run.Services.DeleteService",
		pathExtractor(typeRunService, func(e provider.AuditEvent, name string) provider.Resource {
			s := segmentAfter(name, "services")
			if s == "" {
				return provider.Resource{}
			}
			// The v1 API names namespaces/p/services/s; the inventory keeps the v2 name.
			full := "projects/" + e.AccountExternalID + "/locations/" + e.Region + "/services/" + s
			return provider.Resource{NativeID: full, ARNOrSelfLink: full, Name: s, Region: e.Region}
		})),
	typeRunFunction: pair("google.cloud.functions.FunctionService.CreateFunction", "google.cloud.functions.FunctionService.DeleteFunction",
		pathExtractor(typeRunFunction, functionResource(typeRunFunction))),
	typeFunctionGen1: pair("google.cloud.functions.CloudFunctionsService.CreateFunction", "google.cloud.functions.CloudFunctionsService.DeleteFunction",
		pathExtractor(typeFunctionGen1, functionResource(typeFunctionGen1))),
}

// rebuiltSQLInstance reads Cloud SQL calls: a creation names the project and carries the instance in
// its body; a deletion names the instance.
func rebuiltSQLInstance(e provider.AuditEvent, name string) provider.Resource {
	var l struct {
		Proto struct {
			Request struct {
				Body struct {
					Name            string `json:"name"`
					DatabaseVersion string `json:"databaseVersion"`
					Settings        struct {
						Tier       string            `json:"tier"`
						Edition    string            `json:"edition"`
						UserLabels map[string]string `json:"userLabels"`
					} `json:"settings"`
				} `json:"body"`
			} `json:"request"`
		} `json:"protoPayload"`
	}
	_ = json.Unmarshal(e.Raw, &l)
	b := l.Proto.Request.Body
	n := segmentAfter(name, "instances")
	if n == "" {
		n = b.Name
	}
	if n == "" {
		return provider.Resource{}
	}
	r := provider.Resource{NativeID: e.AccountExternalID + ":" + n, Name: n, Region: e.Region, Tags: b.Settings.UserLabels,
		ARNOrSelfLink: "https://sqladmin.googleapis.com/sql/v1beta4/projects/" + e.AccountExternalID + "/instances/" + n}
	if b.Name != "" {
		r.Attributes = map[string]any{"database_version": b.DatabaseVersion, "tier": b.Settings.Tier, "edition": b.Settings.Edition}
	}
	return r
}

func lbAttrs(kind string) func(computeRequest) map[string]any {
	return func(computeRequest) map[string]any { return map[string]any{"root_kind": kind} }
}

// functionResource reads a function; the v2 API also creates 1st gen functions, whose request
// says GEN_1.
func functionResource(typ string) func(provider.AuditEvent, string) provider.Resource {
	return func(e provider.AuditEvent, name string) provider.Resource {
		if segmentAfter(name, "functions") == "" {
			return provider.Resource{}
		}
		var l struct {
			Proto struct {
				Request struct {
					Function struct {
						Environment string `json:"environment"`
					} `json:"function"`
				} `json:"request"`
			} `json:"protoPayload"`
		}
		t := typ
		if json.Unmarshal(e.Raw, &l) == nil && l.Proto.Request.Function.Environment == "GEN_1" {
			t = typeFunctionGen1
		}
		return provider.Resource{ProviderType: t, NativeID: name, ARNOrSelfLink: name, Name: lastSegment(name), Region: location(name)}
	}
}

// noReconstruction justifies the types without reconstruction.
var noReconstruction = map[string]string{
	typeSSLCert:               certNoReconstruction,
	typeRegionSSLCert:         certNoReconstruction,
	typeCertManagerCert:       certNoReconstruction,
	typeCertManagerRegionCert: certNoReconstruction,
	typeCDNService: "a backend service is a CDN only if its creation enabled Cloud CDN, and its deletion does not say so; " +
		"ephemeral backends without CDN would be rebuilt as CDNs",
	typeCDNBucket: "a backend bucket is a CDN only if its creation enabled Cloud CDN, and its deletion does not say so",
	typeKey:       "Cloud KMS keys cannot be deleted, only their versions destroyed after at least 24 hours, so a sync always sees them",
}

// certNoReconstruction: the audit entry of a certificate has no body, so a rebuilt one would lack
// the fingerprint, expiry and algorithms that are its only use.
const certNoReconstruction = "the audit entry has no certificate body, so a rebuilt certificate would have no fingerprint, expiry or algorithm"
