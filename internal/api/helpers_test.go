package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/catalog"
	"github.com/nachrivcost/cloudminati/internal/certificates"
	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptography"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/discovery"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/metadata"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/registries"
	"github.com/nachrivcost/cloudminati/internal/retention"
	"github.com/nachrivcost/cloudminati/internal/scanner"
	"github.com/nachrivcost/cloudminati/internal/search"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/store"
	"github.com/nachrivcost/cloudminati/providers/aws"
)

const testPassword = "correct horse battery"

type testAPI struct {
	srv  *httptest.Server
	auth *auth.Service
	api  *api
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	pool := dbtest.Pool(t)
	as, err := auth.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, u := range []auth.NewUser{
		{Email: "admin@example.com", Role: auth.RoleAdmin, Password: testPassword},
		{Email: "user@example.com", Role: auth.RoleUser, Password: testPassword},
	} {
		if _, err := as.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	registry, err := provider.NewRegistry(aws.New(aws.Config{}))
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Sync(ctx, pool, registry); err != nil {
		t.Fatal(err)
	}
	jobs, err := queue.NewClient(pool, nil, queue.DefaultConfig(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	keys, err := secrets.ParseKeys(secrets.GenerateKey(), "")
	if err != nil {
		t.Fatal(err)
	}
	vault, err := secrets.Open(ctx, pool, keys)
	if err != nil {
		t.Fatal(err)
	}
	conns := connections.New(pool, vault)
	a := newAPI(Deps{
		Auth: as, OIDC: auth.NewOIDC(as, vault), Hierarchy: hierarchy.New(pool, []string{"aws"}), Connections: conns,
		Discovery:    discovery.New(pool, registry, conns),
		Metadata:     metadata.New(pool),
		Retention:    retention.New(pool, slog.New(slog.DiscardHandler)),
		Certificates: certificates.New(pool),
		Crypto:       cryptography.New(pool),
		Registries:   registries.New(pool, registry, conns, vault),
		Agents:       agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler))),
		Registry:     registry, Store: store.New(pool), Pool: pool, Queue: jobs, Search: search.New(pool),
		Log: slog.New(slog.DiscardHandler),
	})
	srv := httptest.NewServer(a.router)
	t.Cleanup(srv.Close)
	return &testAPI{srv: srv, auth: as, api: a}
}

// client is a browser-like session: a cookie jar plus the CSRF token.
type client struct {
	t    *testing.T
	base string
	http *http.Client
	csrf string
}

func (ta *testAPI) anonymous(t *testing.T) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: ta.srv.URL, http: &http.Client{Jar: jar}}
}

func (ta *testAPI) login(t *testing.T, email string) *client {
	t.Helper()
	c := ta.anonymous(t)
	var me meJSON
	if code := c.do("POST", "/api/auth/login", map[string]string{"email": email, "password": testPassword}, &me); code != 200 {
		t.Fatalf("login %s: %d", email, code)
	}
	c.csrf = me.CSRFToken
	return c
}

// raw sends body as JSON and returns the status and the raw response body.
func (c *client) raw(method, path string, body any) (int, string) {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			c.t.Fatal(err)
		}
	}
	req, _ := http.NewRequest(method, c.base+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if c.csrf != "" {
		req.Header.Set(csrfHeader, c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// do sends body as JSON and decodes the response into out when out is not nil.
func (c *client) do(method, path string, body any, out any) int {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			c.t.Fatal(err)
		}
	}
	req, _ := http.NewRequest(method, c.base+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if c.csrf != "" {
		req.Header.Set(csrfHeader, c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			c.t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
