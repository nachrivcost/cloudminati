package scanner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/anchore/syft/syft/file"
	"github.com/anchore/syft/syft/pkg"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/registries"
	"github.com/nachrivcost/cloudminati/internal/syftmap"
	"github.com/nachrivcost/cloudminati/internal/syftproc"
)

func p(typ pkg.Type, name, ver string) pkg.Package {
	return pkg.Package{Type: typ, Name: name, Version: ver, Locations: file.NewLocationSet(file.NewLocation("/x/" + name))}
}

// found maps packages as the scan process does.
func found(ps ...pkg.Package) []syftproc.Found {
	var out []syftproc.Found
	for _, p := range ps {
		if m, ok := syftmap.Map(p); ok {
			out = append(out, syftproc.Found{Package: m, Display: p.Name})
		}
	}
	return out
}

func TestToItem(t *testing.T) {
	for _, c := range []struct {
		in        pkg.Package
		eco, name string
		kind      string
		norm      []int
	}{
		{p(pkg.DebPkg, "OpenSSL", "3.0.2-0ubuntu1.10"), "deb", "openssl", KindOSPackage, []int{3, 0, 2}},
		{p(pkg.RpmPkg, "openssl-libs", "1:3.5.9-1.el9_9"), "rpm", "openssl-libs", KindOSPackage, []int{3, 5, 9}},
		{p(pkg.ApkPkg, "musl", "1.2.5-r3"), "apk", "musl", KindOSPackage, []int{1, 2, 5}},
		{p(pkg.BinaryPkg, "php-cli", "8.3.37"), "php", "php", KindRuntime, []int{8, 3, 37}},
		{p(pkg.BinaryPkg, "libphp", "8.4.28"), "php", "php", KindRuntime, []int{8, 4, 28}},
		{p(pkg.BinaryPkg, "openjdk", "21.0.13+9-LTS"), "java", "java", KindRuntime, []int{21, 0, 13}},
		{p(pkg.BinaryPkg, "node", "22.23.5"), "nodejs", "nodejs", KindRuntime, []int{22, 23, 5}},
		{p(pkg.GoModulePkg, "stdlib", "go1.23.2"), "go", "go", KindRuntime, []int{1, 23, 2}},
		{p(pkg.GoModulePkg, "github.com/gin-gonic/gin", "v1.10.0"), "golang", "github.com/gin-gonic/gin", KindLibrary, []int{1, 10, 0}},
		{p(pkg.PhpComposerPkg, "symfony/http-kernel", "v6.4.15"), "composer", "symfony/http-kernel", KindLibrary, []int{6, 4, 15}},
		{p(pkg.JavaPkg, "spring-boot", "2.4.5"), "maven", "spring-boot", KindLibrary, []int{2, 4, 5}},
		{p(pkg.NpmPkg, "express", "4.21.2"), "npm", "express", KindLibrary, []int{4, 21, 2}},
		{p(pkg.PythonPkg, "Django_REST.framework", "3.15.2"), "pypi", "django-rest-framework", KindLibrary, []int{3, 15, 2}},
	} {
		var it Item
		var ok bool
		for _, f := range found(c.in) {
			it, ok = toItem(f)
		}
		if !ok || it.Ecosystem != c.eco || it.Name != c.name || it.Kind != c.kind || !slices.Equal(it.Norm, c.norm) || it.Location == "" {
			t.Errorf("%s %s: %+v %v", c.in.Type, c.in.Name, it, ok)
		}
	}
	for _, skip := range []pkg.Package{p(pkg.BinaryPkg, "opcache", "8.3.37"), p(pkg.GemPkg, "rails", "7.1"), p(pkg.NpmPkg, "x", "")} {
		if len(found(skip)) > 0 {
			t.Errorf("%s %s inventoried", skip.Type, skip.Name)
		}
	}
}

type fakeEngine struct {
	mu       sync.Mutex
	size     int64
	sizeErr  error
	catalogs int
	packages []syftproc.Found
	// platform is the image's own one; empty for a multi-platform index.
	platform  string
	cataloged []string
	// private registries answer 401 to anonymous pulls and to wrong users.
	private map[string]string
}

