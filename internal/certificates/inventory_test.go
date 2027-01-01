package certificates_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/certificates"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
)

// TestInventory: a certificate in ACM and on a machine is one entry with both places, the ALB that
// uses it shows it, and the overview counts are the list they open.
func TestInventory(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	id := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(ctx, sql+" RETURNING id", args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO normalized_types (id, label_es) VALUES ('certificate', 'Certificado'), ('vm', 'VM'), ('load_balancer', 'Balanceador') ON CONFLICT DO NOTHING")
	account := func(client, ext string) int64 {
		c := id("INSERT INTO clients (name) VALUES ($1)", client)
		p := id("INSERT INTO projects (client_id, name) VALUES ($1, 'main')", c)
		return id("INSERT INTO cloud_accounts (provider, external_id, name, project_id, status) VALUES ('aws', $1, $1, $2, 'active')", ext, p)
	}
	acme, beta := account("ACME", "111111111111"), account("Beta", "222222222222")
	res := func(acc int64, typ, ptype, name, arn, attrs string) int64 {
		return id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, arn_or_self_link, region, scope_region,
			collector, content_hash, attributes) VALUES ($1, 'aws', $3, $2, $4, $4, $5, 'eu-west-1', 'eu-west-1', 'c', '\x00', $6::jsonb)`,
			acc, typ, ptype, name, arn, attrs)
	}
	alb := "arn:aws:elasticloadbalancing:eu-west-1:111111111111:loadbalancer/app/shop/1"
	acm := res(acme, "certificate", "aws.acm.certificate", "shop.example.com", "arn:aws:acm:eu-west-1:111111111111:certificate/1",
		`{"in_use_by": ["`+alb+`"]}`)
	lb := res(acme, "load_balancer", "aws.elbv2.load_balancer", "shop", alb, "{}")
	vm := res(beta, "vm", "aws.ec2.instance", "web-1", "", "{}")
	cert := func(fp string, notAfter time.Time, bits int, sig string) int64 {
		return id(`INSERT INTO certificates (sha256, subject, issuer, serial, sans, not_before, not_after, key_algorithm, key_bits, signature_algorithm, self_signed)
			VALUES ($1, 'CN=x', 'CN=CA', '01', '{shop.example.com}', now() - interval '1 year', $2, 'rsa', $3, $4, false)`,
			strings.Repeat(fp, 64), notAfter, bits, sig)
	}
	now := time.Now()
	shared := cert("a", now.Add(10*24*time.Hour), 1024, "SHA1-RSA")
	other := cert("b", now.Add(-24*time.Hour), 2048, "SHA256-RSA")
	ag := id("INSERT INTO agents (kind, name, resource_id, token_hash) VALUES ('host', 'web-1', $1, '\\x01')", vm)
	exec("INSERT INTO certificate_locations (certificate_id, resource_id, source) VALUES ($1, $2, 'provider')", shared, acm)
	exec("INSERT INTO certificate_locations (certificate_id, agent_id, source, path) VALUES ($1, $2, 'host_file', '/etc/nginx/shop.crt'), ($3, $2, 'host_file', '/etc/old.pem')",
		shared, ag, other)
	exec(`INSERT INTO certificate_locations (agent_id, source, k8s_namespace, k8s_kind, k8s_name, not_after, key_algorithm, key_bits, sans)
		VALUES ($1, 'cert_manager', 'shop', 'Certificate', 'web', $2, 'rsa', 2048, '{pay.example.com}')`, ag, now.Add(100*24*time.Hour))

	// A GCP load balancer without proxies keeps a null.
	exec("UPDATE resources SET provider = 'gcp' WHERE id = $1", acm)
	nlb := res(acme, "load_balancer", "gcp.lb.regional", "ilb", "ilb", `{"target_proxies": null}`)

	svc := certificates.New(pool)
	if _, err := svc.ForResource(ctx, nlb); err != nil {
		t.Errorf("load balancer without proxies: %v", err)
	}
	page, err := svc.List(ctx, certificates.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 {
		t.Fatalf("entries = %+v", page.Entries)
	}
	first := page.Entries[0]
	if first.Key != strings.Repeat("b", 64) || first.Status != "expired" {
		t.Errorf("expired first: %+v", first)
	}
	sharedKey := strings.Repeat("a", 64)
	d, err := svc.Get(ctx, sharedKey)
	if err != nil {
		t.Fatal(err)
	}
	if d.Locations != 2 || len(d.Places) != 2 || len(d.Clients) != 2 || len(d.Weak) != 2 || d.Status != "expiring" {
		t.Errorf("shared certificate = %+v", d)
	}
	for _, p := range d.Places {
		if p.Resource == nil || p.Client == nil || p.Account == nil {
			t.Errorf("place without hierarchy: %+v", p)
		}
	}
	if len(d.UsedBy) != 1 || d.UsedBy[0].ID != lb {
		t.Errorf("used by = %+v, want the ALB", d.UsedBy)
	}
	rc, err := svc.ForResource(ctx, lb)
	if err != nil || len(rc.Uses) != 1 || rc.Uses[0].Key != sharedKey {
		t.Errorf("ALB certificates = %+v, %v", rc, err)
	}
	rc, err = svc.ForResource(ctx, vm)
	if err != nil || len(rc.Agent) != 3 {
		t.Errorf("VM certificates = %+v, %v", rc, err)
	}

	// Each count is the total of the list it opens, in each scope.
	for _, sc := range []certificates.Scope{{}, {AccountID: &acme}, {AccountID: &beta}} {
		c, err := svc.Counts(ctx, sc)
		if err != nil {
			t.Fatal(err)
		}
		for status, n := range map[string]int64{"": c.Total, "expired": c.Expired, "expiring": c.Expiring, "weak": c.Weak} {
			p, err := svc.List(ctx, certificates.Filter{Scope: sc, Status: status})
			if err != nil {
				t.Fatal(err)
			}
			if p.Total != n {
				t.Errorf("scope %+v status %q: count %d, list %d", sc, status, n, p.Total)
			}
		}
	}
	c, _ := svc.Counts(ctx, certificates.Scope{AccountID: &acme})
	if c != (certificates.Counts{Total: 1, Expiring: 1, Weak: 1}) {
		t.Errorf("ACME counts = %+v", c)
	}
	if p, _ := svc.List(ctx, certificates.Filter{Query: "pay"}); p.Total != 1 || !strings.HasPrefix(p.Entries[0].Key, "loc-") {
		t.Errorf("query pay = %+v", p)
	}
	if _, err := svc.Get(ctx, strings.Repeat("f", 64)); err != certificates.ErrNotFound {
		t.Errorf("unknown: %v", err)
	}
}
