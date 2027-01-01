package audit

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// fakeReconstruction reads {"ids": [...], "ip": "...", "name": "...", "type": "..."} events.
var fakeReconstruction = &provider.Reconstruction{
	CreateEvents: []string{"RunInstances"},
	DeleteEvents: []string{"TerminateInstances"},
	Extract: func(e provider.AuditEvent) ([]provider.Resource, error) {
		var d struct {
			IDs  []string `json:"ids"`
			IP   string   `json:"ip"`
			Name string   `json:"name"`
			Type string   `json:"type"`
		}
		if err := json.Unmarshal(e.Raw, &d); err != nil {
			return nil, err
		}
		var out []provider.Resource
		for _, id := range d.IDs {
			typ := "aws.ec2.instance"
			if d.Type != "" {
				typ = d.Type
			}
			r := provider.Resource{ProviderType: typ, NativeID: id, Name: d.Name, Tags: map[string]string{"Name": d.Name}}
			if d.IP != "" {
				r.IPs = []provider.IP{{Addr: netip.MustParseAddr(d.IP), Kind: provider.IPPrivate}}
			}
			out = append(out, r)
		}
		return out, nil
	},
}

func (e *env) rawEvent(t *testing.T, id, name, raw string, at time.Time, refs ...string) {
	t.Helper()
	if _, err := e.q.InsertAuditEvent(context.Background(), store.InsertAuditEventParams{
		AccountID: e.acc.ID, Provider: "aws", EventID: id, OccurredAt: at, EventName: name, Region: "eu-west-1",
		ResourceRefs: refs, Raw: []byte(raw), Now: at,
		Principal: []byte(`{"type":"machine","id":"karpenter","role":"KarpenterRole","raw_type":"AssumedRole"}`),
	}); err != nil {
		t.Fatal(err)
	}
}

type rebuilt struct {
	id                   int64
	name, region, state  string
	firstSeen, deletedAt time.Time
}

func (e *env) reconstructed(t *testing.T) map[string]rebuilt {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT id, native_id, name, region, state, first_seen_at, deleted_at
		FROM resources WHERE reconstructed ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]rebuilt{}
	for rows.Next() {
		var r rebuilt
		var native string
		if err := rows.Scan(&r.id, &native, &r.name, &r.region, &r.state, &r.firstSeen, &r.deletedAt); err != nil {
			t.Fatal(err)
		}
		out[native] = r
	}
	return out
}

func TestReconstruction(t *testing.T) {
	e := setup(t)
	t0 := e.now
	e.syncAt(t, t0.Add(-50*time.Minute))
	e.instance(t, "i-1", t0.Add(-24*time.Hour))
	// Two spot instances in one call; one is deleted before the next sync.
	e.rawEvent(t, "run", "RunInstances", `{"ids":["i-8","i-9"],"ip":"10.0.0.9","name":"spot"}`, t0.Add(-40*time.Minute), "i-8", "i-9", "spot")
	e.rawEvent(t, "term-9", "TerminateInstances", `{"ids":["i-9"]}`, t0.Add(-20*time.Minute), "i-9")
	// The same deletion logged twice.
	e.rawEvent(t, "term-9b", "TerminateInstances", `{"ids":["i-9"]}`, t0.Add(-20*time.Minute+time.Second), "i-9")
	// Created as another type under the same id: not an instance.
	e.rawEvent(t, "run-5", "RunInstances", `{"ids":["i-5"],"type":"aws.other"}`, t0.Add(-40*time.Minute), "i-5")
	e.rawEvent(t, "term-5", "TerminateInstances", `{"ids":["i-5"]}`, t0.Add(-20*time.Minute), "i-5")
	// Seen by a sync: not ephemeral.
	e.rawEvent(t, "term-1", "TerminateInstances", `{"ids":["i-1"]}`, t0.Add(-20*time.Minute), "i-1")
	// Created before the kept audit events: rebuilt from its deletion only.
	e.rawEvent(t, "term-7", "TerminateInstances", `{"ids":["i-7"]}`, t0.Add(-15*time.Minute), "i-7")

	if res := e.run(t); res.Correlation.Reconstructed != 0 {
		t.Fatalf("within the grace period = %+v", res.Correlation)
	}
	e.now = t0.Add(3 * time.Hour)
	if res := e.run(t); res.Correlation.Reconstructed != 2 {
		t.Fatalf("after the grace period = %+v", res.Correlation)
	}
	got := e.reconstructed(t)
	if len(got) != 2 {
		t.Fatalf("reconstructed = %+v", got)
	}
	r9 := got["i-9"]
	if r9.name != "spot" || r9.region != "eu-west-1" || !r9.firstSeen.Equal(t0.Add(-40*time.Minute)) || !r9.deletedAt.Equal(t0.Add(-20*time.Minute)) {
		t.Errorf("i-9 = %+v", r9)
	}
	cs := e.changes(t, r9.id)
	if len(cs) != 2 || cs[0].kind != "create" || str(cs[0].ref) != "run" || cs[1].kind != "delete" || str(cs[1].ref) != "term-9" {
		t.Fatalf("i-9 changes = %+v", cs)
	}
	for _, c := range cs {
		if c.source != "reconstructed" || c.attribution != "done" || str(c.authorType) != "machine" || str(c.authorID) != "karpenter" {
			t.Errorf("i-9 change = %+v", c)
		}
	}
	var ip string
	var active bool
	if err := e.pool.QueryRow(context.Background(), "SELECT host(ip), active FROM resource_ips WHERE resource_id = $1 AND valid_to IS NOT NULL", r9.id).Scan(&ip, &active); err != nil || ip != "10.0.0.9" || active {
		t.Errorf("i-9 ip = %s active=%v (%v)", ip, active, err)
	}
	r7 := got["i-7"]
	if cs := e.changes(t, r7.id); len(cs) != 1 || cs[0].kind != "delete" || !r7.firstSeen.Equal(r7.deletedAt) {
		t.Errorf("i-7 = %+v, changes %+v", r7, cs)
	}
	if _, ok := got["i-8"]; ok {
		t.Error("i-8 was never deleted")
	}

	var left int
	_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE NOT correlated").Scan(&left)
	if left != 0 {
		t.Errorf("%d audit events left uncorrelated", left)
	}
	e.now = t0.Add(4 * time.Hour)
	if res := e.run(t); res.Correlation.Reconstructed != 0 || len(e.reconstructed(t)) != 2 {
		t.Errorf("a second pass rebuilt again: %+v", res.Correlation)
	}
}

func TestWithExtracted(t *testing.T) {
	ev := provider.AuditEvent{EventName: "TerminateInstances", ResourceRefs: []string{"i-1"}, Raw: []byte(`{"ids":["i-1","i-2"],"name":"web"}`)}
	got := withExtracted(ev, []func(provider.AuditEvent) ([]provider.Resource, error){fakeReconstruction.Extract})
	if strings.Join(got, ",") != "i-1,web,i-2" {
		t.Errorf("refs = %v", got)
	}
	if got := withExtracted(provider.AuditEvent{}, nil); got == nil || len(got) != 0 {
		t.Errorf("no refs = %#v", got)
	}
}
