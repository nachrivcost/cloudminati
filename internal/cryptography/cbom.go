package cryptography

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/cbom"
)

func location(ref, nativeID string, client, project, account, external *string, detail string) cbom.Location {
	l := cbom.Location{Ref: ref, Client: str(client), Project: str(project), Detail: detail}
	if l.Ref == "" {
		l.Ref = nativeID
	}
	if acc := str(account); acc != "" {
		l.Account = acc + " (" + str(external) + ")"
	} else {
		l.Account = str(external)
	}
	return l
}

// scopeName names the client, project or account of the scope; empty for the instance.
func (s *Service) scopeName(ctx context.Context, sc Scope) (string, error) {
	var sql string
	var id int64
	switch {
	case sc.AccountID != nil:
		sql, id = "SELECT 'account:' || name || ' (' || external_id || ')' FROM cloud_accounts WHERE id = $1", *sc.AccountID
	case sc.ProjectID != nil:
		sql, id = "SELECT 'project:' || name FROM projects WHERE id = $1", *sc.ProjectID
	case sc.ClientID != nil:
		sql, id = "SELECT 'client:' || name FROM clients WHERE id = $1", *sc.ClientID
	default:
		return "", nil
	}
	var name string
	err := s.pool.QueryRow(ctx, sql, id).Scan(&name)
	if err == pgx.ErrNoRows {
		return "", ErrNotFound
	}
	return name, err
}

// Inventory gathers the keys, TLS endpoints and certificates of the active resources of a scope.
func (s *Service) Inventory(ctx context.Context, sc Scope) (cbom.Inventory, error) {
	inv := cbom.Inventory{Now: time.Now()}
	var err error
	if inv.Scope, err = s.scopeName(ctx, sc); err != nil {
		return inv, err
	}
	var args sqlArgs
	rows, err := s.pool.Query(ctx, `SELECT x.kind, x.name, x.resource_name, x.state, coalesce(x.algorithm, ''), coalesce(x.key_bits, 0),
			coalesce(x.key_curve, ''), coalesce(x.parameter, ''), coalesce(x.usage, ''), coalesce(x.managed_by, ''),
			coalesce(x.policy, ''), x.protocols, x.ciphers, coalesce(x.pq_key_exchange, false), x.provider, x.provider_type,
			coalesce(x.arn_or_self_link, ''), x.native_id, x.client_name, x.project_name, x.account_name, x.account_external_id
		FROM (`+scoped(sc, &args)+`) x ORDER BY x.resource_id, x.kind, x.name`, args...)
	if err != nil {
		return inv, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name, resName, provider, ptype, ref, native string
		var state, client, project, account, external *string
		var k cbom.Key
		var t cbom.TLS
		if err := rows.Scan(&kind, &name, &resName, &state, &k.Family, &k.Bits, &k.Curve, &k.Parameter, &k.Usage, &k.ManagedBy,
			&t.Policy, &t.Protocols, &t.Ciphers, &t.PQ, &provider, &ptype, &ref, &native, &client, &project, &account, &external); err != nil {
			return inv, err
		}
		if kind == "key" {
			k.Name, k.State, k.Location = resName, str(state), location(ref, native, client, project, account, external, "")
			inv.Keys = append(inv.Keys, k)
			continue
		}
		t.Provider, t.ProviderType, t.Location = provider, ptype, location(ref, native, client, project, account, external, name)
		inv.TLS = append(inv.TLS, t)
	}
	if err := rows.Err(); err != nil {
		return inv, err
	}
	inv.Certificates, err = s.certificates(ctx, sc)
	return inv, err
}

// certificates are the certificates of the scope with every location, by fingerprint.
func (s *Service) certificates(ctx context.Context, sc Scope) ([]cbom.Certificate, error) {
	var args sqlArgs
	where := []string{"(r.id IS NULL OR r.deleted_at IS NULL)"}
	if sc.ClientID != nil {
		where = append(where, "p.client_id = "+args.add(*sc.ClientID))
	}
	if sc.ProjectID != nil {
		where = append(where, "a.project_id = "+args.add(*sc.ProjectID))
	}
	if sc.AccountID != nil {
		where = append(where, "r.account_id = "+args.add(*sc.AccountID))
	}
	sql := `SELECT coalesce(c.key, 'loc-' || l.id), coalesce(c.sha256, ''), coalesce(c.subject, ''), coalesce(c.issuer, ''),
			coalesce(c.serial, ''), c.not_before, coalesce(c.not_after, l.not_after), coalesce(c.key_algorithm, l.key_algorithm, ''),
			coalesce(c.key_bits, l.key_bits, 0), coalesce(c.key_curve, ''), coalesce(c.signature_algorithm, ''),
			l.source, coalesce(l.path, ''), coalesce(l.k8s_namespace || '/' || l.k8s_kind || '/' || l.k8s_name, ''), ag.name,
			coalesce(r.arn_or_self_link, ''), coalesce(r.native_id, ''), cl.name, p.name, a.name, a.external_id
		FROM certificate_locations l
		LEFT JOIN certificates c ON c.id = l.certificate_id
		LEFT JOIN agents ag ON ag.id = l.agent_id
		LEFT JOIN resources r ON r.id = coalesce(l.resource_id, ag.resource_id)
		LEFT JOIN cloud_accounts a ON a.id = r.account_id
		LEFT JOIN projects p ON p.id = a.project_id
		LEFT JOIN clients cl ON cl.id = p.client_id
		WHERE ` + joinAnd(where) + ` ORDER BY 1, l.id`
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cbom.Certificate
	for rows.Next() {
		var c cbom.Certificate
		var source, path, k8s, ref, native string
		var agent, client, project, account, external *string
		if err := rows.Scan(&c.Key, &c.SHA256, &c.Subject, &c.Issuer, &c.Serial, &c.NotBefore, &c.NotAfter, &c.KeyAlgorithm,
			&c.KeyBits, &c.KeyCurve, &c.Signature, &source, &path, &k8s, &agent, &ref, &native, &client, &project, &account, &external); err != nil {
			return nil, err
		}
		detail := path
		if k8s != "" {
			detail = k8s
		}
		loc := location(ref, native, client, project, account, external, detail)
		if source != "provider" {
			if loc.Ref != "" {
				loc.Detail = "agent " + str(agent) + ": " + detail
			} else {
				loc.Ref = "agent:" + str(agent)
			}
		}
		if n := len(out); n > 0 && out[n-1].Key == c.Key {
			out[n-1].Locations = append(out[n-1].Locations, loc)
			continue
		}
		c.Locations = []cbom.Location{loc}
		out = append(out, c)
	}
	return out, rows.Err()
}
