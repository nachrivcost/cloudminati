package api

import (
	"strings"
	"testing"
)

func TestAgents(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	body := map[string]string{"kind": "host", "name": "web-1"}
	if code := user.do("POST", "/api/agents", body, nil); code != 403 {
		t.Errorf("user created an agent: %d", code)
	}
	var created struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	}
	if code := admin.do("POST", "/api/agents", body, &created); code != 201 || !strings.HasPrefix(created.Token, "coa_") {
		t.Fatalf("create: %d", code)
	}
	if code := admin.do("POST", "/api/agents", body, nil); code != 409 {
		t.Errorf("duplicate name: %d", code)
	}
	if code := admin.do("POST", "/api/agents", map[string]string{"kind": "lambda", "name": "x"}, nil); code != 400 {
		t.Errorf("bad kind: %d", code)
	}
	code, raw := admin.raw("GET", "/api/agents", nil)
	if code != 200 || !strings.Contains(raw, `"name":"web-1"`) || strings.Contains(raw, created.Token) {
		t.Errorf("list: %d %s", code, raw)
	}
	if code := admin.do("PUT", "/api/agents/"+itoa(created.ID)+"/resource", map[string]any{"resource_id": 999999}, nil); code != 400 {
		t.Errorf("link to a missing resource: %d", code)
	}
	code, raw = admin.raw("POST", "/api/agents/"+itoa(created.ID)+"/revoke", nil)
	if code != 200 || strings.Contains(raw, `"revoked_at":null`) {
		t.Errorf("revoke: %d %s", code, raw)
	}
	if code := admin.do("POST", "/api/agents/999999/revoke", nil, nil); code != 404 {
		t.Errorf("revoke unknown: %d", code)
	}
}
