package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/version"
	"github.com/nachrivcost/cloudminati/providers/synthetic"
)

type seedOptions struct {
	Clients, Accounts, Deleted int
}

// seed creates the hierarchy with the synthetic accounts already active, so that the
// scheduler spreads their first syncs over one interval, and the deleted resources of months of
// use. The server must have started once with CLOUDMINATI_SYNTHETIC_PROVIDER=load.
func seed(ctx context.Context, pool *pgxpool.Pool, o seedOptions, log *slog.Logger) error {
	var conn int64
	if err := pool.QueryRow(ctx, "SELECT id FROM cloud_connections WHERE provider = 'synthetic' ORDER BY id LIMIT 1").Scan(&conn); err != nil {
		return fmt.Errorf("synthetic connection (start the server with CLOUDMINATI_SYNTHETIC_PROVIDER=load first): %w", err)
	}
	start := time.Now()
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO clients (name) SELECT format('Cliente %s', lpad(g::text, 3, '0')) FROM generate_series(1, $1) g`, o.Clients); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO projects (client_id, name) SELECT id, 'Producción' FROM clients WHERE name LIKE 'Cliente %'`); err != nil {
			return err
		}
		ids := make([]string, o.Accounts)
		for i := range ids {
			ids[i] = synthetic.AccountID(i + 1)
		}
		_, err := tx.Exec(ctx, `INSERT INTO cloud_accounts (provider, external_id, name, project_id, connection_id, status)
			SELECT 'synthetic', e.id, 'account ' || e.id, p.ids[1 + (e.n - 1) % array_length(p.ids, 1)], $2, 'active'
			FROM unnest($1::text[]) WITH ORDINALITY e(id, n),
			     (SELECT array_agg(p.id ORDER BY p.id) ids FROM projects p JOIN clients c ON c.id = p.client_id WHERE c.name LIKE 'Cliente %') p`,
			ids, conn)
		return err
	})
	if err != nil {
		return err
	}
	log.Info("hierarchy created", "clients", o.Clients, "accounts", o.Accounts, "took", time.Since(start).Round(time.Second))
	// Deleted VMs, a third of them with a closed private IP period, in batches. They fall inside the
	// default retention of 90 days, as in an instance in steady state.
	const batch = 250000
	for done := 0; done < o.Deleted; done += batch {
		n := min(batch, o.Deleted-done)
		if _, err := pool.Exec(ctx, `WITH acc AS (SELECT array_agg(id) ids FROM cloud_accounts WHERE provider = 'synthetic'),
			r AS (
				INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector,
					content_hash, first_seen_at, deleted_at, last_changed_at)
				SELECT acc.ids[1 + floor(random() * array_length(acc.ids, 1))::int], 'synthetic', 'synthetic.compute.instance', 'vm',
					'i-del-' || g, 'old-app-' || (g % 500), reg, reg, 'compute', '\x00', d - interval '30 days', d, d
				FROM acc, generate_series($1::bigint, $2::bigint) g,
					LATERAL (SELECT (ARRAY['eu-west-1', 'eu-central-1', 'us-east-1'])[1 + g % 3] reg, now() - random() * interval '85 days' d) x
				RETURNING id, account_id, first_seen_at, deleted_at)
			INSERT INTO resource_ips (resource_id, account_id, ip, kind, valid_from, valid_to, active)
			SELECT id, account_id, ('10.0.0.0'::inet + floor(random() * 16777216)::bigint), 'private', first_seen_at, deleted_at, false
			FROM r WHERE id % 3 = 0`, done+1, done+n); err != nil {
			return err
		}
		log.Info("deleted resources", "done", done+n, "of", o.Deleted)
	}
	_, err = pool.Exec(ctx, "ANALYZE")
	return err
}

type inventoryOptions struct {
	Hosts, Items int
}

// pkg is one package of the synthetic vocabulary with the versions hosts can have.
type pkg struct {
	eco, name, kind string
	versions        []string
}

