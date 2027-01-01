package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestResourceHistory(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	var acme clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &acme)
	var web projectJSON
	admin.do("POST", fmt.Sprintf("/api/clients/%d/projects", acme.ID), map[string]string{"name": "web"}, &web)
	var prod accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111111111111", "name": "prod", "project_id": web.ID}, &prod)

	ctx := context.Background()
	first := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := ta.api.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO sync_runs (account_id, trigger, status, started_at, finished_at) VALUES ($1, 'first', 'completed', $2, $2), ($1, 'scheduled', 'error', $3, $3)`,
		prod.ID, first, first.Add(-time.Hour))
	var rid int64
	if err := ta.api.Pool.QueryRow(ctx, `INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash, reconstructed)
		VALUES ($1, 'aws', 'aws.ec2.instance', 'vm', 'i-1', 'eu-west-1', 'eu-west-1', 'c', '\x00', true) RETURNING id`, prod.ID).Scan(&rid); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO change_events (resource_id, account_id, occurred_at, change_kind, source, attribution, author_type, author_id, author_role, author_session, author_raw_type)
		VALUES ($1, $2, now(), 'state', 'diff+audit', 'done', 'person', 'user@example.com', 'AWSReservedSSO_Admin', 'user@example.com', 'AssumedRole')`, rid, prod.ID)

	var r resourceJSON
	if code := admin.do("GET", "/api/resources/"+itoa(rid), nil, &r); code != 200 {
		t.Fatalf("resource: %d", code)
	}
	// The failed run does not start the tracking.
	if !r.TrackingSince.Equal(first) || !r.Reconstructed {
		t.Errorf("tracking since %v, reconstructed %v", r.TrackingSince, r.Reconstructed)
	}
	events := func(query string) eventsJSON {
		t.Helper()
		var p eventsJSON
		if code := admin.do("GET", "/api/resources/"+itoa(rid)+"/events"+query, nil, &p); code != 200 {
			t.Fatalf("events%s: %d", query, code)
		}
		return p
	}
	evs := events("").Events
	if len(evs) != 1 || evs[0].Attribution != "done" || deref(evs[0].AuthorID) != "user@example.com" || deref(evs[0].AuthorRole) != "AWSReservedSSO_Admin" {
		t.Errorf("events = %+v", evs)
	}

	// Two older changes and a move of the account between them; a move before the resource was seen does not count.
	exec(`UPDATE resources SET first_seen_at = $2 WHERE id = $1`, rid, first)
	exec(`INSERT INTO change_events (resource_id, account_id, occurred_at, change_kind, source) VALUES ($1, $2, $3, 'create', 'diff'), ($1, $2, $4, 'state', 'diff')`,
		rid, prod.ID, first, first.Add(48*time.Hour))
	exec(`DELETE FROM account_moves`)
	exec(`INSERT INTO account_moves (account_id, to_project_id, moved_at) VALUES ($1, $2, $3), ($1, $2, $4)`,
		prod.ID, web.ID, first.Add(-time.Hour), first.Add(24*time.Hour))
	kinds := func(p eventsJSON) string {
		var ks []string
		for _, e := range p.Events {
			ks = append(ks, e.Kind)
		}
		return strings.Join(ks, " ")
	}
	for _, c := range []struct {
		query, kinds string
		total        int64
	}{
		{"", "state state move create", 4},
		{"?limit=3", "state state move", 4},
		{"?limit=3&offset=3", "create", 4},
		{"?offset=10", "", 4},
		{"?from=2026-11-09T10:00:00Z&to=2026-11-10T10:00:00Z", "move", 1},
		{"?to=2026-11-10T11:00:00%2B01:00", "move create", 2},
	} {
		if p := events(c.query); kinds(p) != c.kinds || p.Total != c.total || p.Events == nil {
			t.Errorf("events%s = %q of %d, want %q of %d", c.query, kinds(p), p.Total, c.kinds, c.total)
		}
	}
	if mv := events("?limit=1&offset=2").Events[0]; string(mv.OldValue) != "null" || string(mv.NewValue) != `"web"` {
		t.Errorf("move = %s -> %s", mv.OldValue, mv.NewValue)
	}
	for _, q := range []string{"?from=yesterday", "?limit=-1", "?offset=x"} {
		if code := admin.do("GET", "/api/resources/"+itoa(rid)+"/events"+q, nil, nil); code != 400 {
			t.Errorf("events%s: %d, want 400", q, code)
		}
	}
}
