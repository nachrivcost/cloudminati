package api

import (
	"fmt"
	"testing"
)

func TestHierarchyAPI(t *testing.T) {
	c := newTestAPI(t).login(t, "admin@example.com")

	var acme clientJSON
	if code := c.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &acme); code != 201 {
		t.Fatalf("create client: %d", code)
	}
	var web projectJSON
	if code := c.do("POST", fmt.Sprintf("/api/clients/%d/projects", acme.ID), map[string]string{"name": "web"}, &web); code != 201 {
		t.Fatalf("create project: %d", code)
	}
	var acc accountJSON
	body := map[string]any{"provider": "aws", "external_id": "111122223333", "name": "prod", "project_id": web.ID}
	if code := c.do("POST", "/api/accounts", body, &acc); code != 201 || acc.Status != "active" {
		t.Fatalf("create account: %d %+v", code, acc)
	}

	var e errorBody
	if code := c.do("POST", "/api/accounts", body, &e); code != 409 || e.Error == "" {
		t.Errorf("duplicate account: %d %q", code, e.Error)
	}
	if code := c.do("DELETE", fmt.Sprintf("/api/projects/%d", web.ID), nil, &e); code != 409 {
		t.Errorf("delete project with accounts: %d", code)
	}

	var pending accountJSON
	c.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "444455556666"}, &pending)
	if pending.Status != "pending" || pending.Name != "444455556666" {
		t.Fatalf("pending account: %+v", pending)
	}
	var list []accountJSON
	c.do("GET", "/api/accounts?status=pending", nil, &list)
	if len(list) != 1 || list[0].ID != pending.ID {
		t.Fatalf("pending filter: %+v", list)
	}

	var assigned []accountJSON
	if code := c.do("POST", "/api/accounts/assign", map[string]any{"account_ids": []int64{pending.ID}, "project_id": web.ID}, &assigned); code != 200 {
		t.Fatalf("bulk assign: %d", code)
	}
	c.do("GET", fmt.Sprintf("/api/accounts?project_id=%d", web.ID), nil, &list)
	if len(list) != 2 {
		t.Fatalf("accounts in project: %d", len(list))
	}

	var disabled accountJSON
	c.do("PATCH", fmt.Sprintf("/api/accounts/%d", acc.ID), map[string]any{"enabled": false, "name": "prod-eu"}, &disabled)
	if disabled.Status != "disabled" || disabled.Name != "prod-eu" {
		t.Errorf("patch account: %+v", disabled)
	}
}

func TestAPIErrors(t *testing.T) {
	c := newTestAPI(t).login(t, "admin@example.com")
	var e errorBody
	cases := []struct {
		method, path string
		body         any
		want         int
	}{
		{"GET", "/api/clients/999", nil, 404},
		{"GET", "/api/clients/abc", nil, 400},
		{"POST", "/api/clients", map[string]string{"name": ""}, 400},
		{"POST", "/api/clients", map[string]string{"nombre": "x"}, 400},
		{"POST", "/api/accounts", map[string]string{"provider": "azure", "external_id": "1"}, 400},
		{"GET", "/api/nope", nil, 404},
	}
	for _, tc := range cases {
		if got := c.do(tc.method, tc.path, tc.body, &e); got != tc.want {
			t.Errorf("%s %s: got %d, want %d (%s)", tc.method, tc.path, got, tc.want, e.Error)
		}
	}
}