func (f *fakeEngine) Resolve(_ context.Context, ref Ref, platform string, auth registries.Auth) (resolved, error) {
	if user, ok := f.private[ref.Registry]; ok && auth.Username != user {
		return resolved{}, &transport.Error{StatusCode: http.StatusUnauthorized}
	}
	if f.platform != "" {
		platform = f.platform
	}
	return resolved{Ref: ref, Size: f.size, Platform: platform}, f.sizeErr
}
func (f *fakeEngine) Catalog(_ context.Context, _ Ref, platform string, _ registries.Auth) (catalog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.catalogs++
	f.cataloged = append(f.cataloged, platform)
	return catalog{OSName: "debian", OSVersion: "12", Packages: f.packages}, nil
}

func setup(t *testing.T) (*Service, *fakeEngine, *pgxpool.Pool) {
	t.Helper()
	pool := dbtest.Pool(t)
	jobs, err := queue.NewClient(pool, nil, queue.DefaultConfig(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeEngine{size: 100 << 20}
	s := New(pool, jobs, DefaultConfig(), slog.New(slog.DiscardHandler))
	s.engine = f
	return s, f, pool
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestOneScanPerDigest: 500 resources with the same image
// cause a single scan.
func TestOneScanPerDigest(t *testing.T) {
	s, f, pool := setup(t)
	ref, err := ParseRef("php@sha256:" + fmt.Sprintf("%064x", 1))
	if err != nil || ref.Registry != "index.docker.io" || ref.Repository != "library/php" {
		t.Fatalf("ref = %+v, %v", ref, err)
	}
	ctx := context.Background()
	var wg sync.WaitGroup
	ids := make([]int64, 500)
	errs := make([]error, 500)
	for i := range 500 {
		wg.Go(func() { ids[i], errs[i] = s.Request(ctx, ref, fmt.Sprintf("php:8.3-%d", i%3)) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil || ids[i] != ids[0] {
			t.Fatalf("request %d: id %d, %v", i, ids[i], err)
		}
	}
	if n := count(t, pool, "SELECT count(*) FROM images"); n != 1 {
		t.Errorf("%d images", n)
	}
	if n := count(t, pool, "SELECT count(*) FROM river_job WHERE kind = 'scan_image'"); n != 1 {
		t.Errorf("%d scan jobs", n)
	}
	if n := count(t, pool, "SELECT count(*) FROM image_refs"); n != 3 {
		t.Errorf("%d tags", n)
	}

	f.packages = found(p(pkg.DebPkg, "openssl", "3.0.11-1~deb12u2"), p(pkg.BinaryPkg, "php-cli", "8.3.37"),
		p(pkg.PhpComposerPkg, "symfony/http-kernel", "v6.4.15"), p(pkg.BinaryPkg, "opcache", "8.3.37"))
	for range 3 {
		if err := s.Scan(ctx, ids[0], false); err != nil {
			t.Fatal(err)
		}
	}
	if f.catalogs != 1 {
		t.Errorf("%d catalogs for one digest", f.catalogs)
	}
	var status, osName, scanner string
	_ = pool.QueryRow(ctx, "SELECT scan_status, os_name, scanner_version FROM images").Scan(&status, &osName, &scanner)
	if status != StatusScanned || osName != "debian" || scanner == "" {
		t.Errorf("image = %s %s %q", status, osName, scanner)
	}
	if n := count(t, pool, "SELECT count(*) FROM inventory_items i JOIN software_packages p ON p.id = i.package_id WHERE p.name = ANY('{openssl,php,symfony/http-kernel}')"); n != 3 {
		t.Errorf("%d items", n)
	}
	// Requesting a scanned image again queues nothing.
	if _, err := s.Request(ctx, ref, ""); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "SELECT count(*) FROM river_job WHERE kind = 'scan_image'"); n != 1 {
		t.Errorf("%d scan jobs after a scanned request", n)
	}
}

// TestLimits is the second "done" check: an image over the limit is scan_failed with a reason.
func TestLimits(t *testing.T) {
	s, f, pool := setup(t)
	ctx := context.Background()
	scan := func(digest int) (string, string) {
		t.Helper()
		ref, _ := ParseRef(fmt.Sprintf("ghcr.io/acme/app@sha256:%064x", digest))
		id, err := s.Request(ctx, ref, "")
		if err != nil {
			t.Fatal(err)
		}
		_ = s.Scan(ctx, id, false)
		var st string
		var reason *string
		_ = pool.QueryRow(ctx, "SELECT scan_status, scan_reason FROM images WHERE id = $1", id).Scan(&st, &reason)
		if reason == nil {
			return st, ""
		}
		return st, *reason
	}
	f.size = 5 << 30
	if st, reason := scan(1); st != StatusFailed || reason != "the image is 5.0 GiB compressed, over the 4.0 GiB limit" {
		t.Errorf("big image: %s %q", st, reason)
	}
	f.size = 3600 << 20
	if st, reason := scan(2); st != StatusFailed || reason == "" {
		t.Errorf("temporary space: %s %q", st, reason)
	}
	f.size, f.sizeErr = 0, &transport.Error{StatusCode: http.StatusUnauthorized}
	if st, _ := scan(3); st != StatusInaccessible {
		t.Errorf("denied: %s", st)
	}
	f.sizeErr = &transport.Error{StatusCode: http.StatusTooManyRequests}
	if st, _ := scan(4); st != StatusPending {
		t.Errorf("rate limited: %s", st)
	}
	if f.catalogs != 0 {
		t.Errorf("%d images downloaded", f.catalogs)
	}
	var r errRetry
	if err := classify(&transport.Error{StatusCode: 503}); !errors.As(err, &r) {
		t.Error("503 not retried")
	}
}

// TestRegistryAccess: each case gives the expected status and reason.
func TestRegistryAccess(t *testing.T) {
	s, f, pool := setup(t)
	f.private = map[string]string{"111111111111.dkr.ecr.eu-west-1.amazonaws.com": "AWS", "harbor.acme.com": "robot", "registry.gitlab.com": "deploy"}
	s.SetResolver(func(_ context.Context, host, _ string) (registries.Auth, error) {
		switch host {
		case "111111111111.dkr.ecr.eu-west-1.amazonaws.com":
			return registries.Auth{Username: "AWS", Password: "x", Source: "account"}, nil
		case "222222222222.dkr.ecr.eu-west-1.amazonaws.com":
			return registries.Auth{}, fmt.Errorf("%w: registry %s belongs to aws account 222222222222", registries.ErrNotLinked, host)
		case "harbor.acme.com":
			return registries.Auth{Username: "robot", Password: "x", Source: "credentials"}, nil
		case "registry.gitlab.com":
			return registries.Auth{Username: "wrong", Password: "x", Source: "credentials"}, nil
		}
		return registries.Auth{Source: "anonymous"}, nil
	})
	ctx := context.Background()
	for i, c := range []struct {
		ref, status, reason string
	}{
		{"111111111111.dkr.ecr.eu-west-1.amazonaws.com/api", StatusScanned, ""},
		{"222222222222.dkr.ecr.eu-west-1.amazonaws.com/api", StatusInaccessible, "account not linked: registry 222222222222.dkr.ecr.eu-west-1.amazonaws.com belongs to aws account 222222222222"},
		{"docker.io/library/nginx", StatusScanned, ""},
		{"harbor.acme.com/shop/web", StatusScanned, ""},
		{"quay.example.org/team/private", StatusScanned, ""},
		{"registry.gitlab.com/acme/app", StatusInaccessible, "the credentials configured for registry.gitlab.com do not give access to the image"},
	} {
		ref, err := ParseRef(fmt.Sprintf("%s@sha256:%064x", c.ref, i+10))
		if err != nil {
			t.Fatal(err)
		}
		id, err := s.Request(ctx, ref, "")
		if err != nil {
			t.Fatal(err)
		}
		_ = s.Scan(ctx, id, false)
		var st string
		var reason *string
		_ = pool.QueryRow(ctx, "SELECT scan_status, scan_reason FROM images WHERE id = $1", id).Scan(&st, &reason)
		got := ""
		if reason != nil {
			got = *reason
		}
		if st != c.status || got != c.reason {
			t.Errorf("%s: %s %q", c.ref, st, got)
		}
	}
	// A private third-party registry without credentials.
	f.private["quay.example.org"] = "someone"
	ref, _ := ParseRef(fmt.Sprintf("quay.example.org/team/other@sha256:%064x", 99))
	id, _ := s.Request(ctx, ref, "")
	_ = s.Scan(ctx, id, false)
	var reason string
	_ = pool.QueryRow(ctx, "SELECT scan_reason FROM images WHERE id = $1", id).Scan(&reason)
	if reason != "third-party private registry without credentials (quay.example.org)" {
		t.Errorf("private without credentials: %q", reason)
	}
}

// An arm64-only digest is cataloged for its own platform, not the configured default.
func TestSinglePlatformImage(t *testing.T) {
	s, f, _ := setup(t)
	ctx := context.Background()
	for i, own := range []string{"", "linux/arm64/v8"} {
		ref, err := ParseRef("ghcr.io/acme/api@sha256:" + fmt.Sprintf("%064x", 10+i))
		if err != nil {
			t.Fatal(err)
		}
		id, err := s.Request(ctx, ref, "")
		if err != nil {
			t.Fatal(err)
		}
		f.platform = own
		if err := s.Scan(ctx, id, false); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"linux/amd64", "linux/arm64/v8"}; !reflect.DeepEqual(f.cataloged, want) {
		t.Errorf("cataloged for %v, want %v", f.cataloged, want)
	}
}

func TestLimitPerPackage(t *testing.T) {
	var items []Item
	for i := range 5000 {
		items = append(items, Item{Ecosystem: "npm", Name: "x", Version: "1.0.0", Location: fmt.Sprint(i)})
	}
	items = append(items, Item{Ecosystem: "npm", Name: "x", Version: "9.9.9"}, Item{Ecosystem: "npm", Name: "y", Version: "1"})
	got := LimitPerPackage(items)
	if len(got) != maxPerPackage+1 || !slices.ContainsFunc(got, func(i Item) bool { return i.Version == "9.9.9" }) {
		t.Errorf("%d items kept, or the only 9.9.9 lost", len(got))
	}
}

// TestIndexCannotHideTheSize: the image measured is the image downloaded, also behind an index.
func TestIndexCannotHideTheSize(t *testing.T) {
	small, err := random.Image(100, 1)
	if err != nil {
		t.Fatal(err)
	}
	idx := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{Add: small, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: "amd64"}}})
	srv := httptest.NewServer(registry.New(registry.Logger(log.New(io.Discard, "", 0))))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	tag, _ := name.ParseReference(host + "/a/b:1")
	if err := remote.WriteIndex(tag, idx); err != nil {
		t.Fatal(err)
	}
	d, _ := idx.Digest()
	child, _ := small.Digest()
	e := syftEngine{transport: http.DefaultTransport, allowHTTP: true}
	ref := Ref{Registry: host, Repository: "a/b", Digest: d.String()}
	r, err := e.Resolve(context.Background(), ref, "linux/amd64", registries.Auth{})
	if err != nil || r.Ref.Digest != child.String() || r.Size == 0 {
		t.Errorf("resolved = %+v %v, want the digest of the child %s", r, err, child)
	}
	// Nothing goes over plain HTTP unless it is allowed.
	for _, auth := range []registries.Auth{{}, {Username: "u", Password: "p"}} {
		if _, err := (syftEngine{transport: http.DefaultTransport}).Resolve(context.Background(), ref, "linux/amd64", auth); err == nil || !strings.Contains(err.Error(), "HTTPS") {
			t.Errorf("over HTTP: %v", err)
		}
		if _, err := e.Resolve(context.Background(), ref, "linux/amd64", auth); err != nil {
			t.Errorf("allowed HTTP: %v", err)
		}
	}
}
