package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// TestTurns: one user waits for its own turns, and the others do not.
func TestTurns(t *testing.T) {
	var ts turns
	first, err := ts.take(t.Context(), 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := ts.take(ctx, 1, 1); !errors.Is(err, errBusy) {
		t.Errorf("a second turn of the same user: %v", err)
	}
	other, err := ts.take(t.Context(), 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	other()
	first()
	if len(ts.users) != 0 {
		t.Errorf("%d users remembered", len(ts.users))
	}
}

// TestHeavyRoutesWaitForATurn: with every turn taken, the routes that read a whole scope wait, and
// the rest of the API answers.
func TestHeavyRoutesWaitForATurn(t *testing.T) {
	ta := newTestAPI(t)
	user := ta.login(t, "user@example.com")
	var held []func()
	for {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		release, err := ta.api.Search.Acquire(ctx)
		cancel()
		if err != nil {
			break
		}
		held = append(held, release)
	}
	c := &http.Client{Jar: user.http.Jar, Timeout: 300 * time.Millisecond}
	for _, p := range []string{"/overview", "/account-list", "/certificates", "/cbom", "/resources/1/inventory"} {
		if resp, err := c.Get(user.base + "/api" + p); err == nil {
			_ = resp.Body.Close()
			t.Errorf("%s answered %d without a turn", p, resp.StatusCode)
		}
	}
	if code := user.do("GET", "/api/clients", nil, nil); code != 200 {
		t.Errorf("clients: %d", code)
	}
	for _, release := range held {
		release()
	}
	for _, p := range []string{"/overview", "/account-list", "/certificates", "/cbom"} {
		if code, body := user.raw("GET", "/api"+p, nil); code != 200 {
			t.Errorf("%s: %d %s", p, code, body)
		}
	}
}

// TestSlowReader: a client that does not read its answer holds no turn and no connection.
func TestSlowReader(t *testing.T) {
	ta := newTestAPI(t)
	writing, stop := make(chan struct{}), make(chan struct{})
	h := ta.api.heavy(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for i := range 4 * ta.api.Search.UserSlots() {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		go h(&stuckWriter{httptest.NewRecorder(), writing, stop}, r.WithContext(context.WithValue(r.Context(), userKey, store.User{ID: int64(i)})))
		<-writing
	}
	defer close(stop)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	release, err := ta.api.Search.Acquire(ctx)
	if err != nil {
		t.Fatal("slow readers hold every turn")
	}
	release()
}

type stuckWriter struct {
	http.ResponseWriter
	writing, stop chan struct{}
}

func (s *stuckWriter) WriteHeader(int) {
	s.writing <- struct{}{}
	<-s.stop
}

// TestBulkAssignLimit: repeated accounts count once, and there is a limit.
func TestBulkAssignLimit(t *testing.T) {
	ta := newTestAPI(t)
	admin, user := ta.login(t, "admin@example.com"), ta.login(t, "user@example.com")
	var c clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &c)
	var p projectJSON
	admin.do("POST", "/api/clients/"+itoa(c.ID)+"/projects", map[string]string{"name": "web"}, &p)
	var acc accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111111111111"}, &acc)
	repeated, many := make([]int64, 20_000), make([]int64, 5001)
	for i := range repeated {
		repeated[i] = acc.ID
	}
	for i := range many {
		many[i] = int64(i + 1)
	}
	var got []accountJSON
	if code := user.do("POST", "/api/accounts/assign", map[string]any{"account_ids": repeated, "project_id": p.ID}, &got); code != 200 || len(got) != 1 {
		t.Errorf("repeated: %d, %d accounts", code, len(got))
	}
	if code := user.do("POST", "/api/accounts/assign", map[string]any{"account_ids": many, "project_id": p.ID}, nil); code != 400 {
		t.Errorf("too many: %d", code)
	}
}

func TestGoogleIdentitiesAreHidden(t *testing.T) {
	for _, id := range []string{"hub@hub-project.iam.gserviceaccount.com", "principal://iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/subject/s",
		"//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/providers/aws"} {
		msg := "googleapi: Error 403: " + id + " does not have storage.buckets.list access"
		if got := errorFor(store.User{Role: auth.RoleUser}, msg); got != "googleapi: Error 403: [identity hidden] does not have storage.buckets.list access" {
			t.Errorf("user sees %q", got)
		}
		if got := errorFor(store.User{Role: auth.RoleAdmin}, msg); got != msg {
			t.Errorf("admin sees %q", got)
		}
	}
}

// TestLargeInventory: a cluster agent can report more containers than a page can show.
func TestLargeInventory(t *testing.T) {
	ta := newTestAPI(t)
	admin, user := ta.login(t, "admin@example.com"), ta.login(t, "user@example.com")
	var acc accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111111111111", "name": "prod"}, &acc)
	const hub = "arn:aws:iam::999988887777:user/hub"
	var id int64
	if err := ta.api.Pool.QueryRow(t.Context(), `WITH r AS (INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash)
			VALUES ($1, 'aws', 'aws.eks.cluster', 'k8s_cluster', 'eks', 'eu-west-1', 'eu-west-1', 'c', '\x00') RETURNING id),
		i AS (INSERT INTO images (digest, registry, repository, scan_status, scan_reason) VALUES ('sha256:aa', 'docker.io', 'a', 'inaccessible', 'User: ' || $2::text || ' is not authorized') RETURNING id),
		d AS (INSERT INTO docker_containers (host_resource_id, container_id, name, image_id, state, last_seen_at)
			SELECT r.id, g::text, 'c' || g, i.id, 'running', now() FROM r, i, generate_series(1, 6000) g)
		SELECT id FROM r`, acc.ID, hub).Scan(&id); err != nil {
		t.Fatal(err)
	}
	var got inventoryJSON
	if code := user.do("GET", "/api/resources/"+itoa(id)+"/inventory", nil, &got); code != 200 || len(got.Images) != maxInventoryItems || !got.Truncated {
		t.Fatalf("%d: %d images, truncated %v", code, len(got.Images), got.Truncated)
	}
	if r := got.Images[0].ScanReason; r == nil || strings.Contains(*r, hub) {
		t.Errorf("a user sees the hub: %v", r)
	}
}
