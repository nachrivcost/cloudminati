// Package registries resolves how to pull an image: with the role of a
// linked cloud account for ECR and Artifact Registry, with stored credentials for third-party
// registries, or anonymously.
package registries

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// Auth is how to pull from a registry; empty means anonymous.
type Auth struct {
	Username, Password string
	// Source says where the access comes from, for the scan reason: account, credentials or anonymous.
	Source string
}

// Anonymous reports whether the access has no credentials.
func (a Auth) Anonymous() bool { return a.Username == "" }

// ErrNotLinked means the registry belongs to a cloud account Cloudminati does not read.
var ErrNotLinked = errors.New("account not linked")

// ErrInvalid rejects a bad credential.
var ErrInvalid = errors.New("invalid registry credential")

// ErrNotFound is an unknown credential.
var ErrNotFound = errors.New("registry credential not found")

// Credential is a stored third-party credential, without its secret.
type Credential struct {
	ID        int64     `json:"id"`
	Host      string    `json:"host"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"created_at"`
}

// Service resolves and stores registry access.
type Service struct {
	pool        *pgxpool.Pool
	registry    *provider.Registry
	connections *connections.Service
	vault       *secrets.Vault
}

// New returns the service.
func New(pool *pgxpool.Pool, registry *provider.Registry, conns *connections.Service, vault *secrets.Vault) *Service {
	return &Service{pool: pool, registry: registry, connections: conns, vault: vault}
}

// NormalizeHost folds the Docker Hub aliases into one host, as credentials are keyed by host.
func NormalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
	h = strings.TrimSuffix(h, "/")
	switch h {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		return "docker.io"
	}
	return h
}

// Resolve returns how to pull repository from host.
func (s *Service) Resolve(ctx context.Context, host, repository string) (Auth, error) {
	for _, id := range s.registry.IDs() {
		p, _ := s.registry.Provider(id)
		r, ok := p.(provider.Registries)
		if !ok {
			continue
		}
		owner, ok := r.RegistryOwner(host, repository)
		if !ok {
			continue
		}
		return s.cloudAccess(ctx, id, owner, host, r)
	}
	var user string
	var credID int64
	err := s.pool.QueryRow(ctx, "SELECT username, credential_id FROM registry_credentials WHERE host = $1", NormalizeHost(host)).Scan(&user, &credID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Auth{Source: "anonymous"}, nil
	}
	if err != nil {
		return Auth{}, err
	}
	pass, err := s.vault.Decrypt(ctx, credID)
	if err != nil {
		return Auth{}, err
	}
	return Auth{Username: user, Password: string(pass), Source: "credentials"}, nil
}

// cloudAccess uses the role of the owning account, which must be linked and active.
func (s *Service) cloudAccess(ctx context.Context, prov, owner, host string, r provider.Registries) (Auth, error) {
	acc, err := store.New(s.pool).AccountByExternalID(ctx, store.AccountByExternalIDParams{Provider: prov, ExternalID: owner})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (acc.ProjectID == nil || acc.Status != "active") {
		return Auth{}, fmt.Errorf("%w: registry %s belongs to %s account %s", ErrNotLinked, host, prov, owner)
	}
	if err != nil {
		return Auth{}, err
	}
	pa, err := s.connections.Account(ctx, acc)
	if err != nil {
		return Auth{}, err
	}
	ra, err := r.RegistryAccess(ctx, pa, host)
	if err != nil {
		return Auth{}, err
	}
	return Auth{Username: ra.Username, Password: string(ra.Password), Source: "account"}, nil
}

// List returns the stored credentials without secrets.
func (s *Service) List(ctx context.Context) ([]Credential, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, host, username, created_at FROM registry_credentials ORDER BY host")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Credential])
}

// Create stores a credential for a host; the password is encrypted.
func (s *Service) Create(ctx context.Context, host, username, password string, createdBy *int64) (Credential, error) {
	host = NormalizeHost(host)
	if host == "" || strings.ContainsAny(host, "/ ") || username == "" || password == "" {
		return Credential{}, fmt.Errorf("%w: host, username and password are required, and host is a name such as docker.io", ErrInvalid)
	}
	if !s.vault.Enabled() {
		return Credential{}, secrets.ErrNoKEK
	}
	var c Credential
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		id, err := s.vault.Create(ctx, tx, "registry_password", []byte(password), createdBy)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO registry_credentials (host, username, credential_id, created_by) VALUES ($1, $2, $3, $4)
			RETURNING id, host, username, created_at`, host, username, id, createdBy).Scan(&c.ID, &c.Host, &c.Username, &c.CreatedAt)
	})
	if err != nil && strings.Contains(err.Error(), "registry_credentials_host_key") {
		return Credential{}, fmt.Errorf("%w: there is already a credential for %s", ErrInvalid, host)
	}
	return c, err
}

// Delete removes a credential and its secret.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var credID int64
		err := tx.QueryRow(ctx, "DELETE FROM registry_credentials WHERE id = $1 RETURNING credential_id", id).Scan(&credID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return s.vault.Delete(ctx, tx, credID)
	})
}
