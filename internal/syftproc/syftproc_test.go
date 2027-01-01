package syftproc

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/tarball"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

func put(t *testing.T, root, name string, data []byte) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func debian(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	put(t, root, "etc/os-release", []byte("ID=debian\nVERSION_ID=\"13\"\n"))
	put(t, root, "var/lib/dpkg/status", []byte("Package: openssl\nStatus: install ok installed\nVersion: 3.5.1-1\nArchitecture: amd64\n\n"))
	return root
}

func TestRun(t *testing.T) {
	r, err := Run(context.Background(), Request{Source: SourceDir, Target: debian(t), Parallelism: 1}, Limits{Disk: 64 << 20, Timeout: time.Minute}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if r.OSName != "debian" || r.OSVersion != "13" || len(r.Packages) != 1 || r.Packages[0].Name != "openssl" || r.Packages[0].Kind != agentapi.KindOSPackage {
		t.Errorf("result = %+v", r)
	}
}

// TestMemoryBomb: a small file that takes gigabytes once parsed ends the scan, not the caller.
func TestMemoryBomb(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the limits are only for Linux")
	}
	root := debian(t)
	put(t, root, "srv/vendor/composer/installed.json", []byte(`{"packages":[{}`+strings.Repeat(",{}", 4_000_000)+`]}`))
	_, err := Run(context.Background(), Request{Source: SourceDir, Target: root, Parallelism: 1}, Limits{Memory: minMemory, Timeout: 2 * time.Minute}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "MiB of memory") {
		t.Errorf("err = %v", err)
	}
}

// TestBlockedRead: a FIFO that Syft opens ends with the timeout.
func TestBlockedRead(t *testing.T) {
	target := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(target, "index.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := Run(context.Background(), Request{Source: SourceOCIDir, Target: target, MaxUncompressed: 1}, Limits{Timeout: 2 * time.Second}, t.TempDir())
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 20*time.Second {
		t.Errorf("err = %v after %s", err, time.Since(start))
	}
}

// TestNestedArchives: archives inside archives, which Syft extracts, stay within the disk limit.
func TestNestedArchives(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the limits are only for Linux")
	}
	pack := func(name string, r io.Reader) []byte {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(f, r); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		return buf.Bytes()
	}
	jar := pack("inner.jar", io.LimitReader(zeros{}, 600<<20))
	root := debian(t)
	put(t, root, "srv/app.jar", pack("middle.jar", bytes.NewReader(jar)))
	_, err := Run(context.Background(), Request{Source: SourceDir, Target: root, Parallelism: 1}, Limits{Disk: 20 << 20, Timeout: 2 * time.Minute}, t.TempDir())
	var full errDisk
	if !errors.As(err, &full) {
		t.Errorf("err = %v", err)
	}
}

func TestTrimKeepsSystemPackages(t *testing.T) {
	var r Result
	for range agentapi.MaxPackages + 10 {
		r.Packages = append(r.Packages, Found{Package: agentapi.Package{Ecosystem: "composer", Name: "x", Version: "1", Kind: agentapi.KindLibrary}, Rank: agentapi.Rank(agentapi.KindLibrary)})
	}
	r.Packages = append(r.Packages, Found{Package: agentapi.Package{Ecosystem: "deb", Name: "openssl", Version: "3", Kind: agentapi.KindOSPackage}})
	r.trim()
	if len(r.Packages) != agentapi.MaxPackages || r.Packages[0].Name != "openssl" || r.Dropped != 11 {
		t.Errorf("kept %d, dropped %d, first %+v", len(r.Packages), r.Dropped, r.Packages[0])
	}
}

// TestUncompressedLimit: a small layer of zeros that expands past the budget is refused before
// it reaches the catalogers.
func TestUncompressedLimit(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	const size = 4 << 20
	if err := tw.WriteHeader(&tar.Header{Name: "zeros", Mode: 0o644, Size: size}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(tw, zeros{}, size); err != nil {
		t.Fatal(err)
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
	dir := t.TempDir()
	lp, err := layout.Write(dir, empty.Index)
	if err != nil {
		t.Fatal(err)
	}
	if err := lp.AppendImage(img); err != nil {
		t.Fatal(err)
	}
	var tl ErrTooLarge
	if err := CheckUncompressed(context.Background(), dir, 1<<20); !errors.As(err, &tl) {
		t.Fatalf("over the limit: %v", err)
	}
	if err := CheckUncompressed(context.Background(), dir, 8<<20); err != nil {
		t.Fatalf("under the limit: %v", err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
