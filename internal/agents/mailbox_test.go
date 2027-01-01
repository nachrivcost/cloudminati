package agents_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/scanner"
)

type fakeMailbox struct {
	objects map[string][2]string // key → etag, body
	reads   int
	missing bool
}

func (f *fakeMailbox) DefaultMailbox(a provider.Account) string {
	return "cloudminati-agents-" + a.ExternalID
}

func (f *fakeMailbox) MailboxObjects(context.Context, provider.Account, string) ([]provider.MailboxObject, error) {
	if f.missing {
		return nil, provider.ErrNoMailbox
	}
	var out []provider.MailboxObject
	for k, v := range f.objects {
		out = append(out, provider.MailboxObject{Key: k, ETag: v[0], Size: int64(len(v[1]))})
	}
	return out, nil
}

func (f *fakeMailbox) MailboxRead(_ context.Context, _ provider.Account, _, key string, _ int64) ([]byte, error) {
	f.reads++
	if f.objects[key][1] == "unreadable" {
		return nil, errors.New("InvalidObjectState")
	}
	return []byte(f.objects[key][1]), nil
}

type fakeSource struct{ mb *fakeMailbox }

func (s fakeSource) Mailbox(context.Context, int64) (provider.Mailbox, provider.Account, string, error) {
	return s.mb, provider.Account{ExternalID: "111111111111"}, "cloudminati-agents-111111111111", nil
}

func gz(t *testing.T, v any) string {
	t.Helper()
	b, _ := json.Marshal(v)
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.String()
}

// TestReadMailbox: a report left in the account's bucket
// registers its agent, links it and fills the inventory; unchanged objects are not downloaded and
// a rejected report is shown on the agent.
func TestReadMailbox(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := pool.Exec(ctx, "INSERT INTO normalized_types (id, label_es) VALUES ('vm', 'VM') ON CONFLICT DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	acc := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'a', 'pending') RETURNING id")
	vm := q(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash, attributes)
		VALUES ($1, 'aws', 'aws.ec2.instance', 'vm', 'i-0aaa', 'web-1', 'r', 'r', 'c', '\x00', '{}') RETURNING id`, acc)
	report := func(id string, at time.Time, kind string) agents.Report {
		return agents.Report{Schema: 1, ReportID: id, AgentVersion: "1", Kind: kind, CollectedAt: at,
			Host:     &agentapi.Host{Hostname: "web-1", CloudProvider: "aws", InstanceID: "i-0aaa"},
			Packages: []agentapi.Package{{Ecosystem: "deb", Name: "openssl", Version: "3.0.13", Kind: "os_package"}}}
	}
	t0 := time.Now().Add(-time.Hour).UTC()
	mb := &fakeMailbox{objects: map[string][2]string{
		"cloudminati/agents/i-0aaa/report.json.gz": {"e1", gz(t, report("10000000-0000-4000-8000-000000000000", t0, "host"))},
		"cloudminati/agents/bad/report.json.gz":    {"b1", gz(t, map[string]any{"schema": 1, "kind": "host", "secret": "x"})},
	}}
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	res, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc)
	if err != nil || res.Objects != 2 || res.Read != 1 || res.Rejected != 1 {
		t.Fatalf("first read: %+v %v", res, err)
	}
	var name, transport string
	var resource *int64
	if err := pool.QueryRow(ctx, "SELECT name, transport, resource_id FROM agents WHERE mailbox_key = 'i-0aaa'").Scan(&name, &transport, &resource); err != nil ||
		name != "111111111111/i-0aaa" || transport != "bucket" || resource == nil || *resource != vm {
		t.Fatalf("agent %q %q %v %v", name, transport, resource, err)
	}
	if n := q("SELECT count(*) FROM inventory_items i JOIN inventories v ON v.id = i.inventory_id WHERE v.host_resource_id = $1", vm); n != 1 {
		t.Fatalf("items = %d", n)
	}
	// The invalid object did not pass validation, so it registered no agent.
	if n := q("SELECT count(*) FROM agents"); n != 1 {
		t.Fatalf("agents = %d", n)
	}
	// Unchanged objects are not downloaded again.
	mb.reads = 0
	mb.objects["cloudminati/agents/bad/report.json.gz"] = [2]string{"b1", "x"}
	delete(mb.objects, "cloudminati/agents/bad/report.json.gz")
	if res, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc); err != nil || mb.reads != 0 || res.Read != 0 {
		t.Fatalf("second read: %+v reads %d %v", res, mb.reads, err)
	}
	// A rewritten report is ingested; one with a wrong kind is rejected and shown on the agent.
	mb.objects["cloudminati/agents/i-0aaa/report.json.gz"] = [2]string{"e2", gz(t, report("20000000-0000-4000-8000-000000000000", t0.Add(time.Minute), "cluster"))}
	if res, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc); err != nil || res.Rejected != 1 {
		t.Fatalf("rejected: %+v %v", res, err)
	}
	var lastErr *string
	if err := pool.QueryRow(ctx, "SELECT last_error FROM agents WHERE mailbox_key = 'i-0aaa'").Scan(&lastErr); err != nil || lastErr == nil || !strings.Contains(*lastErr, "kind") {
		t.Fatalf("last_error = %v %v", lastErr, err)
	}
	mb.objects["cloudminati/agents/i-0aaa/report.json.gz"] = [2]string{"e3", gz(t, report("30000000-0000-4000-8000-000000000000", t0.Add(2*time.Minute), "host"))}
	if res, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc); err != nil || res.Read != 1 {
		t.Fatalf("rewritten: %+v %v", res, err)
	}
	if err := pool.QueryRow(ctx, "SELECT last_error FROM agents WHERE mailbox_key = 'i-0aaa'").Scan(&lastErr); err != nil || lastErr != nil {
		t.Fatalf("last_error after a good report = %v", lastErr)
	}
	// An object that cannot be read does not hold back the others.
	mb.objects["cloudminati/agents/a-glacier/report.json.gz"] = [2]string{"g1", "unreadable"}
	mb.objects["cloudminati/agents/z-glacier/report.json.gz"] = [2]string{"g1", "unreadable"}
	mb.objects["cloudminati/agents/i-0aaa/report.json.gz"] = [2]string{"e3b", gz(t, report("40000000-0000-4000-8000-000000000000", t0.Add(3*time.Minute), "host"))}
	if res, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc); err == nil || !strings.Contains(err.Error(), "a-glacier") || !strings.Contains(err.Error(), "z-glacier") || res.Read != 1 {
		t.Fatalf("unreadable objects: %+v %v", res, err)
	}
	delete(mb.objects, "cloudminati/agents/a-glacier/report.json.gz")
	delete(mb.objects, "cloudminati/agents/z-glacier/report.json.gz")
	// A revoked (blocked) agent is skipped.
	if _, err := pool.Exec(ctx, "UPDATE agents SET revoked_at = now() WHERE mailbox_key = 'i-0aaa'"); err != nil {
		t.Fatal(err)
	}
	mb.reads = 0
	mb.objects["cloudminati/agents/i-0aaa/report.json.gz"] = [2]string{"e4", "ignored"}
	if _, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc); err != nil || mb.reads != 0 {
		t.Fatalf("revoked: reads %d %v", mb.reads, err)
	}
	// No bucket: nothing to do.
	mb.missing = true
	if res, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc); err != nil || res.Objects != 0 {
		t.Fatalf("no mailbox: %+v %v", res, err)
	}
}
