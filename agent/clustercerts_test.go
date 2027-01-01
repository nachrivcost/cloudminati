package agent_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// certAPI serves the minimum of a cluster plus cert-manager Certificates and TLS secrets.
func certAPI(t *testing.T, certManager bool, secrets string) (*httptest.Server, *[]string) {
	t.Helper()
	var asked []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+"?"+r.URL.Query().Get("fieldSelector"))
		items := func(xs ...string) { _, _ = fmt.Fprintf(w, `{"metadata":{},"items":[%s]}`, strings.Join(xs, ",")) }
		switch r.URL.Path {
		case "/version":
			_, _ = w.Write([]byte(`{"gitVersion":"v1.34.1"}`))
		case "/api/v1/namespaces/kube-system":
			_, _ = w.Write([]byte(`{"metadata":{"uid":"u-1"}}`))
		case "/api/v1/nodes", "/api/v1/pods", "/apis/apps/v1/replicasets", "/apis/batch/v1/jobs":
			items()
		case "/apis/cert-manager.io/v1/certificates":
			if !certManager {
				http.NotFound(w, r)
				return
			}
			items(`{"metadata":{"namespace":"shop","name":"web"},"spec":{"secretName":"web-tls","dnsNames":["Shop.example.com"],
					"privateKey":{"algorithm":"RSA"}},"status":{"notBefore":"2026-12-01T00:00:00Z","notAfter":"2027-03-01T00:00:00Z"}}`,
				`{"metadata":{"namespace":"shop","name":"api"},"spec":{"secretName":"api-tls","commonName":"api.example.com",
					"privateKey":{"algorithm":"ECDSA","size":384}},"status":{"notAfter":"2027-02-01T00:00:00Z"}}`)
		case "/api/v1/secrets":
			_, _ = w.Write([]byte(secrets))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &asked
}

func TestClusterCertManagerWithoutSecrets(t *testing.T) {
	srv, asked := certAPI(t, true, "")
	var r agentapi.Report
	if err := kube(t, srv).Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Certificates) != 2 {
		t.Fatalf("certificates = %+v", r.Certificates)
	}
	api, web := r.Certificates[0], r.Certificates[1]
	if web.Source != agentapi.CertCertManager || web.Namespace != "shop" || web.Name != "web" || web.SHA256 != "" ||
		web.KeyAlgorithm != "rsa" || web.KeyBits != 2048 || web.SANs[0] != "shop.example.com" || web.NotAfter.Month() != 3 {
		t.Errorf("web = %+v", web)
	}
	if api.KeyAlgorithm != "ecdsa" || api.KeyBits != 384 || api.SANs[0] != "api.example.com" {
		t.Errorf("api = %+v", api)
	}
	for _, p := range *asked {
		if strings.HasPrefix(p, "/api/v1/secrets") {
			t.Error("secrets read without certificates.readTLSSecrets")
		}
	}
}

func TestClusterWithoutCertManager(t *testing.T) {
	srv, _ := certAPI(t, false, "")
	var r agentapi.Report
	if err := kube(t, srv).Collect(context.Background(), &r); err != nil || len(r.Certificates) != 0 {
		t.Fatalf("err %v, certificates %+v", err, r.Certificates)
	}
}

// TestClusterTLSSecrets: tls.crt gives the fingerprint, the Certificate that owns the secret takes
// it, and nothing of tls.key reaches the report.
func TestClusterTLSSecrets(t *testing.T) {
	_, _, ca := newCert(t, "Test CA", nil, true)
	web, webKey, _ := newCert(t, "shop.example.com", ca, false)
	other, _, _ := newCert(t, "legacy.example.com", ca, false)
	keyWithCanary := append([]byte("# "+canaryValue+"\n"), webKey...)
	secret := func(ns, name string, crt, key []byte) string {
		b, _ := json.Marshal(map[string]any{"metadata": map[string]string{"namespace": ns, "name": name},
			"type": "kubernetes.io/tls", "data": map[string]string{
				"tls.crt": base64.StdEncoding.EncodeToString(crt), "tls.key": base64.StdEncoding.EncodeToString(key)}})
		return string(b)
	}
	srv, asked := certAPI(t, true, fmt.Sprintf(`{"metadata":{},"items":[%s,%s]}`,
		secret("shop", "web-tls", web, keyWithCanary), secret("legacy", "old-tls", other, []byte(canaryValue))))
	k := kube(t, srv)
	k.TLSSecrets = true
	var r agentapi.Report
	if err := k.Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), canaryValue) || strings.Contains(string(b), "PRIVATE") {
		t.Fatalf("key material in the report: %s", b)
	}
	got := map[string]agentapi.Certificate{}
	for _, c := range r.Certificates {
		got[c.Source+"/"+c.Namespace+"/"+c.Name] = c
	}
	if c := got["cert_manager/shop/web"]; len(c.SHA256) != 64 || c.Subject != "CN=shop.example.com" {
		t.Errorf("the Certificate did not take its secret: %+v", c)
	}
	if c := got["k8s_secret/legacy/old-tls"]; len(c.SHA256) != 64 {
		t.Errorf("secret outside cert-manager: %+v", c)
	}
	if _, dup := got["k8s_secret/shop/web-tls"]; dup || len(r.Certificates) != 3 {
		t.Errorf("certificates = %v", got)
	}
	found := false
	for _, p := range *asked {
		found = found || p == "/api/v1/secrets?type=kubernetes.io/tls"
	}
	if !found {
		t.Errorf("secrets not listed by type: %v", *asked)
	}
}
