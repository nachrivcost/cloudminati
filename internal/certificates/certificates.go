// Package certificates serves the TLS certificate inventory: its policy, listing and search.
// The X.509 analysis lives in internal/certs, which the agent shares.
package certificates

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/certs"
)

// Service reads the inventory.
type Service struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// New returns the service.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool, now: time.Now} }

// Policy returns the stored policy, or the default.
func (s *Service) Policy(ctx context.Context) (certs.Policy, error) {
	p := certs.DefaultPolicy
	var raw []byte
	err := s.pool.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", certs.PolicyKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.Validate() != nil {
		return certs.DefaultPolicy, nil
	}
	return p, nil
}

// SetPolicy stores the policy.
func (s *Service) SetPolicy(ctx context.Context, p certs.Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if p.WeakHashes == nil {
		p.WeakHashes = []string{}
	}
	b, _ := json.Marshal(p)
	_, err := s.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, certs.PolicyKey, b)
	return err
}
