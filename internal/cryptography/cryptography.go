// Package cryptography serves the cryptographic inventory: TLS policy, figures, the keys and
// listeners of a resource and the CBOM.
package cryptography

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
	"github.com/nachrivcost/cloudminati/internal/search"
)

// ErrNotFound is an unknown client, project or account.
var ErrNotFound = errors.New("scope not found")

func joinAnd(conds []string) string { return strings.Join(conds, " AND ") }

// Service reads the inventory.
type Service struct {
	pool *pgxpool.Pool
}

// New returns the service.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// Scope limits the inventory to a client, project or account; empty is the whole instance.
type Scope struct {
	ClientID, ProjectID, AccountID *int64
}

// Policy returns the stored TLS policy, or the default.
func (s *Service) Policy(ctx context.Context) cryptoinv.Policy {
	return search.CryptoPolicy(ctx, s.pool)
}

// SetPolicy stores the TLS policy.
func (s *Service) SetPolicy(ctx context.Context, p cryptoinv.Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if p.WeakCiphers == nil {
		p.WeakCiphers = []string{}
	}
	b, _ := json.Marshal(p)
	_, err := s.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, cryptoinv.PolicyKey, b)
	return err
}

type sqlArgs []any

func (a *sqlArgs) add(v any) string {
	*a = append(*a, v)
	return fmt.Sprintf("$%d", len(*a))
}

// scoped is CryptoRows of the active resources in scope, with the hierarchy of each.
func scoped(sc Scope, args *sqlArgs) string {
	where := []string{"r.deleted_at IS NULL"}
	if sc.ClientID != nil {
		where = append(where, "p.client_id = "+args.add(*sc.ClientID))
	}
	if sc.ProjectID != nil {
		where = append(where, "a.project_id = "+args.add(*sc.ProjectID))
	}
	if sc.AccountID != nil {
		where = append(where, "r.account_id = "+args.add(*sc.AccountID))
	}
	return `SELECT c.*, r.name AS resource_name, r.state, r.arn_or_self_link, r.native_id, r.provider, r.provider_type, r.normalized_type,
			r.region, r.account_id, a.external_id AS account_external_id, a.name AS account_name, a.project_id, p.name AS project_name,
			p.client_id, cl.name AS client_name
		FROM resource_crypto c JOIN resources r ON r.id = c.resource_id
		JOIN cloud_accounts a ON a.id = r.account_id
		LEFT JOIN projects p ON p.id = a.project_id
		LEFT JOIN clients cl ON cl.id = p.client_id
		WHERE ` + strings.Join(where, " AND ")
}

// Counts are the figures of the overview, in resources so they match the search they open.
type Counts struct {
	Keys              int64 `json:"keys"`
	QuantumVulnerable int64 `json:"quantum_vulnerable"`
	TLSResources      int64 `json:"tls_resources"`
	Weak              int64 `json:"weak"`
	NoPQ              int64 `json:"no_pq"`
}

// Counts returns the figures of a scope with the conditions of key:* , key:quantum-vulnerable,
// tls:*, tls:weak and tls:no-pq.
func (s *Service) Counts(ctx context.Context, sc Scope) (Counts, error) {
	pol := s.Policy(ctx)
	var args sqlArgs
	cond := func(kind, op string) string {
		q := search.Query{Crypto: []search.CryptoFilter{{Kind: kind, Op: op}}}
		return strings.Join(search.CryptoWhere(q, pol, args.add), " AND ")
	}
	parts := []string{
		cond("key", search.CryptoAll), cond("key", search.KeyQuantumVuln), cond("tls", search.CryptoAll),
		cond("tls", search.TLSWeak), cond("tls", search.TLSNoPQ),
	}
	sel := make([]string, len(parts))
	for i, p := range parts {
		sel[i] = "count(DISTINCT x.resource_id) FILTER (WHERE " + p + ")"
	}
	sql := "SELECT " + strings.Join(sel, ", ") + " FROM (" + scoped(sc, &args) + ") x"
	var c Counts
	err := s.pool.QueryRow(ctx, sql, args...).Scan(&c.Keys, &c.QuantumVulnerable, &c.TLSResources, &c.Weak, &c.NoPQ)
	return c, err
}

// ForResource returns the keys and TLS listeners of a resource with the policy applied.
func (s *Service) ForResource(ctx context.Context, id int64) ([]search.CryptoMatch, error) {
	pol := s.Policy(ctx)
	rows, err := s.pool.Query(ctx, `SELECT kind, name, algorithm, key_bits, key_curve, parameter, usage, managed_by,
			quantum_vulnerable, policy, protocols, ciphers, pq_key_exchange
		FROM resource_crypto WHERE resource_id = $1 ORDER BY kind, name`, id)
	if err != nil {
		return nil, err
	}
	out := []search.CryptoMatch{}
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		m.Weak, m.WeakCiphers = search.CryptoWeak(pol, m)
		out = append(out, m)
	}
	return out, rows.Err()
}

func scan(rows pgx.Rows) (search.CryptoMatch, error) {
	var m search.CryptoMatch
	var alg, curve, param, usage, managed, policy *string
	var bits *int
	err := rows.Scan(&m.Kind, &m.Name, &alg, &bits, &curve, &param, &usage, &managed, &m.QuantumVulnerable, &policy, &m.Protocols, &m.Ciphers, &m.PQ)
	m.Algorithm, m.Curve, m.Parameter, m.Usage, m.ManagedBy, m.Policy = str(alg), str(curve), str(param), str(usage), str(managed), str(policy)
	if bits != nil {
		m.KeyBits = *bits
	}
	return m, err
}

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
