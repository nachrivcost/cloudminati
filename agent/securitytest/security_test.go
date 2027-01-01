// Package securitytest runs the agent image in Docker to check that it cannot change the host, leak secrets or listen.
// It needs CLOUDMINATI_AGENT_IMAGE, an agent image built with BuildKit, and Docker 28 or later.
package securitytest

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// run is the documented run command, without the host root and the image.
var run = []string{"run", "--rm", "--uts", "host", "--read-only", "--tmpfs", "/tmp", "--cap-drop", "ALL",
	"--cap-add", "DAC_READ_SEARCH", "--security-opt", "no-new-privileges", "--security-opt", "label=disable"}

const hostRoot = "/:/host:ro"

func agentImage(t *testing.T) string {
	t.Helper()
	img := os.Getenv("CLOUDMINATI_AGENT_IMAGE")
	if img == "" {
		t.Skip("CLOUDMINATI_AGENT_IMAGE is not set")
	}
	return img
}

func docker(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out, errb bytes.Buffer
	cmd := exec.Command("docker", args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		return out.String() + errb.String(), err
	}
	return out.String(), nil
}

func must(t *testing.T, args ...string) string {
	t.Helper()
	out, err := docker(t, args...)
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

var (
	probeOnce sync.Once
	probeImg  string
	probeErr  error
)

// probeImage puts the probe on top of the agent image with the agent's file capability.
func probeImage(t *testing.T) string {
	t.Helper()
	agent := agentImage(t)
	probeOnce.Do(func() {
		dir := t.TempDir()
		arch := strings.TrimSpace(must(t, "version", "--format", "{{.Server.Arch}}"))
		build := exec.Command("go", "build", "-trimpath", "-o", filepath.Join(dir, "probe"), "./probe")
		build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
		if out, err := build.CombinedOutput(); err != nil {
			probeErr = &buildError{string(out), err}
			return
		}
		df := `ARG AGENT
FROM golang:1.27.4-trixie AS caps
COPY probe /probe
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends libcap2-bin >/dev/null && setcap cap_dac_read_search+p /probe
FROM ${AGENT}
COPY --from=caps /probe /probe
ENTRYPOINT ["/probe"]
`
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(df), 0o600); err != nil {
			probeErr = err
			return
		}
		probeImg = "cloudminati-agent-probe:test"
		if out, err := docker(t, "build", "-q", "--build-arg", "AGENT="+agent, "-t", probeImg, dir); err != nil {
			probeErr = &buildError{out, err}
		}
	})
	if probeErr != nil {
		t.Fatal(probeErr)
	}
	return probeImg
}

type buildError struct {
	out string
	err error
}

func (e *buildError) Error() string { return e.err.Error() + "\n" + e.out }

type result struct {
	Op, Path, Err string
	OK            bool
}

func probe(t *testing.T, args ...string) []result {
	t.Helper()
	out := must(t, append(append(append([]string{}, run...), args...), probeImage(t))...)
	var rs []result
	if err := json.Unmarshal([]byte(out), &rs); err != nil {
		t.Fatalf("probe output: %v\n%s", err, out)
	}
	return rs
}

func granted(rs []result) []string {
	var ok []string
	for _, r := range rs {
		if r.OK {
			ok = append(ok, r.Op+" "+r.Path)
		}
	}
	return ok
}

