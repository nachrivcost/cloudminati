package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestManualSyncAsUser(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	var c clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &c)
	var p projectJSON
	admin.do("POST", fmt.Sprintf("/api/clients/%d/projects", c.ID), map[string]string{"name": "web"}, &p)
	var pending accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111122223333"}, &pending)

	if code := user.do("POST", fmt.Sprintf("/api/accounts/%d/sync", pending.ID), map[string]any{}, nil); code != 409 {
		t.Errorf("sync of a pending account: %d", code)
	}
	// Assigning queues the first sync; a manual sync then returns that one.
	user.do("POST", fmt.Sprintf("/api/accounts/%d/assign", pending.ID), map[string]any{"project_id": p.ID}, nil)
	var runs []syncRunJSON
	user.do("GET", fmt.Sprintf("/api/accounts/%d/syncs", pending.ID), nil, &runs)
	if len(runs) != 1 || runs[0].Trigger != "first" || runs[0].Status != "queued" {
		t.Fatalf("runs after assignment = %+v", runs)
	}
	var run syncRunJSON
	if code := user.do("POST", fmt.Sprintf("/api/accounts/%d/sync", pending.ID), map[string]any{}, &run); code != 200 || run.ID != runs[0].ID {
		t.Errorf("manual sync with one queued: %d %+v", code, run)
	}
	if code := user.do("GET", fmt.Sprintf("/api/sync-runs/%d", run.ID), nil, &run); code != 200 || run.Status != "queued" {
		t.Errorf("get run: %d %+v", code, run)
	}
	if code := user.do("GET", "/api/sync-runs/999", nil, nil); code != 404 {
		t.Errorf("missing run: %d", code)
	}
}

func TestSearchEndpoint(t *testing.T) {
	user := newTestAPI(t).login(t, "user@example.com")
	var e errorBody
	if code := user.do("GET", "/api/search?q=", nil, &e); code != 400 || e.Error == "" {
		t.Errorf("empty search: %d %q", code, e.Error)
	}
	var page struct {
		Query struct {
			Kind    string                 `json:"kind"`
			Explain []struct{ Key string } `json:"explain"`
		} `json:"query"`
		Results []any `json:"results"`
	}
	if code := user.do("GET", "/api/search?q=10.0.0.1", nil, &page); code != 200 || page.Query.Kind != "ip" || len(page.Query.Explain) == 0 {
		t.Errorf("ip search: %d %+v", code, page)
	}
}

// Assigning 50 pending accounts in bulk queues 50 first syncs, which validate access first, and
// records 50 moves with the user.
func TestBulkAssignQueuesFirstSyncs(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	var c clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &c)
	var p projectJSON
	admin.do("POST", fmt.Sprintf("/api/clients/%d/projects", c.ID), map[string]string{"name": "web"}, &p)
	ids := make([]int64, 50)
	for i := range ids {
		var a accountJSON
		admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": fmt.Sprintf("1000000000%02d", i)}, &a)
		ids[i] = a.ID
	}
	if code := user.do("POST", "/api/accounts/assign", map[string]any{"account_ids": ids, "project_id": p.ID}, nil); code != 200 {
		t.Fatalf("bulk assign: %d", code)
	}
	var runs, moves int
	err := ta.api.Pool.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM sync_runs WHERE trigger = 'first' AND status = 'queued'),
		(SELECT count(*) FROM account_moves m JOIN users u ON u.id = m.moved_by_user_id WHERE u.email = 'user@example.com')`).Scan(&runs, &moves)
	if err != nil {
		t.Fatal(err)
	}
	if runs != 50 || moves != 50 {
		t.Errorf("first syncs = %d, moves = %d, want 50 and 50", runs, moves)
	}
	var history []moveJSON
	user.do("GET", fmt.Sprintf("/api/accounts/%d/moves", ids[0]), nil, &history)
	if len(history) != 1 || history[0].ToProject == nil || *history[0].ToProject != "web" || history[0].MovedBy == nil || *history[0].MovedBy != "user@example.com" {
		t.Errorf("moves = %+v", history)
	}
}

// The error of a sync names the hub identity; only administrators see it.
func TestSyncErrorsHideTheHub(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	var acc accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111122223333"}, &acc)
	const hub = "arn:aws:iam::999988887777:user/hub"
	if _, err := ta.api.Pool.Exec(t.Context(), `INSERT INTO sync_runs (account_id, trigger, status, error_summary, stats, scopes)
		VALUES ($1, 'manual', 'error', 'User: ' || $2::text || ' is not authorized', jsonb_build_object('missing_permission', jsonb_build_array($2::text)),
			jsonb_build_array(jsonb_build_object('error', 'User: ' || $2::text || ' is not authorized')))`, acc.ID, hub); err != nil {
		t.Fatal(err)
	}
	for c, sees := range map[*client]bool{admin: true, user: false} {
		code, body := c.raw("GET", fmt.Sprintf("/api/accounts/%d/syncs", acc.ID), nil)
		if code != 200 || strings.Contains(body, hub) != sees || !strings.Contains(body, "is not authorized") {
			t.Errorf("admin=%v: %d %s", sees, code, body)
		}
	}
}

func TestRoleOfAnotherAccount(t *testing.T) {
	admin := newTestAPI(t).login(t, "admin@example.com")
	body := map[string]any{"provider": "aws", "external_id": "111122223333", "role_arn": "arn:aws:iam::444455556666:role/CloudminatiReadOnly"}
	if code := admin.do("POST", "/api/accounts", body, nil); code != 400 {
		t.Errorf("create: %d", code)
	}
	var acc accountJSON
	body["role_arn"] = "arn:aws:iam::111122223333:role/CloudminatiReadOnly"
	if code := admin.do("POST", "/api/accounts", body, &acc); code != 201 {
		t.Fatalf("create with its role: %d", code)
	}
	path := fmt.Sprintf("/api/accounts/%d", acc.ID)
	if code := admin.do("PATCH", path, map[string]any{"role_arn": "arn:aws:iam::444455556666:role/x"}, nil); code != 400 {
		t.Errorf("update: %d", code)
	}
	if code := admin.do("PATCH", path, map[string]any{"name": "prod"}, nil); code != 200 {
		t.Errorf("rename: %d", code)
	}
}
