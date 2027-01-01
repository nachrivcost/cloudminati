package search

import (
	"context"
	"testing"
)

// TestAgentDoesNotFillTheSearch: neither images that nobody runs, nor the thousands of items or
// containers of one agent, leave the others without results.
func TestAgentDoesNotFillTheSearch(t *testing.T) {
	limit, share := maxVersionCandidates, maxPerAgent
	maxVersionCandidates, maxPerAgent = 50, 20
	t.Cleanup(func() { maxVersionCandidates, maxPerAgent = limit, share })
	s, f := setup(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	acc := f.account("ACME", "111111111111")
	host := f.resource(acc, "web-1", "i-1", "eu-west-1", nil)
	server := f.resource(acc, "web-2", "i-2", "eu-west-1", nil)
	noisy := f.resource(acc, "noisy", "i-3", "eu-west-1", nil)
	pkg := f.id("INSERT INTO software_packages (ecosystem, name, name_display) VALUES ('deb', 'openssl', 'openssl')")
	item := func(column string, owner int64) {
		inv := f.id("INSERT INTO inventories ("+column+", source, collected_at) VALUES ($1, 'agent', now())", owner)
		exec("INSERT INTO inventory_items (inventory_id, package_id, kind, version_raw, version_norm) VALUES ($1, $2, 'os_package', '3.0.13', '{3,0,13}')", inv, pkg)
	}
	run := func(resource, image int64, n int) {
		exec(`INSERT INTO docker_containers (host_resource_id, container_id, name, image_id, state, last_seen_at)
			SELECT $1, $2::bigint || '-' || g, 'c' || g, $2, 'running', now() FROM generate_series(1, $3::int) g`, resource, image, n)
	}
	want := func(when string, n int) {
		t.Helper()
		for _, in := range []string{"software:openssl", "openssl >= 3"} {
			if p := search(t, s, in, Options{}); len(p.Results) != n {
				t.Errorf("%s: %s = %d results, want %d", when, in, len(p.Results), n)
			}
		}
	}
	item("host_resource_id", host)
	agent := f.id("INSERT INTO agents (kind, name, token_hash) VALUES ('cluster', 'c', '\\x01')")
	image := func(name string, by *int64) int64 {
		id := f.id("INSERT INTO images (digest, registry, repository, scan_status, agent_id) VALUES ('sha256:' || $1::text, 'docker.io', $1, 'scanned', $2)", name, by)
		item("image_id", id)
		return id
	}
	run(server, image("z-shared", nil), 1)
	own := []int64{}
	for i := range 60 {
		own = append(own, image("own"+string(rune('0'+i)), &agent))
	}
	want("images nobody runs", 2)
	for _, id := range own {
		run(noisy, id, 1)
	}
	want("images of one agent", 3)
	exec("DELETE FROM images WHERE agent_id = $1", agent)
	run(noisy, image("public", nil), 60)
	want("containers of one agent", 3)
}
