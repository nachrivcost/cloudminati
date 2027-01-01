package cryptography_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/cryptography"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
)

// TestInventory: each certificate, key and policy of the
// scope appears once with all its places, another client's do not, and deleted resources are left out.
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
	exec(`INSERT INTO normalized_types (id, label_es) VALUES ('crypto_key', 'Clave'), ('load_balancer', 'Balanceador'),
		('certificate', 'Certificado'), ('vm', 'VM') ON CONFLICT DO NOTHING`)
	account := func(client, ext string) (int64, int64) {
		c := id("INSERT INTO clients (name) VALUES ($1)", client)
		p := id("INSERT INTO projects (client_id, name) VALUES ($1, 'main')", c)
		return c, id("INSERT INTO cloud_accounts (provider, external_id, name, project_id, status) VALUES ('aws', $1, $1, $2, 'active')", ext, p)
	}
	acmeID, acme := account("ACME", "111111111111")
	_, beta := account("Beta", "222222222222")
	res := func(acc int64, typ, name string, deleted bool) int64 {
		var at *time.Time
		if deleted {
			now := time.Now()
			at = &now
		}
		return id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, arn_or_self_link, region, scope_region,
			collector, content_hash, state, deleted_at) VALUES ($1, 'aws', 'aws.x', $2, $3, $3, 'arn:' || $3, 'eu-west-1', 'eu-west-1', 'c', '\x00', 'Enabled', $4)`,
			acc, typ, name, at)
	}
	key := func(rid int64, alg string, bits int) {
		exec(`INSERT INTO resource_crypto (resource_id, kind, name, algorithm, key_bits, usage, managed_by, quantum_vulnerable)
			VALUES ($1, 'key', 'k', $2, $3, 'sign', 'customer', $2 = 'rsa')`, rid, alg, bits)
	}
	tls := func(rid int64, policy string) {
		exec(`INSERT INTO resource_crypto (resource_id, kind, name, policy, protocols, ciphers, pq_key_exchange)
			VALUES ($1, 'tls', 'HTTPS:443', $2, '{1.2,1.3}', '{TLS_AES_128_GCM_SHA256}', true)`, rid, policy)
	}
	key(res(acme, "crypto_key", "acme-rsa", false), "rsa", 2048)
	key(res(acme, "crypto_key", "acme-gone", true), "rsa", 4096)
	key(res(beta, "crypto_key", "beta-rsa", false), "rsa", 3072)
	tls(res(acme, "load_balancer", "acme-a", false), "P1")
	tls(res(acme, "load_balancer", "acme-b", false), "P1")
	tls(res(beta, "load_balancer", "beta-lb", false), "P2")

	acm := res(acme, "certificate", "acme-cert", false)
	vm := res(acme, "vm", "acme-vm", false)
	betaVM := res(beta, "vm", "beta-vm", false)
	cert := func(fp string) int64 {
		return id(`INSERT INTO certificates (sha256, subject, issuer, serial, not_before, not_after, key_algorithm, key_bits, signature_algorithm, self_signed)
			VALUES ($1, 'CN=' || $1, 'CN=CA', '01', now() - interval '1 day', now() + interval '1 year', 'rsa', 2048, 'SHA256-RSA', false)`, strings.Repeat(fp, 64))
	}
	shared, betaOnly := cert("a"), cert("b")
	ag := id("INSERT INTO agents (kind, name, resource_id, token_hash) VALUES ('host', 'acme-vm', $1, '\\x01')", vm)
	bag := id("INSERT INTO agents (kind, name, resource_id, token_hash) VALUES ('host', 'beta-vm', $1, '\\x02')", betaVM)
	exec("INSERT INTO certificate_locations (certificate_id, resource_id, source) VALUES ($1, $2, 'provider')", shared, acm)
	exec("INSERT INTO certificate_locations (certificate_id, agent_id, source, path) VALUES ($1, $2, 'host_file', '/etc/shop.crt')", shared, ag)
	exec("INSERT INTO certificate_locations (certificate_id, agent_id, source, path) VALUES ($1, $2, 'host_file', '/etc/beta.crt'), ($3, $2, 'host_file', '/etc/shop.crt')", betaOnly, bag, shared)

	svc := cryptography.New(pool)
	inv, err := svc.Inventory(ctx, cryptography.Scope{ClientID: &acmeID})
	if err != nil {
		t.Fatal(err)
	}
	if inv.Scope != "client:ACME" || len(inv.Keys) != 1 || inv.Keys[0].Name != "acme-rsa" || inv.Keys[0].Location.Client != "ACME" {
		t.Errorf("keys = %+v (scope %q)", inv.Keys, inv.Scope)
	}
	if len(inv.TLS) != 2 || inv.TLS[0].Policy != "P1" || inv.TLS[1].Policy != "P1" {
		t.Errorf("tls = %+v", inv.TLS)
	}
	if len(inv.Certificates) != 1 || len(inv.Certificates[0].Locations) != 2 {
		t.Fatalf("certificates = %+v", inv.Certificates)
	}
	if l := inv.Certificates[0].Locations; l[0].Ref != "arn:acme-cert" || l[1].Ref != "arn:acme-vm" || !strings.Contains(l[1].Detail, "/etc/shop.crt") {
		t.Errorf("certificate places = %+v", l)
	}
	all, err := svc.Inventory(ctx, cryptography.Scope{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Keys) != 2 || len(all.TLS) != 3 || len(all.Certificates) != 2 || len(all.Certificates[0].Locations) != 3 {
		t.Errorf("instance: %d keys, %d tls, %+v", len(all.Keys), len(all.TLS), all.Certificates)
	}
	counts, err := svc.Counts(ctx, cryptography.Scope{ClientID: &acmeID})
	if err != nil {
		t.Fatal(err)
	}
	if counts != (cryptography.Counts{Keys: 1, QuantumVulnerable: 1, TLSResources: 2}) {
		t.Errorf("counts = %+v", counts)
	}
	missing := int64(999999)
	if _, err := svc.Inventory(ctx, cryptography.Scope{ClientID: &missing}); err == nil {
		t.Error("unknown client gives a CBOM")
	}
}

func TestForResourceKey(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	var acc, rid int64
	if err := pool.QueryRow(ctx, "INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '1', '1', 'pending') RETURNING id").Scan(&acc); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO normalized_types (id, label_es) VALUES ('crypto_key', 'Clave') ON CONFLICT DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash)
		VALUES ($1, 'aws', 'aws.kms.key', 'crypto_key', 'k', 'k', 'eu-west-1', 'eu-west-1', 'c', '\x00') RETURNING id`, acc).Scan(&rid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO resource_crypto (resource_id, kind, name, algorithm, key_bits, usage, managed_by, quantum_vulnerable) VALUES ($1, 'key', 'k', 'aes', 256, 'encrypt', 'provider', false)", rid); err != nil {
		t.Fatal(err)
	}
	got, err := cryptography.New(pool).ForResource(ctx, rid)
	if err != nil || len(got) != 1 || got[0].Algorithm != "aes" || got[0].PQ != nil || len(got[0].Weak) != 0 {
		t.Errorf("key = %+v, %v", got, err)
	}
}
