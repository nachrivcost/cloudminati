package gcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/googleapi"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/core/provider/conformance"
)

const project = "lab-project"

// computeAPI serves canned Compute Engine REST responses; status overrides a path's answer.
type computeAPI struct {
	status map[string]int
	body   map[string]string
	// logRequests are the bodies of the entries.list calls.
	logRequests []string
}

func (f *computeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == logEntriesPath {
		b, _ := io.ReadAll(r.Body)
		f.logRequests = append(f.logRequests, string(b))
	}
	if strings.HasPrefix(p, "/compute/v1/") {
		p = strings.TrimPrefix(p, "/compute/v1/projects/"+project)
	}
	w.Header().Set("Content-Type", "application/json")
	if code, ok := f.status[p]; ok {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(f.body[p]))
		return
	}
	body, ok := f.body[p]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write([]byte(body))
}

func newCompute() *computeAPI {
	return &computeAPI{status: map[string]int{}, body: map[string]string{
		"": `{"name":"lab-project","id":"123"}`,
		"/aggregated/instances": `{"items":{
			"zones/europe-west1-d":{"instances":[{"id":"111","name":"web-1","zone":"https://www.googleapis.com/compute/v1/projects/lab-project/zones/europe-west1-d",
				"status":"RUNNING","machineType":"https://www.googleapis.com/compute/v1/projects/lab-project/zones/europe-west1-d/machineTypes/e2-medium",
				"labels":{"env":"prod"},"tags":{"items":["http-server"]},"creationTimestamp":"2026-01-02T03:04:05.000-07:00",
				"networkInterfaces":[{"network":"https://www.googleapis.com/compute/v1/projects/lab-project/global/networks/prod",
					"subnetwork":"https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/subnetworks/prod-ew1",
					"networkIP":"10.10.0.5","accessConfigs":[{"natIP":"34.1.2.3"}]}]}]},
			"zones/us-central1-a":{"warning":{"code":"NO_RESULTS_ON_PAGE"}}}}`,
		"/global/networks": `{"items":[
			{"id":"201","name":"default","IPv4Range":"10.240.0.0/16","gatewayIPv4":"10.240.0.1"},
			{"id":"202","name":"prod","autoCreateSubnetworks":false,"routingConfig":{"routingMode":"REGIONAL"},"mtu":1460,
				"subnetworks":["https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/subnetworks/prod-ew1"]}]}`,
		"/aggregated/subnetworks": `{"items":{"regions/europe-west1":{"subnetworks":[{"id":"301","name":"prod-ew1",
			"region":"https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1",
			"network":"https://www.googleapis.com/compute/v1/projects/lab-project/global/networks/prod","ipCidrRange":"10.10.0.0/24",
			"secondaryIpRanges":[{"rangeName":"pods","ipCidrRange":"10.20.0.0/16"}]}]}}}`,
		"/global/routes": `{"items":[{"id":"401","name":"default-route-x","network":"https://www.googleapis.com/compute/v1/projects/lab-project/global/networks/prod",
			"destRange":"0.0.0.0/0","priority":1000,"nextHopGateway":"https://www.googleapis.com/compute/v1/projects/lab-project/global/gateways/default-internet-gateway",
			"tags":["b","a"]}]}`,
		"/v1/projects/lab-project/locations/-/clusters": `{"clusters":[{"id":"c0ffee","name":"stg-cluster","location":"europe-west1",
			"status":"RUNNING","currentMasterVersion":"1.33.5-gke.1201000","currentNodeVersion":"1.33.5-gke.1201000","endpoint":"10.0.0.2",
			"privateClusterConfig":{"enablePrivateNodes":true,"privateEndpoint":"10.0.0.2","publicEndpoint":"35.1.1.1"},
			"resourceLabels":{"env":"stg"},"createTime":"2025-03-01T10:00:00+00:00"}]}`,
		"/v1/projects/lab-project/instances": `{"items":[
			{"name":"orders","connectionName":"lab-project:europe-west1:orders","region":"europe-west1","state":"RUNNABLE",
				"databaseVersion":"MYSQL_8_0","databaseInstalledVersion":"MYSQL_8_0_31","instanceType":"CLOUD_SQL_INSTANCE",
				"ipAddresses":[{"type":"PRIMARY","ipAddress":"34.2.2.2"},{"type":"PRIVATE","ipAddress":"10.5.0.3"}],
				"settings":{"tier":"db-custom-2-7680","userLabels":{"team":"shop"}}},
			{"name":"reports","region":"us-central1","state":"RUNNABLE","databaseVersion":"SQLSERVER_2019_STANDARD","instanceType":"CLOUD_SQL_INSTANCE",
				"settings":{"activationPolicy":"NEVER"}},
			{"name":"onprem","instanceType":"ON_PREMISES_INSTANCE","databaseVersion":"MYSQL_5_7"}]}`,
		"/b": `{"items":[{"id":"lab-logs","name":"lab-logs","location":"EUROPE-WEST1","locationType":"region","storageClass":"STANDARD",
			"labels":{"env":"prod"},"timeCreated":"2024-05-06T07:08:09.000Z"},{"id":"www.example.com","name":"www.example.com","location":"EU"}]}`,
		"/v2/projects/lab-project/locations/-/functions": `{"functions":[
			{"name":"projects/lab-project/locations/europe-west1/functions/api","environment":"GEN_2","state":"ACTIVE",
				"url":"https://europe-west1-lab-project.cloudfunctions.net/api","buildConfig":{"runtime":"python312","entryPoint":"main"},
				"serviceConfig":{"service":"projects/lab-project/locations/europe-west1/services/api","uri":"https://api-abc-ew.a.run.app"}},
			{"name":"projects/lab-project/locations/us-central1/functions/scheduler","environment":"GEN_1","state":"ACTIVE",
				"url":"https://us-central1-lab-project.cloudfunctions.net/scheduler","buildConfig":{"runtime":"python38"}}]}`,
		"/v2/projects/lab-project/locations/-/services": `{"services":[
			{"name":"projects/lab-project/locations/europe-west1/services/api","uid":"uid-api","labels":{"goog-managed-by":"cloudfunctions"},
				"latestReadyRevision":"projects/lab-project/locations/europe-west1/services/api/revisions/api-00001",
				"trafficStatuses":[{"type":"TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST","percent":100}],"uri":"https://api-abc-ew.a.run.app"},
			{"name":"projects/lab-project/locations/europe-west1/services/web","uid":"uid-web","labels":{"app":"web"},
				"latestReadyRevision":"projects/lab-project/locations/europe-west1/services/web/revisions/web-00003",
				"trafficStatuses":[{"revision":"web-00002","percent":90},{"revision":"web-00003","percent":10},{"revision":"web-00001","percent":0}],
				"terminalCondition":{"state":"CONDITION_SUCCEEDED"},"uri":"https://web-abc-ew.a.run.app",
				"urls":["https://web-123.europe-west1.run.app","https://web-abc-ew.a.run.app"]}]}`,
		"/v2/projects/lab-project/locations/europe-west1/services/web/revisions/web-00002": `{"containers":[{"name":"app","image":"europe-docker.pkg.dev/lab/app/web:v2"}],
			"containerStatuses":[{"name":"app","imageDigest":"europe-docker.pkg.dev/lab/app/web@sha256:aaa"}]}`,
		"/v2/projects/lab-project/locations/europe-west1/services/web/revisions/web-00003": `{"containers":[{"name":"app","image":"europe-docker.pkg.dev/lab/app/web:v3"}],
			"containerStatuses":[{"name":"app","imageDigest":"europe-docker.pkg.dev/lab/app/web@sha256:bbb"}]}`,
		"/aggregated/forwardingRules":                       `{"items": {"global": {"forwardingRules": [{"name": "web-https", "IPAddress": "35.1.1.1", "IPProtocol": "TCP", "portRange": "443-443", "loadBalancingScheme": "EXTERNAL", "target": "https://www.googleapis.com/compute/v1/projects/lab-project/global/targetHttpsProxies/web-https-proxy", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/forwardingRules/web-https", "labels": {"env": "prod"}}]}, "regions/europe-west1": {"forwardingRules": [{"name": "ilb-app-fr", "IPAddress": "10.1.0.10", "IPProtocol": "TCP", "portRange": "80-80", "loadBalancingScheme": "INTERNAL_MANAGED", "target": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/targetHttpProxies/ilb-app-proxy", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/forwardingRules/ilb-app-fr"}, {"name": "ilb-fr", "IPAddress": "10.1.0.20", "IPProtocol": "TCP", "ports": ["5432"], "loadBalancingScheme": "INTERNAL", "backendService": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/backendServices/ilb-svc", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/forwardingRules/ilb-fr"}, {"name": "pool-fr", "IPAddress": "34.9.9.9", "IPProtocol": "TCP", "portRange": "80-80", "loadBalancingScheme": "EXTERNAL", "target": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/targetPools/pool-a", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/forwardingRules/pool-fr", "labels": {"k8s": "svc"}}, {"name": "mesh-fr", "IPAddress": "10.1.0.30", "loadBalancingScheme": "INTERNAL_SELF_MANAGED", "target": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/targetHttpProxies/mesh", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/forwardingRules/mesh-fr"}]}}}`,
		"/global/forwardingRules":                           `{"items": [{"name": "web-https", "IPAddress": "35.1.1.1", "IPProtocol": "TCP", "portRange": "443-443", "loadBalancingScheme": "EXTERNAL", "target": "https://www.googleapis.com/compute/v1/projects/lab-project/global/targetHttpsProxies/web-https-proxy", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/forwardingRules/web-https", "labels": {"env": "prod"}}, {"name": "web-http", "IPAddress": "35.1.1.1", "IPProtocol": "TCP", "portRange": "80-80", "loadBalancingScheme": "EXTERNAL", "target": "https://www.googleapis.com/compute/v1/projects/lab-project/global/targetHttpProxies/web-redirect-proxy", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/forwardingRules/web-http"}, {"name": "tcp-fr", "IPAddress": "35.2.2.2", "portRange": "110-110", "loadBalancingScheme": "EXTERNAL_MANAGED", "target": "https://www.googleapis.com/compute/v1/projects/lab-project/global/targetTcpProxies/tcp-proxy", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/forwardingRules/tcp-fr"}, {"name": "ssl-fr", "IPAddress": "35.3.3.3", "portRange": "993-993", "loadBalancingScheme": "EXTERNAL", "target": "https://www.googleapis.com/compute/v1/projects/lab-project/global/targetSslProxies/ssl-proxy", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/forwardingRules/ssl-fr"}, {"name": "psc-fr", "IPAddress": "10.9.9.9", "target": "all-apis", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/forwardingRules/psc-fr"}]}`,
		"/aggregated/targetHttpProxies":                     `{"items": {"global": {"targetHttpProxies": [{"name": "web-redirect-proxy", "urlMap": "https://www.googleapis.com/compute/v1/projects/lab-project/global/urlMaps/web-redirect", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/targetHttpProxies/web-redirect-proxy"}]}, "regions/europe-west1": {"targetHttpProxies": [{"name": "ilb-app-proxy", "urlMap": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/urlMaps/ilb-app", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/targetHttpProxies/ilb-app-proxy"}]}}}`,
		"/aggregated/targetHttpsProxies":                    `{"items": {"global": {"targetHttpsProxies": [{"name": "web-https-proxy", "urlMap": "https://www.googleapis.com/compute/v1/projects/lab-project/global/urlMaps/web", "sslCertificates": ["https://www.googleapis.com/compute/v1/projects/lab-project/global/sslCertificates/web-cert"], "sslPolicy": "https://www.googleapis.com/compute/v1/projects/lab-project/global/sslPolicies/modern", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/targetHttpsProxies/web-https-proxy"}]}}}`,
		"/aggregated/targetTcpProxies":                      `{"items": {"global": {"targetTcpProxies": [{"name": "tcp-proxy", "service": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendServices/tcp-svc", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/targetTcpProxies/tcp-proxy"}]}}}`,
		"/global/targetSslProxies":                          `{"items": [{"name": "ssl-proxy", "service": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendServices/ssl-svc", "sslCertificates": ["https://www.googleapis.com/compute/v1/projects/lab-project/global/sslCertificates/mail-cert"], "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/targetSslProxies/ssl-proxy"}]}`,
		"/aggregated/urlMaps":                               `{"items": {"global": {"urlMaps": [{"id": "501", "name": "web", "defaultService": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendServices/web-svc", "pathMatchers": [{"name": "m", "defaultService": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendServices/web-svc", "pathRules": [{"paths": ["/static/*"], "service": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendBuckets/statics"}]}], "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/urlMaps/web"}, {"id": "502", "name": "web-redirect", "defaultUrlRedirect": {"httpsRedirect": true}, "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/urlMaps/web-redirect"}, {"id": "503", "name": "orphan-map", "defaultService": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendServices/web-svc", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/urlMaps/orphan-map"}]}, "regions/europe-west1": {"urlMaps": [{"id": "504", "name": "ilb-app", "defaultService": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/backendServices/ilb-app-svc", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/urlMaps/ilb-app"}]}}}`,
		"/aggregated/backendServices":                       `{"items": {"global": {"backendServices": [{"id": "601", "name": "web-svc", "protocol": "HTTP", "enableCDN": true, "cdnPolicy": {"cacheMode": "CACHE_ALL_STATIC"}, "backends": [{"group": "https://www.googleapis.com/compute/v1/projects/lab-project/zones/europe-west1-b/instanceGroups/web-ig"}], "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendServices/web-svc"}, {"id": "602", "name": "tcp-svc", "protocol": "TCP", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendServices/tcp-svc"}, {"id": "603", "name": "ssl-svc", "protocol": "SSL", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendServices/ssl-svc"}]}, "regions/europe-west1": {"backendServices": [{"id": "604", "name": "ilb-svc", "protocol": "TCP", "loadBalancingScheme": "INTERNAL", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/backendServices/ilb-svc"}, {"id": "605", "name": "ilb-app-svc", "protocol": "HTTP", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/backendServices/ilb-app-svc"}]}}}`,
		"/global/backendBuckets":                            `{"items": [{"id": "701", "name": "statics", "bucketName": "lab-statics", "enableCdn": true, "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendBuckets/statics"}, {"id": "702", "name": "unused", "bucketName": "lab-unused", "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/backendBuckets/unused"}]}`,
		"/aggregated/targetPools":                           `{"items": {"regions/europe-west1": {"targetPools": [{"id": "801", "name": "pool-a", "instances": ["https://www.googleapis.com/compute/v1/projects/lab-project/zones/europe-west1-b/instances/node-1"], "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/targetPools/pool-a"}]}}}`,
		"/aggregated/sslCertificates":                       `{"items": {"global": {"sslCertificates": [{"id": "901", "name": "web-cert", "type": "MANAGED", "managed": {"status": "PROVISIONING", "domains": ["WWW.Example.com", "api.example.com"]}, "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/sslCertificates/web-cert"}, {"id": "902", "name": "mail-cert", "type": "SELF_MANAGED", "certificate": ` + jsonString(legacyPEM) + `, "subjectAlternativeNames": ["mail.example.com", "*.example.com"], "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/sslCertificates/mail-cert"}]}, "regions/europe-west1": {"sslCertificates": [{"id": "903", "name": "ilb-cert", "type": "SELF_MANAGED", "certificate": ` + jsonString(legacyPEM) + `, "selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/sslCertificates/ilb-cert"}]}}}`,
		"/v1/projects/lab-project/locations/-/certificates": `{"certificates": [{"name": "projects/lab-project/locations/global/certificates/shop", "managed": {"state": "ACTIVE", "domains": ["shop.example.com"]}, "pemCertificate": ` + jsonString(legacyPEM) + `, "labels": {"env": "prod"}, "usedBy": [{"name": "//certificatemanager.googleapis.com/projects/lab-project/locations/global/certificateMaps/m/certificateMapEntries/e"}]}, {"name": "projects/lab-project/locations/europe-west1/certificates/internal", "selfManaged": {}, "scope": "DEFAULT"}]}`,
		logEntriesPath:                                      `{"entries":[]}`,
		"/aggregated/sslPolicies": `{"items": {"global": {"sslPolicies": [{"name": "modern", "profile": "MODERN", "minTlsVersion": "TLS_1_2", "postQuantumKeyExchange": "DEFERRED",
			"enabledFeatures": ["TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256", "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"],
			"selfLink": "https://www.googleapis.com/compute/v1/projects/lab-project/global/sslPolicies/modern"}]}}}`,
		"/v1/projects/lab-project/locations":                       `{"locations":[{"name":"projects/lab-project/locations/europe-west1"},{"name":"projects/lab-project/locations/global"}]}`,
		"/v1/projects/lab-project/locations/europe-west1/keyRings": `{"keyRings":[{"name":"projects/lab-project/locations/europe-west1/keyRings/app"}]}`,
		"/v1/projects/lab-project/locations/global/keyRings":       `{}`,
		"/v1/projects/lab-project/locations/europe-west1/keyRings/app/cryptoKeys": `{"cryptoKeys":[
			{"name":"projects/lab-project/locations/europe-west1/keyRings/app/cryptoKeys/data","purpose":"ENCRYPT_DECRYPT","rotationPeriod":"7776000s",
				"primary":{"name":"projects/lab-project/locations/europe-west1/keyRings/app/cryptoKeys/data/cryptoKeyVersions/3","state":"ENABLED",
					"algorithm":"GOOGLE_SYMMETRIC_ENCRYPTION","protectionLevel":"SOFTWARE"},"labels":{"env":"prod"},"createTime":"2025-01-02T03:04:05Z"},
			{"name":"projects/lab-project/locations/europe-west1/keyRings/app/cryptoKeys/signer","purpose":"ASYMMETRIC_SIGN",
				"versionTemplate":{"algorithm":"EC_SIGN_P256_SHA256","protectionLevel":"HSM"}}]}`,
		"/v2/projects/lab-project/locations/europe-west1/services/api/revisions/api-00001": `{"containers":[{"name":"worker","image":"europe-west1-docker.pkg.dev/lab/gcf-artifacts/api@sha256:ccc"}]}`,
	}}
}

