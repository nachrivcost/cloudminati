package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/syftproc"
)

// TestMountNames: a mount with the name of a pattern is left out, and the other exclusions work.
func TestMountNames(t *testing.T) {
	root := t.TempDir()
	mounts := []string{"[", "a{b", "s*r", `b\`}
	for i, d := range append([]string{"proc", "keep", "sir"}, mounts...) {
		dir := filepath.Join(root, d, "var/lib/dpkg")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		st := fmt.Sprintf("Package: p%d\nStatus: install ok installed\nVersion: 1.0-1\nArchitecture: amd64\n\n", i)
		if err := os.WriteFile(filepath.Join(dir, "status"), []byte(st), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{"./proc"}
	for _, m := range mounts {
		paths = append(paths, literal([]string{"./" + m})...)
	}
	res, err := runSyft(context.Background(), syftproc.Request{Source: syftproc.SourceDir, Target: root, Parallelism: 1, Exclude: subtrees(paths)},
		syftproc.Limits{Memory: 1500 << 20, Timeout: time.Minute}, func(free int64) int64 { return free }, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range res.Packages {
		got[p.Name] = true
	}
	if len(got) != 2 || !got["p1"] || !got["p2"] {
		t.Errorf("packages = %v, want those of keep and sir", got)
	}
}

// TestCertificatesByNamespace: the namespace with the most certificates loses its own.
func TestCertificatesByNamespace(t *testing.T) {
	s := &certShare{ns: map[string]*nsCerts{}}
	for i := range 3 * maxHostCerts {
		s.add(agentapi.Certificate{Source: agentapi.CertK8sSecret, Namespace: "a-noisy", Name: fmt.Sprint(i)})
	}
	for i := range 10 {
		s.add(agentapi.Certificate{Source: agentapi.CertK8sSecret, Namespace: "shop", Name: fmt.Sprint(i)})
	}
	if s.n != maxHostCerts || len(s.ns["shop"].list) != 10 || s.dropped != 2*maxHostCerts+10 {
		t.Errorf("%d certificates, %d of shop, %d dropped", s.n, len(s.ns["shop"].list), s.dropped)
	}
	if _, ok := s.takeSecret("shop", "3"); !ok || len(s.ns["shop"].list) != 9 || s.n != maxHostCerts-1 {
		t.Error("the certificate of a secret was not taken")
	}
}

func TestCredentialsByNamespace(t *testing.T) {
	ref, err := name.NewDigest("r.example.com/a" + digest)
	if err != nil {
		t.Fatal(err)
	}
	cache := &credCache{creds: map[[2]string][]registryCred{{"shop", "good"}: {{host: "r.example.com", path: "a"}}}}
	p := &imagePull{secrets: map[[2]string]bool{{"shop", "good"}: true}}
	for i := range 2 * maxImageCreds {
		n := [2]string{"a-noisy", fmt.Sprint(i)}
		cache.creds[n], p.secrets[n] = []registryCred{{host: "r.example.com"}}, true
	}
	got := (&PullSecretScans{}).credentials(context.Background(), nil, p, ref, cache)
	if len(got) != maxImageCreds || got[0].path != "a" {
		t.Errorf("%d credentials, first %+v", len(got), got[0])
	}
}

// TestHeldScans: the scans of earlier reports do not add up over the limit.
func TestHeldScans(t *testing.T) {
	s := &PullSecretScans{done: map[string]agentapi.ImageScan{}, failed: map[string]bool{}}
	var ws []agentapi.Workload
	big := agentapi.ImageScan{Packages: []agentapi.Package{{Name: strings.Repeat("x", maxHeldScans/4)}}}
	for i := range 10 {
		img := fmt.Sprintf("r.example.com/a%d", i) + digest
		s.done[img+" linux/amd64"] = big
		ws = append(ws, agentapi.Workload{Containers: []agentapi.PodContainer{{Image: img}}})
	}
	s.scan(context.Background(), nil, ws, imagePulls{})
	if len(s.done) != 3 {
		t.Errorf("%d scans held, want 3", len(s.done))
	}
}

// TestLocalImageThatFails: an image that cannot be scanned does not hold back the containers.
func TestLocalImageThatFails(t *testing.T) {
	dir, err := os.MkdirTemp("", "cm")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix sockets not available:", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { //nolint:gosec // test server
		switch {
		case r.URL.Path == "/containers/json":
			_, _ = fmt.Fprintf(w, `[{"Id":"a","Names":["/broken"],"Image":"broken:1","ImageID":"sha256:%064x","State":"running"},
				{"Id":"b","Names":["/gone"],"Image":"gone:1","ImageID":"sha256:%064x","State":"running"},
				{"Id":"c","Names":["/web"],"Image":"nginx:1","ImageID":"sha256:%064x","State":"running"}]`, 1, 2, 3)
		case strings.Contains(r.URL.Path, fmt.Sprintf("%064x", 1)):
			_, _ = io.WriteString(w, `{"RepoDigests":[]}`)
		case strings.Contains(r.URL.Path, fmt.Sprintf("%064x", 3)):
			_, _ = io.WriteString(w, `{"RepoDigests":["nginx`+digest+`"]}`)
		default:
			http.NotFound(w, r)
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	var r agentapi.Report
	if err := (PrivilegedContainers{Socket: sock, Memory: 1500 << 20, Log: slog.New(slog.DiscardHandler)}).Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r.Containers)
	if len(r.Containers) != 3 || r.Containers[0].LocalImageID == "" || r.Containers[2].Image == "" {
		t.Errorf("containers = %s", b)
	}
}
