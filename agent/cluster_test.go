package agent_test

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

const (
	digestAPI = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	digestNew = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	digestJob = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
	digestDS  = "sha256:4444444444444444444444444444444444444444444444444444444444444444"
)

func podJSON(ns, name, ownerKind, owner, phase string, containers ...[3]string) string {
	refs := ""
	if ownerKind != "" {
		refs = fmt.Sprintf(`,"ownerReferences":[{"kind":%q,"name":%q,"controller":true}]`, ownerKind, owner)
	}
	var specs, sts []string
	for _, c := range containers {
		specs = append(specs, fmt.Sprintf(`{"name":%q,"image":%q}`, c[0], c[1]))
		sts = append(sts, fmt.Sprintf(`{"name":%q,"image":%q,"imageID":%q}`, c[0], c[1], c[2]))
	}
	return fmt.Sprintf(`{"metadata":{"namespace":%q,"name":%q%s},"spec":{"containers":[%s]},"status":{"phase":%q,"containerStatuses":[%s]}}`,
		ns, name, refs, strings.Join(specs, ","), phase, strings.Join(sts, ","))
}

// fakeAPI serves the collections the ClusterRole of the chart allows, pods in two pages.
func fakeAPI(t *testing.T, providerIDs ...string) *httptest.Server {
	t.Helper()
	var nodes []string
	for _, id := range providerIDs {
		nodes = append(nodes, fmt.Sprintf(`{"spec":{"providerID":%q}}`, id))
	}
	page1 := []string{
		podJSON("shop", "api-7d9-a", "ReplicaSet", "api-7d9", "Running", [3]string{"api", "ghcr.io/acme/api:1.4", "ghcr.io/acme/api@" + digestAPI}),
		podJSON("shop", "api-7d9-b", "ReplicaSet", "api-7d9", "Running", [3]string{"api", "ghcr.io/acme/api:1.4", "ghcr.io/acme/api@" + digestAPI}),
		podJSON("shop", "api-8f1-a", "ReplicaSet", "api-8f1", "Pending", [3]string{"api", "ghcr.io/acme/api:1.5", "ghcr.io/acme/api@" + digestNew}),
	}
	page2 := []string{
		podJSON("ops", "backup-29-x", "Job", "backup-29", "Succeeded", [3]string{"backup", "alpine:3.20", "docker-pullable://alpine@" + digestJob}),
		podJSON("kube-system", "fluent-bit-x", "DaemonSet", "fluent-bit", "Running",
			[3]string{"fluent-bit", "fluent/fluent-bit@" + digestDS, "docker.io/fluent/fluent-bit@" + digestDS},
			[3]string{"local", "built:dev", "docker://sha256:5555555555555555555555555555555555555555555555555555555555555555"}),
		podJSON("kube-system", "kube-proxy-node1", "Node", "node1", "Running", [3]string{"kube-proxy", "registry.k8s.io/kube-proxy:v1.33.1", "registry.k8s.io/kube-proxy@" + digestAPI}),
		podJSON("shop", "broken", "", "", "Failed", [3]string{"x", "ghcr.io/acme/x:1", "ghcr.io/acme/x@" + digestNew}),
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		items := func(cont string, xs ...string) {
			_, _ = fmt.Fprintf(w, `{"metadata":{"continue":%q},"items":[%s]}`, cont, strings.Join(xs, ","))
		}
		switch r.URL.Path {
		case "/version":
			_, _ = w.Write([]byte(`{"gitVersion":"v1.33.1-eks-1"}`))
		case "/api/v1/namespaces/kube-system":
			_, _ = w.Write([]byte(`{"metadata":{"name":"kube-system","uid":"6f1c-uid"}}`))
		case "/api/v1/nodes":
			items("", nodes...)
		case "/apis/apps/v1/replicasets":
			items("", `{"metadata":{"namespace":"shop","name":"api-7d9","ownerReferences":[{"kind":"Deployment","name":"api","controller":true}]}}`,
				`{"metadata":{"namespace":"shop","name":"api-8f1","ownerReferences":[{"kind":"Deployment","name":"api","controller":true}]}}`)
		case "/apis/batch/v1/jobs":
			items("", `{"metadata":{"namespace":"ops","name":"backup-29","ownerReferences":[{"kind":"CronJob","name":"backup","controller":true}]}}`)
		case "/api/v1/pods":
			if r.URL.Query().Get("continue") == "" {
				items("next", page1...)
			} else {
				items("", page2...)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func kube(t *testing.T, srv *httptest.Server) *agent.KubeCluster {
	t.Helper()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	tok := filepath.Join(dir, "token")
	if err := os.WriteFile(tok, []byte("tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &agent.KubeCluster{API: srv.URL, CAFile: ca, TokenFile: tok}
}

func TestKubeClusterEKS(t *testing.T) {
	k := kube(t, fakeAPI(t, "aws:///eu-west-1a/i-0aaa0000000000001", "aws:///eu-west-1b/i-0aaa0000000000002"))
	k.ID = "arn:aws:eks:eu-west-1:111111111111:cluster/prod"
	var r agentapi.Report
	if err := k.Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	wantCluster := &agentapi.Cluster{UID: "6f1c-uid", CloudProvider: "aws", ID: k.ID, Location: "eu-west-1", KubernetesVersion: "v1.33.1-eks-1",
		NodeInstanceIDs: []string{"i-0aaa0000000000001", "i-0aaa0000000000002"}}
	if !reflect.DeepEqual(r.Cluster, wantCluster) {
		t.Errorf("cluster = %+v, want %+v", r.Cluster, wantCluster)
	}
	want := []agentapi.Workload{
		{Namespace: "kube-system", Kind: "DaemonSet", Name: "fluent-bit", Containers: []agentapi.PodContainer{{Name: "fluent-bit", Image: "docker.io/fluent/fluent-bit@" + digestDS}}},
		{Namespace: "kube-system", Kind: "Pod", Name: "kube-proxy-node1", Containers: []agentapi.PodContainer{{Name: "kube-proxy", Image: "registry.k8s.io/kube-proxy@" + digestAPI, Tag: "v1.33.1"}}},
		{Namespace: "ops", Kind: "CronJob", Name: "backup", Containers: []agentapi.PodContainer{{Name: "backup", Image: "docker.io/library/alpine@" + digestJob, Tag: "3.20"}}},
		// Mid-rollout: two pods on 1.4 and one on 1.5; the image of most pods is kept.
		{Namespace: "shop", Kind: "Deployment", Name: "api", Containers: []agentapi.PodContainer{{Name: "api", Image: "ghcr.io/acme/api@" + digestAPI, Tag: "1.4"}}},
	}
	if !reflect.DeepEqual(r.Workloads, want) {
		t.Errorf("workloads:\n got %+v\nwant %+v", r.Workloads, want)
	}
}

func TestKubeClusterGKE(t *testing.T) {
	k := kube(t, fakeAPI(t, "gce://node-project/europe-west1-b/gke-apps-pool-1"))
	k.Metadata = func(_ context.Context, key string) string {
		return map[string]string{"instance/attributes/cluster-name": "apps", "instance/attributes/cluster-location": "europe-west1",
			"project/project-id": "proj-1"}[key]
	}
	var r agentapi.Report
	if err := k.Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	c := r.Cluster
	if c.CloudProvider != "gcp" || c.Name != "apps" || c.Location != "europe-west1" || c.CloudAccount != "proj-1" || len(c.NodeInstanceIDs) != 0 {
		t.Errorf("cluster = %+v", c)
	}
}

func TestKubeClusterUnauthorized(t *testing.T) {
	k := kube(t, fakeAPI(t))
	k.TokenFile = filepath.Join(t.TempDir(), "missing")
	if err := k.Collect(context.Background(), &agentapi.Report{}); err == nil {
		t.Fatal("collected without a token")
	}
}

// TestClusterListCut: an answer cut in the middle fails the report instead of sending half a cluster.
func TestClusterListCut(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version", "/api/v1/namespaces/kube-system":
			_, _ = w.Write([]byte(`{"metadata":{"uid":"u-1"}}`))
		default:
			_, _ = w.Write([]byte(`{"kind":"List","items":[{"metadata":{"name":"a"}},{"metadata"`))
		}
	}))
	defer srv.Close()
	var r agentapi.Report
	if err := kube(t, srv).Collect(context.Background(), &r); err == nil {
		t.Errorf("accepted: %+v", r)
	}
}