// legacyPEM is an RSA 1024 certificate signed with SHA-1.
var legacyPEM = func() string {
	b, err := os.ReadFile("../../internal/certs/testdata/rsa1024-sha1.pem")
	if err != nil {
		panic(err)
	}
	return string(b)
}()

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func setup(t *testing.T, api *computeAPI) (*Provider, provider.Account) {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	p := New(Config{Endpoint: srv.URL})
	return p, provider.Account{ExternalID: project, Params: map[string]string{connections.ParamCredentialMode: connections.ModeAmbient}}
}

func collect(t *testing.T, p *Provider, a provider.Account) map[string]provider.Resource {
	t.Helper()
	got := map[string]provider.Resource{}
	scopes, _ := p.ListScopes(context.Background(), a)
	for _, s := range scopes {
		if err := p.Collect(context.Background(), a, s, func(r provider.Resource) error {
			got[r.ProviderType+"/"+r.Name] = r
			return nil
		}); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	return got
}

func TestConformance(t *testing.T) {
	p, a := setup(t, newCompute())
	evs := readFixtures(t, "gce-instances.insert-first", "gce-instances.delete-first")
	conformance.Run(t, p, conformance.Options{Account: &a, ReconstructionSamples: map[string][]provider.AuditEvent{
		typeInstance: {evs["compute.instances.insert"], evs["compute.instances.delete"]},
	}})
}

func TestCollectNormalizes(t *testing.T) {
	p, a := setup(t, newCompute())
	got := collect(t, p, a)
	if len(got) != 29 {
		t.Fatalf("want 29 resources, got %d: %v", len(got), got)
	}
	vm := got[typeInstance+"/web-1"]
	if vm.NativeID != "111" || vm.Region != "europe-west1" || vm.State != "running" || vm.Tags["env"] != "prod" {
		t.Errorf("instance = %+v", vm)
	}
	if len(vm.IPs) != 2 || vm.IPs[0].Kind != provider.IPPrivate || vm.IPs[1].Addr.String() != "34.1.2.3" || vm.IPs[1].Kind != provider.IPPublic {
		t.Errorf("instance IPs = %v", vm.IPs)
	}
	if vm.Attributes["machine_type"] != "e2-medium" || !slices.Equal(vm.Attributes["subnetworks"].([]string), []string{"prod-ew1"}) {
		t.Errorf("instance attributes = %v", vm.Attributes)
	}
	if vm.CreatedAt == nil || vm.CreatedAt.Hour() != 10 {
		t.Errorf("created = %v", vm.CreatedAt)
	}
	legacy := got[typeNetwork+"/default"]
	if legacy.Attributes["subnet_mode"] != "legacy" || !slices.Equal(legacy.Attributes["cidr_blocks"].([]string), []string{"10.240.0.0/16"}) {
		t.Errorf("legacy network = %v", legacy.Attributes)
	}
	if got[typeNetwork+"/prod"].Attributes["subnet_mode"] != "custom" {
		t.Errorf("custom network = %v", got[typeNetwork+"/prod"].Attributes)
	}
	sub := got[typeSubnetwork+"/prod-ew1"]
	if sub.Region != "europe-west1" || sub.Attributes["cidr_block"] != "10.10.0.0/24" || sub.Attributes["network"] != "prod" {
		t.Errorf("subnetwork = %+v", sub)
	}
	rt := got[typeRoute+"/default-route-x"]
	hop := rt.Attributes["next_hop"].(map[string]string)
	if rt.Attributes["scope"] != "network" || hop["gateway"] != "default-internet-gateway" || !slices.Equal(rt.Attributes["network_tags"].([]string), []string{"a", "b"}) {
		t.Errorf("route = %v", rt.Attributes)
	}
}

func TestCollectServices(t *testing.T) {
	p, a := setup(t, newCompute())
	got := collect(t, p, a)
	gke := got[typeCluster+"/stg-cluster"]
	if gke.NativeID != "c0ffee" || gke.Region != "europe-west1" || gke.State != "running" || gke.Version == nil ||
		gke.Version.Product != "kubernetes" || gke.Version.Raw != "1.33.5-gke.1201000" || len(gke.IPs) != 2 {
		t.Errorf("cluster = %+v version %+v", gke, gke.Version)
	}
	db := got[typeSQLInstance+"/orders"]
	if db.NativeID != "lab-project:orders" || db.Version == nil || db.Version.Product != "mysql" || db.Version.Raw != "8.0.31" ||
		db.Version.Precision != 3 || len(db.IPs) != 2 || db.IPs[1].Kind != provider.IPPrivate || db.Tags["team"] != "shop" {
		t.Errorf("sql = %+v version %+v", db, db.Version)
	}
	if got[typeSQLInstance+"/reports"].State != "stopped" || db.State != "runnable" {
		t.Errorf("states = %q, %q", got[typeSQLInstance+"/reports"].State, db.State)
	}
	if v := got[typeSQLInstance+"/reports"].Version; v == nil || v.Product != "sqlserver" || v.Raw != "2019" {
		t.Errorf("sqlserver version = %+v", v)
	}
	if _, ok := got[typeSQLInstance+"/onprem"]; ok {
		t.Error("the external primary of a migration is not an instance")
	}
	b := got[typeBucket+"/lab-logs"]
	if b.Region != provider.Global || b.Attributes["location"] != "europe-west1" || !slices.Equal(b.FQDNs, []string{"lab-logs.storage.googleapis.com"}) {
		t.Errorf("bucket = %+v", b)
	}
	if f := got[typeBucket+"/www.example.com"].FQDNs; len(f) != 0 {
		t.Errorf("a domain-named bucket has no virtual-hosted FQDN, got %v", f)
	}
}

func TestCollectServerless(t *testing.T) {
	p, a := setup(t, newCompute())
	got := collect(t, p, a)
	if _, dup := got[typeRunService+"/api"]; dup {
		t.Error("the Run service of a 2nd gen function is inventoried as the function, not twice")
	}
	web := got[typeRunService+"/web"]
	if web.NativeID != "uid-web" || web.Region != "europe-west1" || web.State != "ready" ||
		!slices.Equal(web.Attributes["image_digests"].([]string), []string{"europe-docker.pkg.dev/lab/app/web@sha256:aaa", "europe-docker.pkg.dev/lab/app/web@sha256:bbb"}) ||
		!slices.Equal(web.FQDNs, []string{"web-abc-ew.a.run.app", "web-123.europe-west1.run.app"}) {
		t.Errorf("run service = %+v", web)
	}
	fn := got[typeRunFunction+"/api"]
	if fn.Version == nil || fn.Version.Raw != "python312" || fn.Attributes["run_service"] != "api" ||
		!slices.Equal(fn.Attributes["image_digests"].([]string), []string{"europe-west1-docker.pkg.dev/lab/gcf-artifacts/api@sha256:ccc"}) ||
		!slices.Contains(fn.FQDNs, "europe-west1-lab-project.cloudfunctions.net") || !slices.Contains(fn.FQDNs, "api-abc-ew.a.run.app") {
		t.Errorf("2nd gen function = %+v", fn)
	}
	gen1 := got[typeFunctionGen1+"/scheduler"]
	if gen1.Region != "us-central1" || gen1.Version == nil || gen1.Version.Raw != "python38" || gen1.Attributes["images"] != nil {
		t.Errorf("1st gen function = %+v", gen1)
	}
}

func TestUnreachableLocations(t *testing.T) {
	scope := provider.Scope{Region: provider.Global, Collector: "serverless"}
	api := newCompute()
	api.body["/v2/projects/lab-project/locations/-/services"] = `{"services":[],"unreachable":["asia-east1","us-east7"]}`
	api.body["/v2/projects/lab-project/locations/asia-east1/services"] = `{"services":[{"name":"projects/lab-project/locations/asia-east1/services/tw","uid":"uid-tw"}]}`
	api.status["/v2/projects/lab-project/locations/us-east7/services"] = http.StatusForbidden
	api.body["/v2/projects/lab-project/locations/us-east7/services"] = `{"error":{"code":403,"message":"Permission denied on 'locations/us-east7' (or it may not exist).","status":"PERMISSION_DENIED",
		"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"LOCATION_POLICY_VIOLATED","domain":"googleapis.com"}]}}`
	p, a := setup(t, api)
	var names []string
	if err := p.Collect(context.Background(), a, scope, func(r provider.Resource) error {
		names = append(names, r.Name)
		return nil
	}); err != nil {
		t.Fatalf("a location retried alone and one forbidden by policy should pass: %v", err)
	}
	if !slices.Contains(names, "tw") {
		t.Errorf("the retried location's service is missing: %v", names)
	}

	api.status["/v2/projects/lab-project/locations/asia-east1/services"] = http.StatusServiceUnavailable
	api.body["/v2/projects/lab-project/locations/asia-east1/services"] = `{"error":{"code":503,"message":"down"}}`
	if err := p.Collect(context.Background(), a, scope, func(provider.Resource) error { return nil }); err == nil || !strings.Contains(err.Error(), "asia-east1") {
		t.Errorf("a location that stays unreachable must fail the scope: %v", err)
	}
}

func TestReasonFromRawDetails(t *testing.T) {
	err := &googleapi.Error{Code: 403, Details: []any{map[string]any{"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "SERVICE_DISABLED"}}}
	if !serviceDisabled(fmt.Errorf("list: %w", err)) {
		t.Error("the reason in the raw details was not read")
	}
}

func TestLoadBalancersPerType(t *testing.T) {
	p, a := setup(t, newCompute())
	got := map[string]provider.Resource{}
	if err := p.Collect(context.Background(), a, provider.Scope{Region: provider.Global, Collector: "compute.load_balancers"}, func(r provider.Resource) error {
		got[r.ProviderType+"/"+r.Name] = r
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		lbType, ip string
	}{
		typeGlobalLB + "/web":          {"application", "35.1.1.1"},
		typeGlobalLB + "/web-redirect": {"application", "35.1.1.1"},
		typeRegionalLB + "/ilb-app":    {"application", "10.1.0.10"},
		typeGlobalLB + "/tcp-svc":      {"proxy", "35.2.2.2"},
		typeGlobalLB + "/ssl-svc":      {"proxy", "35.3.3.3"},
		typeRegionalLB + "/ilb-svc":    {"passthrough", "10.1.0.20"},
		typeRegionalLB + "/pool-a":     {"passthrough", "34.9.9.9"},
		typeCDNService + "/web-svc":    {},
		typeCDNBucket + "/statics":     {},
	}
	if len(got) != len(want) {
		names := make([]string, 0, len(got))
		for k := range got {
			names = append(names, k)
		}
		t.Fatalf("want %d resources (mesh, PSC, orphan URL map and unused bucket excluded), got %v", len(want), names)
	}
	for k, w := range want {
		r, ok := got[k]
		if !ok {
			t.Errorf("missing %s", k)
			continue
		}
		if w.ip == "" {
			continue
		}
		if r.Attributes["lb_type"] != w.lbType || len(r.IPs) != 1 || r.IPs[0].Addr.String() != w.ip {
			t.Errorf("%s = %v %v", k, r.Attributes["lb_type"], r.IPs)
		}
	}
	if ip := got[typeRegionalLB+"/ilb-svc"].IPs[0]; ip.Kind != provider.IPPrivate {
		t.Errorf("internal load balancer IP kind = %s", ip.Kind)
	}
	web := got[typeGlobalLB+"/web"]
	if !slices.Equal(web.FQDNs, []string{"www.example.com", "api.example.com"}) || web.Tags["env"] != "prod" || len(web.Attributes["backends"].([]map[string]any)) != 2 {
		t.Errorf("web = %+v", web)
	}
	if rules := web.Attributes["forwarding_rules"].([]map[string]any); len(rules) != 1 {
		t.Errorf("a global rule is listed twice by the API and must be kept once: %v", rules)
	}
	if !slices.Equal(got[typeGlobalLB+"/ssl-svc"].FQDNs, []string{"mail.example.com"}) {
		t.Errorf("ssl FQDNs = %v", got[typeGlobalLB+"/ssl-svc"].FQDNs)
	}
	if got[typeGlobalLB+"/web-redirect"].Attributes["redirect_only"] != true {
		t.Error("the HTTP-to-HTTPS URL map is its own load balancer, redirect only")
	}
	if region := got[typeRegionalLB+"/pool-a"].Region; region != "europe-west1" {
		t.Errorf("pool region = %s", region)
	}
	if lbs := got[typeCDNService+"/web-svc"].Attributes["load_balancers"]; !slices.Equal(lbs.([]string), []string{"web"}) {
		t.Errorf("CDN load balancers = %v", lbs)
	}
}

func TestMissingZonesFailsTheScope(t *testing.T) {
	api := newCompute()
	api.body["/v1/projects/lab-project/locations/-/clusters"] = `{"clusters":[],"missingZones":["europe-west1-b"]}`
	p, a := setup(t, api)
	err := p.Collect(context.Background(), a, provider.Scope{Region: provider.Global, Collector: "container.clusters"}, func(provider.Resource) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "europe-west1-b") {
		t.Errorf("err = %v", err)
	}
}

func TestServiceDisabledIsEmpty(t *testing.T) {
	api := newCompute()
	disabled := `{"error":{"code":403,"message":"Compute Engine API has not been used in project 123 before or it is disabled.","status":"PERMISSION_DENIED",
		"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"SERVICE_DISABLED","domain":"googleapis.com",
		"metadata":{"service":"compute.googleapis.com","consumer":"projects/lab-project"}}]}}`
	for _, path := range []string{"", "/aggregated/instances", "/global/networks", "/aggregated/subnetworks", "/global/routes",
		"/v1/projects/lab-project/locations/-/clusters", "/v1/projects/lab-project/instances", "/b",
		"/v2/projects/lab-project/locations/-/functions", "/v2/projects/lab-project/locations/-/services",
		"/aggregated/forwardingRules", "/global/forwardingRules", "/aggregated/targetHttpProxies", "/aggregated/targetHttpsProxies",
		"/aggregated/targetTcpProxies", "/global/targetSslProxies", "/aggregated/urlMaps", "/aggregated/backendServices",
		"/global/backendBuckets", "/aggregated/targetPools", "/aggregated/sslCertificates", "/v1/projects/lab-project/locations/-/certificates",
		"/aggregated/sslPolicies", "/v1/projects/lab-project/locations"} {
		api.status[path], api.body[path] = http.StatusForbidden, disabled
	}
	p, a := setup(t, api)
	if got := collect(t, p, a); len(got) != 0 {
		t.Errorf("a project without the Compute API has no resources, got %d", len(got))
	}
	report, err := p.ValidateAccess(context.Background(), a)
	if err != nil || !report.OK() {
		t.Errorf("report = %+v, %v", report, err)
	}
}

// Cloud SQL Admin is client-based: disabled in the quota project, it reports that project.
// Taking it as an empty project would delete every Cloud SQL instance.
func TestServiceDisabledInQuotaProjectFails(t *testing.T) {
	api := newCompute()
	path := "/v1/projects/lab-project/instances"
	api.status[path], api.body[path] = http.StatusForbidden, `{"error":{"code":403,"message":"Cloud SQL Admin API has not been used in project hub-project before or it is disabled.",
		"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"SERVICE_DISABLED","domain":"googleapis.com",
		"metadata":{"service":"sqladmin.googleapis.com","consumer":"projects/hub-project"}}]}}`
	p, a := setup(t, api)
	err := p.Collect(context.Background(), a, provider.Scope{Region: provider.Global, Collector: "sql.instances"}, func(provider.Resource) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "hub-project") {
		t.Errorf("err = %v", err)
	}
	report, err := p.ValidateAccess(context.Background(), a)
	if err != nil || report.OK() {
		t.Errorf("the hub without Cloud SQL Admin must fail the check: %+v %v", report, err)
	}
}

func TestErrorsAreClassified(t *testing.T) {
	for code, want := range map[int]error{http.StatusForbidden: provider.ErrNoAccess, http.StatusTooManyRequests: provider.ErrThrottled} {
		api := newCompute()
		api.status["/global/routes"], api.body["/global/routes"] = code, fmt.Sprintf(`{"error":{"code":%d,"message":"no"}}`, code)
		p, a := setup(t, api)
		err := p.Collect(context.Background(), a, provider.Scope{Region: provider.Global, Collector: "compute.routes"}, func(provider.Resource) error { return nil })
		if !errors.Is(err, want) {
			t.Errorf("HTTP %d: err = %v, want %v", code, err, want)
		}
	}
	api := newCompute()
	api.status["/global/routes"] = http.StatusForbidden
	p, a := setup(t, api)
	report, err := p.ValidateAccess(context.Background(), a)
	if err != nil || !report.OK() {
		t.Errorf("routes are not checked by ValidateAccess: %+v %v", report, err)
	}
}
