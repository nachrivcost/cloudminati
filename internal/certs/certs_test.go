package certs

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

type issued struct {
	der  []byte
	cert *x509.Certificate
	key  crypto.Signer
}

func issue(t *testing.T, key crypto.Signer, cn string, ca bool, parent *issued) issued {
	t.Helper()
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(90 * 24 * time.Hour),
		IsCA:                  ca,
		BasicConstraintsValid: true,
	}
	if !ca {
		tpl.DNSNames = []string{cn, "WWW." + cn + "."}
	}
	parentCert, signer := tpl, key
	if parent != nil {
		parentCert, signer = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, parentCert, key.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return issued{der: der, cert: c, key: key}
}

func rsaKey(t *testing.T, bits int) crypto.Signer {
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func ecKey(t *testing.T, c elliptic.Curve) crypto.Signer {
	k, err := ecdsa.GenerateKey(c, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestParseKeys(t *testing.T) {
	_, ed, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		key   crypto.Signer
		alg   string
		bits  int
		curve string
	}{
		{"rsa2048", rsaKey(t, 2048), KeyRSA, 2048, ""},
		{"rsa4096", rsaKey(t, 4096), KeyRSA, 4096, ""},
		{"p256", ecKey(t, elliptic.P256()), KeyECDSA, 256, "P-256"},
		{"p384", ecKey(t, elliptic.P384()), KeyECDSA, 384, "P-384"},
		{"ed25519", ed, KeyEd25519, 256, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in, err := Parse(issue(t, c.key, "a.example.com", false, nil).der)
			if err != nil {
				t.Fatal(err)
			}
			if in.KeyAlgorithm != c.alg || in.KeyBits != c.bits || in.KeyCurve != c.curve {
				t.Fatalf("key = %s/%d/%s, want %s/%d/%s", in.KeyAlgorithm, in.KeyBits, in.KeyCurve, c.alg, c.bits, c.curve)
			}
			if !in.SelfSigned || in.IsCA {
				t.Fatalf("self-signed leaf: self=%v ca=%v", in.SelfSigned, in.IsCA)
			}
			if !slices.Equal(in.SANs, []string{"a.example.com", "www.a.example.com"}) {
				t.Fatalf("sans = %v", in.SANs)
			}
			if len(in.SHA256) != 64 {
				t.Fatalf("fingerprint %q", in.SHA256)
			}
		})
	}
}

// The fixtures were made with OpenSSL: Go refuses to sign with SHA-1 and MD5.
func TestFixtures(t *testing.T) {
	cases := []struct {
		file, fingerprint, sig string
		bits                   int
	}{
		{"rsa1024-sha1.pem", "5468c874794bc8c6ea9dcfa4dd62dc06f282aedaa67ad4b763f329d2ffeeaa36", "SHA1-RSA", 1024},
		{"rsa2048-md5.pem", "e5633ffbce87be9b9bff5cf0e01a2f22070c2acc9b27c3c045e27bd1ce929670", "MD5-RSA", 2048},
	}
	for _, c := range cases {
		data, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		b, err := LeafPEM(data)
		if err != nil {
			t.Fatal(err)
		}
		if b.Info.SHA256 != c.fingerprint || b.Info.SignatureAlgorithm != c.sig || b.Info.KeyBits != c.bits {
			t.Fatalf("%s: %+v", c.file, b.Info)
		}
		if got := DefaultPolicy.Weak(b.Info.KeyAlgorithm, b.Info.KeyBits, b.Info.SignatureAlgorithm); len(got) == 0 {
			t.Fatalf("%s: not weak", c.file)
		}
	}
}

func TestChainLeafAndKeysSkipped(t *testing.T) {
	ca := issue(t, ecKey(t, elliptic.P384()), "Test CA", true, nil)
	leaf := issue(t, ecKey(t, elliptic.P256()), "shop.example.com", false, &ca)
	keyDER, err := x509.MarshalPKCS8PrivateKey(leaf.key)
	if err != nil {
		t.Fatal(err)
	}
	var bundle bytes.Buffer
	// HAProxy order: key, leaf, chain.
	_ = pem.Encode(&bundle, &pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	_ = pem.Encode(&bundle, &pem.Block{Type: "CERTIFICATE", Bytes: ca.der})
	_ = pem.Encode(&bundle, &pem.Block{Type: "CERTIFICATE", Bytes: leaf.der})

	blocks := ParsePEM(bundle.Bytes())
	if len(blocks) != 2 {
		t.Fatalf("blocks = %d, want 2", len(blocks))
	}
	for _, b := range blocks {
		if bytes.Contains(b.DER, keyDER) {
			t.Fatal("a block kept the private key")
		}
	}
	l, err := Leaf(blocks)
	if err != nil {
		t.Fatal(err)
	}
	if l.Info.Subject != "CN=shop.example.com" || l.Info.SelfSigned || !strings.Contains(l.Info.Issuer, "Test CA") {
		t.Fatalf("leaf = %+v", l.Info)
	}
	if _, err := LeafPEM([]byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n")); err != ErrNoCertificate {
		t.Fatalf("key only: err = %v", err)
	}
}

func TestPolicy(t *testing.T) {
	p := DefaultPolicy
	if got := p.Weak(KeyRSA, 2048, "SHA256-RSA"); len(got) != 0 {
		t.Fatalf("rsa2048 sha256 weak: %v", got)
	}
	if got := p.Weak(KeyRSA, 1024, "SHA1-RSA"); !slices.Equal(got, []string{ReasonShortRSA, ReasonWeakHash}) {
		t.Fatalf("rsa1024 sha1: %v", got)
	}
	if got := p.Weak(KeyECDSA, 256, "ECDSA-SHA256"); len(got) != 0 {
		t.Fatalf("p256: %v", got)
	}
	// Changing the policy changes the answer without touching the stored data.
	p.MinRSABits, p.WeakHashes = 4096, []string{"SHA256"}
	if got := p.Weak(KeyRSA, 2048, "SHA256-RSA"); len(got) != 2 {
		t.Fatalf("stricter policy: %v", got)
	}
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		after time.Time
		want  string
	}{
		{now.Add(-time.Second), StatusExpired},
		{now, StatusExpired},
		{now.AddDate(0, 0, 10), StatusExpiring},
		{now.AddDate(0, 0, 31), StatusValid},
	} {
		if got := DefaultPolicy.Status(c.after, now); got != c.want {
			t.Fatalf("status(%s) = %s, want %s", c.after, got, c.want)
		}
	}
	if err := (Policy{MinRSABits: 2048, ExpiringDays: 30, WeakHashes: []string{"SHA3"}}).Validate(); err == nil {
		t.Fatal("unknown hash accepted")
	}
	if err := DefaultPolicy.Validate(); err != nil {
		t.Fatal(err)
	}
}

// TestHugeKey: checking the signature of a key of any size would take minutes of CPU.
func TestHugeKey(t *testing.T) {
	c := &x509.Certificate{
		RawSubject: []byte("x"), RawIssuer: []byte("x"), SignatureAlgorithm: x509.SHA256WithRSA, Signature: make([]byte, 1<<16),
		PublicKey: &rsa.PublicKey{N: new(big.Int).SetBit(big.NewInt(1), 1<<19-1, 1), E: 65537},
	}
	start := time.Now()
	if !selfSigned(c) || time.Since(start) > time.Second {
		t.Errorf("took %s", time.Since(start))
	}
}

// TestOddCertificates: a certificate with dates or names over what the inventory stores.
func TestOddCertificates(t *testing.T) {
	key := ecKey(t, elliptic.P256())
	issueOdd := func(notAfter time.Time, names ...string) []byte {
		tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "a"}, NotBefore: time.Now(), NotAfter: notAfter, DNSNames: names}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, key.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		return der
	}
	in, err := Parse(issueOdd(time.Now().Add(time.Hour), "ok.example.com", strings.Repeat("a", 5000)))
	if err != nil || !slices.Equal(in.SANs, []string{"ok.example.com"}) {
		t.Errorf("sans = %.200v %v", in.SANs, err)
	}
	odd := issueOdd(time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC))
	if in, err := Parse(odd); err != nil || in.NotAfter.Year() != 9999 {
		t.Errorf("the last valid date: %v %v", in.NotAfter, err)
	}
}
