package search

import (
	"context"
	"slices"
	"testing"
	"time"
)

// TestSoftwareSearch: software and version filters with test images.
func TestSoftwareSearch(t *testing.T) {
	s, f := setup(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO normalized_types (id, label_es) VALUES ('k8s_cluster', 'Cluster'), ('serverless_function', 'Función')")
	acme, beta := f.account("ACME", "111111111111"), f.account("Beta", "222222222222")
	res := func(acc int64, typ, name string) int64 {
		return f.id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash)
			VALUES ($1, 'aws', 'x', $2, $3, $3, 'eu-west-1', 'eu-west-1', 'c', '\x00')`, acc, typ, name)
	}
	host := f.resource(acme, "web-1", "i-1", "eu-west-1", nil)
	cluster := res(beta, "k8s_cluster", "eks-shop")
	fn := res(beta, "serverless_function", "fn-new")
	zip := res(acme, "serverless_function", "fn-zip")
	exec("UPDATE resources SET version_product = 'python', version_raw = 'python3.12', version_ecosystem = 'python', version_precision = 2, version_norm = '{3,12}' WHERE id = $1", zip)
	private := res(acme, "serverless_function", "fn-private")
	custom := res(beta, "serverless_function", "fn-custom")

	pkg := func(eco, name string) int64 {
		return f.id("INSERT INTO software_packages (ecosystem, name, name_display) VALUES ($1, lower($2), $2) ON CONFLICT (ecosystem, name) DO UPDATE SET name = EXCLUDED.name", eco, name)
	}
	item := func(inv, pkg int64, kind, raw, norm string) {
		exec("INSERT INTO inventory_items (inventory_id, package_id, kind, version_raw, version_norm) VALUES ($1, $2, $3, $4, $5::int[])", inv, pkg, kind, raw, norm)
	}
	php, openssl, kernel, django, python := pkg("php", "php"), pkg("deb", "openssl"), pkg("composer", "symfony/http-kernel"), pkg("pypi", "Django"), pkg("python", "python")

	hostInv := f.id("INSERT INTO inventories (host_resource_id, source, collected_at) VALUES ($1, 'agent', now())", host)
	item(hostInv, php, "runtime", "7.4.33", "{7,4,33}")
	item(hostInv, openssl, "os_package", "3.0.13-1~deb12u1", "{3,0,13}")

	old := f.id("INSERT INTO images (digest, registry, repository, scan_status) VALUES ('sha256:aa', 'docker.io', 'acme/shop', 'scanned')")
	oldInv := f.id("INSERT INTO inventories (image_id, source, collected_at) VALUES ($1, 'registry', now())", old)
	item(oldInv, php, "runtime", "7.4.30", "{7,4,30}")
	item(oldInv, kernel, "library", "v6.4.15", "{6,4,15}")
	item(oldInv, django, "library", "5.1.4", "{5,1,4}")
	w := f.id("INSERT INTO k8s_workloads (cluster_resource_id, namespace, kind, name, last_seen_at) VALUES ($1, 'shop', 'Deployment', 'api', now())", cluster)
	exec("INSERT INTO workload_images (workload_id, container_name, image_id) VALUES ($1, 'php', $2)", w, old)

	recent := f.id("INSERT INTO images (digest, registry, repository, scan_status) VALUES ('sha256:bb', 'docker.io', 'acme/new', 'scanned')")
	recentInv := f.id("INSERT INTO inventories (image_id, source, collected_at) VALUES ($1, 'registry', now())", recent)
	item(recentInv, php, "runtime", "8.3.37", "{8,3,37}")
	exec("INSERT INTO resource_images (resource_id, image_id) VALUES ($1, $2)", fn, recent)

	zipInv := f.id("INSERT INTO inventories (host_resource_id, source, collected_at) VALUES ($1, 'runtime', now())", zip)
	item(zipInv, python, "runtime", "3.12", "{3,12}")
	exec(`INSERT INTO resource_inventory_status (resource_id, status, reason) VALUES ($1, 'ok', NULL), ($2, 'runtime_only', 'paquete .zip'),
		($3, 'registry_inaccessible', 'cuenta no vinculada'), ($4, 'not_supported', 'runtime personalizado')`, fn, zip, private, custom)

	ids := func(rs []Result) []int64 {
		out := []int64{}
		for _, r := range rs {
			out = append(out, r.ResourceID)
		}
		slices.Sort(out)
		return out
	}

	// Machines and images, with the image digest and the workload.
	p := search(t, s, "PHP 7.4", Options{})
	if got := ids(p.Results); !slices.Equal(got, []int64{host, cluster}) {
		t.Fatalf("php 7.4 = %v, want host %d and cluster %d", got, host, cluster)
	}
	for _, r := range p.Results {
		if len(r.Software) != 1 || r.Software[0].Package != "php" {
			t.Fatalf("software of %d = %+v", r.ResourceID, r.Software)
		}
		m := r.Software[0]
		if r.ResourceID == cluster && (m.Image != "docker.io/acme/shop@sha256:aa" || m.Via != "workload" || m.Detail != "shop/Deployment/api (php)" || m.Version != "7.4.30") {
			t.Errorf("cluster match = %+v", m)
		}
		if r.ResourceID == host && (m.Source != "agent" || m.Image != "") {
			t.Errorf("host match = %+v", m)
		}
		if r.Client.Name == "" || r.Account.ExternalID == "" {
			t.Errorf("result without hierarchy: %+v", r)
		}
	}
	if got := ids(search(t, s, "php >= 8", Options{}).Results); !slices.Equal(got, []int64{fn}) {
		t.Errorf("php >= 8 = %v, want the serverless %d", got, fn)
	}
	if got := ids(search(t, s, "php 7.4 client:Beta", Options{}).Results); !slices.Equal(got, []int64{cluster}) {
		t.Errorf("php 7.4 client:Beta = %v", got)
	}

	// Libraries with their ecosystem's rules.
	for in, want := range map[string][]int64{
		"symfony/http-kernel < 6":   {},
		"symfony/http-kernel ^6.4":  {cluster},
		"django >=5,<6":             {cluster},
		"django 4":                  {},
		"software:openssl":          {host},
		"software:openssl >= 3.0.2": {host},
		"python 3.12":               {zip}, // managed version and runtime inventory: one result
	} {
		if got := ids(search(t, s, in, Options{}).Results); !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", in, got, want)
		}
	}

	// What has no inventory is counted by reason, in the scope of the search.
	gaps := map[string]int64{}
	for _, g := range search(t, s, "symfony/http-kernel < 6", Options{}).NotInventoried {
		gaps[g.Status] = g.Count
	}
	if gaps["registry_inaccessible"] != 1 || gaps["not_supported"] != 1 || gaps["runtime_only"] != 1 || gaps["ok"] != 0 {
		t.Errorf("gaps = %v", gaps)
	}
	gaps = map[string]int64{}
	for _, g := range search(t, s, "php 7.4 client:ACME", Options{}).NotInventoried {
		gaps[g.Status] = g.Count
	}
	if gaps["not_supported"] != 0 || gaps["registry_inaccessible"] != 1 || gaps["runtime_only"] != 0 {
		t.Errorf("gaps of ACME = %v", gaps)
	}

	// A name followed by a number is a name search when no such package exists; a one-word
	// name that is also a package gets a hint.
	if p := search(t, s, "web 1", Options{}); p.Query.Kind != KindText {
		t.Errorf("web 1 → %s", p.Query.Kind)
	}
	if p := search(t, s, "openssl", Options{}); p.Software == nil || p.Software.Resources != 1 {
		t.Errorf("openssl hint = %+v", p.Software)
	}

	// Gap counts are kept per scope for GapsTTL, whatever the package searched.
	notSupported := func(q string) int64 {
		for _, g := range search(t, s, q, Options{}).NotInventoried {
			if g.Status == "not_supported" {
				return g.Count
			}
		}
		return 0
	}
	s.GapsTTL = time.Minute
	before := notSupported("django 4")
	exec("INSERT INTO resource_inventory_status (resource_id, status, reason) VALUES ($1, 'not_supported', 'x')", res(beta, "serverless_function", "fn-late"))
	if got := notSupported("symfony/http-kernel < 6"); got != before {
		t.Errorf("cached gaps = %d, want %d", got, before)
	}
	s.GapsTTL = 0
	if got := notSupported("symfony/http-kernel < 6"); got != before+1 {
		t.Errorf("gaps without cache = %d, want %d", got, before+1)
	}
}
