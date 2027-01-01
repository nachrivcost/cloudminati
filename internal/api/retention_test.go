package api

import (
	"context"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/retention"
)

func TestRetention(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/retention"}, {"PUT", "/api/retention"}, {"POST", "/api/retention/run"}, {"DELETE", "/api/resources/1"},
	} {
		if code := user.do(c.method, c.path, map[string]any{}, nil); code != 403 {
			t.Errorf("user %s %s: %d", c.method, c.path, code)
		}
	}
	var got retentionJSON
	if code := admin.do("GET", "/api/retention", nil, &got); code != 200 || got.Policy != retention.DefaultPolicy || got.LastRun != nil || got.Running {
		t.Fatalf("get: %d %+v", code, got)
	}
	if code := admin.do("PUT", "/api/retention", map[string]int{"deleted_resource_days": -1, "change_event_days": 30}, nil); code != 400 {
		t.Errorf("invalid policy: %d", code)
	}
	want := retention.Policy{DeletedResourceDays: 30, ChangeEventDays: 180}
	if code := admin.do("PUT", "/api/retention", want, &got); code != 200 || got.Policy != want {
		t.Errorf("put: %d %+v", code, got)
	}
	if code := admin.do("POST", "/api/retention/run", map[string]int{"deleted_resource_days": 1, "change_event_days": 0}, nil); code != 202 {
		t.Errorf("manual run: %d", code)
	}
	if code := admin.do("GET", "/api/retention", nil, &got); code != 200 || !got.Running {
		t.Errorf("queued run not shown: %+v", got)
	}

	var acme clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &acme)
	var prod accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111111111111", "name": "prod"}, &prod)
	var active, gone int64
	for _, r := range []struct {
		id      *int64
		native  string
		deleted string
	}{{&active, "i-1", "NULL"}, {&gone, "i-2", "now()"}} {
		if err := ta.api.Pool.QueryRow(context.Background(), `INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region,
			scope_region, collector, content_hash, deleted_at) VALUES ($1, 'aws', 'aws.ec2.instance', 'vm', $2, 'eu-west-1', 'eu-west-1', 'c', '\x00', `+r.deleted+`)
			RETURNING id`, prod.ID, r.native).Scan(r.id); err != nil {
			t.Fatal(err)
		}
	}
	if code := admin.do("DELETE", "/api/resources/"+itoa(active), nil, nil); code != 409 {
		t.Errorf("remove an active resource: %d", code)
	}
	if code := admin.do("DELETE", "/api/resources/"+itoa(gone), nil, nil); code != 204 {
		t.Errorf("remove a deleted resource: %d", code)
	}
	if code := admin.do("DELETE", "/api/resources/"+itoa(gone), nil, nil); code != 404 {
		t.Errorf("remove it again: %d", code)
	}
}
