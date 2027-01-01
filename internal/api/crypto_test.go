package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

func TestCryptoAPI(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	ctx := context.Background()
	pool := ta.api.Pool
	id := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(ctx, sql+" RETURNING id", args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	c := id("INSERT INTO clients (name) VALUES ('ACME')")
	p := id("INSERT INTO projects (client_id, name) VALUES ($1, 'web')", c)
	acc := id("INSERT INTO cloud_accounts (provider, external_id, name, project_id, status) VALUES ('aws', '111111111111', 'prod', $1, 'active')", p)
	lb := id(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, arn_or_self_link, region, scope_region, collector, content_hash)
		VALUES ($1, 'aws', 'aws.elbv2.load_balancer', 'load_balancer', 'shop', 'shop', 'arn:aws:elasticloadbalancing:eu-west-1:111111111111:loadbalancer/app/shop/1',
		'eu-west-1', 'eu-west-1', 'c', '\x00')`, acc)
	if _, err := pool.Exec(ctx, `INSERT INTO resource_crypto (resource_id, kind, name, policy, protocols, ciphers, pq_key_exchange)
		VALUES ($1, 'tls', 'HTTPS:443', 'ELBSecurityPolicy-2016-08', '{1.0,1.1,1.2}', '{TLS_RSA_WITH_3DES_EDE_CBC_SHA}', false)`, lb); err != nil {
		t.Fatal(err)
	}

	var entries struct {
		Entries []struct {
			Kind string   `json:"kind"`
			Weak []string `json:"weak"`
		} `json:"entries"`
	}
	if code := user.do("GET", "/api/resources/"+strconv.FormatInt(lb, 10)+"/crypto", nil, &entries); code != 200 ||
		len(entries.Entries) != 1 || len(entries.Entries[0].Weak) != 2 {
		t.Errorf("resource crypto: %d %+v", code, entries)
	}
	if code := user.do("PUT", "/api/crypto-policy", cryptoinv.DefaultPolicy, nil); code != 403 {
		t.Errorf("user changes the policy: %d", code)
	}
	if code := admin.do("PUT", "/api/crypto-policy", map[string]any{"min_tls": "2.0"}, nil); code != 400 {
		t.Errorf("invalid policy: %d", code)
	}
	var got cryptoPolicyJSON
	if code := admin.do("PUT", "/api/crypto-policy", cryptoinv.Policy{MinTLS: "1.0"}, &got); code != 200 || got.Policy.MinTLS != "1.0" || got.Policy.WeakCiphers == nil {
		t.Errorf("put: %d %+v", code, got)
	}
	// The policy now accepts TLS 1.0 and no cipher is weak: it applies when reading.
	var ov overviewJSON
	if code := user.do("GET", "/api/clients/"+strconv.FormatInt(c, 10)+"/overview", nil, &ov); code != 200 || ov.Crypto == nil ||
		ov.Crypto.TLSResources != 1 || ov.Crypto.NoPQ != 1 || ov.Crypto.Weak != 0 {
		t.Errorf("overview crypto: %d %+v", code, ov.Crypto)
	}

	resp, err := user.http.Get(user.base + "/api/cbom?client_id=" + strconv.FormatInt(c, 10))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var bom struct {
		SpecVersion string `json:"specVersion"`
		Components  []struct {
			Name string `json:"name"`
		} `json:"components"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&bom); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/vnd.cyclonedx+json" ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "cbom-client-ACME.cdx.json") || bom.SpecVersion != "1.7" || len(bom.Components) != 3 {
		t.Errorf("cbom: %d %v %+v", resp.StatusCode, resp.Header, bom)
	}
	if code := user.do("GET", "/api/cbom?client_id=999999", nil, nil); code != http.StatusNotFound {
		t.Errorf("unknown client: %d", code)
	}
}
