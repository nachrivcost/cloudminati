package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	mrand "math/rand/v2"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

type agentsOptions struct {
	URL      string
	Hosts    int
	Interval time.Duration
	Duration time.Duration
	Workers  int
	Change   float64
	Images   []string
	Out      string
	versions map[int64][]string
}

type simAgent struct {
	resourceID int64
	token      string
}

// agentsLoad gives an HTTPS agent to the hosts seeded by "inventory" and sends their reports to
// the ingest listener, each host once per interval, changing a few versions now and then.
func agentsLoad(ctx context.Context, pool *pgxpool.Pool, o agentsOptions, log *slog.Logger) error {
	agents, err := seedAgents(ctx, pool, o.Hosts)
	if err != nil {
		return err
	}
	if len(agents) == 0 {
		return errors.New("no host inventories: run loadtest inventory first")
	}
	if o.Change > 0 {
		r, err := pool.Query(ctx, "SELECT package_id, array_agg(DISTINCT version_raw) FROM inventory_items GROUP BY 1 HAVING count(DISTINCT version_raw) > 1")
		if err != nil {
			return err
		}
		o.versions = map[int64][]string{}
		for r.Next() {
			var id int64
			var vs []string
			if err := r.Scan(&id, &vs); err != nil {
				return err
			}
			o.versions[id] = vs
		}
		if err := r.Err(); err != nil {
			return err
		}
		if len(o.versions) == 0 {
			return errors.New("no package with more than one version to change to")
		}
	}
	log.Info("agents ready", "agents", len(agents), "interval", o.Interval, "packages_with_versions", len(o.versions))
	if o.Duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Duration)
		defer cancel()
	}
	jobs := make(chan simAgent)
	var mu sync.Mutex
	lat := map[string][]float64{}
	client := &http.Client{Timeout: time.Minute}
	var wg sync.WaitGroup
	for range o.Workers {
		wg.Go(func() {
			for a := range jobs {
				start := time.Now()
				outcome := sendReport(ctx, pool, client, o, a)
				mu.Lock()
				lat[outcome] = append(lat[outcome], float64(time.Since(start).Milliseconds()))
				mu.Unlock()
			}
		})
	}
	tick := time.NewTicker(o.Interval / time.Duration(len(agents)))
	defer tick.Stop()
	start := time.Now()
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
		case <-tick.C:
			select {
			case jobs <- agents[i%len(agents)]:
				continue
			case <-ctx.Done():
			}
		}
		break
	}
	close(jobs)
	wg.Wait()
	return agentsReport(o.Out+"-agents.txt", time.Since(start), lat)
}

