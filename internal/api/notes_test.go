package api

import (
	"fmt"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/metadata"
)

func TestNotesAndLinksAPI(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	var acme clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &acme)
	base := fmt.Sprintf("/api/clients/%d", acme.ID)

	script := "Runbook: <script>alert(1)</script> **reinicio** [x](javascript:alert(1))"
	var n metadata.Note
	if code := user.do("POST", base+"/notes", map[string]string{"body": script}, &n); code != 201 || n.Body != script || n.Author == nil || *n.Author != "user@example.com" {
		t.Fatalf("add note: %d %+v", code, n)
	}
	var second metadata.Note
	admin.do("POST", base+"/notes", map[string]string{"body": "segunda"}, &second)
	var ns []metadata.Note
	user.do("GET", base+"/notes", nil, &ns)
	if len(ns) != 2 || ns[0].ID != second.ID || ns[0].CreatedAt.IsZero() {
		t.Errorf("notes newest first with dates: %+v", ns)
	}
	if code := user.do("POST", base+"/notes", map[string]string{"body": "  "}, nil); code != 400 {
		t.Errorf("empty note: %d", code)
	}
	if code := user.do("POST", "/api/projects/999999/notes", map[string]string{"body": "x"}, nil); code != 404 {
		t.Errorf("note on missing project: %d", code)
	}
	if code := user.do("PATCH", fmt.Sprintf("/api/notes/%d", second.ID), map[string]string{"body": "mía"}, nil); code != 403 {
		t.Errorf("edit someone else's note: %d", code)
	}
	var edited metadata.Note
	if code := user.do("PATCH", fmt.Sprintf("/api/notes/%d", n.ID), map[string]string{"body": "editada"}, &edited); code != 200 || edited.Body != "editada" {
		t.Errorf("edit own note: %d %+v", code, edited)
	}
	if code := admin.do("DELETE", fmt.Sprintf("/api/notes/%d", n.ID), nil, nil); code != 204 {
		t.Errorf("admin deletes a note: %d", code)
	}

	for _, bad := range []map[string]string{
		{"title": "x", "url": "javascript:alert(1)"},
		{"title": "x", "url": "ftp://example.com"},
		{"title": "", "url": "https://example.com"},
		{"title": "x", "url": "https://"},
	} {
		if code := user.do("POST", base+"/links", bad, nil); code != 400 {
			t.Errorf("bad link %v: %d", bad, code)
		}
	}
	var l metadata.Link
	if code := user.do("POST", base+"/links", map[string]string{"title": "Wiki", "url": "https://wiki.example.com/acme"}, &l); code != 201 {
		t.Fatalf("add link: %d", code)
	}
	var ls []metadata.Link
	admin.do("GET", base+"/links", nil, &ls)
	if len(ls) != 1 || ls[0].CreatedBy == nil {
		t.Errorf("links: %+v", ls)
	}
	var other metadata.Link
	admin.do("POST", base+"/links", map[string]string{"title": "Admin", "url": "http://example.com"}, &other)
	if code := user.do("DELETE", fmt.Sprintf("/api/links/%d", other.ID), nil, nil); code != 403 {
		t.Errorf("delete someone else's link: %d", code)
	}
	if code := user.do("DELETE", fmt.Sprintf("/api/links/%d", l.ID), nil, nil); code != 204 {
		t.Errorf("delete own link: %d", code)
	}
}
