package search

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// TestCryptoSearch: each key: and tls: filter, combined with
// client and type, and the TLS policy applied when reading.
func TestCryptoSearch(t *testing.T) {
	s, f := setup(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO normalized_types (id, label_es) VALUES ('crypto_key', 'Clave'), ('load_balancer', 'Balanceador'), ('cdn', 'CDN')")
	acme, beta := f.account("ACME", "111111111111"), f.account("Beta", "222222222222")
	res := func(acc int64, typ, name string) int64 {
		return f.id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash)
			VALUES ($1, 'aws', 'x', $2, $3, $3, 'eu-west-1', 'eu-west-1', 'c', '\x00')`, acc, typ, name)
	}
	key := func(rid int64, alg string, bits int, curve, param, usage, managed string, vuln bool) {
		exec(`INSERT INTO resource_crypto (resource_id, kind, name, algorithm, key_bits, key_curve, parameter, usage, managed_by, quantum_vulnerable)
			VALUES ($1, 'key', 'k', $2, nullif($3, 0), nullif($4, ''), nullif($5, ''), $6, $7, $8)`, rid, alg, bits, curve, param, usage, managed, vuln)
	}
	tls := func(rid int64, name, policy string, protocols, ciphers []string, pq bool) {
		exec(`INSERT INTO resource_crypto (resource_id, kind, name, policy, protocols, ciphers, pq_key_exchange)
			VALUES ($1, 'tls', $2, $3, $4, $5, $6)`, rid, name, policy, protocols, ciphers, pq)
	}
	rsa := res(beta, "crypto_key", "signing")
	key(rsa, "rsa", 2048, "", "", "sign", "customer", true)
	mldsa := res(beta, "crypto_key", "pq-signing")
	key(mldsa, "ml-dsa", 0, "", "65", "sign", "customer", false)
	ec := res(acme, "crypto_key", "alias/aws/ebs")
	key(ec, "ec", 256, "P-256", "", "sign", "provider", true)
	aes := res(acme, "crypto_key", "data")
	key(aes, "aes", 256, "", "GCM", "encrypt", "provider", false)
	legacy := res(acme, "load_balancer", "shop-alb")
	tls(legacy, "HTTPS:443", "ELBSecurityPolicy-2016-08", []string{"1.0", "1.1", "1.2"},
		[]string{"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256", "TLS_RSA_WITH_3DES_EDE_CBC_SHA"}, false)
	modern := res(acme, "load_balancer", "api-alb")
	tls(modern, "HTTPS:443", "ELBSecurityPolicy-TLS13-1-2-Res-PQ-2025-09", []string{"1.2", "1.3"},
		[]string{"TLS_AES_128_GCM_SHA256", "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256"}, true)
	cdn := res(beta, "cdn", "E123")
	tls(cdn, "viewer", "TLSv1.2_2021", []string{"1.2", "1.3"}, []string{"TLS_AES_128_GCM_SHA256", "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256"}, true)

	ids := func(p Page) []int64 {
		out := []int64{}
		for _, r := range p.Results {
			out = append(out, r.ResourceID)
		}
		slices.Sort(out)
		return out
	}
	sorted := func(xs ...int64) []int64 { slices.Sort(xs); return xs }
	for q, want := range map[string][]int64{
		"key:*":                              sorted(rsa, mldsa, ec, aes),
		"key:quantum-vulnerable":             sorted(rsa, ec),
		"key:quantum-safe":                   sorted(mldsa, aes),
		"key:alg:rsa-2048":                   {rsa},
		"key:alg:rsa-4096":                   {},
		"key:alg:ec-p256":                    {ec},
		"key:alg:ml-dsa-65":                  {mldsa},
		"key:alg:ml-dsa":                     {mldsa},
		"key:usage:encrypt":                  {aes},
		"key:managed:customer":               sorted(rsa, mldsa),
		"key:quantum-vulnerable client:Beta": {rsa},
		"key:* type:crypto_key client:ACME":  sorted(ec, aes),
		"key:* signing":                      {rsa, mldsa},
		"tls:*":                              sorted(legacy, modern, cdn),
		"tls:weak":                           {legacy},
		"tls:<1.2":                           {legacy},
		"tls:1.3":                            sorted(modern, cdn),
		"tls:no-pq":                          {legacy},
		"tls:pq type:cdn":                    {cdn},
		"tls:policy:2016":                    {legacy},
		"tls:cipher:3des":                    {legacy},
		"tls:* client:Beta":                  {cdn},
	} {
		if got := ids(search(t, s, q, Options{})); !slices.Equal(got, sorted(want...)) {
			t.Errorf("%s = %v, want %v", q, got, sorted(want...))
		}
	}

	// What matched comes with each result, with the policy applied.
	p := search(t, s, "tls:weak", Options{})
	if len(p.Results) != 1 || len(p.Results[0].Crypto) != 1 {
		t.Fatalf("tls:weak = %+v", p.Results)
	}
	m := p.Results[0].Crypto[0]
	if !slices.Equal(m.Weak, []string{"old_protocol", "weak_cipher"}) || !slices.Equal(m.WeakCiphers, []string{"TLS_RSA_WITH_3DES_EDE_CBC_SHA"}) {
		t.Errorf("weak detail = %+v", m)
	}
	p = search(t, s, "key:alg:rsa", Options{})
	if m := p.Results[0].Crypto[0]; m.Algorithm != "rsa" || m.KeyBits != 2048 || m.QuantumVulnerable == nil || !*m.QuantumVulnerable {
		t.Errorf("key detail = %+v", m)
	}

	// A stricter policy changes the result without recalculating anything.
	exec(`INSERT INTO settings (key, value) VALUES ('crypto.policy', '{"min_tls":"1.3","weak_ciphers":["CBC"]}')`)
	if got := ids(search(t, s, "tls:weak", Options{})); !slices.Equal(got, sorted(legacy, modern, cdn)) {
		t.Errorf("tls:weak with a strict policy = %v", got)
	}

	for _, bad := range []string{"key:alg:rot13", "key:usage:fly", "tls:<ssl3", "tls:something", "key:* tls:*", "key:* cert:*"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%s: no error", bad)
		} else if strings.Contains(err.Error(), "SQL") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
