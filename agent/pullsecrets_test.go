package agent_test

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/tarball"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// privateRegistry serves images only with user/password, like a registry reachable from the
// cluster alone; it returns its host and the digest of an Alpine-like image that carries a secret
// file with the canary.
func privateRegistry(t *testing.T, user, password string) (host, digest string) {
	t.Helper()
	reg := registry.New(registry.Logger(log.New(io.Discard, "", 0)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != user || p != password {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reg.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	host = strings.TrimPrefix(srv.URL, "http://")
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range map[string]string{
		"etc/os-release":       "ID=alpine\nVERSION_ID=3.20.3\n",
		"lib/apk/db/installed": "P:musl\nV:1.2.5-r1\nA:x86_64\n\nP:busybox\nV:1.36.1-r29\nA:x86_64\n\n",
		"root/.env":            "API_TOKEN=" + canaryValue + "\n",
		"app/config/prod.yaml": "password: " + canaryValue + "\n",
	} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	layer, err := tarball.LayerFromOpener(func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(buf.Bytes())), nil })
	if err != nil {
		t.Fatal(err)
	}
	img, err := mutate.AppendLayers(empty.Image, layer)
	if err != nil {
		t.Fatal(err)
	}
	img, err = mutate.ConfigFile(img, &v1.ConfigFile{OS: "linux", Architecture: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := name.ParseReference(host + "/team/app:1.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.Write(ref, img, remote.WithAuth(&authn.Basic{Username: user, Password: password})); err != nil {
		t.Fatal(err)
	}
	d, err := img.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return host, d.String()
}

func dockerConfigSecret(t *testing.T, auths map[string][2]string) string {
	t.Helper()
	cfg := map[string]map[string]map[string]string{"auths": {}}
	for host, up := range auths {
		cfg["auths"][host] = map[string]string{"auth": base64.StdEncoding.EncodeToString([]byte(up[0] + ":" + up[1]))}
	}
	b, _ := json.Marshal(cfg)
	out, _ := json.Marshal(map[string]any{"type": "kubernetes.io/dockerconfigjson", "data": map[string][]byte{".dockerconfigjson": b}})
	return string(out)
}

// TestPullSecretScanCanary: with the mode on, an image of a registry that needs the pod's pull secret is
// scanned in the cluster; a wrong, more specific credential is tried first and skipped; an image
// without a pull secret is left to the instance; no secret value reaches the report.
func TestPullSecretScanCanary(t *testing.T) {
	password := canaryValue + "-pw"
	host, digest := privateRegistry(t, "robot", password)
	private := host + "/team/app@" + digest
	pods := []string{
		fmt.Sprintf(`{"metadata":{"namespace":"shop","name":"app-1","ownerReferences":[{"kind":"StatefulSet","name":"app","controller":true}]},
			"spec":{"nodeName":"n1","imagePullSecrets":[{"name":"regcred"},{"name":"wrong"}],"containers":[{"name":"app","image":"%[1]s/team/app:1.0"}]},
			"status":{"phase":"Running","containerStatuses":[{"name":"app","imageID":%[2]q}]}}`, host, private),
		podJSON("shop", "web-1", "StatefulSet", "web", "Running", [3]string{"web", "nginx:1.27", "docker.io/library/nginx@" + digestAPI}),
	}
	secrets := map[string]string{
		"/api/v1/namespaces/shop/secrets/regcred": dockerConfigSecret(t, map[string][2]string{host: {"robot", password}}),
		"/api/v1/namespaces/shop/secrets/wrong":   dockerConfigSecret(t, map[string][2]string{host + "/team": {"robot", canaryValue + "-old"}}),
	}
	var mu sync.Mutex
	asked := map[string]int{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[r.URL.Path]++
		mu.Unlock()
		items := func(xs ...string) { _, _ = fmt.Fprintf(w, `{"metadata":{},"items":[%s]}`, strings.Join(xs, ",")) }
		switch p := r.URL.Path; {
		case p == "/version":
			_, _ = w.Write([]byte(`{"gitVersion":"v1.34.1"}`))
		case p == "/api/v1/namespaces/kube-system":
			_, _ = w.Write([]byte(`{"metadata":{"uid":"u-1"}}`))
		case p == "/api/v1/nodes":
			items(`{"metadata":{"name":"n1","labels":{"kubernetes.io/os":"linux","kubernetes.io/arch":"amd64"}},"spec":{}}`)
		case p == "/api/v1/pods":
			items(pods...)
		case p == "/apis/apps/v1/replicasets", p == "/apis/batch/v1/jobs":
			items()
		case secrets[p] != "":
			_, _ = w.Write([]byte(secrets[p]))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	k := kube(t, srv)
	k.PullSecrets = &agent.PullSecretScans{TmpLimit: 64 << 20}
	var r agentapi.Report
	if err := k.Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	if !r.PullSecrets || len(r.ImageScans) != 1 {
		t.Fatalf("image scans = %+v", r.ImageScans)
	}
	sc := r.ImageScans[0]
	got := map[string]string{}
	for _, p := range sc.Packages {
		got[p.Name] = p.Version
	}
	if sc.Image != private || sc.Platform != "linux/amd64" || sc.OSName != "alpine" || got["musl"] != "1.2.5-r1" || got["busybox"] != "1.36.1-r29" {
		t.Errorf("scan = %+v", sc)
	}
	b, _ := json.Marshal(r)
	for _, leak := range []string{canaryValue, "robot", base64.StdEncoding.EncodeToString([]byte("robot:" + password))} {
		if strings.Contains(string(b), leak) {
			t.Errorf("the report carries %q: %s", leak, b)
		}
	}
	// The next report reuses the scan: the secrets are read again, the image is not.
	var r2 agentapi.Report
	if err := k.Collect(context.Background(), &r2); err != nil {
		t.Fatal(err)
	}
	if len(r2.ImageScans) != 1 || asked["/api/v1/namespaces/shop/secrets/regcred"] != 2 {
		t.Errorf("second report: scans %d, secret reads %d", len(r2.ImageScans), asked["/api/v1/namespaces/shop/secrets/regcred"])
	}
}
