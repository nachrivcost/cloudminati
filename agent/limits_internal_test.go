package agent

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
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

const digest = "@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// TestListSkipsOddItems: one object that Go cannot decode does not hide the others.
func TestListSkipsOddItems(t *testing.T) {
	items := make([]string, 0, 3)
	for _, d := range []string{"2027-03-01T00:00:00Z", "2016-12-31T23:59:60Z", "2027-04-01T00:00:00Z"} {
		items = append(items, fmt.Sprintf(`{"metadata":{"name":"c"},"status":{"notAfter":%q}}`, d))
	}
	n := 0
	_, err := decodeList(strings.NewReader(`{"items":[`+strings.Join(items, ",")+`]}`), func(cmCertificate) { n++ })
	if err != nil || n != 2 {
		t.Errorf("%d items, %v", n, err)
	}
	if _, err := decodeList(strings.NewReader(`{"items":[`+items[0]), func(cmCertificate) {}); err == nil {
		t.Error("a cut list is not an error")
	}
}

func TestCertManagerNames(t *testing.T) {
	var cm cmCertificate
	cm.Spec.DNSNames = []string{strings.Repeat("a", 1<<20), "ok.example.com"}
	if c := fromCertManager(cm); len(c.SANs) != 1 || c.SANs[0] != "ok.example.com" {
		t.Errorf("%d names", len(c.SANs))
	}
}

func TestImageRefLimits(t *testing.T) {
	if _, _, ok := imageRef("docker.io/library/nginx"+digest, "nginx:1.27"); !ok {
		t.Error("a normal image is left out")
	}
	for _, bad := range [][2]string{{"r.example.com/" + strings.Repeat("a/", 600) + "x" + digest, "x"}, {"docker.io/library/nginx" + digest, "nginx:" + strings.Repeat("t", 300)}} {
		if _, _, ok := imageRef(bad[0], bad[1]); ok {
			t.Errorf("%.40s %.20s accepted", bad[0], bad[1])
		}
	}
}

// TestPullSecretLimits: the pods of one user cannot take the time or the memory of the others.
func TestPullSecretLimits(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		time.Sleep(20 * time.Millisecond)
		_, _ = io.WriteString(w, `{"type":"Opaque"}`)
	}))
	defer srv.Close()
	tok := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tok, []byte("t"), 0o600); err != nil {
		t.Fatal(err)
	}
	k := &KubeCluster{API: srv.URL, TokenFile: tok, client: srv.Client()}
	pulls := imagePulls{}
	var ws []agentapi.Workload
	for i := range 50 {
		img := fmt.Sprintf("r.example.com/a%d", i) + digest
		pulls.add(img, "ns", []string{fmt.Sprintf("s%d", i)}, "linux/amd64")
		ws = append(ws, agentapi.Workload{Namespace: "ns", Kind: "Pod", Name: "p", Containers: []agentapi.PodContainer{{Name: "c", Image: img}}})
	}
	s := &PullSecretScans{Budget: 100 * time.Millisecond, Log: slog.New(slog.DiscardHandler)}
	if out := s.scan(context.Background(), k, ws, pulls); len(out) != 0 || asked > 10 {
		t.Errorf("%d secrets read past the budget", asked)
	}

	cache := &credCache{creds: map[[2]string][]registryCred{}}
	for i := range 2000 {
		cache.put([2]string{"ns", fmt.Sprint(i)}, []registryCred{{path: strings.Repeat("p", maxAuth-1000)}})
		if cache.size > maxHeldCreds {
			t.Fatalf("%d bytes of credentials", cache.size)
		}
	}
	many := &credCache{creds: map[[2]string][]registryCred{{"ns", "s"}: make([]registryCred, 0, 100)}}
	for range 100 {
		many.creds[[2]string{"ns", "s"}] = append(many.creds[[2]string{"ns", "s"}], registryCred{host: "r.example.com"})
	}
	ref, err := name.NewDigest("r.example.com/a" + digest)
	if err != nil {
		t.Fatal(err)
	}
	p := &imagePull{secrets: map[[2]string]bool{{"ns", "s"}: true}}
	if got := s.credentials(context.Background(), k, p, ref, many); len(got) != maxImageCreds {
		t.Errorf("%d credentials to try", len(got))
	}
}

// TestHostCertificateReadOnce: links to one file cost one read.
func TestHostCertificateReadOnce(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "srv"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "srv/a.pem"), []byte("-----BEGIN"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.pem", filepath.Join(root, "srv/b.pem")); err != nil {
		t.Fatal(err)
	}
	ds, err := os.ReadDir(filepath.Join(root, "srv"))
	if err != nil {
		t.Fatal(err)
	}
	read := &certCache{files: map[fileID]*agentapi.Certificate{}}
	for _, d := range ds {
		readHostCert(root, "/srv/"+d.Name(), d, nil, read)
	}
	if len(read.files) != 1 {
		t.Errorf("%d files read, want 1", len(read.files))
	}
}

func TestCloudLocalAddresses(t *testing.T) {
	_, err := (&http.Client{Transport: RegistryTransport(true)}).Get("http://[fd00:ec2::254]/latest/meta-data/") //nolint:bodyclose // it never connects
	if err == nil || !strings.Contains(err.Error(), "not a registry address") {
		t.Errorf("metadata address: %v", err)
	}
}

func TestMailboxOwner(t *testing.T) {
	if m := accountBucket.FindStringSubmatch("cloudminati-agents-123456789012"); m == nil || m[1] != "123456789012" {
		t.Errorf("owner = %v", m)
	}
	if accountBucket.MatchString("my-bucket-123456789012") {
		t.Error("a bucket with another name has no known owner")
	}
}
