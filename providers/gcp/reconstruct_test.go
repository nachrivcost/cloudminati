package gcp

import (
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// readFixtures runs the recorded entries through the audit reader, as the core stores them.
func readFixtures(t *testing.T, names ...string) map[string]provider.AuditEvent {
	t.Helper()
	var es []map[string]any
	for _, n := range names {
		es = append(es, fixture(t, n))
	}
	p, a, _ := auditSetup(t, entries(t, es...))
	got, _, err := fetch(t, p, []provider.Account{a}, []provider.AuditCursor{{AccountExternalID: project, Source: auditSource, Time: auditNow.Add(-24 * time.Hour)}})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]provider.AuditEvent{}
	for _, e := range got {
		out[e.EventName] = e
	}
	return out
}

func TestReconstructInstance(t *testing.T) {
	evs := readFixtures(t, "gce-instances.insert-first", "gce-instances.delete-first")
	rs, err := reconstructions[typeInstance].Extract(evs["compute.instances.insert"])
	if err != nil || len(rs) != 1 {
		t.Fatalf("insert = %+v, %v", rs, err)
	}
	r := rs[0]
	if r.NativeID != "1257177343469869443" || r.Name != "gke-stg-cluster-stg-pool-v-f513bd81-g8vx" || r.Region != "europe-west1" ||
		r.Tags["goog-k8s-cluster-name"] != "stg-cluster" || len(r.IPs) != 0 {
		t.Errorf("insert = %+v", r)
	}
	if sn, _ := r.Attributes["subnetworks"].([]string); len(sn) != 1 || sn[0] != "stg-private-subnet" {
		t.Errorf("subnetworks = %v", r.Attributes["subnetworks"])
	}
	rs, err = reconstructions[typeInstance].Extract(evs["compute.instances.delete"])
	if err != nil || len(rs) != 1 || rs[0].NativeID != "424254388781651852" ||
		rs[0].ARNOrSelfLink != "https://www.googleapis.com/compute/v1/projects/lab-project/zones/europe-west1-d/instances/gke-stg-cluster-stg-pool-293ccf46-ex4o" {
		t.Errorf("delete = %+v, %v", rs, err)
	}
}

func TestReconstructByResourceName(t *testing.T) {
	ev := func(name, resourceName, region string) provider.AuditEvent {
		return provider.AuditEvent{AccountExternalID: project, EventName: name, Region: region,
			Raw: []byte(`{"protoPayload":{"resourceName":"` + resourceName + `"}}`)}
	}
	for _, c := range []struct {
		typ string
		ev  provider.AuditEvent
		id  string
		reg string
	}{
		{typeSQLInstance, ev("cloudsql.instances.delete", "projects/lab-project/instances/db1", "europe-west1"), "lab-project:db1", "europe-west1"},
		{typeBucket, ev("storage.buckets.delete", "projects/_/buckets/b1", ""), "b1", provider.Global},
		{typeRunService, ev("google.cloud.run.Services.DeleteService", "namespaces/lab-project/services/api", "europe-west1"),
			"projects/lab-project/locations/europe-west1/services/api", "europe-west1"},
		{typeRunFunction, ev("google.cloud.functions.FunctionService.DeleteFunction", "projects/lab-project/locations/europe-west1/functions/f1", "europe-west1"),
			"projects/lab-project/locations/europe-west1/functions/f1", "europe-west1"},
		{typeCluster, ev("google.container.ClusterManager.DeleteCluster", "projects/lab-project/locations/europe-west1/clusters/c1", "europe-west1"),
			"projects/lab-project/locations/europe-west1/clusters/c1", "europe-west1"},
	} {
		rs, err := reconstructions[c.typ].Extract(c.ev)
		if err != nil || len(rs) != 1 || rs[0].ProviderType != c.typ || rs[0].NativeID != c.id || rs[0].Region != c.reg {
			t.Errorf("%s: %+v, %v", c.ev.EventName, rs, err)
		}
	}
	if _, err := reconstructions[typeCluster].Extract(ev("google.container.ClusterManager.DeleteCluster",
		"projects/lab-project/locations/europe-west1/clusters/c1/nodePools/np", "europe-west1")); err == nil {
		t.Error("a node pool is not a cluster")
	}
}

func TestReconstructLoadBalancer(t *testing.T) {
	raw := `{"protoPayload":{"resourceName":"projects/lab-project/regions/europe-west1/targetPools/tp1",
		"response":{"targetId":"42","targetLink":"https://www.googleapis.com/compute/v1/projects/lab-project/regions/europe-west1/targetPools/tp1"}}}`
	rs, err := reconstructions[typeRegionalLB].Extract(provider.AuditEvent{EventName: "compute.targetPools.delete", Region: "europe-west1", Raw: []byte(raw)})
	if err != nil || len(rs) != 1 || rs[0].NativeID != "target_pool:42" || rs[0].Name != "tp1" {
		t.Errorf("target pool = %+v, %v", rs, err)
	}
}

func TestReconstructFirstGenFromV2(t *testing.T) {
	raw := `{"protoPayload":{"resourceName":"projects/lab-project/locations/europe-west1/functions/f1",
		"request":{"function":{"name":"projects/lab-project/locations/europe-west1/functions/f1","environment":"GEN_1"}}}}`
	rs, err := reconstructions[typeRunFunction].Extract(provider.AuditEvent{EventName: "google.cloud.functions.FunctionService.CreateFunction", Raw: []byte(raw)})
	if err != nil || len(rs) != 1 || rs[0].ProviderType != typeFunctionGen1 {
		t.Errorf("v2 creation of a 1st gen function = %+v, %v", rs, err)
	}
}

func TestReconstructSQLCreation(t *testing.T) {
	raw := `{"protoPayload":{"resourceName":"projects/lab-project","request":{"body":{"name":"db1","databaseVersion":"POSTGRES_16","settings":{"tier":"db-f1-micro"}}}}}`
	rs, err := reconstructions[typeSQLInstance].Extract(provider.AuditEvent{AccountExternalID: "lab-project", EventName: "cloudsql.instances.create", Region: "europe-west1", Raw: []byte(raw)})
	if err != nil || len(rs) != 1 || rs[0].NativeID != "lab-project:db1" || rs[0].Attributes["tier"] != "db-f1-micro" {
		t.Errorf("creation = %+v, %v", rs, err)
	}
}
