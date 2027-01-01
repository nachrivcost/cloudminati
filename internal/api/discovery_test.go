package api

import (
	"fmt"
	"testing"
)

func TestDiscoverySources(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	var conn connectionJSON
	if code := admin.do("POST", "/api/connections", map[string]any{"provider": "aws", "name": "hub", "credential_mode": "ambient"}, &conn); code != 201 {
		t.Fatalf("create connection: %d", code)
	}
	body := map[string]any{"kind": "aws_org", "external_id": "999999999999", "name": "Example Org", "connection_id": conn.ID}
	if code := user.do("POST", "/api/discovery-sources", body, nil); code != 403 {
		t.Errorf("a user created a source: %d", code)
	}
	var src discoverySourceJSON
	if code := admin.do("POST", "/api/discovery-sources", body, &src); code != 201 || src.Provider != "aws" || src.NextRunAt == nil {
		t.Fatalf("create: %d %+v", code, src)
	}
	if code := admin.do("POST", "/api/discovery-sources", body, nil); code != 409 {
		t.Errorf("duplicate source: %d", code)
	}
	var list []discoverySourceJSON
	if admin.do("GET", "/api/discovery-sources", nil, &list); len(list) != 1 {
		t.Fatalf("list: %+v", list)
	}
	if code := admin.do("POST", fmt.Sprintf("/api/discovery-sources/%d/run", src.ID), map[string]any{}, nil); code != 202 {
		t.Errorf("run: %d", code)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/discovery-sources/%d", src.ID), nil, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code := admin.do("POST", "/api/discovery-sources/999/run", map[string]any{}, nil); code != 404 {
		t.Errorf("run of a missing source: %d", code)
	}
}