// realPackages are what the search mix asks for: runtimes, OS packages and libraries.
var realPackages = []pkg{
	{"php", "php", "runtime", []string{"7.4.33", "8.1.31", "8.2.27", "8.3.37", "8.4.28"}},
	{"python", "python", "runtime", []string{"3.8.20", "3.10.16", "3.11.11", "3.12.16", "3.13.5"}},
	{"nodejs", "nodejs", "runtime", []string{"16.20.2", "18.20.8", "20.20.0", "22.23.5", "24.4.1"}},
	{"java", "java", "runtime", []string{"1.8.0", "11.0.27", "17.0.15", "21.0.13", "25.0.1"}},
	{"deb", "openssl", "os_package", []string{"1.1.1n-0+deb11u5", "3.0.11-1~deb12u2", "3.0.13-1~deb12u1", "3.0.15-1~deb12u1", "3.5.1-1"}},
	{"rpm", "openssl-libs", "os_package", []string{"1:1.1.1k-12.el8_9", "1:3.0.7-27.el9", "1:3.2.2-6.el9_5", "1:3.5.1-3.el9_6", "1:3.5.9-1.el9_9"}},
	{"deb", "curl", "os_package", []string{"7.74.0-1.3+deb11u14", "7.88.1-10+deb12u8", "7.88.1-10+deb12u12", "8.11.1-1", "8.14.1-2"}},
	{"composer", "symfony/http-kernel", "library", []string{"v5.4.48", "v6.4.15", "v6.4.50", "v7.1.11", "v7.3.4"}},
	{"composer", "laravel/framework", "library", []string{"v9.52.20", "v10.48.29", "v11.44.2", "v12.21.0", "v12.30.1"}},
	{"pypi", "django", "library", []string{"3.2.25", "4.2.20", "5.0.14", "5.1.4", "5.2.6"}},
	{"pypi", "flask", "library", []string{"2.2.5", "2.3.3", "3.0.3", "3.1.0", "3.1.2"}},
	{"npm", "express", "library", []string{"4.17.1", "4.18.2", "4.21.1", "4.21.2", "5.1.0"}},
	{"npm", "lodash", "library", []string{"4.17.15", "4.17.19", "4.17.20", "4.17.21", "4.17.21"}},
	{"maven", "org.apache.logging.log4j:log4j-core", "library", []string{"2.14.1", "2.17.1", "2.20.0", "2.23.1", "2.24.3"}},
	{"maven", "org.springframework:spring-core", "library", []string{"5.3.39", "6.0.23", "6.1.14", "6.2.1", "6.2.10"}},
	{"golang", "golang.org/x/net", "library", []string{"v0.17.0", "v0.23.0", "v0.33.0", "v0.38.0", "v0.43.0"}},
}

// vocabularySize is prime, so that the 130 packages of a host never repeat.
const vocabularySize = 1009

var fillerEcos = []struct{ eco, kind string }{
	{"deb", "os_package"}, {"rpm", "os_package"}, {"apk", "os_package"}, {"npm", "library"}, {"pypi", "library"}, {"maven", "library"}, {"composer", "library"},
}

func vocabulary() []pkg {
	out := append([]pkg(nil), realPackages...)
	for i := len(out); i < vocabularySize; i++ {
		e := fillerEcos[i%len(fillerEcos)]
		name := fmt.Sprintf("lib%04d", i)
		if e.eco == "composer" {
			name = "vendor/" + name
		}
		vs := make([]string, 5)
		for j := range vs {
			vs[j] = fmt.Sprintf("%d.%d.%d", 1+i%4, j*3, (i*j)%20)
		}
		out = append(out, pkg{e.eco, name, e.kind, vs})
	}
	return out
}

