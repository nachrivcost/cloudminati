package agent_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/agents"
)

// TestHostileCertificateFiles: whoever can write under /srv or /opt can neither block the agent
// nor make it read outside the host root.
func TestHostileCertificateFiles(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "host")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	crt, _, _ := newCert(t, "outside.example.com", nil, false)
	ok, _, _ := newCert(t, "ok.example.com", nil, false)
	must(os.MkdirAll(filepath.Join(root, "srv/app"), 0o755))
	must(os.MkdirAll(filepath.Join(root, "sys"), 0o755))
	must(os.WriteFile(filepath.Join(base, "token.pem"), crt, 0o600))
	must(os.WriteFile(filepath.Join(root, "sys/pseudo"), crt, 0o600))
	must(os.WriteFile(filepath.Join(root, "srv/app/ok.pem"), ok, 0o600))
	must(syscall.Mkfifo(filepath.Join(root, "srv/app/fifo.pem"), 0o600))
	must(os.Symlink("fifo.pem", filepath.Join(root, "srv/app/link.pem")))
	must(os.Symlink("/sys/pseudo", filepath.Join(root, "srv/app/pseudo.pem")))
	must(os.Symlink(base, filepath.Join(root, "srv/d")))
	must(os.Symlink("d/token.pem", filepath.Join(root, "srv/through.pem")))
	must(os.Symlink("app", filepath.Join(root, "srv/current")))
	must(os.Symlink("current/ok.pem", filepath.Join(root, "srv/current.pem")))

	var r agentapi.Report
	done := make(chan error, 1)
	go func() { done <- agent.HostCertificates{Root: root}.Collect(context.Background(), &r) }()
	select {
	case err := <-done:
		must(err)
	case <-time.After(10 * time.Second):
		t.Fatal("the agent is blocked")
	}
	var got []string
	for _, c := range r.Certificates {
		got = append(got, c.Path+" "+c.Subject)
	}
	if want := "/srv/app/ok.pem CN=ok.example.com,/srv/current.pem CN=ok.example.com"; strings.Join(got, ",") != want {
		t.Errorf("certificates = %v, want %s", got, want)
	}
}

type hostile agentapi.Report

func (f hostile) Collect(_ context.Context, r *agentapi.Report) error {
	r.Host, r.Cluster, r.Packages, r.Workloads, r.Certificates = f.Host, f.Cluster, f.Packages, f.Workloads, f.Certificates
	return nil
}

// TestOddItemsDoNotSilenceTheAgent: what a user of the host or the cluster can create over the
// limits is left out, and the instance accepts the rest.
func TestOddItemsDoNotSilenceTheAgent(t *testing.T) {
	long := strings.Repeat("x", 300)
	fp := strings.Repeat("ab", 32)
	cert := func(path string, sans ...string) agentapi.Certificate {
		return agentapi.Certificate{Source: agentapi.CertHostFile, Path: path, SHA256: fp, SANs: sans, Subject: "CN=" + strings.Repeat("s", 2000),
			NotBefore: time.Now(), NotAfter: time.Now(), KeyAlgorithm: "rsa", KeyBits: 2048, SignatureAlgorithm: "SHA256-RSA"}
	}
	huge := cert("/srv/huge.pem")
	huge.KeyBits = 1 << 20
	undated, late := cert("/srv/undated.pem"), cert("/srv/late.pem")
	undated.NotBefore = time.Time{}
	late.NotAfter = time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("", -3600)).UTC()
	var containers []agentapi.PodContainer
	for i := range 60 {
		containers = append(containers, agentapi.PodContainer{Name: fmt.Sprintf("c%02d", i), Image: "docker.io/library/nginx@" + digestAPI})
	}
	for kind, body := range map[string]agentapi.Report{
		agentapi.KindHost: {
			Host: &agentapi.Host{Hostname: long, IPs: []string{"10.0.0.1", "nope", "fe80::1%eth0"}},
			Packages: []agentapi.Package{{Ecosystem: "npm", Name: long, Version: "1", Kind: "library"}, {Ecosystem: "npm", Name: "a\nb", Version: "1", Kind: "library"},
				{Ecosystem: "npm", Name: "ok", Version: "1", Kind: "library", Location: strings.Repeat("/x", 1000)}},
			Certificates: []agentapi.Certificate{cert("/srv/a.pem", long, "ok.example.com"), cert("/srv/\x01.pem"), huge, undated, late},
		},
		agentapi.KindCluster: {
			Cluster: &agentapi.Cluster{UID: "u-1", Name: long},
			Workloads: []agentapi.Workload{{Namespace: "shop", Kind: "Pod", Name: "many", Containers: containers},
				{Namespace: "shop", Kind: "Pod", Name: "bad", Containers: []agentapi.PodContainer{{Name: "c", Image: "not an image"}}}},
		},
	} {
		a, err := agent.New(agent.Config{Kind: kind, ReportPaths: true}, hostile(body), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		r, err := a.Build(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if err := agents.Validate(&r, kind, time.Now()); err != nil {
			t.Errorf("%s: the instance rejects the report: %v", kind, err)
		}
		if kind == agentapi.KindHost && (len(r.Packages) != 1 || len(r.Certificates) != 1 || len(r.Certificates[0].SANs) != 1) {
			t.Errorf("host report = %+v", r)
		}
		if kind == agentapi.KindCluster && (len(r.Workloads) != 1 || len(r.Workloads[0].Containers) != agentapi.MaxPodImages) {
			t.Errorf("cluster report = %+v", r)
		}
	}
}

// TestRegistryTransport: no credential over plain HTTP, and nothing on the pod's own addresses.
func TestRegistryTransport(t *testing.T) {
	asked := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer srv.Close()
	for allow, want := range map[bool]string{false: "does not answer over HTTPS", true: "not a registry address"} {
		resp, err := (&http.Client{Transport: agent.RegistryTransport(allow)}).Get(srv.URL)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("allowHTTP=%v: %v", allow, err)
		}
	}
	if asked {
		t.Error("the request reached the server")
	}
}
