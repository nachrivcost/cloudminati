// Package hierarchy manages clients, projects and cloud accounts.
package hierarchy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/store"
)

// Account statuses.
const (
	StatusPending        = "pending"
	StatusActive         = "active"
	StatusNoAccess       = "no_access"
	StatusRemovedFromOrg = "removed_from_org"
	StatusDisabled       = "disabled"
)

var (
	// ErrNotFound means the referenced client, project or account does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict means the change breaks a rule of the hierarchy; the wrapped message says which.
	ErrConflict = errors.New("conflict")
	// ErrInvalid means the input is malformed.
	ErrInvalid = errors.New("invalid")
)

// Service applies the hierarchy rules over the store.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	// providers are the names accepted for new accounts.
	providers []string
}

// New returns a Service accepting accounts of the given providers.
func New(pool *pgxpool.Pool, providers []string) *Service {
	return &Service{pool: pool, q: store.New(pool), providers: providers}
}

func cleanName(kind, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: %s name is required", ErrInvalid, kind)
	}
	return name, nil
}

// CreateClient adds a client.
func (s *Service) CreateClient(ctx context.Context, name string) (store.Client, error) {
	name, err := cleanName("client", name)
	if err != nil {
		return store.Client{}, err
	}
	c, err := s.q.CreateClient(ctx, name)
	return c, mapErr(err, fmt.Sprintf("a client named %q already exists", name))
}

// GetClient returns a client.
func (s *Service) GetClient(ctx context.Context, id int64) (store.Client, error) {
	c, err := s.q.GetClient(ctx, id)
	return c, mapErr(err, "")
}

// ListClients returns every client by name.
func (s *Service) ListClients(ctx context.Context) ([]store.Client, error) {
	return s.q.ListClients(ctx)
}

// RenameClient changes the name of a client.
func (s *Service) RenameClient(ctx context.Context, id int64, name string) (store.Client, error) {
	name, err := cleanName("client", name)
	if err != nil {
		return store.Client{}, err
	}
	c, err := s.q.RenameClient(ctx, store.RenameClientParams{ID: id, Name: name})
	return c, mapErr(err, fmt.Sprintf("a client named %q already exists", name))
}

