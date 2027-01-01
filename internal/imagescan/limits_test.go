package imagescan

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// TestHostileManifest: a registry cannot make the client take gigabytes for a manifest, neither by
// size, nor by element count, nor compressed, nor behind a redirect.
func TestHostileManifest(t *testing.T) {
	const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var body []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/manifests/") {
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		}
	})
	mux.HandleFunc("/elsewhere", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		_, _ = zw.Write(body)
		_ = zw.Close()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ref, err := name.ParseReference(strings.TrimPrefix(srv.URL, "http://") + "/x@" + digest)
	if err != nil {
		t.Fatal(err)
	}
	for want, b := range map[string][]byte{
		"is over 4 MiB":     bytes.Repeat([]byte(" "), 5<<20),
		"too many elements": []byte(`{"layers":[{}` + strings.Repeat(",{}", 100_000) + `]}`),
		"does not match":    []byte(`{"schemaVersion":2}`),
	} {
		body = b
		_, err := remote.Image(ref, remote.WithTransport(Limited(http.DefaultTransport)))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

// TestStalledDownload: a registry that stops, or drips, does not hold a scan until its limit.
func TestStalledDownload(t *testing.T) {
	old := stallTime
	stallTime = 200 * time.Millisecond
	defer func() { stallTime = old }()
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok" {
			_, _ = w.Write(make([]byte, 3*stallBytes))
			return
		}
		for r.URL.Path == "/drip" {
			if _, err := w.Write([]byte("x")); err != nil {
				return
			}
			_ = http.NewResponseController(w).Flush()
			time.Sleep(10 * time.Millisecond)
		}
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(stop)
	c := &http.Client{Transport: Unstalled(http.DefaultTransport)}
	for path, want := range map[string]error{"/ok": nil, "/drip": ErrStalled, "/mute": ErrStalled} {
		start := time.Now()
		resp, err := c.Get(srv.URL + path)
		if err == nil {
			_, err = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		if !errors.Is(err, want) || time.Since(start) > 5*time.Second {
			t.Errorf("%s: %v after %s", path, err, time.Since(start))
		}
	}
}

func TestLimitedLeavesBlobsAlone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, maxManifest+10)) }))
	defer srv.Close()
	resp, err := (&http.Client{Transport: Limited(http.DefaultTransport)}).Get(srv.URL + "/v2/x/manifests/blobs/sha256:a")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if n, err := io.Copy(io.Discard, resp.Body); err != nil || n != maxManifest+10 {
		t.Errorf("read %d, %v", n, err)
	}
}

func TestCheckElements(t *testing.T) {
	if err := checkElements([]byte(`{"a":"` + strings.Repeat(`,{[\",`, 60_000) + `"}`)); err != nil {
		t.Errorf("text counted as elements: %v", err)
	}
}
