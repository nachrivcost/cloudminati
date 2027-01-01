package discovery

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// fakeOrg is an "aws" provider whose organization holds accounts.
type fakeOrg struct {
	accounts []provider.DiscoveredAccount
	err      error
	got      provider.DiscoverySource
}

func (f *fakeOrg) Descriptor() provider.Descriptor {
	return provider.Descriptor{ID: "aws", Name: "fake"}
}
func (f *fakeOrg) ValidateAccess(context.Context, provider.Account) (provider.AccessReport, error) {
	return provider.AccessReport{}, nil
}
func (f *fakeOrg) ListScopes(context.Context, provider.Account) ([]provider.Scope, error) {
	return nil, nil
}
func (f *fakeOrg) Collect(context.Context, provider.Account, provider.Scope, func(provider.Resource) error) error {
	return nil
}
func (f *fakeOrg) FetchAuditEvents(context.Context, []provider.Account, []provider.AuditCursor, func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	return nil, provider.ErrNotSupported
}
func (f *fakeOrg) Discover(_ context.Context, s provider.DiscoverySource) ([]provider.DiscoveredAccount, error) {
	f.got = s
	return f.accounts, f.err
}

type env struct {
	svc  *Service
	org  *fakeOrg
	h    *hierarchy.Service
	q    *store.Queries
	src  store.DiscoverySource
	conn int64
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	org := &fakeOrg{}
	reg, err := provider.NewRegistry(org)
	if err != nil {
		t.Fatal(err)
	}
	vault, _ := secrets.Open(ctx, pool, secrets.StaticKeys{})
	var conn int64
	if err := pool.QueryRow(ctx, "INSERT INTO cloud_connections (provider, name, credential_mode, default_role_name) VALUES ('aws', 'hub', 'ambient', 'CloudminatiReadOnly') RETURNING id").Scan(&conn); err != nil {
		t.Fatal(err)
	}
	svc := New(pool, reg, connections.New(pool, vault))
	src, err := svc.Create(ctx, NewSource{Kind: "aws_org", ExternalID: "999999999999", Name: "Org", ConnectionID: conn})
	if err != nil {
		t.Fatal(err)
	}
	return &env{svc: svc, org: org, h: hierarchy.New(pool, []string{"aws"}), q: store.New(pool), src: src, conn: conn}
}

