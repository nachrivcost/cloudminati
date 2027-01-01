package search

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/dbtest"
)

type fixture struct {
	pool *pgxpool.Pool
	t    *testing.T
}

func (f fixture) id(sql string, args ...any) int64 {
	f.t.Helper()
	var id int64
	if err := f.pool.QueryRow(context.Background(), sql+" RETURNING id", args...).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// account creates client → project → account.
func (f fixture) account(client, external string) int64 {
	c := f.id("INSERT INTO clients (name) VALUES ($1)", client)
	p := f.id("INSERT INTO projects (client_id, name) VALUES ($1, 'main')", c)
	return f.id("INSERT INTO cloud_accounts (provider, external_id, name, project_id, status) VALUES ('aws', $1, $1, $2, 'active')", external, p)
}

func (f fixture) resource(account int64, name, native, region string, deleted *time.Time) int64 {
	id := f.id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash, deleted_at, tags)
		VALUES ($1, 'aws', 'aws.ec2.instance', 'vm', $2, $3, $4, $4, 'ec2.instances', '\x00', $5, '{"env": "prod"}')`, account, native, name, region, deleted)
	if deleted == nil {
		if _, err := f.pool.Exec(context.Background(), "INSERT INTO resource_tags VALUES ($1, $2, 'env', 'prod')", id, account); err != nil {
			f.t.Fatal(err)
		}
	}
	return id
}

func (f fixture) ip(account, resource int64, ip string, from time.Time, to *time.Time) {
	f.id(`INSERT INTO resource_ips (resource_id, account_id, ip, kind, valid_from, valid_to, active) VALUES ($1, $2, $3, 'private', $4, $5::timestamptz, $5::timestamptz IS NULL)`,
		resource, account, ip, from, to)
}

func (f fixture) fqdn(account, resource int64, name string) {
	f.id(`INSERT INTO resource_fqdns (resource_id, account_id, fqdn) VALUES ($1, $2, $3)`, resource, account, name)
}

func setup(t *testing.T) (*Searcher, fixture) {
	pool := dbtest.Pool(t)
	f := fixture{pool: pool, t: t}
	if _, err := pool.Exec(context.Background(), "INSERT INTO normalized_types (id, label_es) VALUES ('vm', 'Máquina virtual')"); err != nil {
		t.Fatal(err)
	}
	return New(pool), f
}

func search(t *testing.T, s *Searcher, in string, o Options) Page {
	t.Helper()
	q, err := Parse(in)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Search(context.Background(), q, o)
	if err != nil {
		t.Fatalf("%s: %v", in, err)
	}
	return p
}

// TestPrivateIPInSeveralClients: a private address is found in every client that uses it.
func TestPrivateIPInSeveralClients(t *testing.T) {
	s, f := setup(t)
	acme, globex := f.account("ACME", "111111111111"), f.account("Globex", "222222222222")
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	gone := t0.Add(48 * time.Hour)

	r1 := f.resource(acme, "web-1", "i-1", "eu-west-1", nil)
	f.ip(acme, r1, "10.0.0.5", t0, nil)
	r2 := f.resource(globex, "db-proxy", "i-2", "us-east-1", nil)
	f.ip(globex, r2, "10.0.0.5", t0, nil)
	old := f.resource(globex, "old-web", "i-3", "us-east-1", &gone)
	f.ip(globex, old, "10.0.0.5", t0, &gone)
	// Pending accounts never appear.
	pending := f.id("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '3', '3', 'pending')")
	pr := f.resource(pending, "hidden", "i-4", "eu-west-1", nil)
	f.ip(pending, pr, "10.0.0.5", t0, nil)

	p := search(t, s, "10.0.0.5", Options{GroupBy: GroupClient})
	if p.Total != 2 || len(p.Results) != 2 {
		t.Fatalf("active results = %d (total %d)", len(p.Results), p.Total)
	}
	clients := map[string]Result{}
	for _, r := range p.Results {
		clients[r.Client.Name] = r
	}
	if r := clients["Globex"]; r.Account.ExternalID != "222222222222" || r.Project.Name != "main" || r.Region != "us-east-1" || r.Name != "db-proxy" {
		t.Errorf("globex result = %+v", r)
	}
	if len(p.Groups) != 2 || p.Groups[0].Count != 1 {
		t.Errorf("groups = %+v", p.Groups)
	}

	p = search(t, s, "10.0.0.5 deleted:true", Options{})
	if len(p.Results) != 3 {
		t.Fatalf("with deleted = %d", len(p.Results))
	}
	var found bool
	for _, r := range p.Results {
		if r.Name == "old-web" {
			found = true
			if r.DeletedAt == nil || !r.DeletedAt.Equal(gone) || r.Match == nil || r.Match.ValidTo == nil || !r.Match.ValidFrom.Equal(t0) {
				t.Errorf("deleted result lacks its period: %+v %+v", r, r.Match)
			}
		}
	}
	if !found {
		t.Error("deleted resource missing")
	}
}

func TestCIDRPagination(t *testing.T) {
	s, f := setup(t)
	acc := f.account("ACME", "111111111111")
	t0 := time.Now()
	for i := range 7 {
		r := f.resource(acc, "vm", "i-"+string(rune('a'+i)), "eu-west-1", nil)
		f.ip(acc, r, "10.1.0."+string(rune('1'+i)), t0, nil)
	}
	other := f.resource(acc, "vm", "i-z", "eu-west-1", nil)
	f.ip(acc, other, "10.2.0.1", t0, nil)

	var got []string
	cur := ""
	for range 10 {
		p := search(t, s, "10.1.0.0/16", Options{Limit: 3, Cursor: cur})
		for _, r := range p.Results {
			got = append(got, r.Match.Value)
		}
		if p.Total != 7 {
			t.Fatalf("total = %d", p.Total)
		}
		if cur = p.NextCursor; cur == "" {
			break
		}
	}
	if len(got) != 7 || got[0] != "10.1.0.1" || got[6] != "10.1.0.7" {
		t.Errorf("pages = %v", got)
	}
}

func TestFQDNAndText(t *testing.T) {
	s, f := setup(t)
	acc := f.account("ACME", "111111111111")
	r := f.resource(acc, "orders-db", "db-ABC", "eu-west-1", nil)
	f.fqdn(acc, r, "orders.abc.eu-west-1.rds.amazonaws.com")
	lb := f.resource(acc, "edge", "app/edge/1", "eu-west-1", nil)
	f.fqdn(acc, lb, "edge-1.eu-west-1.elb.amazonaws.com")

	if p := search(t, s, "orders.abc.eu-west-1.rds.amazonaws.com", Options{}); len(p.Results) != 1 || p.Results[0].Name != "orders-db" {
		t.Errorf("exact fqdn = %+v", p.Results)
	}
	if p := search(t, s, "*.rds.amazonaws.com", Options{}); len(p.Results) != 1 {
		t.Errorf("suffix = %d results", len(p.Results))
	}
	// No exact match: falls back to partial.
	p := search(t, s, "eu-west-1.elb.amazonaws.com", Options{})
	if len(p.Results) != 1 || p.Query.Kind != KindFQDNPart {
		t.Errorf("fallback = %s %d", p.Query.Kind, len(p.Results))
	}
	if p := search(t, s, "ORDERS", Options{}); len(p.Results) != 1 {
		t.Errorf("text = %d", len(p.Results))
	}
	if p := search(t, s, "db-abc", Options{}); len(p.Results) != 1 {
		t.Errorf("native id = %d", len(p.Results))
	}
	if p := search(t, s, "type:vm tag:env=prod client:acme", Options{}); p.Total != 2 {
		t.Errorf("filters = %d", p.Total)
	}
	if p := search(t, s, "type:vm region:us-east-1", Options{}); p.Total != 0 {
		t.Errorf("region filter = %d", p.Total)
	}
	if _, err := s.Search(context.Background(), Query{Kind: KindText, Term: "x"}, Options{Cursor: "not-a-cursor"}); err != ErrBadCursor {
		t.Errorf("bad cursor: %v", err)
	}
}

func TestVersionAndAccountFilters(t *testing.T) {
	s, f := setup(t)
	acme, globex := f.account("ACME", "111111111111"), f.account("Globex", "222222222222")
	db := f.resource(acme, "orders", "db-1", "eu-west-1", nil)
	f.resource(acme, "web", "i-1", "eu-west-1", nil)
	f.resource(globex, "other", "i-2", "eu-west-1", nil)
	if _, err := f.pool.Exec(context.Background(), "UPDATE resources SET version_product = 'mysql', version_raw = '8.0.31' WHERE id = $1", db); err != nil {
		t.Fatal(err)
	}

	if p := search(t, s, "product:MySQL", Options{}); p.Total != 1 || p.Results[0].Name != "orders" {
		t.Errorf("product = %d", p.Total)
	}
	if p := search(t, s, "product:mysql version:8.0.31 version:8.4.8", Options{}); p.Total != 1 {
		t.Errorf("versions = %d", p.Total)
	}
	if p := search(t, s, "version:8.4.8", Options{}); p.Total != 0 {
		t.Errorf("other version = %d", p.Total)
	}
	if p := search(t, s, "* account:111111111111", Options{}); p.Total != 2 || p.Query.Kind != KindAll {
		t.Errorf("account by id = %d %s", p.Total, p.Query.Kind)
	}
	if p := search(t, s, "*", Options{}); p.Total != 3 {
		t.Errorf("all = %d", p.Total)
	}
}

// TestVersionSearch covers products, constraints and indeterminate versions.
func TestVersionSearch(t *testing.T) {
	s, f := setup(t)
	acme, globex := f.account("ACME", "111111111111"), f.account("Globex", "222222222222")
	set := func(id int64, product, eco, raw string, norm string) {
		t.Helper()
		if _, err := f.pool.Exec(context.Background(), "UPDATE resources SET version_product = $2, version_ecosystem = $3, version_raw = $4, version_norm = $5::int[] WHERE id = $1",
			id, product, eco, raw, norm); err != nil {
			t.Fatal(err)
		}
	}
	set(f.resource(acme, "eks-prod", "eks-1", "eu-west-1", nil), "kubernetes", "k8s", "1.35", "{1,35}")
	set(f.resource(globex, "gke-prod", "gke-1", "europe-west1", nil), "kubernetes", "k8s", "1.35.2-gke.1234", "{1,35,2}")
	set(f.resource(acme, "eks-old", "eks-2", "eu-west-1", nil), "kubernetes", "k8s", "1.34", "{1,34}")
	set(f.resource(acme, "rds", "db-1", "eu-west-1", nil), "mysql", "mysql", "8.0.31", "{8,0,31}")
	set(f.resource(globex, "aurora", "db-2", "eu-west-1", nil), "mysql", "mysql", "8.0.mysql_aurora.3.05.2", "{8,0}")
	set(f.resource(acme, "pg14", "db-3", "eu-west-1", nil), "postgresql", "postgresql", "14.9", "{14,9}")
	set(f.resource(acme, "pg15", "db-4", "eu-west-1", nil), "postgresql", "postgresql", "15", "{15}")
	gone := time.Now()
	set(f.resource(acme, "eks-gone", "eks-3", "eu-west-1", &gone), "kubernetes", "k8s", "1.35", "{1,35}")

	names := func(rs []Result) map[string]bool {
		m := map[string]bool{}
		for _, r := range rs {
			m[r.Name] = true
		}
		return m
	}
	for _, c := range []struct {
		in          string
		want, maybe []string
	}{
		{"Kubernetes 1.35", []string{"eks-prod", "gke-prod"}, nil}, // EKS and GKE together
		{"EKS 1.35", []string{"eks-prod", "gke-prod"}, nil},        // an alias names the product, not the provider
		{"MySQL 8.0", []string{"rds", "aurora"}, nil},              // any provider, Aurora included
		{"mysql 8.0.31", []string{"rds"}, []string{"aurora"}},      // Aurora 8.0 might be 8.0.31
		{"postgresql < 15", []string{"pg14"}, nil},
		{"postgres < 15.5", []string{"pg14"}, []string{"pg15"}},
		{"kubernetes >= 1.35 type:vm", []string{"eks-prod", "gke-prod"}, nil},
		{"kubernetes 1.35 deleted:true", []string{"eks-prod", "gke-prod", "eks-gone"}, nil},
	} {
		p := search(t, s, c.in, Options{})
		got, maybe := names(p.Results), names(p.Indeterminate)
		if p.Query.Kind != KindVersion || len(got) != len(c.want) || int(p.Total) != len(c.want) || len(maybe) != len(c.maybe) || int(p.IndeterminateTotal) != len(c.maybe) {
			t.Errorf("%s: kind %s, got %v (total %d), indeterminate %v", c.in, p.Query.Kind, got, p.Total, maybe)
			continue
		}
		for _, n := range c.want {
			if !got[n] {
				t.Errorf("%s: missing %s", c.in, n)
			}
		}
		for _, n := range c.maybe {
			if !maybe[n] {
				t.Errorf("%s: %s not indeterminate", c.in, n)
			}
		}
	}
	// Grouped by client.
	p := search(t, s, "kubernetes 1.35", Options{GroupBy: GroupClient})
	if len(p.Groups) != 2 || p.Groups[0].Count != 1 || p.Groups[1].Count != 1 {
		t.Errorf("groups = %+v", p.Groups)
	}
	// A product without a version, or with words, stays a text search.
	for _, in := range []string{"mysql", "mysql prod", "kubernetes-prod 1"} {
		if q, _ := Parse(in); q.Kind == KindVersion {
			t.Errorf("%q parsed as a version search", in)
		}
	}
}
