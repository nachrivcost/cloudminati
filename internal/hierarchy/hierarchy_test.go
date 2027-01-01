package hierarchy

import (
	"context"
	"errors"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/dbtest"
)

func newService(t *testing.T) *Service {
	t.Helper()
	return New(dbtest.Pool(t), []string{"aws", "gcp"})
}

func TestAccountCannotBeInTwoProjects(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	acme, _ := s.CreateClient(ctx, "ACME")
	globex, _ := s.CreateClient(ctx, "Globex")
	web, _ := s.CreateProject(ctx, acme.ID, "web")
	data, _ := s.CreateProject(ctx, globex.ID, "data")

	if _, err := s.CreateAccount(ctx, NewAccount{Provider: "aws", ExternalID: "111122223333", ProjectID: &web.ID}); err != nil {
		t.Fatal(err)
	}
	_, err := s.CreateAccount(ctx, NewAccount{Provider: "aws", ExternalID: "111122223333", ProjectID: &data.ID})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("second link: got %v, want ErrConflict", err)
	}
	if want := `account 111122223333 is already linked to project "web"`; err.Error() != "conflict: "+want {
		t.Errorf("message = %q", err)
	}

	// Same identifier in another provider is another account.
	if _, err := s.CreateAccount(ctx, NewAccount{Provider: "gcp", ExternalID: "111122223333", ProjectID: &data.ID}); err != nil {
		t.Errorf("gcp account with the same id: %v", err)
	}
}

func TestPendingAccountsAreNotSchedulable(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	c, _ := s.CreateClient(ctx, "ACME")
	p, _ := s.CreateProject(ctx, c.ID, "web")

	a, err := s.CreateAccount(ctx, NewAccount{Provider: "aws", ExternalID: "111122223333"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != StatusPending || a.ProjectID != nil || Schedulable(a) {
		t.Fatalf("new account without project: status %s, project %v, schedulable %v", a.Status, a.ProjectID, Schedulable(a))
	}
	if _, err := s.SetAccountEnabled(ctx, a.ID, true); !errors.Is(err, ErrConflict) {
		t.Errorf("enabling a pending account: got %v, want ErrConflict", err)
	}

	a, err = s.AssignAccount(ctx, a.ID, p.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != StatusActive || !Schedulable(a) {
		t.Fatalf("assigned account: status %s, schedulable %v", a.Status, Schedulable(a))
	}

	a, _ = s.SetAccountEnabled(ctx, a.ID, false)
	if Schedulable(a) {
		t.Error("disabled account is schedulable")
	}
}

func TestDatabaseRejectsPendingWithProject(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	c, _ := s.CreateClient(ctx, "ACME")
	p, _ := s.CreateProject(ctx, c.ID, "web")
	_, err := s.pool.Exec(ctx, `INSERT INTO cloud_accounts (provider, external_id, name, project_id, status)
		VALUES ('aws', '1', '1', $1, 'pending')`, p.ID)
	if err == nil {
		t.Fatal("a pending account with a project was accepted")
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '2', '2', 'active')`)
	if err == nil {
		t.Fatal("an active account without a project was accepted")
	}
}

func TestMoveIsRecorded(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	c, _ := s.CreateClient(ctx, "ACME")
	web, _ := s.CreateProject(ctx, c.ID, "web")
	data, _ := s.CreateProject(ctx, c.ID, "data")
	a, _ := s.CreateAccount(ctx, NewAccount{Provider: "aws", ExternalID: "111122223333"})

	var user int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO users (email, role, auth_source) VALUES ('ana@example.com', 'user', 'local') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignAccount(ctx, a.ID, web.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignAccount(ctx, a.ID, data.ID, &user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignAccount(ctx, a.ID, data.ID, &user); err != nil {
		t.Fatal(err)
	}
	moves, err := s.AccountMoves(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(moves) != 2 {
		t.Fatalf("got %d moves, want 2 (a no-op assignment is not a move)", len(moves))
	}
	if moves[0].FromProjectID != nil || *moves[0].ToProjectID != web.ID {
		t.Errorf("first move = %+v", moves[0])
	}
	if *moves[1].FromProjectID != web.ID || *moves[1].ToProjectID != data.ID || *moves[1].MovedByUserID != user {
		t.Errorf("second move = %+v", moves[1])
	}
}

func TestBulkAssignIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	c, _ := s.CreateClient(ctx, "ACME")
	p, _ := s.CreateProject(ctx, c.ID, "web")
	a1, _ := s.CreateAccount(ctx, NewAccount{Provider: "aws", ExternalID: "1"})
	a2, _ := s.CreateAccount(ctx, NewAccount{Provider: "aws", ExternalID: "2"})

	if _, err := s.AssignAccounts(ctx, []int64{a1.ID, 999999}, p.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bulk with a missing account: got %v, want ErrNotFound", err)
	}
	if a, _ := s.GetAccount(ctx, a1.ID); a.Status != StatusPending {
		t.Error("a failed bulk assignment left changes behind")
	}
	got, err := s.AssignAccounts(ctx, []int64{a1.ID, a2.ID}, p.ID, nil)
	if err != nil || len(got) != 2 {
		t.Fatalf("bulk assign: %v, %d accounts", err, len(got))
	}
}

func TestDeleteRules(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	c, _ := s.CreateClient(ctx, "ACME")
	p, _ := s.CreateProject(ctx, c.ID, "web")
	a, _ := s.CreateAccount(ctx, NewAccount{Provider: "aws", ExternalID: "1", ProjectID: &p.ID})

	if err := s.DeleteClient(ctx, c.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("delete client with projects: %v", err)
	}
	if err := s.DeleteProject(ctx, p.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("delete project with accounts: %v", err)
	}
	if err := s.DeleteAccount(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteClient(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteClient(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
}

func TestValidation(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if _, err := s.CreateClient(ctx, "  "); !errors.Is(err, ErrInvalid) {
		t.Errorf("blank client: %v", err)
	}
	if _, err := s.CreateClient(ctx, "ACME"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateClient(ctx, "acme"); !errors.Is(err, ErrConflict) {
		t.Errorf("client names are case-insensitive: %v", err)
	}
	if _, err := s.CreateAccount(ctx, NewAccount{Provider: "azure", ExternalID: "1"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown provider: %v", err)
	}
	if _, err := s.CreateProject(ctx, 999, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("project of a missing client: %v", err)
	}
}
