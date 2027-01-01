package gcp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// fakeGoogle answers the token endpoints and records the hosts it was asked for.
type fakeGoogle struct{ hosts []string }

func (f *fakeGoogle) RoundTrip(r *http.Request) (*http.Response, error) {
	f.hosts = append(f.hosts, r.URL.Host)
	body := `{"access_token":"t","token_type":"Bearer","expires_in":3600}`
	switch r.URL.Host {
	case "iamcredentials.googleapis.com":
		body = `{"accessToken":"t2","expireTime":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`
	case "oauth2.googleapis.com", "sts.googleapis.com":
	default:
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

type failing struct{ msg string }

func (f failing) Token() (*oauth2.Token, error) { return nil, errors.New(f.msg) }

// TestURLSourceAnswer: what a URL credential source answers does not reach the error.
func TestURLSourceAnswer(t *testing.T) {
	_, err := quietSource{failing{"oauth2/google/externalaccount: status code 403: <html>\ninternal page"}}.Token()
	if err == nil || err.Error() != "oauth2/google/externalaccount: status code 403" {
		t.Errorf("err = %v", err)
	}
	if _, err := (quietSource{failing{"another error"}}).Token(); err == nil || err.Error() != "another error" {
		t.Errorf("err = %v", err)
	}
}

func account(mode string, cred []byte) provider.Account {
	return provider.Account{Params: map[string]string{connections.ParamCredentialMode: mode}, Credential: cred}
}

func TestHubIdentityServiceAccountKey(t *testing.T) {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	key, _ := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "hub@lab.iam.gserviceaccount.com", "private_key_id": "1",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":   "https://oauth2.googleapis.com/token",
	})
	f := &fakeGoogle{}
	p := New(Config{HTTPClient: &http.Client{Transport: f}})
	got, err := p.HubIdentity(context.Background(), account(connections.ModeSAKey, key))
	if err != nil || got != "hub@lab.iam.gserviceaccount.com" {
		t.Fatalf("identity = %q, %v", got, err)
	}
	if len(f.hosts) != 1 || f.hosts[0] != "oauth2.googleapis.com" {
		t.Errorf("hosts = %v", f.hosts)
	}

	// A key of another type is never loaded, even if it reached the database.
	user := []byte(`{"type":"authorized_user","client_id":"a","client_secret":"b","refresh_token":"c"}`)
	if _, err := p.HubIdentity(context.Background(), account(connections.ModeSAKey, user)); err == nil {
		t.Error("authorized_user loaded as a service account key")
	}
}

func TestHubIdentityWorkloadIdentityFederation(t *testing.T) {
	tok := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tok, []byte("subject-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{
		"type":                              "external_account",
		"audience":                          "//iam.googleapis.com/projects/123/locations/global/workloadIdentityPools/pool/providers/oidc",
		"subject_token_type":                "urn:ietf:params:oauth:token-type:jwt",
		"token_url":                         "https://sts.googleapis.com/v1/token",
		"service_account_impersonation_url": "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/hub@lab.iam.gserviceaccount.com:generateAccessToken",
		"credential_source":                 map[string]string{"file": tok},
	})
	f := &fakeGoogle{}
	p := New(Config{HTTPClient: &http.Client{Transport: f}})
	got, err := p.HubIdentity(context.Background(), account(connections.ModeWIFConfig, cfg))
	if err != nil || got != "hub@lab.iam.gserviceaccount.com" {
		t.Fatalf("identity = %q, %v", got, err)
	}
	if strings.Join(f.hosts, ",") != "sts.googleapis.com,iamcredentials.googleapis.com" {
		t.Errorf("hosts = %v", f.hosts)
	}
}
