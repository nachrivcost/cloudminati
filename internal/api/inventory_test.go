package api

import (
	"context"
	"testing"
)

func TestResourceInventory(t *testing.T) {
	ta := newTestAPI(t)
	user := ta.login(t, "user@example.com")
	admin := ta.login(t, "admin@example.com")
	var prod accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111111111111", "name": "prod"}, &prod)
	ctx := context.Background()
	id := func(sql string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := ta.api.Pool.QueryRow(ctx, sql+" RETURNING id", args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	fn := id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash)
		VALUES ($1, 'aws', 'aws.lambda.function', 'serverless_function', 'fn', 'eu-west-1', 'eu-west-1', 'c', '\x00')`, prod.ID)
	img := id("INSERT INTO images (digest, registry, repository, scan_status, os_name, os_version) VALUES ('sha256:aa', 'docker.io', 'acme/api', 'scanned', 'debian', '12')")
	inv := id("INSERT INTO inventories (image_id, source, collected_at) VALUES ($1, 'registry', now())", img)
	pkg := id("INSERT INTO software_packages (ecosystem, name, name_display) VALUES ('deb', 'openssl', 'openssl')")
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO inventory_items (inventory_id, package_id, kind, version_raw) VALUES ($1, $2, 'os_package', '3.0.13-1')", []any{inv, pkg}},
		{"INSERT INTO resource_images (resource_id, image_id) VALUES ($1, $2)", []any{fn, img}},
		{"INSERT INTO resource_inventory_status (resource_id, status) VALUES ($1, 'ok')", []any{fn}},
	} {
		if _, err := ta.api.Pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	var got inventoryJSON
	if code := user.do("GET", "/api/resources/"+itoa(fn)+"/inventory", nil, &got); code != 200 {
		t.Fatalf("inventory: %d", code)
	}
	if got.Status == nil || got.Status.Status != "ok" || len(got.Images) != 1 || got.Images[0].Reference != "docker.io/acme/api@sha256:aa" ||
		got.Images[0].Via != "serverless" || len(got.Items) != 1 || got.Items[0].Package != "openssl" || got.Items[0].ImageID == nil {
		t.Errorf("inventory = %+v", got)
	}
	if code := user.do("GET", "/api/resources/999999/inventory", nil, nil); code != 404 {
		t.Errorf("missing resource: %d", code)
	}
}