// TestHostUnchangeable: run as documented, nothing of the host, its containers or its
// images can be created, opened for writing, re-owned or reached through a runtime socket.
func TestHostUnchangeable(t *testing.T) {
	rs := probe(t, "-v", hostRoot)
	if ok := granted(rs); len(ok) > 0 {
		t.Errorf("the agent's user could change the host:\n%s", strings.Join(ok, "\n"))
	}
	ops := map[string]int{}
	for _, r := range rs {
		ops[r.Op]++
	}
	// An empty run would pass: the host must at least have its usual directories and files.
	if ops["create"] < 8 || ops["open-write"] < 3 || ops["chown"] < 2 {
		t.Errorf("too few attempts, is / the host? %v", ops)
	}
	t.Logf("%d attempts refused: %v", len(rs), ops)

	// Regressions the battery must catch.
	t.Run("writable submount", func(t *testing.T) {
		// What Docker before 25 or a kernel before 5.12 does with /tmp.
		if ok := granted(probe(t, "-v", hostRoot, "-v", "/tmp:/host/tmp")); !contains(ok, "create /tmp") {
			t.Errorf("a writable /host/tmp went unnoticed: %v", ok)
		}
	})
	t.Run("root user", func(t *testing.T) {
		rs := probe(t, "--user", "0:0", "-v", hostRoot)
		sock := false
		for _, r := range rs {
			sock = sock || r.Op == "connect"
		}
		if !sock {
			t.Skip("no runtime socket on this host")
		}
		if ok := granted(rs); !hasOp(ok, "connect") {
			t.Errorf("root reached no runtime socket: %v", ok)
		}
	})
	t.Run("agent refuses", func(t *testing.T) {
		// The agent's own start check fails closed before collecting anything.
		tok := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(tok, []byte("coa_test"), 0o644); err != nil { //nolint:gosec // read by UID 65532 in the container
			t.Fatal(err)
		}
		out, err := docker(t, append(append([]string{}, run...), "-v", hostRoot, "-v", "/tmp:/host/tmp",
			"-v", tok+":/run/token:ro", "-e", "CLOUDMINATI_AGENT_TOKEN_FILE=/run/token",
			"-e", "CLOUDMINATI_INGEST_URL=https://127.0.0.1:9", "-e", "CLOUDMINATI_START_DELAY=0s", agentImage(t), "--once")...)
		if err == nil || !strings.Contains(out, "unsafe container") || !strings.Contains(out, "/tmp is writable") {
			t.Errorf("the agent ran with a writable /host/tmp: %v\n%s", err, out)
		}
	})
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func hasOp(xs []string, op string) bool {
	for _, x := range xs {
		if strings.HasPrefix(x, op+" ") {
			return true
		}
	}
	return false
}

func canary(t *testing.T) string {
	t.Helper()
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "cmcanary" + hex.EncodeToString(b)
}

// fixture builds the canary host and returns its image and canary.
func fixture(t *testing.T) (string, string) {
	t.Helper()
	agentImage(t)
	c := canary(t)
	img := "cloudminati-canary-host:test"
	must(t, "build", "-q", "--build-arg", "CANARY="+c, "-t", img, "testdata/canary")
	return img, c
}

// TestNoSecretsInReport, for the host agent: secrets in the places an inventory reads
// (package metadata) and next to them (.env, credentials, keys) never reach the report or the log.
func TestNoSecretsInReport(t *testing.T) {
	img, c := fixture(t)
	out := must(t, append(append([]string{}, run...), "--mount", "type=image,source="+img+",target=/host",
		agentImage(t), "--dry-run")...)
	// The packages next to the secrets must be in the report, or their absence proves nothing.
	for _, want := range []string{`"leftpad-canary"`, `"canarypkg"`, `"os_name": "debian"`, `"/etc/haproxy/certs/shop.pem"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %s: the fixture was not read", want)
		}
	}
	if n := strings.Count(out, c); n > 0 {
		i := strings.Index(out, c)
		t.Errorf("the canary appears %d times in the report or log, first near: %q", n, out[max(0, i-200):min(len(out), i+50)])
	}
}

// TestNoListeningPort: while it waits to resend, the running agent listens on nothing.
func TestNoListeningPort(t *testing.T) {
	img, _ := fixture(t)
	tok := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tok, []byte("coa_test"), 0o644); err != nil { //nolint:gosec // read by UID 65532 in the container
		t.Fatal(err)
	}
	args := append([]string{}, run...)
	args[1] = "-d" // replaces --rm: the container is removed below
	id := strings.TrimSpace(must(t, append(args, "--mount", "type=image,source="+img+",target=/host",
		"-v", tok+":/run/token:ro", "-e", "CLOUDMINATI_AGENT_TOKEN_FILE=/run/token",
		"-e", "CLOUDMINATI_INGEST_URL=https://127.0.0.1:9", "-e", "CLOUDMINATI_START_DELAY=0s", agentImage(t))...))
	t.Cleanup(func() { _, _ = docker(t, "rm", "-f", id) })
	deadline := time.Now().Add(2 * time.Minute)
	for {
		b, _ := exec.Command("docker", "logs", id).CombinedOutput() // the agent logs to stderr
		logs := string(b)
		if strings.Contains(logs, "report failed; retrying") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the agent never tried to send:\n%s", logs)
		}
		time.Sleep(2 * time.Second)
	}
	if state := strings.TrimSpace(must(t, "inspect", "-f", "{{.State.Running}}", id)); state != "true" {
		t.Fatalf("the agent stopped: %s", state)
	}
	if l := listeners(t, id); len(l) > 0 {
		t.Errorf("the agent's container listens:\n%s", strings.Join(l, "\n"))
	}
	t.Run("listener", func(t *testing.T) {
		// The check must see a container that does listen.
		nc := strings.TrimSpace(must(t, "run", "-d", "busybox:1.37.0", "nc", "-lk", "-p", "8080"))
		t.Cleanup(func() { _, _ = docker(t, "rm", "-f", nc) })
		if l := listeners(t, nc); len(l) == 0 {
			t.Error("a listening container went unnoticed")
		}
	})
}

// listeners are the listening sockets in the network namespace of a container.
func listeners(t *testing.T, id string) []string {
	t.Helper()
	out := must(t, "run", "--rm", "--network", "container:"+id, "busybox:1.37.0", "netstat", "-ltnuw")
	var l []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && (strings.HasPrefix(f[0], "tcp") || strings.HasPrefix(f[0], "udp") || strings.HasPrefix(f[0], "raw")) {
			l = append(l, line)
		}
	}
	return l
}

// TestChartOpensNoPort, for clusters: the chart renders no port, Service or host network.
func TestChartOpensNoPort(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	chart := filepath.Join("..", "..", "deploy", "helm", "cloudminati-agent")
	for _, set := range [][]string{
		{"--set", "ingest.url=https://agents.example", "--set", "token.value=coa_x"},
		{"--set", "transport=bucket", "--set", "bucket.name=gs://b"},
	} {
		out, err := exec.Command("helm", append([]string{"template", "t", chart}, set...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("helm template %v: %v\n%s", set, err, out)
		}
		for _, bad := range []string{"containerPort", "hostPort", "hostNetwork: true", "kind: Service\n", "kind: Ingress", "nodePort"} {
			if strings.Contains(string(out), bad) {
				t.Errorf("helm template %v renders %q", set, strings.TrimSpace(bad))
			}
		}
	}
}
