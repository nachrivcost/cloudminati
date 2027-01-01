package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

// mcpServer serves /api and /mcp from one instance, as the web listener does.
func (ta *testAPI) mcpServer(t *testing.T) *httptest.Server {
	t.Helper()
	apiH, mcpH := NewWithMCP(ta.api.Deps)
	mux := http.NewServeMux()
	mux.Handle("/api/", apiH)
	mux.Handle("/mcp", mcpH)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func connectMCP(t *testing.T, srv *httptest.Server, token string) (*mcp.ClientSession, error) {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer{token, http.DefaultTransport}},
	}, nil)
	if err == nil {
		t.Cleanup(func() { _ = cs.Close() })
	}
	return cs, err
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if out != nil && !res.IsError {
		if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return res
}

func mcpStatus(t *testing.T, srv *httptest.Server, header, value string) int {
	t.Helper()
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if header != "" {
		req.Header.Set(header, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestMCP(t *testing.T) {
	ta := newTestAPI(t)
	srv := ta.mcpServer(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	var acme clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &acme)
	var web projectJSON
	admin.do("POST", fmt.Sprintf("/api/clients/%d/projects", acme.ID), map[string]string{"name": "web"}, &web)
	var prod accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111111111111", "name": "prod", "project_id": web.ID}, &prod)
	ctx := context.Background()
	var rid int64
	if err := ta.api.Pool.QueryRow(ctx, `INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash)
		VALUES ($1, 'aws', 'aws.ec2.instance', 'vm', 'i-1', 'checkout-web', 'eu-west-1', 'eu-west-1', 'c', '\x00') RETURNING id`, prod.ID).Scan(&rid); err != nil {
		t.Fatal(err)
	}

	var tok createdTokenJSON
	if code := user.do("POST", "/api/auth/tokens", map[string]any{"name": "laptop", "expires_in_days": 30}, &tok); code != 201 || !strings.HasPrefix(tok.Token, "cmt_") {
		t.Fatalf("create token: %d %+v", code, tok)
	}
	var list []map[string]any
	user.do("GET", "/api/auth/tokens", nil, &list)
	if len(list) != 1 || list[0]["token"] != nil {
		t.Errorf("tokens = %+v; want one, without the secret", list)
	}

	t.Run("authentication", func(t *testing.T) {
		if code := mcpStatus(t, srv, "", ""); code != 401 {
			t.Errorf("no token: %d", code)
		}
		if code := mcpStatus(t, srv, "Authorization", "Bearer cmt_wrong"); code != 401 {
			t.Errorf("unknown token: %d", code)
		}
		base, _ := url.Parse(user.base)
		c := user.http.Jar.Cookies(base)[0]
		if code := mcpStatus(t, srv, "Cookie", c.Name+"="+c.Value); code != 401 {
			t.Errorf("session cookie: %d", code)
		}
		// The token opens /mcp only.
		req, _ := http.NewRequest("GET", srv.URL+"/api/auth/me", nil)
		req.Header.Set("Authorization", "Bearer "+tok.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Errorf("token on /api: %d", resp.StatusCode)
		}
	})

	t.Run("batches", func(t *testing.T) {
		for body, want := range map[string]int{
			` [{"jsonrpc":"2.0","id":1,"method":"tools/list"},{"jsonrpc":"2.0","id":2,"method":"tools/list"}]`: 400,
			` {"jsonrpc":"2.0","id":1,"method":"tools/list"}`:                                                  200,
		} {
			req, _ := http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("Authorization", "Bearer "+tok.Token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != want {
				t.Errorf("%.40s: %d, want %d", body, resp.StatusCode, want)
			}
		}
	})

	cs, err := connectMCP(t, srv, tok.Token)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("tools are read-only", func(t *testing.T) {
		tools, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, tl := range tools.Tools {
			names[tl.Name] = true
			if tl.Name == "search" && (!strings.Contains(tl.Description, "managed_db") || strings.Contains(tl.Description, "%!")) {
				t.Errorf("search description does not list the normalized types: %s", tl.Description)
			}
			if tl.Annotations == nil || !tl.Annotations.ReadOnlyHint {
				t.Errorf("%s is not marked read-only", tl.Name)
			}
		}
		for _, n := range []string{"search", "get_resource", "resource_history", "resource_inventory", "overview", "list_accounts", "list_hierarchy", "get_certificate"} {
			if !names[n] {
				t.Errorf("missing tool %s", n)
			}
		}
	})
	t.Run("search and details", func(t *testing.T) {
		var page struct {
			Total   int64 `json:"total"`
			Results []struct {
				ResourceID int64                 `json:"resource_id"`
				Client     struct{ Name string } `json:"client"`
			} `json:"results"`
		}
		callTool(t, cs, "search", map[string]any{"query": "checkout"}, &page)
		if page.Total != 1 || page.Results[0].ResourceID != rid || page.Results[0].Client.Name != "ACME" {
			t.Errorf("search = %+v", page)
		}
		var detail struct {
			Resource resourceJSON    `json:"resource"`
			Notes    json.RawMessage `json:"notes"`
		}
		callTool(t, cs, "get_resource", map[string]any{"resource_id": rid}, &detail)
		if detail.Resource.Name != "checkout-web" || detail.Resource.Client == nil || detail.Notes == nil {
			t.Errorf("get_resource = %+v", detail)
		}
		var h struct {
			Clients  []clientJSON     `json:"clients"`
			Projects []map[string]any `json:"projects"`
		}
		callTool(t, cs, "list_hierarchy", nil, &h)
		if len(h.Clients) != 1 || len(h.Projects) != 1 {
			t.Errorf("list_hierarchy = %+v", h)
		}
		var accs struct {
			Accounts []accountRowJSON `json:"accounts"`
		}
		callTool(t, cs, "list_accounts", map[string]any{"client_id": acme.ID}, &accs)
		if len(accs.Accounts) != 1 || accs.Accounts[0].Resources != 1 {
			t.Errorf("list_accounts = %+v", accs)
		}
		var ov map[string]any
		callTool(t, cs, "overview", map[string]any{"scope": "client", "id": acme.ID}, &ov)
		if ov["scope"] != "client" {
			t.Errorf("overview = %v", ov["scope"])
		}
		var hist struct {
			Events []eventJSON `json:"events"`
		}
		callTool(t, cs, "resource_history", map[string]any{"resource_id": rid}, &hist)
		if hist.Events == nil {
			t.Error("resource_history without events list")
		}
		var inv inventoryJSON
		callTool(t, cs, "resource_inventory", map[string]any{"resource_id": rid}, &inv)
	})
	t.Run("errors are tool results", func(t *testing.T) {
		if res := callTool(t, cs, "get_resource", map[string]any{"resource_id": 999999}, nil); !res.IsError {
			t.Error("unknown resource is not an error")
		}
		if res := callTool(t, cs, "overview", map[string]any{"scope": "planet"}, nil); !res.IsError {
			t.Error("bad scope is not an error")
		}
	})

	t.Run("revoke, expire and disable", func(t *testing.T) {
		if code := admin.do("DELETE", "/api/auth/tokens/"+itoa(tok.ID), nil, nil); code != 404 {
			t.Errorf("another user's token: %d", code)
		}
		var t2, t3 createdTokenJSON
		user.do("POST", "/api/auth/tokens", map[string]any{"name": "ci"}, &t2)
		user.do("POST", "/api/auth/tokens", map[string]any{"name": "old"}, &t3)
		if code := user.do("DELETE", "/api/auth/tokens/"+itoa(tok.ID), nil, nil); code != 204 {
			t.Fatalf("revoke: %d", code)
		}
		if code := mcpStatus(t, srv, "Authorization", "Bearer "+tok.Token); code != 401 {
			t.Errorf("revoked token: %d", code)
		}
		if _, err := ta.api.Pool.Exec(ctx, "UPDATE api_tokens SET expires_at = now() - interval '1 second' WHERE id = $1", t3.ID); err != nil {
			t.Fatal(err)
		}
		if code := mcpStatus(t, srv, "Authorization", "Bearer "+t3.Token); code != 401 {
			t.Errorf("expired token: %d", code)
		}
		if code := mcpStatus(t, srv, "Authorization", "Bearer "+t2.Token); code != 200 {
			t.Errorf("valid token: %d", code)
		}
		if _, err := ta.api.Pool.Exec(ctx, "UPDATE users SET disabled = true WHERE email = 'user@example.com'"); err != nil {
			t.Fatal(err)
		}
		if code := mcpStatus(t, srv, "Authorization", "Bearer "+t2.Token); code != 401 {
			t.Errorf("token of a disabled user: %d", code)
		}
	})
}

func TestAPITokenValidation(t *testing.T) {
	ta := newTestAPI(t)
	user := ta.login(t, "user@example.com")
	for _, body := range []map[string]any{{"name": ""}, {"name": "x", "expires_in_days": 400}, {"name": strings.Repeat("a", 101)}} {
		if code := user.do("POST", "/api/auth/tokens", body, nil); code != 400 {
			t.Errorf("%v: %d, want 400", body, code)
		}
	}
	for i := range 20 {
		user.do("POST", "/api/auth/tokens", map[string]any{"name": fmt.Sprint("t", i)}, nil)
	}
	if code := user.do("POST", "/api/auth/tokens", map[string]any{"name": "one too many"}, nil); code != 400 {
		t.Errorf("21st token: %d, want 400", code)
	}
}
