package agent_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newCert(t *testing.T, cn string, ca *testCA, isCA bool) ([]byte, []byte, *testCA) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour),
		IsCA: isCA, BasicConstraintsValid: true,
	}
	if !strings.Contains(cn, " ") {
		tmpl.DNSNames = []string{cn}
	}
	parent, signer := tmpl, key
	if ca != nil {
		parent, signer = ca.cert, ca.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	c, _ := x509.ParseCertificate(der)
	p := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return p, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), &testCA{cert: c, key: key, pem: p}
}

func TestHostCertificates(t *testing.T) {
	root := t.TempDir()
	write := func(path string, data []byte) {
		t.Helper()
		p := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, path string) {
		t.Helper()
		p := filepath.Join(root, path)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	caPEM, _, ca := newCert(t, "Test CA", nil, true)
	shop, shopKey, _ := newCert(t, "shop.example.com", ca, false)
	mail, mailKey, _ := newCert(t, "mail.example.com", ca, false)
	old, _, _ := newCert(t, "old.example.com", ca, false)
	extra, _, _ := newCert(t, "extra.example.com", ca, false)
	der, _ := pem.Decode(mail)

	write("etc/nginx/ssl/shop.crt", append(append([]byte{}, shop...), caPEM...))
	write("etc/nginx/ssl/shop.key", append(append([]byte{}, shopKey...), shop...))
	write("etc/haproxy/mail.pem", append(append([]byte{}, mailKey...), mail...))
	write("srv/app/mail.der", der.Bytes)
	write("etc/letsencrypt/archive/shop/cert1.pem", old)
	write("etc/letsencrypt/archive/shop/cert2.pem", shop)
	link("../../archive/shop/cert2.pem", "etc/letsencrypt/live/shop/cert.pem")
	link("../../archive/shop/cert2.pem", "etc/letsencrypt/live/shop/fullchain.pem")
	write("etc/letsencrypt/live/shop/privkey.pem", shopKey)
	write("usr/share/ca-certificates/mozilla/Test.crt", caPEM)
	link("/usr/share/ca-certificates/mozilla/Test.crt", "etc/ssl/certs/Test.pem")
	write("etc/ssl/certs/ca-certificates.crt", caPEM)
	write("etc/ssl/certs/0a1b2c3d.0", shop)
	write("etc/ssl/certs/intranet.pem", mail)
	write("opt/app/ca.pem", caPEM)
	write("opt/app/tests/fixture.pem", old)
	write("opt/app/node_modules/x/cert.pem", old)
	link("/../../../outside.pem", "opt/escape.pem")
	write("opt/big.pem", append(shop, make([]byte, 1<<20)...))
	write("data/certs/extra.crt", extra)
	write("etc/pki/product-default/479.pem", old)
	// openssl req -x509 marks a self-signed server certificate as a CA.
	self, _, _ := newCert(t, "self.example.com", nil, true)
	write("etc/nginx/ssl/self.pem", self)

	var r agentapi.Report
	if err := (agent.HostCertificates{Root: root, Extra: []string{"/data/certs"}}).Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range r.Certificates {
		got[c.Path] = c.Subject
		if c.Source != agentapi.CertHostFile || len(c.SHA256) != 64 || c.KeyAlgorithm != "ecdsa" {
			t.Errorf("certificate %+v", c)
		}
	}
	want := map[string]string{
		"/data/certs/extra.crt":               "CN=extra.example.com",
		"/etc/haproxy/mail.pem":               "CN=mail.example.com",
		"/etc/letsencrypt/live/shop/cert.pem": "CN=shop.example.com",
		"/etc/nginx/ssl/shop.crt":             "CN=shop.example.com",
		"/etc/ssl/certs/intranet.pem":         "CN=mail.example.com",
		"/srv/app/mail.der":                   "CN=mail.example.com",
		"/etc/nginx/ssl/self.pem":             "CN=self.example.com",
	}
	if len(got) != len(want) {
		t.Errorf("found %v, want %v", got, want)
	}
	for p, s := range want {
		if got[p] != s {
			t.Errorf("%s = %q, want %q", p, got[p], s)
		}
	}
	// Nothing of a key reaches the report.
	b := strings.Builder{}
	for _, c := range r.Certificates {
		b.WriteString(c.Subject + c.Issuer + c.Serial + strings.Join(c.SANs, ","))
	}
	if strings.Contains(b.String(), "PRIVATE") {
		t.Error("key material in the report")
	}
}
