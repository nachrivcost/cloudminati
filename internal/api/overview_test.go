package api

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestOverviewScales(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	var acme, globex clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &acme)
	admin.do("POST", "/api/clients", map[string]string{"name": "Globex"}, &globex)
	var web, empty projectJSON
	admin.do("POST", fmt.Sprintf("/api/clients/%d/projects", acme.ID), map[string]string{"name": "web"}, &web)
	admin.do("POST", fmt.Sprintf("/api/clients/%d/projects", acme.ID), map[string]string{"name": "empty"}, &empty)
	var prod, broken, pending accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111111111111", "name": "prod", "project_id": web.ID}, &prod)
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "222222222222", "name": "broken", "project_id": web.ID}, &broken)
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "333333333333"}, &pending)

	ctx := context.Background()
	pool := ta.api.Pool
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE cloud_accounts SET last_sync_at = now() - interval '1 hour', last_sync_status = 'completed' WHERE id = $1`, prod.ID)
	exec(`UPDATE cloud_accounts SET status = 'no_access' WHERE id = $1`, broken.ID)
	exec(`INSERT INTO sync_runs (account_id, trigger, status, started_at, finished_at) VALUES ($1, 'first', 'completed', '2026-11-08 10:00+00', '2026-11-08 10:05+00')`, prod.ID)
	insert := `INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash, version_product, version_raw, deleted_at)
		VALUES ($1, 'aws', $2, $3, $4, 'eu-west-1', 'eu-west-1', 'c', '\x00', $5, $6, $7)`
	exec(insert, prod.ID, "aws.ec2.instance", "vm", "i-1", nil, nil, nil)
	exec(insert, prod.ID, "aws.ec2.instance", "vm", "i-2", nil, nil, nil)
	exec(insert, prod.ID, "aws.ec2.instance", "vm", "i-gone", nil, nil, "2026-01-01")
	exec(insert, prod.ID, "aws.rds.instance", "managed_db", "db-1", "postgresql", "15.6", nil)
	exec(`INSERT INTO change_events (resource_id, account_id, occurred_at, change_kind, source)
		SELECT id, account_id, now(), 'state', 'diff' FROM resources WHERE native_id = 'i-1'`)
	exec(`INSERT INTO change_events (resource_id, account_id, occurred_at, change_kind, source)
		SELECT id, account_id, now(), 'create', 'diff' FROM resources WHERE native_id = 'i-2'`)

	var g overviewJSON
	if code := user.do("GET", "/api/overview", nil, &g); code != 200 {
		t.Fatalf("global: %d", code)
	}
	if g.Clients != 2 || g.Projects != 2 || g.Accounts != 2 || g.Pending != 1 || g.Resources != 3 {
		t.Errorf("global totals = %+v", g)
	}
	if len(g.Children) != 2 || g.Children[0].Name != "ACME" || g.Children[0].Resources != 3 || g.Children[1].Name != "Globex" || g.ChildKind != "client" {
		t.Errorf("global children = %+v", g.Children)
	}
	if len(g.Health.Oldest) != 1 || g.Health.Oldest[0].Account.ID != prod.ID {
		t.Errorf("oldest accounts = %+v", g.Health.Oldest)
	}
	if g.Health.OK != 1 || g.Health.Problems != 1 || len(g.Health.Accounts) != 1 || g.Health.Accounts[0].Account.ID != broken.ID {
		t.Errorf("global health = %+v", g.Health)
	}
	if len(g.Types) != 2 || g.Types[0].Type != "vm" || g.Types[0].Count != 2 {
		t.Errorf("types = %+v", g.Types)
	}
	if len(g.Versions) != 1 || g.Versions[0].Product != "postgresql" || g.Versions[0].Version != "15.6" {
		t.Errorf("versions = %+v", g.Versions)
	}
	if len(g.Changes) != 1 || g.Changes[0].Kind != "state" {
		t.Errorf("changes skip creates: %+v", g.Changes)
	}

	var c overviewJSON
	user.do("GET", fmt.Sprintf("/api/clients/%d/overview", acme.ID), nil, &c)
	if len(c.Path) != 1 || c.ChildKind != "project" || len(c.Children) != 2 || c.Children[0].Name != "empty" || c.Children[1].Problems != 1 {
		t.Errorf("client overview = %+v", c)
	}
	var p overviewJSON
	user.do("GET", fmt.Sprintf("/api/projects/%d/overview", web.ID), nil, &p)
	if len(p.Path) != 2 || p.ChildKind != "account" || len(p.Children) != 2 || p.Children[0].Name != "broken" || p.Children[0].Status != "no_access" {
		t.Errorf("project overview = %+v", p)
	}
	var a overviewJSON
	user.do("GET", fmt.Sprintf("/api/accounts/%d/overview", prod.ID), nil, &a)
	if len(a.Path) != 3 || a.Account == nil || a.Resources != 3 || len(a.Children) != 0 {
		t.Errorf("account overview = %+v", a)
	}
	if a.TrackingSince == nil || a.TrackingSince.UTC().Format(time.RFC3339) != "2026-11-08T10:00:00Z" {
		t.Errorf("tracking since = %v", a.TrackingSince)
	}
	var pa overviewJSON
	if code := user.do("GET", fmt.Sprintf("/api/accounts/%d/overview", pending.ID), nil, &pa); code != 200 || pa.Accounts != 0 || pa.TrackingSince != nil {
		t.Errorf("pending account overview: %d %+v", code, pa)
	}

	var rows []accountRowJSON
	user.do("GET", "/api/account-list?provider=aws", nil, &rows)
	if len(rows) != 2 || rows[0].Name != "broken" || !rows[0].Problem || rows[1].Resources != 3 || rows[1].Client.Name != "ACME" {
		t.Errorf("account list = %+v", rows)
	}
	user.do("GET", "/api/account-list?problems=true", nil, &rows)
	if len(rows) != 1 || rows[0].ID != broken.ID {
		t.Errorf("problem accounts = %+v", rows)
	}
	user.do("GET", fmt.Sprintf("/api/account-list?provider=gcp&client_id=%d", acme.ID), nil, &rows)
	if len(rows) != 0 {
		t.Errorf("gcp accounts = %+v", rows)
	}
	if code := user.do("GET", "/api/account-list?client_id=x", nil, nil); code != 400 {
		t.Errorf("bad client_id: %d", code)
	}
	if code := user.do("GET", "/api/clients/999999/overview", nil, nil); code != 404 {
		t.Errorf("missing client: %d", code)
	}
}
