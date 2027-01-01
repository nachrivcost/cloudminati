package agent_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

type fixed []agentapi.Package

func (f fixed) Collect(_ context.Context, r *agentapi.Report) error {
	r.Host = &agentapi.Host{Hostname: "web-1"}
	r.Packages = append([]agentapi.Package(nil), f...)
	return nil
}

var pkgs = fixed{{Ecosystem: "deb", Name: "openssl", Version: "3.0.13", Kind: "os_package", Location: "/var/lib/dpkg/status"}}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func tokenFile(t *testing.T, token string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad(t *testing.T) {
	tok := tokenFile(t, "coa_secret")
	ok := map[string]string{"CLOUDMINATI_INGEST_URL": "https://agents.example.com", "CLOUDMINATI_AGENT_TOKEN_FILE": tok}
	c, err := agent.Load(env(ok), false)
	if err != nil || c.Token != "coa_secret" || c.Interval != 6*time.Hour || !c.ReportPaths {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	for name, m := range map[string]map[string]string{
		"plain http":     {"CLOUDMINATI_INGEST_URL": "http://agents.example.com", "CLOUDMINATI_AGENT_TOKEN_FILE": tok},
		"no url":         {"CLOUDMINATI_AGENT_TOKEN_FILE": tok},
		"not a token":    {"CLOUDMINATI_INGEST_URL": "https://a.example.com", "CLOUDMINATI_AGENT_TOKEN_FILE": tokenFile(t, "hunter2")},
		"short interval": {"CLOUDMINATI_INGEST_URL": "https://a.example.com", "CLOUDMINATI_AGENT_TOKEN_FILE": tok, "CLOUDMINATI_REPORT_INTERVAL": "1m"},
		"bad kind":       {"CLOUDMINATI_INGEST_URL": "https://a.example.com", "CLOUDMINATI_AGENT_TOKEN_FILE": tok, "CLOUDMINATI_AGENT_KIND": "lambda"},
	} {
		if _, err := agent.Load(env(m), false); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the error shows the token", name)
		}
	}
	if _, err := agent.Load(env(map[string]string{"CLOUDMINATI_INGEST_URL": "http://localhost:8081", "CLOUDMINATI_AGENT_TOKEN_FILE": tok}), false); err != nil {
		t.Errorf("http to localhost: %v", err)
	}
	if _, err := agent.Load(env(map[string]string{"CLOUDMINATI_AGENT_TOKEN_FILE": "/nonexistent"}), true); err != nil {
		t.Errorf("dry run needs no endpoint nor token: %v", err)
	}
}

// TestDryRunIsWhatIsSent: the printed report is,
// byte for byte once compacted, the body the instance receives.
func TestDryRunIsWhatIsSent(t *testing.T) {
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer coa_x" || r.Header.Get("Content-Encoding") != "gzip" {
			t.Errorf("headers: %v", r.Header)
		}
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		got, _ = io.ReadAll(zr)
		_, _ = w.Write([]byte(`{"outcome":"stored"}`))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	cfg := agent.Config{Kind: "host", IngestURL: u, Token: "coa_x", Interval: 6 * time.Hour, ReportPaths: false}
	a, err := agent.New(cfg, pkgs, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	a.Fix(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC), "11111111-1111-4111-8111-111111111111")
	var dry bytes.Buffer
	if err := a.DryRun(context.Background(), &dry); err != nil {
		t.Fatal(err)
	}
	r, err := a.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Send(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, dry.Bytes()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(compact.Bytes(), got) {
		t.Fatalf("dry run:\n%s\nsent:\n%s", compact.Bytes(), got)
	}
	if strings.Contains(dry.String(), "dpkg") {
		t.Error("report_paths=false kept the location")
	}
}

func TestSendOutcomes(t *testing.T) {
	status, retry := 0, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	a, err := agent.New(agent.Config{Kind: "host", IngestURL: u, Token: "coa_x", Interval: time.Hour}, pkgs, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := a.Build(context.Background())
	for _, c := range []struct {
		status int
		retry  string
		wait   time.Duration
	}{{429, "600", 10 * time.Minute}, {503, "", -1}, {400, "", 0}, {401, "", 0}, {200, "", 0}} {
		status, retry = c.status, c.retry
		if wait, err := a.Send(context.Background(), r); err == nil || wait != c.wait {
			t.Errorf("%d: wait %v err %v, want %v", c.status, wait, err, c.wait)
		}
	}
}

func TestPrivateCA(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"outcome":"stored"}`))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	cfg := agent.Config{Kind: "host", IngestURL: u, Token: "coa_x", Interval: time.Hour}
	a, _ := agent.New(cfg, pkgs, slog.New(slog.DiscardHandler))
	r, _ := a.Build(context.Background())
	if _, err := a.Send(context.Background(), r); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("unknown CA accepted: %v", err)
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.CAFile = ca
	a, err := agent.New(cfg, pkgs, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Send(context.Background(), r); err != nil {
		t.Fatalf("with the CA bundle: %v", err)
	}
}

func TestHostIdentity(t *testing.T) {
	root := t.TempDir()
	for p, v := range map[string]string{
		"proc/sys/kernel/hostname":         "web-1\n",
		"etc/os-release":                   "NAME=\"Ubuntu\"\nID=ubuntu\nVERSION_ID=\"24.04\"\n",
		"sys/class/dmi/id/sys_vendor":      "Amazon EC2\n",
		"sys/class/dmi/id/board_asset_tag": "i-0123456789abcdef0\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// os-release is usually an absolute link to /usr/lib/os-release.
	if err := os.Rename(filepath.Join(root, "etc/os-release"), filepath.Join(root, "etc/real")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "usr/lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "etc/real"), filepath.Join(root, "usr/lib/os-release")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/lib/os-release", filepath.Join(root, "etc/os-release")); err != nil {
		t.Fatal(err)
	}
	var r agentapi.Report
	if err := (agent.HostIdentity{Root: root}).Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	want := agentapi.Host{Hostname: "web-1", OSName: "ubuntu", OSVersion: "24.04", CloudProvider: "aws", InstanceID: "i-0123456789abcdef0"}
	if r.Host == nil || r.Host.Hostname != want.Hostname || r.Host.OSName != want.OSName || r.Host.OSVersion != want.OSVersion ||
		r.Host.CloudProvider != want.CloudProvider || r.Host.InstanceID != want.InstanceID {
		t.Fatalf("host = %+v", r.Host)
	}
}

// TestNoListener: no code of the agent opens a port.
func TestNoListener(t *testing.T) {
	listen := regexp.MustCompile(`\bnet\.Listen|ListenAndServe|http\.Serve\(|ListenPacket|ListenUDP|ListenTCP|ListenUnix`)
	for _, dir := range []string{".", "../cmd/cloudminati-agent", "../internal/agentapi"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if listen.Match(b) {
				t.Errorf("%s opens a listener", f)
			}
		}
	}
}

func TestMountExclusions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mountinfo")
	info := `36 35 98:0 / /host rw,relatime - overlay overlay rw
37 36 0:5 / /host/Users rw - virtiofs mac rw
38 36 0:6 / /host/srv/share rw shared:1 - nfs4 nas:/export rw
39 36 0:7 / /host/home/a\040b rw - fuse.sshfs x rw
40 36 8:1 / /host/data rw - ext4 /dev/sdb1 rw
41 35 0:8 / /etc/hosts rw - nfs x rw
`
	if err := os.WriteFile(p, []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(agent.MountExclusions(p, "/host"), " ")
	if got != "./Users ./srv/share ./home/a b" {
		t.Fatalf("exclusions = %q", got)
	}
}

// TestCheck: a host root with a writable /tmp or a reachable runtime socket is refused.
func TestCheck(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"tmp", "run", "dev/shm", "var/tmp", "proc"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := agent.Check(root, false); !errors.Is(err, agent.ErrUnsafe) || !strings.Contains(err.Error(), "/tmp is writable") {
		t.Fatalf("writable root: %v", err)
	}
	ro := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ro, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(ro, "run", "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix sockets not available:", err)
	}
	defer func() { _ = ln.Close() }()
	if err := os.Chmod(filepath.Join(ro, "run"), 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(filepath.Join(ro, "run"), 0o755) }()
	if _, err := agent.Check(ro, false); !errors.Is(err, agent.ErrUnsafe) || !strings.Contains(err.Error(), "docker.sock accepts connections") {
		t.Fatalf("socket: %v", err)
	}
	if _, err := agent.Check(ro, true); err != nil {
		t.Fatalf("privileged mode refused its socket: %v", err)
	}
}

func TestHostIPs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "proc/1/net")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		// eth0 10.0.0.0/24 with the default route, docker0 172.17.0.0/16.
		"route": "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
			"eth0\t00000000\t0100000A\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" +
			"eth0\t0000000A\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n" +
			"docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n",
		"fib_trie": "Main:\n  +-- 0.0.0.0/0 3 0 5\n     |-- 10.0.0.5\n        /32 host LOCAL\n     |-- 172.17.0.1\n        /32 host LOCAL\n" +
			"     |-- 127.0.0.1\n        /32 host LOCAL\n",
		"if_inet6": "2a050d18000000000000000000000005 02 40 00 80 eth0\nfe800000000000000000000000000001 02 40 20 80 eth0\n" +
			"2a050d180000000000000000000000ff 03 40 00 80 docker0\n",
	}
	for n, v := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(agent.HostIPs(root), " "); got != "10.0.0.5 2a05:d18::5" {
		t.Fatalf("ips = %q", got)
	}
	// Compute Engine: a /32 address and only a route to the gateway.
	gce := map[string]string{
		"route": "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
			"ens4\t00000000\t0100840A\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
			"ens4\t0100840A\t00000000\t0005\t0\t0\t100\tFFFFFFFF\t0\t0\t0\n" +
			"docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n",
		"fib_trie": "Main:\n     |-- 10.132.0.7\n        /32 host LOCAL\n     |-- 172.17.0.1\n        /32 host LOCAL\n",
		"if_inet6": "",
	}
	for n, v := range gce {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(agent.HostIPs(root), " "); got != "10.132.0.7" {
		t.Fatalf("gce ips = %q", got)
	}
}

func TestGCEIdentity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Metadata-Flavor") != "Google" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(map[string]string{"/instance/id": "4120938493021", "/project/project-id": "proj-1"}[r.URL.Path]))
	}))
	defer srv.Close()
	agent.SetGCEMetadata(srv.URL + "/")
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sys/class/dmi/id"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sys/class/dmi/id/product_name"), []byte("Google Compute Engine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var r agentapi.Report
	if err := (agent.HostIdentity{Root: root}).Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Host.CloudProvider != "gcp" || r.Host.InstanceID != "4120938493021" || r.Host.CloudAccount != "proj-1" {
		t.Fatalf("host = %+v", r.Host)
	}
}