// DeleteClient removes a client without projects.
func (s *Service) DeleteClient(ctx context.Context, id int64) error {
	n, err := s.q.DeleteClient(ctx, id)
	if err != nil {
		return mapErr(err, "the client still has projects")
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateProject adds a project to a client.
func (s *Service) CreateProject(ctx context.Context, clientID int64, name string) (store.Project, error) {
	name, err := cleanName("project", name)
	if err != nil {
		return store.Project{}, err
	}
	if _, err := s.GetClient(ctx, clientID); err != nil {
		return store.Project{}, err
	}
	p, err := s.q.CreateProject(ctx, store.CreateProjectParams{ClientID: clientID, Name: name})
	return p, mapErr(err, fmt.Sprintf("the client already has a project named %q", name))
}

// GetProject returns a project.
func (s *Service) GetProject(ctx context.Context, id int64) (store.Project, error) {
	p, err := s.q.GetProject(ctx, id)
	return p, mapErr(err, "")
}

// ListProjects returns the projects of a client by name.
func (s *Service) ListProjects(ctx context.Context, clientID int64) ([]store.Project, error) {
	if _, err := s.GetClient(ctx, clientID); err != nil {
		return nil, err
	}
	return s.q.ListProjects(ctx, clientID)
}

// RenameProject changes the name of a project.
func (s *Service) RenameProject(ctx context.Context, id int64, name string) (store.Project, error) {
	name, err := cleanName("project", name)
	if err != nil {
		return store.Project{}, err
	}
	p, err := s.q.RenameProject(ctx, store.RenameProjectParams{ID: id, Name: name})
	return p, mapErr(err, fmt.Sprintf("the client already has a project named %q", name))
}

// DeleteProject removes a project without accounts.
func (s *Service) DeleteProject(ctx context.Context, id int64) error {
	n, err := s.q.DeleteProject(ctx, id)
	if err != nil {
		return mapErr(err, "the project still has accounts")
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// NewAccount is the input of CreateAccount.
type NewAccount struct {
	Provider   string
	ExternalID string
	Name       string
	// ProjectID nil leaves the account pending.
	ProjectID *int64
	RoleARN   *string
	// ConnectionID nil uses the only connection of the provider, if there is one.
	ConnectionID *int64
}

// CreateAccount registers a cloud account, linked to a project or pending. An account exists once
// per provider, so it can never be in two projects.
func (s *Service) CreateAccount(ctx context.Context, in NewAccount) (store.CloudAccount, error) {
	if !slices.Contains(s.providers, in.Provider) {
		return store.CloudAccount{}, fmt.Errorf("%w: unknown provider %q", ErrInvalid, in.Provider)
	}
	in.ExternalID = strings.TrimSpace(in.ExternalID)
	if in.ExternalID == "" {
		return store.CloudAccount{}, fmt.Errorf("%w: account identifier is required", ErrInvalid)
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = in.ExternalID
	}
	status := StatusPending
	if in.ProjectID != nil {
		if _, err := s.GetProject(ctx, *in.ProjectID); err != nil {
			return store.CloudAccount{}, err
		}
		status = StatusActive
	}
	if in.ConnectionID != nil {
		c, err := s.q.GetConnection(ctx, *in.ConnectionID)
		if err != nil {
			return store.CloudAccount{}, mapErr(err, "")
		}
		if c.Provider != in.Provider {
			return store.CloudAccount{}, fmt.Errorf("%w: connection %q is for %s", ErrInvalid, c.Name, c.Provider)
		}
	}
	a, err := s.q.CreateAccount(ctx, store.CreateAccountParams{
		Provider: in.Provider, ExternalID: in.ExternalID, Name: in.Name,
		ProjectID: in.ProjectID, RoleArn: in.RoleARN, Status: status, ConnectionID: in.ConnectionID,
	})
	if isUnique(err) {
		return a, s.alreadyLinked(ctx, in.Provider, in.ExternalID)
	}
	return a, mapErr(err, "")
}

func (s *Service) alreadyLinked(ctx context.Context, provider, externalID string) error {
	accounts, err := s.q.ListAccounts(ctx, store.ListAccountsParams{Provider: &provider})
	if err != nil {
		return err
	}
	for _, a := range accounts {
		if a.ExternalID != externalID {
			continue
		}
		if a.ProjectID == nil {
			return fmt.Errorf("%w: account %s is already registered and pending assignment", ErrConflict, externalID)
		}
		p, err := s.q.GetProject(ctx, *a.ProjectID)
		if err != nil {
			return err
		}
		return fmt.Errorf("%w: account %s is already linked to project %q", ErrConflict, externalID, p.Name)
	}
	return fmt.Errorf("%w: account %s already exists", ErrConflict, externalID)
}

// GetAccount returns an account.
func (s *Service) GetAccount(ctx context.Context, id int64) (store.CloudAccount, error) {
	a, err := s.q.GetAccount(ctx, id)
	return a, mapErr(err, "")
}

// AccountFilter narrows ListAccounts; nil fields do not filter.
type AccountFilter struct {
	ProjectID *int64
	Status    *string
	Provider  *string
}

// ListAccounts returns the accounts matching the filter.
func (s *Service) ListAccounts(ctx context.Context, f AccountFilter) ([]store.CloudAccount, error) {
	return s.q.ListAccounts(ctx, store.ListAccountsParams{ProjectID: f.ProjectID, Status: f.Status, Provider: f.Provider})
}

// UpdateAccount changes the display name and role of an account.
func (s *Service) UpdateAccount(ctx context.Context, id int64, name string, roleARN *string) (store.CloudAccount, error) {
	name, err := cleanName("account", name)
	if err != nil {
		return store.CloudAccount{}, err
	}
	a, err := s.q.UpdateAccount(ctx, store.UpdateAccountParams{ID: id, Name: name, RoleArn: roleARN})
	return a, mapErr(err, "")
}

// AssignAccount links an account to a project: it assigns a pending account or moves an
// assigned one. Every change is recorded in account_moves. userID may be nil.
func (s *Service) AssignAccount(ctx context.Context, id, projectID int64, userID *int64) (store.CloudAccount, error) {
	var out store.CloudAccount
	err := s.inTx(ctx, func(tx *Service) (err error) {
		out, err = tx.assignInTx(ctx, id, projectID, userID)
		return err
	})
	return out, err
}

// maxBulkAssign bounds one bulk assignment, which locks its accounts until the end.
const maxBulkAssign = 5000

// AssignAccounts assigns several accounts to one project in a single transaction.
func (s *Service) AssignAccounts(ctx context.Context, ids []int64, projectID int64, userID *int64) ([]store.CloudAccount, error) {
	// In one order, so that two assignments never deadlock.
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) > maxBulkAssign {
		return nil, fmt.Errorf("%w: at most %d accounts at a time", ErrInvalid, maxBulkAssign)
	}
	var out []store.CloudAccount
	err := s.inTx(ctx, func(tx *Service) error {
		for _, id := range ids {
			a, err := tx.assignInTx(ctx, id, projectID, userID)
			if err != nil {
				return fmt.Errorf("account %d: %w", id, err)
			}
			out = append(out, a)
		}
		return nil
	})
	return out, err
}

// inTx runs fn with a Service bound to one transaction.
func (s *Service) inTx(ctx context.Context, fn func(*Service) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return fn(&Service{pool: s.pool, q: s.q.WithTx(tx), providers: s.providers})
	})
}

func (s *Service) assignInTx(ctx context.Context, id, projectID int64, userID *int64) (store.CloudAccount, error) {
	a, err := s.q.GetAccountForUpdate(ctx, id)
	if err != nil {
		return a, mapErr(err, "")
	}
	if _, err := s.q.GetProject(ctx, projectID); err != nil {
		return a, mapErr(err, "")
	}
	if a.ProjectID != nil && *a.ProjectID == projectID {
		return a, nil
	}
	status := a.Status
	if status == StatusPending {
		status = StatusActive
	}
	moved, err := s.q.SetAccountProject(ctx, store.SetAccountProjectParams{ID: id, ProjectID: &projectID, Status: status})
	if err != nil {
		return a, err
	}
	return moved, s.q.InsertAccountMove(ctx, store.InsertAccountMoveParams{
		AccountID: id, FromProjectID: a.ProjectID, ToProjectID: &projectID, MovedByUserID: userID,
	})
}

// SetAccountEnabled disables an account (no syncs) or enables it again.
func (s *Service) SetAccountEnabled(ctx context.Context, id int64, enabled bool) (store.CloudAccount, error) {
	a, err := s.GetAccount(ctx, id)
	if err != nil {
		return a, err
	}
	if a.Status == StatusPending {
		return a, fmt.Errorf("%w: assign the account to a project first", ErrConflict)
	}
	status := StatusDisabled
	if enabled {
		status = StatusActive
	}
	a, err = s.q.SetAccountStatus(ctx, store.SetAccountStatusParams{ID: id, Status: status})
	return a, mapErr(err, "")
}

// AccountMoves returns the project changes of an account, oldest first.
func (s *Service) AccountMoves(ctx context.Context, id int64) ([]store.ListAccountMovesRow, error) {
	return s.q.ListAccountMoves(ctx, id)
}

// DeleteAccount removes an account.
func (s *Service) DeleteAccount(ctx context.Context, id int64) error {
	n, err := s.q.DeleteAccount(ctx, id)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Schedulable reports whether the scheduler may sync the account.
func Schedulable(a store.CloudAccount) bool {
	return a.Status == StatusActive && a.ProjectID != nil
}

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// mapErr turns store errors into the package errors; conflict is the message for constraint violations.
func mapErr(err error, conflict string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505", "23503":
			if conflict == "" {
				conflict = pg.Message
			}
			return fmt.Errorf("%w: %s", ErrConflict, conflict)
		case "23514":
			return fmt.Errorf("%w: %s", ErrInvalid, pg.Message)
		}
	}
	return err
}