// seedAgents creates, once, an agent linked to each host inventory and keeps its token in
// loadtest_agents: this tool only runs against test instances.
func seedAgents(ctx context.Context, pool *pgxpool.Pool, hosts int) ([]simAgent, error) {
	if _, err := pool.Exec(ctx, "CREATE TABLE IF NOT EXISTS loadtest_agents (resource_id bigint PRIMARY KEY, token text NOT NULL)"); err != nil {
		return nil, err
	}
	r, err := pool.Query(ctx, `SELECT host_resource_id FROM inventories i WHERE source = 'agent' AND host_resource_id IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM loadtest_agents a WHERE a.resource_id = i.host_resource_id) ORDER BY 1 LIMIT $1`, hosts)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(r, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		token := "coa_" + rand.Text() + rand.Text()
		h := sha256.Sum256([]byte(token))
		if err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO agents (kind, name, token_hash, token_prefix, resource_id, link_mode)
				VALUES ('host', $1, $2, $3, $4, 'manual')`, fmt.Sprintf("loadtest-%d", id), h[:], token[:10], id); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO loadtest_agents (resource_id, token) VALUES ($1, $2)", id, token)
			return err
		}); err != nil {
			return nil, err
		}
	}
	r, err = pool.Query(ctx, "SELECT resource_id, token FROM loadtest_agents ORDER BY hashint8(resource_id) LIMIT $1", hosts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(r, func(row pgx.CollectableRow) (simAgent, error) {
		var a simAgent
		err := row.Scan(&a.resourceID, &a.token)
		return a, err
	})
}

// sendReport sends the host's stored inventory, sometimes with new versions, and returns the
// outcome or the error class.
func sendReport(ctx context.Context, pool *pgxpool.Pool, client *http.Client, o agentsOptions, a simAgent) string {
	r, err := pool.Query(ctx, `SELECT p.id, p.ecosystem, p.name, i.kind, i.version_raw FROM inventories v
		JOIN inventory_items i ON i.inventory_id = v.id JOIN software_packages p ON p.id = i.package_id
		WHERE v.host_resource_id = $1`, a.resourceID)
	if err != nil {
		return "error:db"
	}
	type item struct {
		pkg int64
		p   agentapi.Package
	}
	items, err := pgx.CollectRows(r, func(row pgx.CollectableRow) (item, error) {
		var x item
		err := row.Scan(&x.pkg, &x.p.Ecosystem, &x.p.Name, &x.p.Kind, &x.p.Version)
		return x, err
	})
	if err != nil {
		return "error:db"
	}
	changed := false
	//nolint:gosec // load mix, not security
	if len(items) > 0 && mrand.Float64() < o.Change {
		for range 1 + mrand.IntN(3) { //nolint:gosec // load mix, not security
			x := &items[mrand.IntN(len(items))] //nolint:gosec // load mix, not security
			if vs := o.versions[x.pkg]; len(vs) > 0 {
				if v := vs[mrand.IntN(len(vs))]; v != x.p.Version { //nolint:gosec // load mix, not security
					x.p.Version, changed = v, true
				}
			}
		}
	}
	rep := agentapi.Report{Schema: agentapi.SchemaVersion, ReportID: newUUID(), AgentVersion: "loadtest", Kind: agentapi.KindHost,
		CollectedAt: time.Now().UTC(), Host: &agentapi.Host{Hostname: fmt.Sprintf("lt-%d", a.resourceID), OSName: "debian", OSVersion: "12"}}
	if len(o.Images) > 0 {
		img := o.Images[int(a.resourceID%int64(len(o.Images)))]
		rep.Containers = []agentapi.Container{{ID: fmt.Sprintf("%064x", a.resourceID), Name: "app", Image: img, State: "running"}}
	}
	seen := map[agentapi.Package]bool{}
	for _, x := range items {
		if !seen[x.p] {
			seen[x.p] = true
			rep.Packages = append(rep.Packages, x.p)
		}
	}
	var body bytes.Buffer
	zw := gzip.NewWriter(&body)
	if err := json.NewEncoder(zw).Encode(rep); err != nil {
		return "error:encode"
	}
	_ = zw.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.URL, "/")+"/agent/v1/report", &body)
	if err != nil {
		return "error:request"
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "cancelled"
		}
		return "error:transport"
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Outcome string `json:"outcome"`
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &out) != nil {
		return fmt.Sprintf("http:%d", resp.StatusCode)
	}
	if changed {
		return out.Outcome + " (changed)"
	}
	return out.Outcome
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func agentsReport(path string, elapsed time.Duration, lat map[string][]float64) error {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Agent reports over %s\n\n| Outcome | n | p50 ms | p95 ms | p99 ms |\n|---|---|---|---|---|\n", elapsed.Round(time.Second))
	for k, v := range lat {
		fmt.Fprintf(&sb, "| %s | %d | %.0f | %.0f | %.0f |\n", k, len(v), percentile(v, 0.50), percentile(v, 0.95), percentile(v, 0.99))
	}
	fmt.Print(sb.String())
	return os.WriteFile(path, []byte(sb.String()), 0o644) //nolint:gosec // a test report
}
