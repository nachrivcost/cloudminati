package scanner

import (
	"context"
	"os"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

// TestLiveScan scans real public images with Syft. It downloads them, so it only runs with
// CLOUDMINATI_SCAN_LIVE=1.
func TestLiveScan(t *testing.T) {
	if os.Getenv("CLOUDMINATI_SCAN_LIVE") == "" {
		t.Skip("set CLOUDMINATI_SCAN_LIVE=1 to download and scan public images")
	}
	s, _, pool := setup(t)
	s.engine = New(pool, nil, DefaultConfig(), s.log).engine
	ctx := context.Background()
	for _, c := range []struct{ tag, product string }{
		{"docker.io/library/php:8.3-cli", "php"},
		{"docker.io/library/python:3.12-slim", "python"},
	} {
		tag, err := name.ParseReference(c.tag)
		if err != nil {
			t.Fatal(err)
		}
		desc, err := remote.Head(tag)
		if err != nil {
			t.Fatal(err)
		}
		ref, err := ParseRef(tag.Context().Name() + "@" + desc.Digest.String())
		if err != nil {
			t.Fatal(err)
		}
		id, err := s.Request(ctx, ref, c.tag)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Scan(ctx, id, true); err != nil {
			t.Fatal(err)
		}
		var status, osName string
		var reason *string
		_ = pool.QueryRow(ctx, "SELECT scan_status, coalesce(os_name, ''), scan_reason FROM images WHERE id = $1", id).Scan(&status, &osName, &reason)
		var runtime string
		_ = pool.QueryRow(ctx, `SELECT i.version_raw FROM inventory_items i JOIN inventories v ON v.id = i.inventory_id
			JOIN software_packages p ON p.id = i.package_id WHERE v.image_id = $1 AND i.kind = 'runtime' AND p.name = $2`, id, c.product).Scan(&runtime)
		var items int
		_ = pool.QueryRow(ctx, "SELECT count(*) FROM inventory_items i JOIN inventories v ON v.id = i.inventory_id WHERE v.image_id = $1", id).Scan(&items)
		t.Logf("%s: %s %s, %s %s, %d items", c.tag, status, osName, c.product, runtime, items)
		if status != StatusScanned || osName == "" || runtime == "" || items < 50 {
			t.Errorf("%s: status %s (%q), runtime %q, %d items", c.tag, status, *reason, runtime, items)
		}
	}
}
