package syncer

import (
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

func balancer(id, policy string, protocols ...string) provider.Resource {
	return provider.Resource{ProviderType: "fake.lb.balancer", NativeID: id, Name: id, Region: provider.Global,
		Attributes: map[string]any{"tls": []map[string]any{{"listener": "HTTPS:443", "policy": policy}}},
		Crypto: []provider.Crypto{{Kind: provider.CryptoTLS, Name: "HTTPS:443", Policy: policy, Protocols: protocols,
			Ciphers: []string{"ECDHE-RSA-AES128-GCM-SHA256", "TLS_AES_128_GCM_SHA256"}}}}
}

func TestCrypto(t *testing.T) {
	e := setup(t)
	key := provider.Resource{ProviderType: "fake.kms.key", NativeID: "k1", Name: "k1", Region: provider.Global, State: "Enabled",
		Attributes: map[string]any{"key_spec": "RSA_2048"},
		Crypto:     []provider.Crypto{{Kind: provider.CryptoKey, Name: "k1", Algorithm: "rsa", Bits: 2048, Usage: "sign", ManagedBy: "customer"}}}
	e.fake.set(scopeFiles, balancer("lb1", "old", "TLSv1", "1.2"), key)
	if res := e.sync(t); res.Stats.Created != 2 {
		t.Fatalf("first sync: %+v", res)
	}
	// Protocols are normalized and sorted, OpenSSL names become IANA ones and RSA is quantum-vulnerable.
	if n := e.count(t, `SELECT count(*) FROM resource_crypto WHERE kind = 'tls' AND protocols = '{1.0,1.2}' AND pq_key_exchange = false
		AND ciphers = '{TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,TLS_AES_128_GCM_SHA256}'`); n != 1 {
		t.Fatalf("tls rows = %d, want 1", n)
	}
	if n := e.count(t, "SELECT count(*) FROM resource_crypto WHERE kind = 'key' AND algorithm = 'rsa' AND key_bits = 2048 AND quantum_vulnerable"); n != 1 {
		t.Fatalf("key rows = %d, want 1", n)
	}

	// A policy change rewrites the rows and is a change of the tls attribute.
	e.fake.set(scopeFiles, balancer("lb1", "new", "1.2", "1.3"), key)
	if res := e.sync(t); res.Stats.Updated != 1 {
		t.Fatalf("second sync: %+v", res.Stats)
	}
	if n := e.count(t, "SELECT count(*) FROM resource_crypto WHERE policy = 'new' AND protocols = '{1.2,1.3}'"); n != 1 {
		t.Fatalf("rows after the change = %d", n)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE field = 'tls'"); n != 1 {
		t.Fatalf("tls change events = %d, want 1", n)
	}

	// Without access to the TLS settings the stored ones stay and nothing is recorded.
	blind := provider.Resource{ProviderType: "fake.lb.balancer", NativeID: "lb1", Name: "lb1", Region: provider.Global,
		Attributes: map[string]any{provider.AttrTLSUnavailable: "AccessDenied"}}
	e.fake.set(scopeFiles, blind, key)
	e.sync(t)
	if n := e.count(t, "SELECT count(*) FROM resource_crypto WHERE policy = 'new'"); n != 1 {
		t.Fatalf("tls rows kept = %d, want 1", n)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE field = 'tls'"); n != 1 {
		t.Fatalf("tls change events = %d, want 1", n)
	}
	if n := e.count(t, "SELECT count(*) FROM resources WHERE native_id = 'lb1' AND attributes->'tls'->0->>'policy' = 'new'"); n != 1 {
		t.Fatal("tls attribute not kept")
	}

	// The first settings read after a denial are stored but are not a change; the next ones are.
	lb2 := provider.Resource{ProviderType: "fake.lb.balancer", NativeID: "lb2", Name: "lb2", Region: provider.Global}
	e.fake.set(scopeFiles, blind, key, lb2)
	e.sync(t)
	lb2.Attributes = map[string]any{provider.AttrTLSUnavailable: "AccessDenied"}
	e.fake.set(scopeFiles, blind, key, lb2)
	e.sync(t)
	e.fake.set(scopeFiles, blind, key, balancer("lb2", "old", "1.2"))
	e.sync(t)
	if n := e.count(t, `SELECT count(*) FROM resource_crypto c JOIN resources r ON r.id = c.resource_id
		WHERE r.native_id = 'lb2' AND c.policy = 'old' AND NOT r.attributes ? 'tls_unavailable'`); n != 1 {
		t.Fatalf("tls rows once readable = %d, want 1", n)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE field = 'tls'"); n != 1 {
		t.Fatalf("tls change events once readable = %d, want 1", n)
	}
	e.fake.set(scopeFiles, blind, key, balancer("lb2", "new", "1.2"))
	e.sync(t)
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE field = 'tls'"); n != 2 {
		t.Fatalf("tls change events after a real change = %d, want 2", n)
	}

	// A deleted resource leaves no rows; an unknown algorithm fails the scope.
	e.fake.set(scopeFiles, key)
	e.sync(t)
	if n := e.count(t, "SELECT count(*) FROM resource_crypto WHERE kind = 'tls'"); n != 0 {
		t.Fatalf("tls rows after delete = %d", n)
	}
	bad := key
	bad.Crypto = []provider.Crypto{{Kind: provider.CryptoKey, Name: "k1", Algorithm: "rot13"}}
	e.fake.set(scopeFiles, bad)
	if res := e.sync(t); res.Status == StatusCompleted {
		t.Fatalf("an unknown algorithm completed the sync: %+v", res)
	}
}
