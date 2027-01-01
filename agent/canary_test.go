package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// canaryValue stands for a secret: it must never reach a report.
const canaryValue = "cmcanary-7f3a9c1e"

// TestClusterCanary: secrets in pod specs, annotations and Secrets of the API stay out of the
// report, and the agent asks only for what its ClusterRole allows.
func TestClusterCanary(t *testing.T) {
	c := canaryValue
	pod := fmt.Sprintf(`{"metadata":{"namespace":"shop","name":"api-1","labels":{"token":%[1]q},
		"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{\"env\":[{\"value\":\"%[1]s\"}]}"},
		"ownerReferences":[{"kind":"StatefulSet","name":"api","controller":true}]},
		"spec":{"containers":[{"name":"api","image":"ghcr.io/acme/api:1","args":["--password=%[1]s"],
			"env":[{"name":"DB_PASSWORD","value":%[1]q}]}],"volumes":[{"name":"s","secret":{"secretName":"db"}}]},
		"status":{"phase":"Running","containerStatuses":[{"name":"api","image":"ghcr.io/acme/api:1",
			"imageID":"ghcr.io/acme/api@%[2]s"}]}}`, c, digestAPI)
	allowed := map[string]bool{"/version": true, "/api/v1/namespaces/kube-system": true, "/api/v1/nodes": true,
		"/apis/apps/v1/replicasets": true, "/apis/batch/v1/jobs": true, "/api/v1/pods": true,
		"/apis/cert-manager.io/v1/certificates": true}
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		items := func(xs ...string) { _, _ = fmt.Fprintf(w, `{"metadata":{},"items":[%s]}`, strings.Join(xs, ",")) }
		switch r.URL.Path {
		case "/version":
			_, _ = w.Write([]byte(`{"gitVersion":"v1.34.1"}`))
		case "/api/v1/namespaces/kube-system":
			_, _ = fmt.Fprintf(w, `{"metadata":{"uid":"u-1","annotations":{"k":%q}}}`, c)
		case "/api/v1/nodes":
			items(fmt.Sprintf(`{"metadata":{"annotations":{"k":%q}},"spec":{"providerID":"aws:///eu-west-1a/i-0aaa0000000000001"}}`, c))
		case "/api/v1/pods":
			items(pod)
		case "/apis/apps/v1/replicasets", "/apis/batch/v1/jobs":
			items()
		default:
			_, _ = fmt.Fprintf(w, `{"metadata":{},"items":[{"data":{"password":%q}}]}`, c)
		}
	}))
	defer srv.Close()
	var r agentapi.Report
	if err := kube(t, srv).Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), c) {
		t.Errorf("the report carries the canary: %s", b)
	}
	if len(r.Workloads) != 1 {
		t.Errorf("workloads = %+v: the pod with the secrets was not read", r.Workloads)
	}
	for _, p := range asked {
		if !allowed[p] {
			t.Errorf("the agent asked for %s, outside its ClusterRole", p)
		}
	}
}

// TestPrivilegedCanary: in privileged mode the Docker API also returns environment, labels and
// commands; none of them reaches the report.
func TestPrivilegedCanary(t *testing.T) {
	dir, err := os.MkdirTemp("", "cm") // short: unix socket paths are limited to about 100 bytes
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix sockets not available:", err)
	}
	c := canaryValue
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { //nolint:gosec // test server
		switch {
		case r.URL.Path == "/containers/json":
			_, _ = fmt.Fprintf(w, `[{"Id":"abc","Names":["/web"],"Image":"nginx:1.27","ImageID":"sha256:%064x","State":"running",
				"Command":"nginx --token %[2]s","Labels":{"secret":%[2]q},"Mounts":[{"Source":"/srv/%[2]s"}]}]`, 1, c)
		case strings.HasPrefix(r.URL.Path, "/images/"):
			_, _ = fmt.Fprintf(w, `{"RepoDigests":["nginx@%s"],"Config":{"Env":["API_KEY=%s"],"Labels":{"k":%q}}}`, digestAPI, c, c)
		default:
			http.NotFound(w, r)
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	var r agentapi.Report
	if err := (agent.PrivilegedContainers{Socket: sock}).Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	if len(r.Containers) != 1 || strings.Contains(string(b), c) {
		t.Errorf("report = %s", b)
	}
}
