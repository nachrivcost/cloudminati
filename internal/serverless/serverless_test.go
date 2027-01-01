package serverless_test

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/scanner"
	"github.com/nachrivcost/cloudminati/internal/serverless"
	"github.com/nachrivcost/cloudminati/providers/aws"
	"github.com/nachrivcost/cloudminati/providers/gcp"
)

const (
	digestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// TestRun: every serverless resource ends with an image inventory,
// "runtime only" or "not inventoried" with a reason.
func TestRun(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	id := func(sql string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, sql+" RETURNING id", args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO normalized_types (id, label_es) VALUES ('serverless_function', 'Función'), ('serverless_container', 'Contenedor') ON CONFLICT DO NOTHING")
	awsAcc := id("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'prod', 'pending')")
	gcpAcc := id("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('gcp', 'proj-1', 'proj', 'pending')")
	res := func(acc int64, prov, typ, norm, native, attrs, product, raw string, version []int) int64 {
		var p, r *string
		if raw != "" {
			r = &raw
		}
		if product != "" {
			p = &product
		}
		return id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector,
			content_hash, attributes, version_product, version_raw, version_ecosystem, version_precision, version_norm)
			VALUES ($1, $2, $3, $4, $5, 'eu-west-1', 'eu-west-1', 'c', '\x00', $6, $7, $8, $7, $9, $10)`,
			acc, prov, typ, norm, native, attrs, p, r, len(version), version)
	}
	ecr := "111111111111.dkr.ecr.eu-west-1.amazonaws.com/api@" + digestA
	imgFn := res(awsAcc, "aws", "aws.lambda.function", "serverless_function", "fn-img", `{"package_type": "Image", "image_uri": "`+ecr+`"}`, "", "", nil)
	imgFn2 := res(awsAcc, "aws", "aws.lambda.function", "serverless_function", "fn-img2", `{"package_type": "Image", "image_uri": "`+ecr+`"}`, "", "", nil)
	zipFn := res(awsAcc, "aws", "aws.lambda.function", "serverless_function", "fn-zip", `{"package_type": "Zip", "runtime": "python3.12"}`, "python", "python3.12", []int{3, 12})
	custom := res(awsAcc, "aws", "aws.lambda.function", "serverless_function", "fn-custom", `{"package_type": "Zip", "runtime": "provided.al2023"}`, "", "provided.al2023", nil)
	ar := "europe-west1-docker.pkg.dev/proj-1/repo/web@"
	run := res(gcpAcc, "gcp", "gcp.run.service", "serverless_container", "svc", `{"images": [
		{"revision": "web-001", "container": "web", "image": "europe-west1-docker.pkg.dev/proj-1/repo/web:1", "image_digest": "`+ar+digestA+`"},
		{"revision": "web-002", "container": "web", "image": "europe-west1-docker.pkg.dev/proj-1/repo/web:2", "image_digest": "`+ar+digestB+`"}]}`, "", "", nil)
	gen1 := res(gcpAcc, "gcp", "gcp.functions.gen1", "serverless_function", "f1", `{"runtime": "nodejs20"}`, "nodejs", "nodejs20", []int{20})

	exec("INSERT INTO clients (name) VALUES ('c')")
	proj := id("INSERT INTO projects (client_id, name) SELECT id, 'p' FROM clients LIMIT 1")
	exec("UPDATE cloud_accounts SET status = 'active', project_id = $1", proj)
	reg, err := provider.NewRegistry(aws.New(aws.Config{}), gcp.New(gcp.Config{}))
	if err != nil {
		t.Fatal(err)
	}
	svc := serverless.New(pool, reg, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.NewTextHandler(io.Discard, nil))))
	for _, acc := range []int64{awsAcc, gcpAcc} {
		if _, err := svc.Run(ctx, acc); err != nil {
			t.Fatal(err)
		}
	}
	status := func(rid int64) (string, string) {
		t.Helper()
		var st string
		var reason *string
		if err := pool.QueryRow(ctx, "SELECT status, reason FROM resource_inventory_status WHERE resource_id = $1", rid).Scan(&st, &reason); err != nil {
			t.Fatalf("status of %d: %v", rid, err)
		}
		if reason == nil {
			return st, ""
		}
		return st, *reason
	}
	for rid, want := range map[int64]string{imgFn: "pending_scan", imgFn2: "pending_scan", zipFn: "runtime_only", custom: "not_supported", run: "pending_scan", gen1: "runtime_only"} {
		if st, reason := status(rid); st != want || (want != "pending_scan" && reason == "") {
			t.Errorf("resource %d: %s %q, want %s with a reason", rid, st, reason, want)
		}
	}

	// Two Lambdas and a Cloud Run revision share one digest: one image row.
	var images, uses int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM images").Scan(&images); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM image_usages WHERE image_id = (SELECT id FROM images WHERE digest = $1)", digestA).Scan(&uses); err != nil {
		t.Fatal(err)
	}
	if images != 2 || uses != 3 {
		t.Errorf("images = %d, uses of A = %d; want 2 and 3", images, uses)
	}
	var tags int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM image_refs").Scan(&tags); err != nil || tags != 2 {
		t.Errorf("image_refs = %d (%v), want the two Cloud Run tags", tags, err)
	}

	// The runtime is searchable as an inventory item.
	var raw, loc string
	if err := pool.QueryRow(ctx, `SELECT ii.version_raw, ii.location FROM inventory_items ii JOIN inventories i ON i.id = ii.inventory_id
		JOIN software_packages p ON p.id = ii.package_id WHERE i.host_resource_id = $1 AND p.name = 'python' AND ii.kind = 'runtime'`, zipFn).Scan(&raw, &loc); err != nil {
		t.Fatal(err)
	}
	if raw != "3.12" || loc != "python3.12" {
		t.Errorf("runtime item = %q at %q", raw, loc)
	}

	// Scans move the status of every resource using the image: the worst image wins.
	exec("UPDATE images SET scan_status = 'scanned' WHERE digest = $1", digestA)
	exec("UPDATE images SET scan_status = 'inaccessible', scan_reason = 'account not linked' WHERE digest = $1", digestB)
	if err := scanner.RefreshStatus(ctx, pool, []int64{imgFn, imgFn2, run}); err != nil {
		t.Fatal(err)
	}
	if st, _ := status(imgFn); st != "ok" {
		t.Errorf("Lambda with a scanned image: %s", st)
	}
	if st, reason := status(run); st != "registry_inaccessible" || reason != "account not linked" {
		t.Errorf("Cloud Run with one inaccessible revision: %s %q", st, reason)
	}

	// A second run changes nothing; a deleted function loses its links and status.
	exec("UPDATE resources SET deleted_at = now() WHERE id = $1", imgFn2)
	if _, err := svc.Run(ctx, awsAcc); err != nil {
		t.Fatal(err)
	}
	if st, _ := status(imgFn); st != "ok" {
		t.Errorf("after a second run: %s", st)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM resource_images WHERE resource_id = $1)
		+ (SELECT count(*) FROM resource_inventory_status WHERE resource_id = $1)`, imgFn2).Scan(&left); err != nil || left != 0 {
		t.Errorf("deleted function keeps %d rows (%v)", left, err)
	}
	var runtimes int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM inventories WHERE source = 'runtime'").Scan(&runtimes); err != nil || runtimes != 2 {
		t.Errorf("runtime inventories = %d (%v), want 2", runtimes, err)
	}
}
