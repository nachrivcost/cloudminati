package api

import (
	"strings"
	"testing"
)

func TestRegistryCredentials(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	body := map[string]string{"host": "harbor.acme.com", "username": "robot", "password": "s3cret-value"}
	if code := user.do("POST", "/api/registry-credentials", body, nil); code != 403 {
		t.Errorf("user created a credential: %d", code)
	}
	code, raw := admin.raw("POST", "/api/registry-credentials", body)
	if code != 201 || strings.Contains(raw, "s3cret") {
		t.Fatalf("create: %d %s", code, raw)
	}
	if code := admin.do("POST", "/api/registry-credentials", map[string]string{"host": "harbor.acme.com", "username": "x", "password": "y"}, nil); code != 400 {
		t.Errorf("duplicate: %d", code)
	}
	code, raw = admin.raw("GET", "/api/registry-credentials", nil)
	if code != 200 || !strings.Contains(raw, `"host":"harbor.acme.com"`) || strings.Contains(raw, "s3cret") {
		t.Errorf("list: %d %s", code, raw)
	}
	if code := user.do("GET", "/api/registry-credentials", nil, nil); code != 403 {
		t.Errorf("user listed credentials: %d", code)
	}
	var list []struct {
		ID int64 `json:"id"`
	}
	admin.do("GET", "/api/registry-credentials", nil, &list)
	if code := admin.do("DELETE", "/api/registry-credentials/"+itoa(list[0].ID), nil, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
}
