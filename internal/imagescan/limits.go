package imagescan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
)

const (
	// maxManifest is the size every registry must accept (OCI distribution spec); the client allows 100 MiB.
	maxManifest = 4 << 20
	// maxElements bounds the values of a manifest or configuration: an empty object takes three bytes
	// of JSON and over a hundred of memory.
	maxElements = 50_000
)

// Limited bounds the manifests a registry answers, after decompression, before the client parses them.
func Limited(rt http.RoundTripper) http.RoundTripper { return limitedTransport{rt} }

type limitedTransport struct{ next http.RoundTripper }

func (t limitedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if err != nil || resp.StatusCode != http.StatusOK || r.Method != http.MethodGet || !isManifest(r) {
		return resp, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxManifest+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxManifest {
		return nil, fmt.Errorf("the image manifest is over %d MiB", maxManifest>>20)
	}
	if err := checkElements(b); err != nil {
		return nil, fmt.Errorf("image manifest: %w", err)
	}
	resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	return resp, nil
}

// ErrStalled is a registry that stops sending, or sends too slowly to be a slow link.
var ErrStalled = errors.New("the registry stopped sending the image")

// A response must bring stallBytes every stallTime, and its headers in the first one.
var stallTime = time.Minute

const stallBytes = 256 << 10

// Unstalled cuts the downloads that do not advance, which would hold a scan until its time limit.
func Unstalled(rt http.RoundTripper) http.RoundTripper { return unstalled{rt} }

type unstalled struct{ next http.RoundTripper }

func (t unstalled) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(r.Context())
	timer := time.AfterFunc(stallTime, func() { cancel(ErrStalled) })
	b := &stallBody{ctx: ctx, timer: timer, cancel: cancel}
	resp, err := t.next.RoundTrip(r.WithContext(ctx))
	if err != nil {
		timer.Stop()
		err = b.cause(err)
		cancel(nil)
		return nil, err
	}
	b.ReadCloser, resp.Body = resp.Body, b
	return resp, nil
}

type stallBody struct {
	io.ReadCloser
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
	n      int
}

func (b *stallBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.n += n; b.n >= stallBytes {
		b.n = 0
		b.timer.Reset(stallTime)
	}
	if err != nil && err != io.EOF {
		err = b.cause(err)
	}
	return n, err
}

func (b *stallBody) Close() error {
	b.timer.Stop()
	err := b.ReadCloser.Close()
	b.cancel(nil)
	return err
}

func (b *stallBody) cause(err error) error {
	if errors.Is(context.Cause(b.ctx), ErrStalled) {
		return ErrStalled
	}
	return err
}

// HTTPSOnly refuses plain HTTP, which the registry client tries for private addresses whose HTTPS
// port does not answer: a credential must not travel in the clear. hint says how to allow it.
func HTTPSOnly(rt http.RoundTripper, hint string) http.RoundTripper { return httpsOnly{rt, hint} }

type httpsOnly struct {
	next http.RoundTripper
	hint string
}

func (h httpsOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, fmt.Errorf("the registry %s does not answer over HTTPS (%s)", r.URL.Host, h.hint)
	}
	return h.next.RoundTrip(r)
}

// isManifest looks at the request that started the redirects, if any.
func isManifest(r *http.Request) bool {
	for r.Response != nil && r.Response.Request != nil {
		r = r.Response.Request
	}
	return path.Base(path.Dir(r.URL.Path)) == "manifests"
}

// checkElements counts the values of a JSON document without decoding it.
func checkElements(b []byte) error {
	n, quoted := 0, false
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && (c == ',' || c == '{' || c == '['):
			if n++; n > maxElements {
				return errors.New("too many elements")
			}
		}
	}
	return nil
}

// ConfigFile parses the configuration of an image whose sizes CompressedSize accepted.
func ConfigFile(img v1.Image) (*v1.ConfigFile, error) {
	raw, err := img.RawConfigFile()
	if err != nil {
		return nil, err
	}
	if err := checkElements(raw); err != nil {
		return nil, fmt.Errorf("image configuration: %w", err)
	}
	return img.ConfigFile()
}
