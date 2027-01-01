package search

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestCertificateSearch: certificates across clients with their hierarchy.
func TestCertificateSearch(t *testing.T) {
	s, f := setup(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO normalized_types (id, label_es) VALUES ('certificate', 'Certificado'), ('k8s_cluster', 'Cluster')")
	acme, beta := f.account("ACME", "111111111111"), f.account("Beta", "222222222222")
	res := func(acc int64, typ, name string) int64 {
		return f.id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash)
			VALUES ($1, 'aws', 'x', $2, $3, $3, 'eu-west-1', 'eu-west-1', 'c', '\x00')`, acc, typ, name)
	}
	day := 24 * time.Hour
	cert := func(fp, subject, issuer string, sans []string, notAfter time.Time, alg string, bits int, sig string) int64 {
		return f.id(`INSERT INTO certificates (sha256, subject, issuer, serial, sans, not_before, not_after, key_algorithm, key_bits, signature_algorithm, self_signed)
			VALUES ($1, $2, $3, '01', $4, now() - interval '400 days', $5, $6, $7, $8, false)`, strings.Repeat(fp, 64), subject, issuer, sans, notAfter, alg, bits, sig)
	}
	now := time.Now()
	legacy := cert("a", "CN=shop.example.com", "CN=Old CA", []string{"shop.example.com"}, now.Add(10*day), "rsa", 1024, "SHA1-RSA")
	wild := cert("b", "CN=*.example.com", "CN=R11,O=Let's Encrypt", []string{"*.example.com", "example.com"}, now.Add(-2*day), "ecdsa", 256, "ECDSA-SHA384")
	good := cert("c", "CN=api.other.org", "CN=Amazon RSA 2048 M02", []string{"api.other.org"}, now.Add(200*day), "rsa", 2048, "SHA256-RSA")

	acm := res(acme, "certificate", "shop-acm")
	exec("INSERT INTO certificate_locations (certificate_id, resource_id, source) VALUES ($1, $2, 'provider')", legacy, acm)
	acm2 := res(beta, "certificate", "api-acm")
	exec("INSERT INTO certificate_locations (certificate_id, resource_id, source) VALUES ($1, $2, 'provider')", good, acm2)
	vm := f.resource(beta, "web-1", "i-1", "eu-west-1", nil)
	cluster := res(beta, "k8s_cluster", "eks-shop")
	agent := func(kind, name string, resource *int64) int64 {
		return f.id("INSERT INTO agents (kind, name, resource_id, token_hash) VALUES ($1, $2, $3, sha256(convert_to($2::text, 'UTF8')))", kind, name, resource)
	}
	vmAgent, clusterAgent, loose := agent("host", "web-1", &vm), agent("cluster", "eks", &cluster), agent("host", "lost", nil)
	exec("INSERT INTO certificate_locations (certificate_id, agent_id, source, path) VALUES ($1, $2, 'host_file', '/etc/nginx/ssl/shop.crt')", legacy, vmAgent)
	exec("INSERT INTO certificate_locations (certificate_id, agent_id, source, path) VALUES ($1, $2, 'host_file', '/etc/ssl/wild.pem')", wild, vmAgent)
	exec(`INSERT INTO certificate_locations (agent_id, source, k8s_namespace, k8s_kind, k8s_name, not_after, key_algorithm, key_bits, sans)
		VALUES ($1, 'cert_manager', 'shop', 'Certificate', 'web', $2, 'rsa', 2048, '{pay.example.com}')`, clusterAgent, now.Add(5*day))
	exec("INSERT INTO certificate_locations (certificate_id, agent_id, source, path) VALUES ($1, $2, 'host_file', '/srv/x.pem')", legacy, loose)

	ids := func(p Page) []int64 {
		out := []int64{}
		for _, r := range p.Results {
			out = append(out, r.ResourceID)
		}
		slices.Sort(out)
		return out
	}
	sorted := func(xs ...int64) []int64 { slices.Sort(xs); return xs }

	p := search(t, s, "cert:expires<30d", Options{})
	if got := ids(p); !slices.Equal(got, sorted(acm, vm, cluster)) {
		t.Fatalf("expires<30d = %v, want acm %d, vm %d, cluster %d", got, acm, vm, cluster)
	}
	if p.CertificatesUnlinked != 1 {
		t.Errorf("unlinked = %d, want the agent without resource", p.CertificatesUnlinked)
	}
	for _, r := range p.Results {
		if r.Client.Name == "" || r.Account.ExternalID == "" {
			t.Errorf("result %d without hierarchy: %+v", r.ResourceID, r)
		}
		if r.ResourceID == vm && (len(r.Certificates) != 1 || r.Certificates[0].Location != "/etc/nginx/ssl/shop.crt" || r.Certificates[0].Status != "expiring") {
			t.Errorf("vm certificates = %+v", r.Certificates)
		}
		if r.ResourceID == cluster && r.Certificates[0].Location != "shop/Certificate/web" {
			t.Errorf("cluster certificates = %+v", r.Certificates)
		}
	}

	p = search(t, s, "cert:weak", Options{})
	if got := ids(p); !slices.Equal(got, sorted(acm, vm)) {
		t.Fatalf("weak = %v", got)
	}
	if w := p.Results[0].Certificates[0].Weak; !slices.Contains(w, "short_rsa_key") || !slices.Contains(w, "weak_signature") {
		t.Errorf("weak reasons = %v", w)
	}
	// Raising the minimum RSA size changes the answer without recalculating anything.
	exec(`INSERT INTO settings (key, value) VALUES ('certificates.policy', '{"min_rsa_bits": 3072, "weak_hashes": [], "expiring_days": 30}')`)
	if got := ids(search(t, s, "cert:weak", Options{})); !slices.Equal(got, sorted(acm, acm2, vm, cluster)) {
		t.Fatalf("weak with 3072 bits = %v", got)
	}
	exec("DELETE FROM settings WHERE key = 'certificates.policy'")

	if got := ids(search(t, s, "cert:expired", Options{})); !slices.Equal(got, []int64{vm}) {
		t.Errorf("expired = %v", got)
	}
	if got := ids(search(t, s, "cert:domain:*.example.com", Options{})); !slices.Equal(got, sorted(acm, vm, cluster)) {
		t.Errorf("domain *.example.com = %v", got)
	}
	// An exact name also finds the wildcard that covers it.
	if got := ids(search(t, s, "cert:domain:www.example.com", Options{})); !slices.Equal(got, []int64{vm}) {
		t.Errorf("domain www.example.com = %v", got)
	}
	if got := ids(search(t, s, "cert:issuer:amazon", Options{})); !slices.Equal(got, []int64{acm2}) {
		t.Errorf("issuer = %v", got)
	}
	if got := ids(search(t, s, "cert:alg:rsa-1024", Options{})); !slices.Equal(got, sorted(acm, vm)) {
		t.Errorf("alg rsa-1024 = %v", got)
	}
	if got := ids(search(t, s, "cert:alg:sha1", Options{})); !slices.Equal(got, sorted(acm, vm)) {
		t.Errorf("alg sha1 = %v", got)
	}
	if got := ids(search(t, s, "cert:sha256:"+strings.Repeat("c", 64), Options{})); !slices.Equal(got, []int64{acm2}) {
		t.Errorf("sha256 = %v", got)
	}
	if got := ids(search(t, s, "cert:weak client:Beta", Options{})); !slices.Equal(got, []int64{vm}) {
		t.Errorf("weak in Beta = %v", got)
	}
	if got := ids(search(t, s, "cert:all pay", Options{})); !slices.Equal(got, []int64{cluster}) {
		t.Errorf("cert:all pay = %v", got)
	}
	// A bare name hints at the certificates that carry it, the wildcard included.
	if h := search(t, s, "shop.example.com", Options{}).Certificates; h == nil || h.Count != 4 || h.Query != "cert:domain:shop.example.com" {
		t.Errorf("hint = %+v", h)
	}
	if _, err := Parse("cert:strong"); !errors.Is(err, ErrCertFilter) {
		t.Errorf("unknown filter: %v", err)
	}
}
