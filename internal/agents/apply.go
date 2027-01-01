package agents

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/scanner"
)

// apply writes a report to the inventory of the agent's resource, touching only what changed.
func apply(ctx context.Context, tx pgx.Tx, agentID int64, kind string, resourceID int64, rep Report, images map[string]int64) error {
	if kind == KindCluster {
		return applyWorkloads(ctx, tx, resourceID, rep, images)
	}
	if err := applyPackages(ctx, tx, agentID, resourceID, rep); err != nil {
		return err
	}
	if err := applyContainers(ctx, tx, resourceID, rep, images); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO resource_inventory_status (resource_id, status, reason, updated_at) VALUES ($1, 'ok', NULL, $2)
		ON CONFLICT (resource_id) DO UPDATE SET status = 'ok', reason = NULL, updated_at = EXCLUDED.updated_at`, resourceID, rep.CollectedAt)
	return err
}

// unapply removes what the agent wrote for a resource it no longer reports on.
func unapply(ctx context.Context, tx pgx.Tx, agentID int64, kind string, resourceID int64) error {
	if kind == KindCluster {
		_, err := tx.Exec(ctx, "DELETE FROM k8s_workloads WHERE cluster_resource_id = $1", resourceID)
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM inventories WHERE agent_id = $1", agentID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM docker_containers WHERE host_resource_id = $1", resourceID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "DELETE FROM resource_inventory_status WHERE resource_id = $1 AND status = 'ok'", resourceID)
	return err
}

type row struct {
	pkg                     int64
	kind, version, location string
}

func applyPackages(ctx context.Context, tx pgx.Tx, agentID, resourceID int64, rep Report) error {
	items := make([]scanner.Item, 0, len(rep.Packages))
	for _, p := range rep.Packages {
		if it, ok := scanner.Normalize(scanner.Item{Ecosystem: p.Ecosystem, Name: p.Name, Display: p.Name, Kind: p.Kind,
			Version: p.Version, Location: p.Location}); ok {
			items = append(items, it)
		}
	}
	items = scanner.LimitPerPackage(items)
	var inv int64
	if err := tx.QueryRow(ctx, `INSERT INTO inventories (host_resource_id, agent_id, source, collected_at) VALUES ($1, $2, 'agent', $3)
		ON CONFLICT (host_resource_id) WHERE host_resource_id IS NOT NULL
		DO UPDATE SET agent_id = EXCLUDED.agent_id, source = 'agent', collected_at = EXCLUDED.collected_at RETURNING id`,
		resourceID, agentID, rep.CollectedAt).Scan(&inv); err != nil {
		return err
	}
	ids, err := scanner.PackageIDs(ctx, tx, items)
	if err != nil {
		return err
	}
	want := make(map[row]scanner.Item, len(items))
	for _, it := range items {
		want[row{ids[scanner.Key(it)], it.Kind, it.Version, it.Location}] = it
	}
	rows, err := tx.Query(ctx, `SELECT package_id, kind, version_raw, coalesce(location, '') FROM inventory_items WHERE inventory_id = $1`, inv)
	if err != nil {
		return err
	}
	have, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		err := r.Scan(&x.pkg, &x.kind, &x.version, &x.location)
		return x, err
	})
	if err != nil {
		return err
	}
	var del []row
	for _, x := range have {
		if _, ok := want[x]; ok {
			delete(want, x)
		} else {
			del = append(del, x)
		}
	}
	if len(del) > 0 {
		pk, kinds, vers, locs := make([]int64, len(del)), make([]string, len(del)), make([]string, len(del)), make([]string, len(del))
		for i, x := range del {
			pk[i], kinds[i], vers[i], locs[i] = x.pkg, x.kind, x.version, x.location
		}
		if _, err := tx.Exec(ctx, `DELETE FROM inventory_items i USING unnest($2::bigint[], $3::text[], $4::text[], $5::text[]) AS d(p, k, v, l)
			WHERE i.inventory_id = $1 AND i.package_id = d.p AND i.kind = d.k AND i.version_raw = d.v AND coalesce(i.location, '') = d.l`,
			inv, pk, kinds, vers, locs); err != nil {
			return err
		}
	}
	if len(want) == 0 {
		return nil
	}
	add := make([][]any, 0, len(want))
	for x, it := range want {
		norm := make([]int32, 0, len(it.Norm))
		for _, n := range it.Norm {
			norm = append(norm, int32(n)) //nolint:gosec // version components are small
		}
		var loc *string
		if x.location != "" {
			loc = &x.location
		}
		add = append(add, []any{inv, x.pkg, x.kind, x.version, norm, loc})
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"inventory_items"},
		[]string{"inventory_id", "package_id", "kind", "version_raw", "version_norm", "location"}, pgx.CopyFromRows(add))
	return err
}

func applyContainers(ctx context.Context, tx pgx.Tx, resourceID int64, rep Report, images map[string]int64) error {
	ids := make([]string, len(rep.Containers))
	names, states := make([]string, len(rep.Containers)), make([]string, len(rep.Containers))
	imgs := make([]*int64, len(rep.Containers))
	for i, c := range rep.Containers {
		ids[i], names[i], states[i] = c.ID, c.Name, c.State
		if id, ok := images[c.Image]; ok && c.Image != "" {
			imgs[i] = &id
		} else if id, ok := images["local:"+c.LocalImageID]; ok {
			imgs[i] = &id
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM docker_containers WHERE host_resource_id = $1 AND container_id <> ALL($2)`, resourceID, ids); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO docker_containers (host_resource_id, container_id, name, image_id, state, last_seen_at)
		SELECT $1, * , $6 FROM unnest($2::text[], $3::text[], $4::bigint[], $5::text[])
		ON CONFLICT (host_resource_id, container_id) DO UPDATE SET name = EXCLUDED.name, image_id = EXCLUDED.image_id,
			state = EXCLUDED.state, last_seen_at = EXCLUDED.last_seen_at`, resourceID, ids, names, imgs, states, rep.CollectedAt)
	return err
}

func applyWorkloads(ctx context.Context, tx pgx.Tx, clusterID int64, rep Report, images map[string]int64) error {
	ns, kinds, names := make([]string, len(rep.Workloads)), make([]string, len(rep.Workloads)), make([]string, len(rep.Workloads))
	for i, w := range rep.Workloads {
		ns[i], kinds[i], names[i] = w.Namespace, w.Kind, w.Name
	}
	if _, err := tx.Exec(ctx, `DELETE FROM k8s_workloads w WHERE w.cluster_resource_id = $1 AND NOT EXISTS (
		SELECT 1 FROM unnest($2::text[], $3::text[], $4::text[]) AS r(n, k, m) WHERE r.n = w.namespace AND r.k = w.kind AND r.m = w.name)`,
		clusterID, ns, kinds, names); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `INSERT INTO k8s_workloads (cluster_resource_id, namespace, kind, name, last_seen_at)
		SELECT $1, n, k, m, $5 FROM unnest($2::text[], $3::text[], $4::text[]) AS r(n, k, m)
		ON CONFLICT (cluster_resource_id, namespace, kind, name) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at
		RETURNING id, namespace, kind, name`, clusterID, ns, kinds, names, rep.CollectedAt)
	if err != nil {
		return err
	}
	type wkey struct{ ns, kind, name string }
	wid := map[wkey]int64{}
	for rows.Next() {
		var id int64
		var k wkey
		if err := rows.Scan(&id, &k.ns, &k.kind, &k.name); err != nil {
			return err
		}
		wid[k] = id
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var wl []int64
	var cn []string
	var im []int64
	for _, w := range rep.Workloads {
		for _, c := range w.Containers {
			wl, cn, im = append(wl, wid[wkey{w.Namespace, w.Kind, w.Name}]), append(cn, c.Name), append(im, images[c.Image])
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workload_images wi USING k8s_workloads w WHERE wi.workload_id = w.id AND w.cluster_resource_id = $1
		AND NOT EXISTS (SELECT 1 FROM unnest($2::bigint[], $3::text[], $4::bigint[]) AS r(w, c, i)
			WHERE r.w = wi.workload_id AND r.c = wi.container_name AND r.i = wi.image_id)`, clusterID, wl, cn, im); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workload_images (workload_id, container_name, image_id)
		SELECT * FROM unnest($1::bigint[], $2::text[], $3::bigint[]) ON CONFLICT (workload_id, container_name) DO UPDATE SET image_id = EXCLUDED.image_id`,
		wl, cn, im)
	return err
}
