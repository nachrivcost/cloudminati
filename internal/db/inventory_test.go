package db_test

import (
	"context"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/dbtest"
)

// TestInventoryModel: the model exists and image_usages returns
// the uses of an image from its three origins.
func TestInventoryModel(t *testing.T) {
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
	exec("INSERT INTO normalized_types (id, label_es) VALUES ('vm', 'VM'), ('k8s_cluster', 'Cluster'), ('serverless_function', 'Función') ON CONFLICT DO NOTHING")
	acc := id("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'prod', 'pending')")
	res := func(typ, native string) int64 {
		return id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash)
			VALUES ($1, 'aws', 'x', $2, $3, 'eu-west-1', 'eu-west-1', 'c', '\x00')`, acc, typ, native)
	}
	host, cluster, fn := res("vm", "i-1"), res("k8s_cluster", "eks-1"), res("serverless_function", "fn-1")

	img := id("INSERT INTO images (digest, registry, repository) VALUES ('sha256:aa', 'docker.io', 'library/php')")
	exec("INSERT INTO image_refs (image_id, reference) VALUES ($1, 'php:8.3'), ($1, 'php:8.3-cli')", img)
	inv := id("INSERT INTO inventories (image_id, source, collected_at) VALUES ($1, 'registry', now())", img)
	pkg := id("INSERT INTO software_packages (ecosystem, name, name_display) VALUES ('php-composer', 'symfony/http-kernel', 'symfony/http-kernel')")
	exec("INSERT INTO inventory_items (inventory_id, package_id, kind, version_raw, version_norm) VALUES ($1, $2, 'library', 'v6.4.15', '{6,4,15}')", inv, pkg)

	exec("INSERT INTO docker_containers (host_resource_id, container_id, name, image_id, state, last_seen_at) VALUES ($1, 'c1', 'web', $2, 'running', now())", host, img)
	w := id("INSERT INTO k8s_workloads (cluster_resource_id, namespace, kind, name, last_seen_at) VALUES ($1, 'shop', 'Deployment', 'api', now())", cluster)
	exec("INSERT INTO workload_images (workload_id, container_name, image_id) VALUES ($1, 'php', $2)", w, img)
	exec("INSERT INTO resource_images (resource_id, image_id) VALUES ($1, $2)", fn, img)

	rows, err := pool.Query(ctx, "SELECT via, resource_id, detail FROM image_usages WHERE image_id = $1 ORDER BY via", img)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for rows.Next() {
		var via, detail string
		var rid int64
		if err := rows.Scan(&via, &rid, &detail); err != nil {
			t.Fatal(err)
		}
		got[via] = rid
		if via == "workload" && detail != "shop/Deployment/api (php)" {
			t.Errorf("workload detail = %q", detail)
		}
	}
	if len(got) != 3 || got["container"] != host || got["workload"] != cluster || got["serverless"] != fn {
		t.Fatalf("usages = %v", got)
	}

	// One inventory per image, never both a host and an image.
	if _, err := pool.Exec(ctx, "INSERT INTO inventories (image_id, source, collected_at) VALUES ($1, 'registry', now())", img); err == nil {
		t.Error("second inventory of the same image accepted")
	}
	if _, err := pool.Exec(ctx, "INSERT INTO inventories (host_resource_id, image_id, source, collected_at) VALUES ($1, $2, 'agent', now())", host, img); err == nil {
		t.Error("inventory of a host and an image accepted")
	}
	// A host inventory goes with its resource (retention).
	hinv := id("INSERT INTO inventories (host_resource_id, source, collected_at) VALUES ($1, 'agent', now())", host)
	exec("INSERT INTO inventory_items (inventory_id, package_id, kind, version_raw) VALUES ($1, $2, 'library', 'v6.4.15')", hinv, pkg)
	exec("DELETE FROM resources WHERE id = $1", host)
	var left int
	_ = pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM inventories WHERE id = $1) + (SELECT count(*) FROM docker_containers)", hinv).Scan(&left)
	if left != 0 {
		t.Errorf("%d host rows left after deleting the resource", left)
	}
	var usages int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM image_usages WHERE image_id = $1", img).Scan(&usages)
	if usages != 2 {
		t.Errorf("usages after deleting the host = %d", usages)
	}
}