// inventory gives host inventories to active synthetic VMs and marks the rest as without agent.
func inventory(ctx context.Context, pool *pgxpool.Pool, o inventoryOptions, log *slog.Logger) error {
	if o.Items > vocabularySize {
		return errors.New("items per host must not exceed the vocabulary")
	}
	start := time.Now()
	vocab := vocabulary()
	if _, err := pool.Exec(ctx, `DROP TABLE IF EXISTS loadtest_versions;
		CREATE TABLE loadtest_versions (pidx int, vidx int, package_id bigint, kind text, raw text, norm int[], PRIMARY KEY (pidx, vidx))`); err != nil {
		return err
	}
	var rows [][]any
	for i, p := range vocab {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO software_packages (ecosystem, name, name_display) VALUES ($1, lower($2), $2)
			ON CONFLICT (ecosystem, name) DO UPDATE SET name_display = EXCLUDED.name_display RETURNING id`, p.eco, p.name).Scan(&id); err != nil {
			return err
		}
		for j, v := range p.versions {
			up := v
			if _, rest, ok := strings.Cut(up, ":"); ok {
				up = rest
			}
			if k := strings.LastIndex(up, "-"); k > 0 && (p.eco == "deb" || p.eco == "rpm") {
				up = up[:k]
			}
			norm := []int32{}
			for _, n := range version.ParseDotted(strings.TrimPrefix(up, "v")) {
				norm = append(norm, int32(n)) //nolint:gosec // small
			}
			rows = append(rows, []any{i, j, id, p.kind, v, norm})
		}
	}
	if _, err := pool.CopyFrom(ctx, pgx.Identifier{"loadtest_versions"}, []string{"pidx", "vidx", "package_id", "kind", "raw", "norm"}, pgx.CopyFromRows(rows)); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, `INSERT INTO inventories (host_resource_id, source, collected_at)
		SELECT id, 'agent', now() FROM resources WHERE provider_type = 'synthetic.compute.instance' AND deleted_at IS NULL
		ORDER BY hashint8(id) LIMIT $1 ON CONFLICT DO NOTHING`, o.Hosts); err != nil {
		return err
	}
	var invs []int64
	r, err := pool.Query(ctx, "SELECT id FROM inventories WHERE source = 'agent' AND NOT EXISTS (SELECT 1 FROM inventory_items i WHERE i.inventory_id = inventories.id)")
	if err != nil {
		return err
	}
	invs, err = pgx.CollectRows(r, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	const batch = 2000
	for i := 0; i < len(invs); i += batch {
		chunk := invs[i:min(i+batch, len(invs))]
		if _, err := pool.Exec(ctx, `INSERT INTO inventory_items (inventory_id, package_id, kind, version_raw, version_norm)
			SELECT inv, v.package_id, v.kind, v.raw, v.norm
			FROM unnest($1::bigint[]) AS u(inv) CROSS JOIN generate_series(0, $2 - 1) g
			JOIN loadtest_versions v ON v.pidx = ((inv * 7919 + g * 104729) % $3) AND v.vidx = ((inv + g) % 5)`,
			chunk, o.Items, vocabularySize); err != nil {
			return err
		}
		if (i/batch)%5 == 0 {
			log.Info("inventories", "done", min(i+batch, len(invs)), "of", len(invs))
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO resource_inventory_status (resource_id, status, reason)
		SELECT r.id, CASE WHEN i.id IS NULL THEN 'no_agent' ELSE 'ok' END, CASE WHEN i.id IS NULL THEN 'sin agente instalado' END
		FROM resources r LEFT JOIN inventories i ON i.host_resource_id = r.id
		WHERE r.provider_type = 'synthetic.compute.instance' AND r.deleted_at IS NULL
		ON CONFLICT (resource_id) DO NOTHING`); err != nil {
		return err
	}
	var items int64
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM inventory_items").Scan(&items); err != nil {
		return err
	}
	_, err = pool.Exec(ctx, "DROP TABLE loadtest_versions; ANALYZE")
	log.Info("inventory done", "hosts", len(invs), "items", items, "took", time.Since(start).Round(time.Second))
	return err
}
