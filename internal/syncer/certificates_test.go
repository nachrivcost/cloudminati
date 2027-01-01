package syncer

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

func selfSigned(t *testing.T, cn string, serial int64) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: cn}, DNSNames: []string{cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Duration(serial) * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func cert(id string, der []byte) provider.Resource {
	return provider.Resource{ProviderType: "fake.tls.certificate", NativeID: id, Name: id, Region: provider.Global,
		Attributes: map[string]any{"type": "IMPORTED"}, Certificate: der}
}

func TestCertificates(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	first := selfSigned(t, "shop.example.com", 30)
	// The same certificate imported twice is one fingerprint with two locations.
	e.fake.set(scopeFiles, cert("arn:cert/1", first), cert("arn:cert/2", first))
	if res := e.sync(t); res.Stats.Created != 2 {
		t.Fatalf("first sync: %+v", res)
	}
	if n := e.count(t, "SELECT count(*) FROM certificates"); n != 1 {
		t.Fatalf("certificates = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM certificate_locations l JOIN certificates c ON c.id = l.certificate_id
		WHERE l.source = 'provider' AND c.sans = '{shop.example.com}' AND c.key_algorithm = 'ecdsa' AND l.key_bits = 256`); n != 2 {
		t.Fatalf("locations = %d, want 2", n)
	}
	var fp string
	if err := e.pool.QueryRow(ctx, "SELECT attributes->>'fingerprint' FROM resources WHERE native_id = 'arn:cert/1'").Scan(&fp); err != nil || len(fp) != 64 {
		t.Fatalf("fingerprint attribute %q: %v", fp, err)
	}

	// A renewal keeps the resource and records the new fingerprint; a deleted resource
	// leaves no location.
	e.fake.set(scopeFiles, cert("arn:cert/1", selfSigned(t, "shop.example.com", 60)))
	if res := e.sync(t); res.Stats.Updated != 1 || res.Stats.Deleted != 1 {
		t.Fatalf("second sync: %+v", res.Stats)
	}
	if n := e.count(t, "SELECT count(*) FROM change_events WHERE field = 'fingerprint' AND old_value = to_jsonb($1::text)", fp); n != 1 {
		t.Fatalf("fingerprint change events = %d, want 1", n)
	}
	if n := e.count(t, "SELECT count(*) FROM certificate_locations"); n != 1 {
		t.Fatalf("locations after renewal = %d, want 1", n)
	}
	if n := e.count(t, "SELECT count(*) FROM certificates"); n != 2 {
		t.Fatalf("certificates after renewal = %d, want 2", n)
	}

	e.fake.set(scopeFiles, provider.Resource{ProviderType: "fake.tls.certificate", NativeID: "bad", Region: provider.Global, Certificate: []byte("x")})
	if res := e.sync(t); res.Status == StatusCompleted {
		t.Fatalf("an unparsable certificate completed the sync: %+v", res)
	}
}
