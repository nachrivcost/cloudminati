package agents_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/scanner"
)

const (
	digestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func hostReport(id string, at time.Time, pkgs ...agentapi.Package) agents.Report {
	return agents.Report{
		Schema: agents.SchemaVersion, ReportID: id, AgentVersion: "1.0.0", Kind: agents.KindHost, CollectedAt: at,
		Host:     &agentapi.Host{Hostname: "web-1", OSName: "ubuntu", OSVersion: "24.04", CloudProvider: "aws", InstanceID: "i-0notinventoried"},
		Packages: pkgs,
		Containers: []agentapi.Container{
			{ID: "0123456789ab", Name: "web", Image: "docker.io/library/nginx@" + digestA, Tag: "1.29-alpine", State: "running"},
		},
	}
}

func post(t *testing.T, h http.Handler, token string, body any, gz bool) (int, string) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if gz {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(b)
		_ = zw.Close()
		b = buf.Bytes()
	}
	req := httptest.NewRequest("POST", "/agent/v1/report", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if gz {
		req.Header.Set("Content-Encoding", "gzip")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

// TestIngest: a revoked token gets 401 at once, a report with fields
// outside the schema is rejected, and sending the same report twice does not duplicate data.
func TestIngest(t *testing.T) {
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
	scans := scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler))
	svc := agents.New(pool, scans)
	// A new handler has a fresh rate limiter; the limit is checked on its own below.
	h := func() http.Handler { return agents.Handler(svc, slog.New(slog.DiscardHandler)) }

	if _, err := pool.Exec(ctx, "INSERT INTO normalized_types (id, label_es) VALUES ('vm', 'VM'), ('k8s_cluster', 'Cluster') ON CONFLICT DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	acc := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'prod', 'pending') RETURNING id")
	vm := q(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash, attributes)
		VALUES ($1, 'aws', 'aws.ec2.instance', 'vm', 'i-0abc', 'eu-west-1', 'eu-west-1', 'c', '\x00', '{}') RETURNING id`, acc)

	a, token, err := svc.Create(ctx, agents.KindHost, "web-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, agents.TokenPrefix) || *a.TokenPrefix != token[:10] {
		t.Fatalf("token %q, prefix %v", token[:6], a.TokenPrefix)
	}
	if _, _, err := svc.Create(ctx, agents.KindHost, "web-1", nil); err != agents.ErrConflict {
		t.Fatalf("duplicate name: %v", err)
	}

	php := agentapi.Package{Ecosystem: "deb", Name: "PHP8.3-cli", Version: "8.3.6-0ubuntu0.24.04.5", Kind: "os_package"}
	ssl := agentapi.Package{Ecosystem: "deb", Name: "openssl", Version: "3.0.13-0ubuntu3.5", Kind: "os_package"}
	t0 := time.Now().Add(-time.Hour).UTC()
	r1 := hostReport("11111111-1111-4111-8111-111111111111", t0, php, ssl)

	// Not linked yet: stored as a snapshot only.
	if code, body := post(t, h(), token, r1, true); code != 200 || !strings.Contains(body, `"stored"`) {
		t.Fatalf("first report: %d %s", code, body)
	}
	if n := q("SELECT count(*) FROM inventories WHERE agent_id = $1", a.ID); n != 0 {
		t.Fatalf("unlinked agent wrote %d inventories", n)
	}
	// Linking applies the stored snapshot.
	if _, err := svc.Link(ctx, a.ID, &vm); err != nil {
		t.Fatal(err)
	}
	items := func() int64 {
		return q("SELECT count(*) FROM inventory_items i JOIN inventories v ON v.id = i.inventory_id WHERE v.host_resource_id = $1", vm)
	}
	if n := items(); n != 2 {
		t.Fatalf("items after link = %d, want 2", n)
	}
	if n := q("SELECT count(*) FROM software_packages WHERE ecosystem = 'deb' AND name = 'php8.3-cli'"); n != 1 {
		t.Fatal("package name not normalized")
	}
	if n := q("SELECT count(*) FROM docker_containers d JOIN images i ON i.id = d.image_id WHERE d.host_resource_id = $1 AND i.digest = $2", vm, digestA); n != 1 {
		t.Fatal("container not linked to its image")
	}
	if n := q("SELECT count(*) FROM resource_inventory_status WHERE resource_id = $1 AND status = 'ok'", vm); n != 1 {
		t.Fatal("inventory status not ok")
	}

	// The same report again changes nothing.
	if code, body := post(t, h(), token, r1, false); code != 200 || !strings.Contains(body, `"duplicate"`) {
		t.Fatalf("duplicate: %d %s", code, body)
	}
	if n := items(); n != 2 {
		t.Fatalf("items after duplicate = %d", n)
	}

	// A newer report replaces the snapshot, touching only what changed.
	ctidOf := func(name string) string {
		var ctid string
		if err := pool.QueryRow(ctx, `SELECT i.ctid::text FROM inventory_items i JOIN software_packages p ON p.id = i.package_id
			WHERE p.name = $1`, name).Scan(&ctid); err != nil {
			t.Fatal(err)
		}
		return ctid
	}
	before := ctidOf("openssl")
	ssl2 := ssl
	ssl2.Version = "3.0.13-0ubuntu3.6"
	r2 := hostReport("22222222-2222-4222-8222-222222222222", t0.Add(time.Minute), php, ssl2)
	r2.Containers[0].Image = "docker.io/library/nginx@" + digestB
	if code, body := post(t, h(), token, r2, true); code != 200 || !strings.Contains(body, `"applied"`) {
		t.Fatalf("second report: %d %s", code, body)
	}
	if n := items(); n != 2 {
		t.Fatalf("items after update = %d", n)
	}
	if ctidOf("php8.3-cli") == "" || ctidOf("openssl") == before {
		t.Fatal("openssl row was not replaced")
	}
	var v string
	if err := pool.QueryRow(ctx, `SELECT i.version_raw FROM inventory_items i JOIN software_packages p ON p.id = i.package_id WHERE p.name = 'openssl'`).Scan(&v); err != nil || v != ssl2.Version {
		t.Fatalf("openssl version %q, %v", v, err)
	}
	if n := q("SELECT count(*) FROM docker_containers d JOIN images i ON i.id = d.image_id WHERE i.digest = $1", digestB); n != 1 {
		t.Fatal("container image not updated")
	}
	// An older report is ignored.
	if code, body := post(t, h(), token, hostReport("33333333-3333-4333-8333-333333333333", t0, php), true); code != 200 || !strings.Contains(body, `"outdated"`) {
		t.Fatalf("old report: %d %s", code, body)
	}

	// Fields outside the closed schema, or bad values, are rejected.
	for name, body := range map[string]string{
		"unknown field": `{"schema":1,"report_id":"44444444-4444-4444-8444-444444444444","agent_version":"1","kind":"host",` +
			`"collected_at":"` + time.Now().UTC().Format(time.RFC3339) + `","host":{"hostname":"h","env":{"DB_PASSWORD":"x"}}}`,
		"wrong kind": fmt.Sprintf(`{"schema":1,"report_id":"44444444-4444-4444-8444-444444444444","agent_version":"1","kind":"cluster","collected_at":%q}`,
			time.Now().UTC().Format(time.RFC3339)),
		"no digest": `{"schema":1,"report_id":"44444444-4444-4444-8444-444444444444","agent_version":"1","kind":"host","collected_at":"` +
			time.Now().UTC().Format(time.RFC3339) + `","host":{"hostname":"h"},"containers":[{"id":"0123456789ab","name":"x","image":"nginx:latest","state":"running"}]}`,
	} {
		req := httptest.NewRequest("POST", "/agent/v1/report", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}

	// Rate limit per agent: the fourth report in a row waits.
	limited := h()
	for i := range 4 {
		code, _ := post(t, limited, token, r2, true)
		if want := map[bool]int{true: http.StatusTooManyRequests, false: http.StatusOK}[i == 3]; code != want {
			t.Fatalf("report %d: %d, want %d", i+1, code, want)
		}
	}

	// A revoked token is refused at once.
	if _, err := svc.Revoke(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if code, _ := post(t, h(), token, r2, true); code != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d", code)
	}
	if code, _ := post(t, h(), "coa_nope", r2, true); code != http.StatusUnauthorized {
		t.Fatalf("unknown token: %d", code)
	}

	if _, err := svc.AutoLink(ctx, a.ID); !errors.Is(err, agents.ErrInvalid) {
		t.Fatalf("link of a revoked agent: %v", err)
	}

	// Unlinking removes what the agent wrote.
	if _, err := svc.Link(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if n := items() + q("SELECT count(*) FROM docker_containers WHERE host_resource_id = $1", vm); n != 0 {
		t.Fatalf("%d rows left after unlink", n)
	}
}

func TestClusterReport(t *testing.T) {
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
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	if _, err := pool.Exec(ctx, "INSERT INTO normalized_types (id, label_es) VALUES ('vm', 'VM'), ('k8s_cluster', 'Cluster') ON CONFLICT DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	acc := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'prod', 'pending') RETURNING id")
	vm := q(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash, attributes)
		VALUES ($1, 'aws', 'aws.ec2.instance', 'vm', 'i-0abc', 'eu-west-1', 'eu-west-1', 'c', '\x00', '{}') RETURNING id`, acc)
	eks := q(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash, attributes)
		VALUES ($1, 'aws', 'aws.eks.cluster', 'k8s_cluster', 'prod', 'eu-west-1', 'eu-west-1', 'c', '\x00', '{}') RETURNING id`, acc)
	a, _, err := svc.Create(ctx, agents.KindCluster, "prod-eks", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Link(ctx, a.ID, &vm); err == nil {
		t.Fatal("a cluster agent linked to a vm")
	}
	if _, err := svc.Link(ctx, a.ID, &eks); err != nil {
		t.Fatal(err)
	}
	rep := agents.Report{Schema: 1, ReportID: "55555555-5555-4555-8555-555555555555", AgentVersion: "1", Kind: agents.KindCluster,
		CollectedAt: time.Now().Add(-time.Minute), Cluster: &agentapi.Cluster{UID: "uid-1"}, Workloads: []agentapi.Workload{
			{Namespace: "shop", Kind: "Deployment", Name: "api", Containers: []agentapi.PodContainer{{Name: "api", Image: "ghcr.io/acme/api@" + digestA}}},
			{Namespace: "shop", Kind: "Deployment", Name: "web", Containers: []agentapi.PodContainer{{Name: "web", Image: "ghcr.io/acme/web@" + digestB}}},
		}}
	if out, err := svc.Ingest(ctx, a.ID, rep); err != nil || out != agents.Applied {
		t.Fatalf("ingest: %v %v", out, err)
	}
	rep.ReportID, rep.CollectedAt, rep.Workloads = "66666666-6666-4666-8666-666666666666", rep.CollectedAt.Add(time.Second), rep.Workloads[:1]
	if _, err := svc.Ingest(ctx, a.ID, rep); err != nil {
		t.Fatal(err)
	}
	if n := q("SELECT count(*) FROM image_usages WHERE resource_id = $1", eks); n != 1 {
		t.Fatalf("usages after removing a workload = %d, want 1", n)
	}
	rep.ReportID = "77777777-7777-4777-8777-777777777777"
	rep.CollectedAt = rep.CollectedAt.Add(time.Second)
	rep.Workloads = append(rep.Workloads, rep.Workloads[0])
	if _, err := svc.Ingest(ctx, a.ID, rep); err == nil {
		t.Fatal("duplicated workload accepted")
	}
}

func TestClusterAutoLink(t *testing.T) {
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
	if _, err := pool.Exec(ctx, "INSERT INTO normalized_types (id, label_es) VALUES ('vm', 'VM'), ('k8s_cluster', 'Cluster') ON CONFLICT DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	awsA := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'a', 'pending') RETURNING id")
	awsB := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '222222222222', 'b', 'pending') RETURNING id")
	gcp := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('gcp', 'proj-1', 'p', 'pending') RETURNING id")
	res := func(acc int64, prov, typ, native, name, region, link string, tags map[string]string) int64 {
		id := q(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, arn_or_self_link, name, region, scope_region, collector, content_hash, attributes)
			VALUES ($1, $2, $2 || '.' || $3, $3, $4, $5, $6, $7, $7, 'c', '\x00', '{}') RETURNING id`, acc, prov, typ, native, link, name, region)
		for k, v := range tags {
			if _, err := pool.Exec(ctx, "INSERT INTO resource_tags (resource_id, account_id, key, value) VALUES ($1, $2, $3, $4)", id, acc, k, v); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	arn := func(acc, name string) string { return "arn:aws:eks:eu-west-1:" + acc + ":cluster/" + name }
	prod := res(awsA, "aws", "k8s_cluster", arn("111111111111", "prod"), "prod", "eu-west-1", arn("111111111111", "prod"), nil)
	dev := res(awsA, "aws", "k8s_cluster", arn("111111111111", "dev"), "dev", "eu-west-1", arn("111111111111", "dev"), nil)
	solo := res(awsB, "aws", "k8s_cluster", arn("222222222222", "solo"), "solo", "eu-west-1", arn("222222222222", "solo"), nil)
	res(awsA, "aws", "vm", "i-0aaa0000000000001", "node-1", "eu-west-1", "", map[string]string{"eks:cluster-name": "prod"})
	res(awsA, "aws", "vm", "i-0aaa0000000000002", "node-2", "eu-west-1", "", map[string]string{"kubernetes.io/cluster/dev": "owned"})
	res(awsA, "aws", "vm", "i-0aaa0000000000003", "node-3", "eu-west-1", "", nil)
	res(awsB, "aws", "vm", "i-0bbb0000000000001", "node-b", "eu-west-1", "", nil)
	gke := res(gcp, "gcp", "k8s_cluster", "123", "apps", "europe-west1", "https://container.googleapis.com/v1/projects/proj-1/locations/europe-west1/clusters/apps", nil)
	res(gcp, "gcp", "k8s_cluster", "456", "apps", "us-central1", "https://container.googleapis.com/v1/projects/proj-1/locations/us-central1/clusters/apps", nil)

	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	n := 0
	report := func(name string, c agentapi.Cluster) agents.Agent {
		t.Helper()
		a, _, err := svc.Create(ctx, agents.KindCluster, name, nil)
		if err != nil {
			t.Fatal(err)
		}
		n++
		c.UID = name
		rep := agents.Report{Schema: 1, ReportID: fmt.Sprintf("%08d-0000-4000-8000-000000000000", n), AgentVersion: "1", Kind: agents.KindCluster,
			CollectedAt: time.Now().Add(-time.Minute), Cluster: &c, Workloads: []agentapi.Workload{
				{Namespace: "shop", Kind: "Deployment", Name: "api", Containers: []agentapi.PodContainer{{Name: "api", Image: "ghcr.io/acme/api@" + digestA}}}}}
		if _, err := svc.Ingest(ctx, a.ID, rep); err != nil {
			t.Fatal(err)
		}
		a, err = svc.Get(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	linked := func(a agents.Agent, want int64) {
		t.Helper()
		if a.ResourceID == nil || *a.ResourceID != want || a.LinkMode == nil || *a.LinkMode != "auto" {
			t.Errorf("%s: resource %v mode %v note %v, want %d auto", a.Name, a.ResourceID, a.LinkMode, a.LinkNote, want)
		}
	}
	amb := report("two-clusters", agentapi.Cluster{CloudProvider: "aws", NodeInstanceIDs: []string{"i-0aaa0000000000003"}})
	if amb.ResourceID != nil || amb.LinkNote == nil || !strings.Contains(*amb.LinkNote, "2 clusters") {
		t.Errorf("ambiguous nodes: resource %v note %v", amb.ResourceID, amb.LinkNote)
	}
	linked(report("by-tag", agentapi.Cluster{CloudProvider: "aws", NodeInstanceIDs: []string{"i-0aaa0000000000001", "i-0aaa0000000000003"}}), prod)
	linked(report("by-arn", agentapi.Cluster{CloudProvider: "aws", ID: arn("111111111111", "dev")}), dev)
	linked(report("only-one", agentapi.Cluster{CloudProvider: "aws", NodeInstanceIDs: []string{"i-0bbb0000000000001"}}), solo)
	linked(report("gke", agentapi.Cluster{CloudProvider: "gcp", Name: "apps", CloudAccount: "proj-1", Location: "europe-west1"}), gke)
	same := report("gke-no-location", agentapi.Cluster{CloudProvider: "gcp", Name: "apps", CloudAccount: "proj-1"})
	if same.ResourceID == nil || *same.ResourceID == gke {
		t.Errorf("name without location: resource %v note %v, want the free us-central1 cluster", same.ResourceID, same.LinkNote)
	}
	if a := report("taken", agentapi.Cluster{CloudProvider: "aws", ID: arn("111111111111", "prod")}); a.ResourceID != nil {
		t.Errorf("second agent took cluster %d", *a.ResourceID)
	}
	if a := report("nothing", agentapi.Cluster{CloudProvider: "aws"}); a.ResourceID != nil || a.LinkNote == nil {
		t.Errorf("no hints: resource %v note %v", a.ResourceID, a.LinkNote)
	}
}

func TestDecodeLimits(t *testing.T) {
	big := `{"schema":1,"agent_version":"` + strings.Repeat("a", agents.MaxUncompressed) + `"}`
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = io.Copy(zw, strings.NewReader(big))
	_ = zw.Close()
	if _, err := agents.Decode(&buf, true); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("gzip bomb: %v", err)
	}
}

// TestDecodeShape: a report of a few KiB that expands into millions of empty elements is refused
// before they are allocated, wherever they are; one at the limits still goes through.
func TestDecodeShape(t *testing.T) {
	bomb := strings.Repeat("{},", 3_000_000) + "{}"
	for name, body := range map[string]string{
		"packages":            `{"packages":[` + bomb + `]}`,
		"split in two fields": `{"packages":[` + bomb[:len(bomb)/2] + `{}],"certificates":[` + bomb[:len(bomb)/2] + `{}]}`,
		"in a container":      `{"containers":[{"packages":[` + bomb + `]}]}`,
		"after an escape":     `{"kind":"\\\"[","packages":[` + bomb + `]}`,
		"depth":               strings.Repeat(`{"host":`, 100) + "{}" + strings.Repeat("}", 100),
	} {
		if _, err := agents.Decode(strings.NewReader(body), false); !errors.Is(err, agents.ErrInvalid) || !strings.Contains(err.Error(), "too ") {
			t.Errorf("%s: %v", name, err)
		}
	}
	pkgs := strings.TrimSuffix(strings.Repeat(`{"name":"a,[{\\"},`, agentapi.MaxPackages), ",")
	rep, err := agents.Decode(strings.NewReader(`{"packages":[`+pkgs+`],"containers":[{"packages":[`+pkgs+`]}]}`), false)
	if err != nil || len(rep.Packages) != agentapi.MaxPackages || len(rep.Containers[0].Packages) != agentapi.MaxPackages {
		t.Errorf("report at the limits: %d packages, %v", len(rep.Packages), err)
	}
}

// TestAutoLink: a host report links itself to its
// machine by instance id (EC2, Compute Engine) or by IP, and an ambiguous one waits.
func TestAutoLink(t *testing.T) {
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
	awsA := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'a', 'pending') RETURNING id")
	awsB := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '222222222222', 'b', 'pending') RETURNING id")
	gcp := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('gcp', 'proj-1', 'p', 'pending') RETURNING id")
	vm := func(acc int64, prov, native, name string, ips ...string) int64 {
		id := q(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash, attributes)
			VALUES ($1, $2, $2 || '.vm', 'vm', $3, $4, 'r', 'r', 'c', '\x00', '{}') RETURNING id`, acc, prov, native, name)
		for _, ip := range ips {
			if _, err := pool.Exec(ctx, "INSERT INTO resource_ips (resource_id, account_id, ip, kind) VALUES ($1, $2, $3, 'private')", id, acc, ip); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	ec2 := vm(awsA, "aws", "i-0aaa", "web-1", "10.0.0.5")
	gce := vm(gcp, "gcp", "4120938493021", "api-1", "10.128.0.7")
	byIP := vm(awsA, "aws", "i-0bbb", "db-1", "10.0.1.9")
	twinA := vm(awsA, "aws", "i-0ccc", "app-a", "10.9.9.9")
	_ = vm(awsB, "aws", "i-0ddd", "app-b", "10.9.9.9")
	_ = twinA

	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	n := 0
	report := func(name string, h agentapi.Host) agents.Agent {
		t.Helper()
		a, _, err := svc.Create(ctx, agents.KindHost, name, nil)
		if err != nil {
			t.Fatal(err)
		}
		n++
		rep := agents.Report{Schema: 1, ReportID: fmt.Sprintf("%08d-0000-4000-8000-000000000000", n), AgentVersion: "1", Kind: agents.KindHost,
			CollectedAt: time.Now().Add(-time.Minute), Host: &h, Packages: []agentapi.Package{{Ecosystem: "deb", Name: "openssl", Version: "3.0.13", Kind: "os_package"}}}
		if _, err := svc.Ingest(ctx, a.ID, rep); err != nil {
			t.Fatal(err)
		}
		a, err = svc.Get(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	linked := func(a agents.Agent, want int64) {
		t.Helper()
		if a.ResourceID == nil || *a.ResourceID != want || a.LinkMode == nil || *a.LinkMode != "auto" {
			t.Errorf("%s: resource %v mode %v note %v, want %d auto", a.Name, a.ResourceID, a.LinkMode, a.LinkNote, want)
		}
	}
	first := report("ec2", agentapi.Host{Hostname: "ip-10-0-0-5", CloudProvider: "aws", InstanceID: "i-0aaa", IPs: []string{"10.0.0.5"}})
	linked(first, ec2)
	linked(report("gce", agentapi.Host{Hostname: "api-1", CloudProvider: "gcp", InstanceID: "4120938493021", CloudAccount: "proj-1"}), gce)
	linked(report("by-ip", agentapi.Host{Hostname: "db", IPs: []string{"192.168.0.1", "10.0.1.9"}}), byIP)
	amb := report("twin", agentapi.Host{Hostname: "other", IPs: []string{"10.9.9.9"}})
	if amb.ResourceID != nil || amb.LinkNote == nil || !strings.Contains(*amb.LinkNote, "match 2 machines") {
		t.Errorf("ambiguous: resource %v note %v", amb.ResourceID, amb.LinkNote)
	}
	linked(report("twin-by-name", agentapi.Host{Hostname: "app-a", IPs: []string{"10.9.9.9"}}), twinA)
	none := report("unknown", agentapi.Host{Hostname: "x", CloudProvider: "aws", InstanceID: "i-0zzz"})
	if none.ResourceID != nil || none.LinkNote == nil {
		t.Errorf("no match: resource %v note %v", none.ResourceID, none.LinkNote)
	}
	// A machine already taken by an agent is not linked to a second one.
	dup := report("ec2-again", agentapi.Host{Hostname: "ip-10-0-0-5", CloudProvider: "aws", InstanceID: "i-0aaa"})
	if dup.ResourceID != nil {
		t.Errorf("second agent took machine %d", *dup.ResourceID)
	}
	// An administrator resolves the ambiguous one by hand; the next report keeps that choice.
	if _, err := svc.Link(ctx, amb.ID, &twinA); err == nil {
		t.Error("linked to a machine another agent has")
	}
	var twinB int64
	if err := pool.QueryRow(ctx, "SELECT id FROM resources WHERE native_id = 'i-0ddd'").Scan(&twinB); err != nil {
		t.Fatal(err)
	}
	if a, err := svc.Link(ctx, amb.ID, &twinB); err != nil || *a.LinkMode != "manual" {
		t.Fatalf("manual link: %v %v", a.LinkMode, err)
	}
	if n := q("SELECT count(*) FROM inventories WHERE agent_id = $1", amb.ID); n != 1 {
		t.Fatalf("manual link applied %d inventories", n)
	}

	// An agent of a client only links to machines of that client's accounts.
	clientA := q("INSERT INTO clients (name) VALUES ('A') RETURNING id")
	clientB := q("INSERT INTO clients (name) VALUES ('B') RETURNING id")
	for acc, cl := range map[int64]int64{awsA: clientA, awsB: clientB} {
		p := q("INSERT INTO projects (client_id, name) VALUES ($1, 'p') RETURNING id", cl)
		if _, err := pool.Exec(ctx, "UPDATE cloud_accounts SET project_id = $2, status = 'active' WHERE id = $1", acc, p); err != nil {
			t.Fatal(err)
		}
	}
	scoped := func(name string, client int64, h agentapi.Host) agents.Agent {
		t.Helper()
		a, _, err := svc.CreateFor(ctx, agents.KindHost, name, &client, nil)
		if err != nil {
			t.Fatal(err)
		}
		n++
		rep := agents.Report{Schema: 1, ReportID: fmt.Sprintf("%08d-0000-4000-8000-000000000000", n), AgentVersion: "1", Kind: agents.KindHost,
			CollectedAt: time.Now().Add(-time.Minute), Host: &h}
		if _, err := svc.Ingest(ctx, a.ID, rep); err != nil {
			t.Fatal(err)
		}
		a, _ = svc.Get(ctx, a.ID)
		return a
	}
	free := vm(awsA, "aws", "i-0eee", "free-a", "10.0.2.2")
	if a := scoped("other-client", clientB, agentapi.Host{Hostname: "x", CloudProvider: "aws", InstanceID: "i-0eee"}); a.ResourceID != nil {
		t.Errorf("agent of client B linked to %d, a machine of client A", *a.ResourceID)
	}
	linked(scoped("same-client", clientA, agentapi.Host{Hostname: "x", CloudProvider: "aws", InstanceID: "i-0eee"}), free)

	// Revoking unlinks and takes the agent's inventory off the machine; the machine is free again.
	if a, err := svc.Revoke(ctx, first.ID); err != nil || a.ResourceID != nil || a.RevokedAt == nil {
		t.Fatalf("revoke: %+v %v", a, err)
	}
	if n := q("SELECT count(*) FROM inventories WHERE host_resource_id = $1", ec2); n != 0 {
		t.Errorf("revoked agent keeps %d inventories on the machine", n)
	}
	linked(scoped("replacement", clientA, agentapi.Host{Hostname: "ip-10-0-0-5", CloudProvider: "aws", InstanceID: "i-0aaa"}), ec2)
}

// TestStale: an agent that stops reporting turns stale after the
// threshold, and its data stays visible with its date.
func TestStale(t *testing.T) {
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
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	a, _, err := svc.Create(ctx, agents.KindHost, "web-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if a, _ = svc.Get(ctx, a.ID); a.State != agents.StateNever {
		t.Fatalf("new agent state %q", a.State)
	}
	at := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	rep := agents.Report{Schema: 1, ReportID: "99999999-0000-4000-8000-000000000000", AgentVersion: "1.2.0", Kind: agents.KindHost, CollectedAt: at,
		Host:     &agentapi.Host{Hostname: "web-1", CloudProvider: "aws", InstanceID: "i-0aaa"},
		Packages: []agentapi.Package{{Ecosystem: "deb", Name: "openssl", Version: "3.0.13", Kind: "os_package"}}}
	if out, err := svc.Ingest(ctx, a.ID, rep); err != nil || out != agents.Applied {
		t.Fatalf("ingest: %v %v", out, err)
	}
	if a, _ = svc.Get(ctx, a.ID); a.State != agents.StateActive || a.ResourceName == nil || *a.ResourceName != "web-1" {
		t.Fatalf("after a report: %q %v", a.State, a.ResourceName)
	}
	if err := svc.SetStaleHours(ctx, 0); err == nil {
		t.Error("threshold 0 accepted")
	}
	if err := svc.SetStaleHours(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.MarkStale(ctx); err != nil || n != 0 {
		t.Fatalf("fresh agent marked: %d %v", n, err)
	}
	// The agent stopped three hours ago.
	if _, err := pool.Exec(ctx, "UPDATE agents SET last_report_at = now() - interval '3 hours' WHERE id = $1", a.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.MarkStale(ctx); err != nil || n != 1 {
		t.Fatalf("stale agent: %d %v", n, err)
	}
	if a, _ = svc.Get(ctx, a.ID); a.State != agents.StateStale {
		t.Fatalf("state %q, want stale", a.State)
	}
	var status, reason string
	if err := pool.QueryRow(ctx, "SELECT status, reason FROM resource_inventory_status WHERE resource_id = $1", vm).Scan(&status, &reason); err != nil ||
		status != "agent_stale" || !strings.Contains(reason, "web-1") {
		t.Fatalf("status %q %q %v", status, reason, err)
	}
	var collected time.Time
	if err := pool.QueryRow(ctx, "SELECT collected_at FROM inventories WHERE host_resource_id = $1", vm).Scan(&collected); err != nil || !collected.Equal(at) {
		t.Fatalf("collected_at %v %v, want %v", collected, err, at)
	}
	if n := q("SELECT count(*) FROM inventory_items i JOIN inventories v ON v.id = i.inventory_id WHERE v.host_resource_id = $1", vm); n != 1 {
		t.Fatalf("items kept = %d", n)
	}
	// A new report brings it back.
	rep.ReportID, rep.CollectedAt = "99999999-0000-4000-8000-000000000001", time.Now().UTC()
	if _, err := svc.Ingest(ctx, a.ID, rep); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT status FROM resource_inventory_status WHERE resource_id = $1", vm).Scan(&status); err != nil || status != "ok" {
		t.Fatalf("after a new report: %q %v", status, err)
	}
}

// TestPrivilegedLocalImage: only a privileged report may carry the
// packages of an image built on the host, and they become that image's inventory.
func TestPrivilegedLocalImage(t *testing.T) {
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
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	a, _, err := svc.Create(ctx, agents.KindHost, "web-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	local := "sha256:" + strings.Repeat("c", 64)
	rep := agents.Report{Schema: 1, ReportID: "a0000000-0000-4000-8000-000000000000", AgentVersion: "1", Kind: agents.KindHost,
		CollectedAt: time.Now().Add(-time.Minute), Host: &agentapi.Host{Hostname: "web-1", CloudProvider: "aws", InstanceID: "i-0aaa"},
		Containers: []agentapi.Container{{ID: strings.Repeat("a", 64), Name: "app", Tag: "acme/app:dev", State: "running", LocalImageID: local,
			Packages: []agentapi.Package{{Ecosystem: "pypi", Name: "Flask", Version: "3.1.0", Kind: "library", Location: "/app/venv"}}}}}
	if _, err := svc.Ingest(ctx, a.ID, rep); err == nil || !strings.Contains(err.Error(), "privileged") {
		t.Fatalf("unprivileged local scan accepted: %v", err)
	}
	rep.Privileged = true
	if out, err := svc.Ingest(ctx, a.ID, rep); err != nil || out != agents.Applied {
		t.Fatalf("privileged: %v %v", out, err)
	}
	var registry, status string
	if err := pool.QueryRow(ctx, "SELECT registry, scan_status FROM images WHERE digest = $1", local).Scan(&registry, &status); err != nil || registry != "local" || status != "scanned" {
		t.Fatalf("image %q %q %v", registry, status, err)
	}
	if n := q(`SELECT count(*) FROM inventory_items i JOIN inventories v ON v.id = i.inventory_id JOIN images im ON im.id = v.image_id
		JOIN software_packages p ON p.id = i.package_id WHERE im.digest = $1 AND p.name = 'flask' AND v.source = 'agent'`, local); n != 1 {
		t.Fatalf("image items = %d", n)
	}
	if n := q("SELECT count(*) FROM image_usages u JOIN images im ON im.id = u.image_id WHERE u.resource_id = $1 AND im.digest = $2", vm, local); n != 1 {
		t.Fatalf("usages = %d", n)
	}
	if a, _ = svc.Get(ctx, a.ID); !a.Privileged {
		t.Error("agent not marked privileged")
	}

	// A local image id equal to a registry digest must not touch that image.
	shared := "sha256:" + strings.Repeat("d", 64)
	reg := q("INSERT INTO images (digest, registry, repository, scan_status) VALUES ($1, 'docker.io', 'library/nginx', 'pending') RETURNING id", shared)
	rep.ReportID = "a0000000-0000-4000-8000-000000000001"
	rep.CollectedAt = time.Now()
	rep.Containers[0].LocalImageID = shared
	if out, err := svc.Ingest(ctx, a.ID, rep); err != nil || out != agents.Applied {
		t.Fatalf("second report: %v %v", out, err)
	}
	var regStatus string
	if err := pool.QueryRow(ctx, "SELECT registry || ' ' || scan_status FROM images WHERE id = $1", reg).Scan(&regStatus); err != nil || regStatus != "docker.io pending" {
		t.Fatalf("registry image changed: %q %v", regStatus, err)
	}
	if n := q("SELECT count(*) FROM inventories WHERE image_id = $1", reg); n != 0 {
		t.Fatalf("registry image got %d inventories from an agent", n)
	}
	if n := q("SELECT count(*) FROM images WHERE digest = $1", shared); n != 2 {
		t.Fatalf("rows for the shared digest = %d, want the registry one and the local one", n)
	}

	// Another agent that declares the same image id keeps its own inventory of it.
	b, _, err := svc.Create(ctx, agents.KindHost, "other", nil)
	if err != nil {
		t.Fatal(err)
	}
	rep.ReportID = "a0000000-0000-4000-8000-000000000002"
	rep.Host = &agentapi.Host{Hostname: "other"}
	rep.Containers[0].Packages = []agentapi.Package{{Ecosystem: "pypi", Name: "fake", Version: "1", Kind: "library"}}
	if _, err := svc.Ingest(ctx, b.ID, rep); err != nil {
		t.Fatal(err)
	}
	if n := q(`SELECT count(*) FROM image_usages u JOIN inventories v ON v.image_id = u.image_id JOIN inventory_items i ON i.inventory_id = v.id
		JOIN software_packages p ON p.id = i.package_id WHERE u.resource_id = $1 AND p.name = 'flask'`, vm); n != 1 {
		t.Fatalf("the first agent's image has flask %d times after the other agent's report, want 1", n)
	}
}

// TestPullSecretScans: the scan a cluster agent made with a pull secret is the agent's own image
// row. Workloads use it only where the instance cannot read the image, also when the instance
// finds that out after the report; another agent's scan of the same digest changes nothing.
func TestPullSecretScans(t *testing.T) {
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
	scans := scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler))
	svc := agents.New(pool, scans)
	if _, err := pool.Exec(ctx, "INSERT INTO normalized_types (id, label_es) VALUES ('k8s_cluster', 'Cluster') ON CONFLICT DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	acc := q("INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'prod', 'pending') RETURNING id")
	cluster := func(name string) int64 {
		return q(`INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash, attributes)
			VALUES ($1, 'aws', 'aws.eks.cluster', 'k8s_cluster', $2, 'eu-west-1', 'eu-west-1', 'c', '\x00', '{}') RETURNING id`, acc, name)
	}
	eks, other := cluster("prod"), cluster("other")
	newAgent := func(name string, res int64) agents.Agent {
		a, _, err := svc.Create(ctx, agents.KindCluster, name, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Link(ctx, a.ID, &res); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a, b := newAgent("prod-eks", eks), newAgent("other-eks", other)
	// Only reachable from the cluster: the instance refuses internal addresses.
	private := "10.43.0.12:5000/team/app@" + digestA
	public := "ghcr.io/acme/web@" + digestB
	rep := agents.Report{Schema: 1, ReportID: "88888888-8888-4888-8888-888888888888", AgentVersion: "1", Kind: agents.KindCluster,
		CollectedAt: time.Now().Add(-time.Minute), Cluster: &agentapi.Cluster{UID: "uid-1"}, Workloads: []agentapi.Workload{
			{Namespace: "shop", Kind: "Deployment", Name: "app", Containers: []agentapi.PodContainer{{Name: "app", Image: private}}},
			{Namespace: "shop", Kind: "Deployment", Name: "web", Containers: []agentapi.PodContainer{{Name: "web", Image: public}}},
		}, ImageScans: []agentapi.ImageScan{{Image: private, Platform: "linux/amd64", OSName: "alpine", OSVersion: "3.20.3",
			Packages: []agentapi.Package{{Ecosystem: "apk", Name: "musl", Version: "1.2.5-r1", Kind: "os_package"}}}}}
	if _, err := svc.Ingest(ctx, a.ID, rep); err == nil || !strings.Contains(err.Error(), "pull secrets") {
		t.Fatalf("scans without the mode accepted: %v", err)
	}
	rep.PullSecrets = true
	bad := rep
	bad.ImageScans = []agentapi.ImageScan{{Image: "ghcr.io/acme/other@" + digestB, Platform: "linux/amd64"}}
	if _, err := svc.Ingest(ctx, a.ID, bad); err == nil || !strings.Contains(err.Error(), "not the image of a workload") {
		t.Fatalf("scan of an image outside the workloads accepted: %v", err)
	}
	if out, err := svc.Ingest(ctx, a.ID, rep); err != nil || out != agents.Applied {
		t.Fatalf("ingest: %v %v", out, err)
	}
	shared := q("SELECT id FROM images WHERE digest = $1 AND agent_id IS NULL", digestA)
	own := q("SELECT id FROM images WHERE digest = $1 AND agent_id = $2 AND scan_status = 'scanned'", digestA, a.ID)
	used := func(res int64) int64 {
		return q("SELECT image_id FROM image_usages WHERE resource_id = $1 AND detail LIKE 'shop/Deployment/app %'", res)
	}
	if got := used(eks); got != shared {
		t.Fatalf("while the instance may scan the image, the workload uses %d, want the shared %d", got, shared)
	}
	// The instance cannot reach the registry: the workload moves to the agent's scan.
	if err := scans.Scan(ctx, shared, true); err != nil {
		t.Fatal(err)
	}
	if st := q("SELECT count(*) FROM images WHERE id = $1 AND scan_status = 'inaccessible'", shared); st != 1 {
		t.Fatal("the instance read a registry on an internal address")
	}
	if got := used(eks); got != own {
		t.Fatalf("after the instance failed, the workload uses %d, want the agent's %d", got, own)
	}
	if n := q(`SELECT count(*) FROM inventory_items i JOIN inventories v ON v.id = i.inventory_id JOIN software_packages p ON p.id = i.package_id
		WHERE v.image_id = $1 AND v.source = 'cluster_agent' AND p.name = 'musl'`, own); n != 1 {
		t.Fatalf("agent image items = %d", n)
	}
	// Another cluster's agent reports other packages for the digest: only its own cluster sees them.
	rep2 := rep
	rep2.ReportID, rep2.Cluster = "99999999-9999-4999-8999-999999999999", &agentapi.Cluster{UID: "uid-2"}
	rep2.ImageScans = []agentapi.ImageScan{{Image: private, Platform: "linux/amd64",
		Packages: []agentapi.Package{{Ecosystem: "apk", Name: "openssl", Version: "1.0.0-r0", Kind: "os_package"}}}}
	if _, err := svc.Ingest(ctx, b.ID, rep2); err != nil {
		t.Fatal(err)
	}
	if n := q(`SELECT count(*) FROM image_usages u JOIN inventories v ON v.image_id = u.image_id JOIN inventory_items i ON i.inventory_id = v.id
		JOIN software_packages p ON p.id = i.package_id WHERE u.resource_id = $1 AND p.name = 'openssl'`, eks); n != 0 {
		t.Fatal("another agent's scan reached this cluster")
	}
	if got := used(other); got == own || got == shared {
		t.Fatalf("the other cluster uses image %d", got)
	}
	// A later report goes straight to the agent's scan, and dropping it leaves the shared image.
	rep.ReportID, rep.CollectedAt = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", rep.CollectedAt.Add(time.Second)
	if _, err := svc.Ingest(ctx, a.ID, rep); err != nil {
		t.Fatal(err)
	}
	if got := used(eks); got != own {
		t.Fatalf("second report: workload uses %d, want %d", got, own)
	}
	rep.ReportID, rep.CollectedAt, rep.ImageScans = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", rep.CollectedAt.Add(time.Second), nil
	if _, err := svc.Ingest(ctx, a.ID, rep); err != nil {
		t.Fatal(err)
	}
	if got := used(eks); got != shared {
		t.Fatalf("without the scan, the workload uses %d, want the shared %d", got, shared)
	}
	if n := q("SELECT count(*) FROM images WHERE agent_id = $1", a.ID); n != 0 {
		t.Fatalf("stale agent images = %d", n)
	}
	if ag, _ := svc.Get(ctx, a.ID); !ag.PullSecrets {
		t.Error("agent not marked with the pull secrets mode")
	}
	if _, err := svc.Revoke(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if n := q("SELECT count(*) FROM images WHERE agent_id = $1", b.ID); n != 0 {
		t.Fatalf("a revoked agent keeps %d images", n)
	}
}