func (e *env) run(t *testing.T, ids ...string) Result {
	t.Helper()
	e.org.accounts = nil
	for _, id := range ids {
		e.org.accounts = append(e.org.accounts, provider.DiscoveredAccount{ExternalID: id, Name: "acc " + id})
	}
	res, err := e.svc.Run(context.Background(), e.src.ID)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (e *env) account(t *testing.T, id string) (store.CloudAccount, bool) {
	t.Helper()
	as, err := e.q.ListAccounts(context.Background(), store.ListAccountsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range as {
		if a.ExternalID == id {
			return a, true
		}
	}
	return store.CloudAccount{}, false
}

func TestNewAccountsArePending(t *testing.T) {
	e := setup(t)
	res := e.run(t, "111111111111", "222222222222")
	if res != (Result{Found: 2, Added: 2}) {
		t.Fatalf("result %+v", res)
	}
	a, ok := e.account(t, "111111111111")
	if !ok || a.Status != hierarchy.StatusPending || a.ProjectID != nil || a.Name != "acc 111111111111" ||
		a.ConnectionID == nil || *a.ConnectionID != e.conn || a.DiscoverySourceID == nil || *a.DiscoverySourceID != e.src.ID {
		t.Fatalf("discovered account %+v", a)
	}
	if e.org.got.Kind != "aws_org" || e.org.got.Account.ExternalID != "999999999999" ||
		e.org.got.Account.Params[connections.ParamRoleARN] != "arn:aws:iam::999999999999:role/CloudminatiReadOnly" {
		t.Fatalf("source passed to the provider %+v", e.org.got)
	}
	if res := e.run(t, "111111111111", "222222222222"); res != (Result{Found: 2}) {
		t.Fatalf("a second run changed something: %+v", res)
	}
	src, _ := e.svc.Get(context.Background(), e.src.ID)
	if src.LastStatus == nil || *src.LastStatus != StatusOK || src.LastFound == nil || *src.LastFound != 2 {
		t.Fatalf("source after run %+v", src)
	}
}

func TestAccountsLeavingTheOrganization(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.run(t, "111111111111", "222222222222")
	c, _ := e.h.CreateClient(ctx, "ACME")
	p, _ := e.h.CreateProject(ctx, c.ID, "web")
	assigned, _ := e.account(t, "111111111111")
	if _, err := e.h.AssignAccount(ctx, assigned.ID, p.ID, nil); err != nil {
		t.Fatal(err)
	}

	if res := e.run(t); res != (Result{Removed: 1, Dropped: 1}) {
		t.Fatalf("result %+v", res)
	}
	if a, _ := e.account(t, "111111111111"); a.Status != hierarchy.StatusRemovedFromOrg || a.ProjectID == nil {
		t.Fatalf("an assigned account must stay, removed from the organization: %+v", a)
	}
	if _, ok := e.account(t, "222222222222"); ok {
		t.Fatal("a pending account that left was never synced and must be dropped")
	}

	if res := e.run(t, "111111111111"); res != (Result{Found: 1, Restored: 1}) {
		t.Fatalf("result %+v", res)
	}
	if a, _ := e.account(t, "111111111111"); a.Status != hierarchy.StatusActive {
		t.Fatalf("an account back in the organization must be active again: %+v", a)
	}
}

func TestKnownAccountsAreLinkedNotDuplicated(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	c, _ := e.h.CreateClient(ctx, "ACME")
	p, _ := e.h.CreateProject(ctx, c.ID, "web")
	manual, err := e.h.CreateAccount(ctx, hierarchy.NewAccount{Provider: "aws", ExternalID: "111111111111", Name: "prod", ProjectID: &p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if res := e.run(t, "111111111111"); res != (Result{Found: 1}) {
		t.Fatalf("result %+v", res)
	}
	a, _ := e.account(t, "111111111111")
	if a.ID != manual.ID || a.Name != "prod" || a.Status != hierarchy.StatusActive || a.DiscoverySourceID == nil {
		t.Fatalf("known account %+v", a)
	}
}

func TestFailedDiscoveryRemovesNothing(t *testing.T) {
	e := setup(t)
	e.run(t, "111111111111")
	e.org.err = provider.ErrNoAccess
	_, err := e.svc.Run(context.Background(), e.src.ID)
	if !errors.Is(err, ErrFailed) || !errors.Is(err, provider.ErrNoAccess) {
		t.Fatalf("want ErrFailed wrapping the provider error, got %v", err)
	}
	if _, ok := e.account(t, "111111111111"); !ok {
		t.Fatal("a failed read must not drop accounts")
	}
	src, _ := e.svc.Get(context.Background(), e.src.ID)
	if src.LastStatus == nil || *src.LastStatus != StatusFailed || src.LastError == nil {
		t.Fatalf("source after a failed run %+v", src)
	}
}

func TestCreateValidates(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	for name, in := range map[string]NewSource{
		"unknown kind":        {Kind: "azure_tenant", ExternalID: "x", ConnectionID: e.conn},
		"provider not here":   {Kind: "gcp_org", ExternalID: "1", ConnectionID: e.conn},
		"missing external id": {Kind: "aws_org", ExternalID: " ", ConnectionID: e.conn},
		"duplicate":           {Kind: "aws_org", ExternalID: "999999999999", ConnectionID: e.conn},
	} {
		if _, err := e.svc.Create(ctx, in); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if src, _ := e.svc.Get(ctx, e.src.ID); src.NextRunAt == nil || time.Since(*src.NextRunAt) > time.Minute {
		t.Errorf("a new source must be due at once: %+v", src.NextRunAt)
	}
}

func TestSetTrail(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	str := func(s string) *string { return &s }
	src, err := e.svc.SetTrail(ctx, e.src.ID, str(" s3://org-logs/o-abcdefghij/AWSLogs/o-abcdefghij/ "), str("222233334444"))
	if err != nil || src.TrailUri == nil || *src.TrailUri != "s3://org-logs/o-abcdefghij/AWSLogs/o-abcdefghij" || *src.TrailAccountID != "222233334444" {
		t.Fatalf("trail = %v %v, %v", src.TrailUri, src.TrailAccountID, err)
	}
	for name, in := range map[string][2]string{
		"not an organization trail": {"s3://org-logs/AWSLogs", "222233334444"},
		"not s3":                    {"https://org-logs/AWSLogs/o-abcdefghij", "222233334444"},
		"owner missing":             {"s3://org-logs/AWSLogs/o-abcdefghij", ""},
		"owner not an account":      {"s3://org-logs/AWSLogs/o-abcdefghij", "2222"},
	} {
		if _, err := e.svc.SetTrail(ctx, e.src.ID, str(in[0]), str(in[1])); !errors.Is(err, hierarchy.ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if src, err := e.svc.SetTrail(ctx, e.src.ID, str(""), nil); err != nil || src.TrailUri != nil || src.TrailAccountID != nil {
		t.Errorf("empty fields must remove the trail: %+v %v", src, err)
	}
	// The trail goes with the source from its creation too.
	src, err = e.svc.Create(ctx, NewSource{Kind: "aws_org", ExternalID: "888888888888", ConnectionID: e.conn,
		TrailURI: str("s3://org-logs/AWSLogs/o-abcdefghij"), TrailAccountID: str("222233334444")})
	if err != nil || src.TrailUri == nil {
		t.Errorf("create with a trail: %+v %v", src, err)
	}
}
