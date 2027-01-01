package loadgen_test

import (
	"math"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/loadgen"
	"github.com/nachrivcost/cloudminati/internal/pgtest"
)

const scale = 0.002

func pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	p, err := pgxpool.New(t.Context(), pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func scalar(t *testing.T, p *pgxpool.Pool, q string) float64 {
	t.Helper()
	var v float64
	if err := p.QueryRow(t.Context(), q).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

func TestReproducible(t *testing.T) {
	t.Parallel()
	p := pool(t)
	sums := map[string]map[string]string{}
	for _, run := range []struct {
		schema string
		seed   uint64
	}{{"run_a", 42}, {"run_b", 42}, {"run_c", 43}} {
		if _, err := loadgen.Generate(t.Context(), p, loadgen.Options{Schema: run.schema, Scale: scale, Seed: run.seed}); err != nil {
			t.Fatal(err)
		}
		s, err := loadgen.Checksums(t.Context(), p, run.schema)
		if err != nil {
			t.Fatal(err)
		}
		sums[run.schema] = s
	}
	for _, table := range loadgen.Tables {
		if sums["run_a"][table] != sums["run_b"][table] {
			t.Errorf("%s differs between two runs with the same seed", table)
		}
	}
	if sums["run_a"]["resources"] == sums["run_c"]["resources"] {
		t.Error("a different seed produced the same resources")
	}
}

func TestVolumes(t *testing.T) {
	t.Parallel()
	const scale = 0.01 // enough clients for IPs to repeat across them
	p := pool(t)
	st, err := loadgen.Generate(t.Context(), p, loadgen.Options{Schema: "loadtest", Scale: scale, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	ref := func(n int) float64 { return math.Round(float64(n) * scale) }

	exact := map[string]float64{
		"clients":        ref(loadgen.RefClients),
		"cloud_accounts": ref(loadgen.RefAccounts),
		"resources":      ref(loadgen.RefActiveResources) + ref(loadgen.RefDeletedResources),
	}
	for table, want := range exact {
		if float64(st[table]) != want {
			t.Errorf("%s = %d, want %v", table, st[table], want)
		}
	}
	if got := scalar(t, p, "SELECT count(*) FROM loadtest.resources WHERE deleted_at IS NULL"); got != ref(loadgen.RefActiveResources) {
		t.Errorf("active resources = %v", got)
	}

	approx := func(name string, got, want, tolerance float64) {
		if math.Abs(got-want) > want*tolerance {
			t.Errorf("%s = %v, want %v ± %.0f %%", name, got, want, tolerance*100)
		}
	}
	approx("resource_ips", float64(st["resource_ips"]), 2_000_000*scale, 0.15)
	approx("inventory_items", float64(st["inventory_items"]), 6_500_000*scale, 0.15)
	approx("shared private IPs",
		scalar(t, p, "SELECT avg((ip << '192.168.0.0/16')::int) FROM loadtest.resource_ips WHERE kind = 'private'"), 0.05, 0.3)

	// The same private IP must exist in more than one client.
	repeated := scalar(t, p, `
		SELECT count(*) FROM (
		  SELECT i.ip FROM loadtest.resource_ips i
		  JOIN loadtest.resources r ON r.id = i.resource_id
		  JOIN loadtest.cloud_accounts a ON a.id = r.account_id
		  JOIN loadtest.projects pr ON pr.id = a.project_id
		  GROUP BY i.ip HAVING count(DISTINCT pr.client_id) > 1) x`)
	if repeated == 0 {
		t.Error("no IP is repeated across clients")
	}
	if pending := scalar(t, p, "SELECT count(*) FROM loadtest.resources r JOIN loadtest.cloud_accounts a ON a.id = r.account_id WHERE a.project_id IS NULL"); pending != 0 {
		t.Errorf("pending accounts have %v resources, want none", pending)
	}
}

func TestExistingSchemaNeedsReset(t *testing.T) {
	t.Parallel()
	p := pool(t)
	opts := loadgen.Options{Schema: "loadtest", Scale: 0.0005, Seed: 1}
	if _, err := loadgen.Generate(t.Context(), p, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := loadgen.Generate(t.Context(), p, opts); err == nil {
		t.Fatal("a second run without Reset must fail instead of mixing data")
	}
	opts.Reset = true
	if _, err := loadgen.Generate(t.Context(), p, opts); err != nil {
		t.Fatal(err)
	}
}
