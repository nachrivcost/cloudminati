package gcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

const logEntriesPath = "/v2/entries:list"

var auditNow = time.Date(2026, 11, 17, 18, 0, 0, 0, time.UTC)

// fixture is a real entry moved to the test project.
func fixture(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile("testdata/audit/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var e map[string]any
	if err := json.Unmarshal([]byte(strings.ReplaceAll(string(b), "example-stg", project)), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func entries(t *testing.T, es ...map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"entries": es})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func auditSetup(t *testing.T, body string) (*Provider, provider.Account, *computeAPI) {
	t.Helper()
	api := newCompute()
	api.body[logEntriesPath] = body
	p, a := setup(t, api)
	p.cfg.now = func() time.Time { return auditNow }
	return p, a, api
}

func fetch(t *testing.T, p *Provider, accounts []provider.Account, cursors []provider.AuditCursor) ([]provider.AuditEvent, []provider.AuditCursor, error) {
	t.Helper()
	var got []provider.AuditEvent
	next, err := p.FetchAuditEvents(context.Background(), accounts, cursors, func(e provider.AuditEvent) error {
		got = append(got, e)
		return nil
	})
	return got, next, err
}

func TestAuditEvents(t *testing.T) {
	failed := fixture(t, "gce-instances.delete-first")
	failed["insertId"] = "failed"
	failed["protoPayload"].(map[string]any)["status"] = map[string]any{"code": 7, "message": "PERMISSION_DENIED"}
	other := fixture(t, "gce-instances.delete-first")
	other["logName"] = "projects/other-project/logs/cloudaudit.googleapis.com%2Factivity"
	p, a, api := auditSetup(t, entries(t,
		fixture(t, "gce-instances.insert-first"), fixture(t, "gce-instances.insert-last"),
		fixture(t, "gce-instances.delete-first"), failed, other))

	cursor := auditNow.Add(-time.Hour)
	got, next, err := fetch(t, p, []provider.Account{a}, []provider.AuditCursor{{AccountExternalID: project, Source: auditSource, Time: cursor}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want the first entries of the insert and the delete only, got %d: %+v", len(got), got)
	}
	ins := got[0]
	if ins.EventName != "compute.instances.insert" || ins.Region != "europe-west1" || ins.AccountExternalID != project ||
		ins.EventID != project+"/-hynwvzr7azk" || !ins.OccurredAt.Equal(time.Date(2026, 11, 17, 9, 4, 59, 758797000, time.UTC)) {
		t.Errorf("insert: %+v", ins)
	}
	for _, ref := range []string{"1257177343469869443", "gke-stg-cluster-stg-pool-v"} {
		if !strings.Contains(strings.Join(ins.ResourceRefs, " "), ref) {
			t.Errorf("insert refs %v miss %s", ins.ResourceRefs, ref)
		}
	}
	if ins.Author.Type != provider.AuthorProviderService || ins.Author.RawType != "serviceAccount" {
		t.Errorf("GKE robot: %+v", ins.Author)
	}
	if d := got[1].Author; d.Type != provider.AuthorProviderService || d.ID != "111122223333@cloudservices.gserviceaccount.com" {
		t.Errorf("Google APIs service agent: %+v", d)
	}
	if len(next) != 1 || next[0].Source != auditSource || !next[0].Time.Equal(auditNow) {
		t.Errorf("cursors: %+v", next)
	}

	var req struct {
		ResourceNames []string `json:"resourceNames"`
		Filter        string   `json:"filter"`
	}
	if err := json.Unmarshal([]byte(api.logRequests[0]), &req); err != nil {
		t.Fatal(err)
	}
	from := cursor.Add(-provider.AuditOverlap).Format(time.RFC3339)
	if len(req.ResourceNames) != 1 || req.ResourceNames[0] != "projects/"+project ||
		!strings.Contains(req.Filter, `timestamp>="`+from+`"`) || !strings.Contains(req.Filter, `"run.googleapis.com"`) ||
		!strings.Contains(req.Filter, `log_id("cloudaudit.googleapis.com/activity")`) {
		t.Errorf("request: %+v", req)
	}
}

func TestAuditBatchesProjects(t *testing.T) {
	p, a, api := auditSetup(t, `{"entries":[]}`)
	var accounts []provider.Account
	for i := range 150 {
		accounts = append(accounts, provider.Account{ExternalID: fmt.Sprintf("p-%03d", i), Params: a.Params})
	}
	start := time.Now()
	_, next, err := fetch(t, p, accounts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(api.logRequests) != 2 || len(next) != 150 {
		t.Fatalf("want 2 requests and 150 cursors, got %d and %d", len(api.logRequests), len(next))
	}
	if d := time.Since(start); d < time.Second {
		t.Errorf("two requests took %s; the limiter allows one per %s", d, auditInterval)
	}
	if !strings.Contains(api.logRequests[1], `"projects/p-149"`) || strings.Contains(api.logRequests[1], `"projects/p-099"`) {
		t.Errorf("second batch: %s", api.logRequests[1])
	}
}

func TestAuditDenied(t *testing.T) {
	p, a, api := auditSetup(t, `{"error":{"code":403,"message":"denied","status":"PERMISSION_DENIED"}}`)
	api.status[logEntriesPath] = http.StatusForbidden
	_, next, err := fetch(t, p, []provider.Account{a}, nil)
	if !errors.Is(err, provider.ErrNoAccess) || len(next) != 0 {
		t.Fatalf("want ErrNoAccess and no cursors, got %v %v", err, next)
	}
}

func TestGCPAuthor(t *testing.T) {
	type deleg = struct {
		FirstPartyPrincipal struct {
			PrincipalEmail string `json:"principalEmail"`
		} `json:"firstPartyPrincipal"`
		ThirdPartyPrincipal json.RawMessage `json:"thirdPartyPrincipal"`
	}
	impersonated := authenticationInfo{PrincipalEmail: "deployer@lab-project.iam.gserviceaccount.com", PrincipalSubject: "serviceAccount:deployer@lab-project.iam.gserviceaccount.com"}
	var d deleg
	d.FirstPartyPrincipal.PrincipalEmail = "ana@example.com"
	impersonated.Delegation = append(impersonated.Delegation, d)
	for _, c := range []struct {
		in   authenticationInfo
		want provider.Author
	}{
		{authenticationInfo{PrincipalEmail: "ana@example.com", PrincipalSubject: "user:ana@example.com"},
			provider.Author{Type: provider.AuthorPerson, ID: "ana@example.com", RawType: "user"}},
		{authenticationInfo{PrincipalEmail: "ci@lab-project.iam.gserviceaccount.com"},
			provider.Author{Type: provider.AuthorMachine, ID: "ci@lab-project.iam.gserviceaccount.com", RawType: "email"}},
		{authenticationInfo{PrincipalEmail: "123-compute@developer.gserviceaccount.com"},
			provider.Author{Type: provider.AuthorMachine, ID: "123-compute@developer.gserviceaccount.com", RawType: "email"}},
		{authenticationInfo{PrincipalEmail: "service-123@gcp-sa-cloudscheduler.iam.gserviceaccount.com"},
			provider.Author{Type: provider.AuthorProviderService, ID: "service-123@gcp-sa-cloudscheduler.iam.gserviceaccount.com", RawType: "email"}},
		{authenticationInfo{PrincipalEmail: "service-deploy@lab-project.iam.gserviceaccount.com"},
			provider.Author{Type: provider.AuthorMachine, ID: "service-deploy@lab-project.iam.gserviceaccount.com", RawType: "email"}},
		{impersonated, provider.Author{Type: provider.AuthorPerson, ID: "ana@example.com", Role: "deployer@lab-project.iam.gserviceaccount.com",
			Session: "ana@example.com", RawType: "serviceAccount+delegation"}},
		{authenticationInfo{}, provider.Author{Type: provider.AuthorUnknown, RawType: "missing", UnknownReason: provider.UnknownProviderUnknown}},
	} {
		if got := author(c.in); got != c.want {
			t.Errorf("%+v: got %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestMethodName(t *testing.T) {
	for in, want := range map[string]string{
		"v1.compute.instances.insert":                       "compute.instances.insert",
		"beta.compute.instances.setLabels":                  "compute.instances.setLabels",
		"google.cloud.run.v2.Services.UpdateService":        "google.cloud.run.Services.UpdateService",
		"google.container.v1beta1.ClusterManager.SetLabels": "google.container.ClusterManager.SetLabels",
		"cloudsql.instances.update":                         "cloudsql.instances.update",
	} {
		if got := methodName(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
	for _, m := range eventMappings() {
		if methodName(m.EventName) != m.EventName {
			t.Errorf("mapping %s keeps an API version", m.EventName)
		}
	}
}
