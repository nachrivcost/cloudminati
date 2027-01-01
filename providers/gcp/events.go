package gcp

import (
	"sort"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// Change kinds, shortened for the mapping table.
const (
	kCreate  = provider.ChangeCreate
	kDelete  = provider.ChangeDelete
	kRename  = provider.ChangeRename
	kTags    = provider.ChangeTags
	kState   = provider.ChangeState
	kSize    = provider.ChangeSize
	kVersion = provider.ChangeVersion
	kNetwork = provider.ChangeNetwork
	kOther   = provider.ChangeOther
)

// eventMap lists, per native type, the audit methodNames without their API version (see
// methodName) and the changes each can explain. Names from each service's audit
// logging page (https://docs.cloud.google.com/compute/docs/logging/audit-logging); GKE and Cloud Storage do not list theirs; storage.buckets.update is
// assumed.
var eventMap = map[string]map[string][]provider.ChangeKind{
	typeSSLCert:               {"compute.sslCertificates.insert": {kCreate}, "compute.sslCertificates.delete": {kDelete}},
	typeRegionSSLCert:         {"compute.regionSslCertificates.insert": {kCreate}, "compute.regionSslCertificates.delete": {kDelete}},
	typeCertManagerCert:       certManagerEvents,
	typeCertManagerRegionCert: certManagerEvents,
	typeInstance: {
		"compute.instances.insert": {kCreate}, "compute.instances.delete": {kDelete, kState},
		"compute.instances.start": {kState, kNetwork}, "compute.instances.stop": {kState, kNetwork}, "compute.instances.reset": {kState},
		"compute.instances.suspend": {kState, kNetwork}, "compute.instances.resume": {kState, kNetwork},
		"compute.instances.setLabels": {kTags}, "compute.instances.setMachineType": {kSize},
		"compute.instances.setTags": {kNetwork}, "compute.instances.updateNetworkInterface": {kNetwork},
		"compute.instances.addAccessConfig": {kNetwork}, "compute.instances.deleteAccessConfig": {kNetwork},
		"compute.instances.update":  {kSize, kNetwork, kTags, kOther},
		"compute.instances.setName": {kRename},
	},
	typeNetwork: {
		"compute.networks.insert": {kCreate}, "compute.networks.delete": {kDelete},
		"compute.networks.patch": {kOther}, "compute.networks.switchToCustomMode": {kOther},
	},
	typeSubnetwork: {
		"compute.subnetworks.insert": {kCreate}, "compute.subnetworks.delete": {kDelete},
		"compute.subnetworks.patch": {kNetwork}, "compute.subnetworks.expandIpCidrRange": {kNetwork},
	},
	typeRoute: {"compute.routes.insert": {kCreate}, "compute.routes.delete": {kDelete}},
	typeCluster: {
		"google.container.ClusterManager.CreateCluster": {kCreate}, "google.container.ClusterManager.DeleteCluster": {kDelete, kState},
		"google.container.ClusterManager.UpdateCluster":  {kVersion, kState, kNetwork},
		"google.container.ClusterManager.SetLabels":      {kTags},
		"google.container.ClusterManager.UpdateNodePool": {kVersion},
	},
	typeSQLInstance: {
		"cloudsql.instances.create": {kCreate}, "cloudsql.instances.delete": {kDelete, kState},
		"cloudsql.instances.update": {kSize, kVersion, kNetwork, kTags, kState}, "cloudsql.instances.restart": {kState},
	},
	typeBucket: {
		"storage.buckets.create": {kCreate}, "storage.buckets.delete": {kDelete},
		"storage.buckets.update": {kTags, kOther},
	},
	typeRunService: {
		"google.cloud.run.Services.CreateService": {kCreate}, "google.cloud.run.Services.DeleteService": {kDelete},
		"google.cloud.run.Services.UpdateService":  {kVersion, kState, kNetwork, kTags},
		"google.cloud.run.Services.ReplaceService": {kVersion, kState, kNetwork, kTags},
	},
	typeRunFunction: {
		"google.cloud.functions.FunctionService.CreateFunction": {kCreate}, "google.cloud.functions.FunctionService.DeleteFunction": {kDelete},
		"google.cloud.functions.FunctionService.UpdateFunction": {kVersion, kState, kNetwork, kTags},
	},
	typeFunctionGen1: {
		"google.cloud.functions.CloudFunctionsService.CreateFunction": {kCreate}, "google.cloud.functions.CloudFunctionsService.DeleteFunction": {kDelete},
		"google.cloud.functions.CloudFunctionsService.UpdateFunction": {kVersion, kState, kNetwork, kTags},
	},
	// A composed load balancer is named after its root piece, so only the root's events name it.
	typeGlobalLB: {
		"compute.urlMaps.insert": {kCreate}, "compute.urlMaps.delete": {kDelete},
		"compute.urlMaps.update": {kOther}, "compute.urlMaps.patch": {kOther},
		"compute.backendServices.update": {kOther}, "compute.backendServices.patch": {kOther},
	},
	typeRegionalLB: {
		"compute.regionUrlMaps.insert": {kCreate}, "compute.regionUrlMaps.delete": {kDelete},
		"compute.regionUrlMaps.update": {kOther}, "compute.regionUrlMaps.patch": {kOther},
		"compute.regionBackendServices.update": {kOther}, "compute.regionBackendServices.patch": {kOther},
		"compute.targetPools.insert": {kCreate}, "compute.targetPools.delete": {kDelete},
		"compute.targetPools.addInstance": {kOther}, "compute.targetPools.removeInstance": {kOther},
	},
	typeCDNService: {
		"compute.backendServices.update": {kOther}, "compute.backendServices.patch": {kOther},
	},
	typeCDNBucket: {
		"compute.backendBuckets.update": {kOther}, "compute.backendBuckets.patch": {kOther},
	},
	typeKey: kmsEvents,
}

// kmsEvents are the Cloud KMS methods as the audit log names them: short, unlike other services.
var kmsEvents = map[string][]provider.ChangeKind{
	"CreateCryptoKey": {kCreate}, "UpdateCryptoKey": {kTags, kOther}, "UpdateCryptoKeyPrimaryVersion": {kOther, kState},
	"CreateCryptoKeyVersion": {kOther}, "DestroyCryptoKeyVersion": {kState}, "RestoreCryptoKeyVersion": {kState},
	"UpdateCryptoKeyVersion": {kState},
}

func eventMappings() []provider.EventMapping {
	var out []provider.EventMapping
	for _, c := range collectors {
		for _, t := range c.types {
			m := eventMap[t.ProviderType]
			names := make([]string, 0, len(m))
			for n := range m {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				out = append(out, provider.EventMapping{EventName: n, ProviderType: t.ProviderType, ChangeKinds: m[n]})
			}
		}
	}
	return out
}

var certManagerEvents = map[string][]provider.ChangeKind{
	"google.cloud.certificatemanager.CertificateManager.CreateCertificate": {kCreate},
	"google.cloud.certificatemanager.CertificateManager.DeleteCertificate": {kDelete},
	"google.cloud.certificatemanager.CertificateManager.UpdateCertificate": {kTags, kOther},
}
