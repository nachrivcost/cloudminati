package certificates

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/search"
)

// Status filters of the list, the same as the cert: search.
const (
	FilterExpired  = "expired"
	FilterExpiring = "expiring"
	FilterWeak     = "weak"
)

// ErrNotFound is an unknown certificate.
var ErrNotFound = errors.New("certificate not found")

// Scope limits the inventory to a client, project or account; empty is the whole instance.
type Scope struct {
	ClientID, ProjectID, AccountID *int64
}

// Filter selects the entries of the list.
type Filter struct {
	Scope
	Status string
	// Query narrows by name, issuer or fingerprint, with the words of the cert: search.
	Query  string
	Limit  int
	Offset int
}

// Entry is a certificate with all its locations, or a cert-manager Certificate read without
// its secret, which has no fingerprint and stands alone.
type Entry struct {
	// Key is the SHA-256 fingerprint, or loc-<id> for a location without one.
	Key                string     `json:"key"`
	SHA256             string     `json:"sha256,omitempty"`
	Subject            string     `json:"subject,omitempty"`
	Issuer             string     `json:"issuer,omitempty"`
	Serial             string     `json:"serial,omitempty"`
	SANs               []string   `json:"sans"`
	NotBefore          *time.Time `json:"not_before,omitempty"`
	NotAfter           *time.Time `json:"not_after"`
	KeyAlgorithm       string     `json:"key_algorithm,omitempty"`
	KeyBits            int        `json:"key_bits,omitempty"`
	KeyCurve           string     `json:"key_curve,omitempty"`
	SignatureAlgorithm string     `json:"signature_algorithm,omitempty"`
	SelfSigned         bool       `json:"self_signed"`
	Status             string     `json:"status"`
	Weak               []string   `json:"weak"`
	Locations          int64      `json:"locations"`
	Sources            []string   `json:"sources"`
	Clients            []string   `json:"clients"`
}

// Page is a page of the list.
type Page struct {
	Entries []Entry `json:"entries"`
	Total   int64   `json:"total"`
}

// Counts are the figures of the overview.
type Counts struct {
	Total    int64 `json:"total"`
	Expired  int64 `json:"expired"`
	Expiring int64 `json:"expiring"`
	Weak     int64 `json:"weak"`
}

type sqlArgs []any

func (a *sqlArgs) add(v any) string {
	*a = append(*a, v)
	return fmt.Sprintf("$%d", len(*a))
}

// entries is one row per certificate, or per location without one, of the locations in scope,
// with the columns search.CertWhere expects.
func entries(sc Scope, args *sqlArgs) string {
	var where []string
	if sc.ClientID != nil {
		where = append(where, "p.client_id = "+args.add(*sc.ClientID))
	}
	if sc.ProjectID != nil {
		where = append(where, "a.project_id = "+args.add(*sc.ProjectID))
	}
	if sc.AccountID != nil {
		where = append(where, "r.account_id = "+args.add(*sc.AccountID))
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	return `SELECT coalesce(c.key, 'loc-' || g.lone) AS key, c.sha256, c.subject, c.issuer, c.serial,
			coalesce(c.sans, l.sans, '{}') AS sans, c.not_before, coalesce(c.not_after, l.not_after) AS not_after,
			coalesce(c.key_algorithm, l.key_algorithm) AS alg, coalesce(c.key_bits, l.key_bits) AS bits, c.key_curve,
			c.signature_algorithm AS sig, coalesce(c.self_signed, false) AS self_signed, g.n, g.sources, g.clients
		FROM (SELECT s.certificate_id, CASE WHEN s.certificate_id IS NULL THEN s.id END AS lone, count(*) AS n,
				array_agg(DISTINCT s.source) AS sources,
				coalesce(array_agg(DISTINCT cl.name) FILTER (WHERE cl.name IS NOT NULL), '{}') AS clients
			FROM certificate_locations s
			LEFT JOIN agents ag ON ag.id = s.agent_id
			LEFT JOIN resources r ON r.id = coalesce(s.resource_id, ag.resource_id)
			LEFT JOIN cloud_accounts a ON a.id = r.account_id
			LEFT JOIN projects p ON p.id = a.project_id
			LEFT JOIN clients cl ON cl.id = p.client_id` + cond + `
			GROUP BY 1, 2) g
		LEFT JOIN certificates c ON c.id = g.certificate_id
		LEFT JOIN certificate_locations l ON l.id = g.lone`
}

func statusFilter(status string) ([]search.CertFilter, error) {
	switch status {
	case "":
		return nil, nil
	case FilterExpired:
		return []search.CertFilter{{Op: search.CertExpired}}, nil
	case FilterExpiring:
		return []search.CertFilter{{Op: search.CertExpiring}}, nil
	case FilterWeak:
		return []search.CertFilter{{Op: search.CertWeak}}, nil
	}
	return nil, fmt.Errorf("status must be expired, expiring or weak")
}

// List returns the certificates of a scope, those expiring first.
func (s *Service) List(ctx context.Context, f Filter) (Page, error) {
	fs, err := statusFilter(f.Status)
	if err != nil {
		return Page{}, err
	}
	q := search.Query{Certs: fs}
	if t := strings.TrimSpace(f.Query); t != "" {
		parsed, err := search.Parse("cert:all " + t)
		if err != nil {
			return Page{}, err
		}
		q.Certs, q.Term = append(q.Certs, parsed.Certs...), parsed.Term
	}
	pol, err := s.Policy(ctx)
	if err != nil {
		return Page{}, err
	}
	var args sqlArgs
	sql := "SELECT x.*, count(*) OVER () FROM (" + entries(f.Scope, &args) + ") x"
	if where := search.CertWhere(q, pol, args.add); len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	sql += " ORDER BY x.not_after NULLS LAST, x.key LIMIT " + strconv.Itoa(limit) + " OFFSET " + strconv.Itoa(max(f.Offset, 0))
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	page := Page{Entries: []Entry{}}
	now := s.now()
	for rows.Next() {
		e, err := scanEntry(rows, pol, now, &page.Total)
		if err != nil {
			return Page{}, err
		}
		page.Entries = append(page.Entries, e)
	}
	return page, rows.Err()
}

func scanEntry(rows pgx.Rows, pol certs.Policy, now time.Time, total *int64) (Entry, error) {
	var e Entry
	var sha, subject, issuer, serial, alg, curve, sig *string
	var bits *int
	if err := rows.Scan(&e.Key, &sha, &subject, &issuer, &serial, &e.SANs, &e.NotBefore, &e.NotAfter, &alg, &bits, &curve, &sig,
		&e.SelfSigned, &e.Locations, &e.Sources, &e.Clients, total); err != nil {
		return e, err
	}
	e.SHA256, e.Subject, e.Issuer, e.Serial, e.KeyAlgorithm, e.KeyCurve, e.SignatureAlgorithm =
		str(sha), str(subject), str(issuer), str(serial), str(alg), str(curve), str(sig)
	if bits != nil {
		e.KeyBits = *bits
	}
	if e.NotAfter != nil {
		e.Status = pol.Status(*e.NotAfter, now)
	}
	e.Weak = pol.Weak(e.KeyAlgorithm, e.KeyBits, e.SignatureAlgorithm)
	if e.Weak == nil {
		e.Weak = []string{}
	}
	return e, nil
}

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Counts are the certificates of a scope, and how many are expired, expiring or weak, with the
// same conditions as the list they open.
func (s *Service) Counts(ctx context.Context, sc Scope) (Counts, error) {
	pol, err := s.Policy(ctx)
	if err != nil {
		return Counts{}, err
	}
	var args sqlArgs
	cond := func(op string) string {
		return strings.Join(search.CertWhere(search.Query{Certs: []search.CertFilter{{Op: op}}}, pol, args.add), " AND ")
	}
	expired, expiring, weak := cond(search.CertExpired), cond(search.CertExpiring), cond(search.CertWeak)
	sql := "SELECT count(*), count(*) FILTER (WHERE " + expired + "), count(*) FILTER (WHERE " + expiring + "), count(*) FILTER (WHERE " + weak +
		") FROM (" + entries(sc, &args) + ") x"
	var c Counts
	err = s.pool.QueryRow(ctx, sql, args...).Scan(&c.Total, &c.Expired, &c.Expiring, &c.Weak)
	return c, err
}

// Ref names a level of the hierarchy or an object.
type Ref struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Location is one place where a certificate is.
type Location struct {
	Source string `json:"source"`
	// Where is the path on the machine or namespace/Kind/name in the cluster.
	Where      string    `json:"where,omitempty"`
	Resource   *Resource `json:"resource,omitempty"`
	Agent      *Ref      `json:"agent,omitempty"`
	Client     *Ref      `json:"client,omitempty"`
	Project    *Ref      `json:"project,omitempty"`
	Account    *Ref      `json:"account,omitempty"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

// Resource is the resource of a location: the provider certificate, or the machine or cluster of the agent.
type Resource struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	NormalizedType string `json:"normalized_type"`
	ProviderType   string `json:"provider_type"`
	Provider       string `json:"provider"`
}

// Detail is a certificate with every location and the resources that use it.
type Detail struct {
	Entry
	FirstSeenAt *time.Time `json:"first_seen_at,omitempty"`
	Places      []Location `json:"places"`
	UsedBy      []Resource `json:"used_by"`
}

const locationCols = `l.source, coalesce(l.path, l.k8s_namespace || '/' || l.k8s_kind || '/' || l.k8s_name, ''), l.last_seen_at,
		r.id, coalesce(nullif(r.name, ''), r.native_id), r.normalized_type, r.provider_type, r.provider,
		ag.id, ag.name, cl.id, cl.name, p.id, p.name, a.id, a.name
	FROM certificate_locations l
	LEFT JOIN agents ag ON ag.id = l.agent_id
	LEFT JOIN resources r ON r.id = coalesce(l.resource_id, ag.resource_id)
	LEFT JOIN cloud_accounts a ON a.id = r.account_id
	LEFT JOIN projects p ON p.id = a.project_id
	LEFT JOIN clients cl ON cl.id = p.client_id`

func scanLocation(rows pgx.Rows) (Location, error) {
	var l Location
	var rid, agID, clID, pID, aID *int64
	var rName, rType, rPType, rProv, agName, clName, pName, aName *string
	if err := rows.Scan(&l.Source, &l.Where, &l.LastSeenAt, &rid, &rName, &rType, &rPType, &rProv, &agID, &agName,
		&clID, &clName, &pID, &pName, &aID, &aName); err != nil {
		return l, err
	}
	if rid != nil {
		l.Resource = &Resource{ID: *rid, Name: str(rName), NormalizedType: str(rType), ProviderType: str(rPType), Provider: str(rProv)}
	}
	ref := func(id *int64, name *string) *Ref {
		if id == nil {
			return nil
		}
		return &Ref{ID: *id, Name: str(name)}
	}
	l.Agent, l.Client, l.Project, l.Account = ref(agID, agName), ref(clID, clName), ref(pID, pName), ref(aID, aName)
	return l, nil
}

// Get returns a certificate by fingerprint, or a lone location by loc-<id>.
func (s *Service) Get(ctx context.Context, key string) (Detail, error) {
	pol, err := s.Policy(ctx)
	if err != nil {
		return Detail{}, err
	}
	var args sqlArgs
	sql := "SELECT x.*, 0::bigint FROM (" + entries(Scope{}, &args) + ") x WHERE x.key = " + args.add(key)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return Detail{}, err
	}
	var d Detail
	found := false
	for rows.Next() {
		var ignored int64
		if d.Entry, err = scanEntry(rows, pol, s.now(), &ignored); err != nil {
			rows.Close()
			return Detail{}, err
		}
		found = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Detail{}, err
	}
	if !found {
		return Detail{}, ErrNotFound
	}
	var where string
	var largs []any
	if d.SHA256 != "" {
		where, largs = "l.certificate_id = (SELECT id FROM certificates WHERE key = $1)", []any{key}
		if err := s.pool.QueryRow(ctx, "SELECT first_seen_at FROM certificates WHERE key = $1", key).Scan(&d.FirstSeenAt); err != nil {
			return Detail{}, err
		}
	} else {
		id, _ := strconv.ParseInt(strings.TrimPrefix(key, "loc-"), 10, 64)
		where, largs = "l.id = $1", []any{id}
	}
	lrows, err := s.pool.Query(ctx, "SELECT "+locationCols+" WHERE "+where+" ORDER BY l.source, 2", largs...)
	if err != nil {
		return Detail{}, err
	}
	d.Places = []Location{}
	for lrows.Next() {
		l, err := scanLocation(lrows)
		if err != nil {
			lrows.Close()
			return Detail{}, err
		}
		d.Places = append(d.Places, l)
	}
	lrows.Close()
	if err := lrows.Err(); err != nil {
		return Detail{}, err
	}
	d.UsedBy, err = s.usedBy(ctx, d.Places)
	return d, err
}

// usedBy finds the load balancers and CDNs that use the provider certificates of the places: ACM
// lists their ARNs in in_use_by; GCP load balancers name their SSL certificates.
func (s *Service) usedBy(ctx context.Context, places []Location) ([]Resource, error) {
	var ids []int64
	for _, p := range places {
		if p.Source == "provider" && p.Resource != nil {
			ids = append(ids, p.Resource.ID)
		}
	}
	out := []Resource{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT u.id, coalesce(nullif(u.name, ''), u.native_id), u.normalized_type, u.provider_type, u.provider
		FROM resources c JOIN resources u ON u.account_id = c.account_id AND u.deleted_at IS NULL AND u.id <> c.id
		WHERE c.id = ANY($1) AND (
			(c.attributes->'in_use_by' ? u.arn_or_self_link)
			OR (c.provider = 'gcp' AND EXISTS (SELECT 1 FROM jsonb_array_elements(`+targetProxies+`) px
				WHERE px->'certificates' ? c.name)))
		ORDER BY 2`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Resource
		if err := rows.Scan(&r.ID, &r.Name, &r.NormalizedType, &r.ProviderType, &r.Provider); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// targetProxies are the proxies of a load balancer u, stored as null when it has none.
const targetProxies = `CASE jsonb_typeof(u.attributes->'target_proxies') WHEN 'array' THEN u.attributes->'target_proxies' ELSE '[]' END`

// ResourceCertificates are the certificates of a resource: its own (a provider certificate), those
// its agent found, and those it uses as a load balancer or CDN.
type ResourceCertificates struct {
	Own   []Entry `json:"own"`
	Agent []Entry `json:"agent"`
	Uses  []Entry `json:"uses"`
}

// ForResource returns the certificates of a resource.
func (s *Service) ForResource(ctx context.Context, id int64) (ResourceCertificates, error) {
	out := ResourceCertificates{Own: []Entry{}, Agent: []Entry{}, Uses: []Entry{}}
	pol, err := s.Policy(ctx)
	if err != nil {
		return out, err
	}
	keys := func(sql string) ([]string, error) {
		rows, err := s.pool.Query(ctx, sql, id)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[string])
	}
	sets := []struct {
		dst *[]Entry
		sql string
	}{
		{&out.Own, `SELECT coalesce(c.key, 'loc-' || l.id) FROM certificate_locations l LEFT JOIN certificates c ON c.id = l.certificate_id
			WHERE l.resource_id = $1`},
		{&out.Agent, `SELECT DISTINCT coalesce(c.key, 'loc-' || l.id) FROM certificate_locations l JOIN agents ag ON ag.id = l.agent_id
			LEFT JOIN certificates c ON c.id = l.certificate_id WHERE ag.resource_id = $1`},
		{&out.Uses, `SELECT DISTINCT coalesce(cc.key, 'loc-' || l.id) FROM resources u
			JOIN resources c ON c.account_id = u.account_id AND c.normalized_type = 'certificate' AND c.deleted_at IS NULL
			JOIN certificate_locations l ON l.resource_id = c.id LEFT JOIN certificates cc ON cc.id = l.certificate_id
			WHERE u.id = $1 AND ((c.attributes->'in_use_by' ? u.arn_or_self_link)
				OR (c.provider = 'gcp' AND EXISTS (SELECT 1 FROM jsonb_array_elements(` + targetProxies + `) px
					WHERE px->'certificates' ? c.name)))`},
	}
	for _, set := range sets {
		ks, err := keys(set.sql)
		if err != nil {
			return out, err
		}
		if len(ks) == 0 {
			continue
		}
		var args sqlArgs
		sql := "SELECT x.*, 0::bigint FROM (" + entries(Scope{}, &args) + ") x WHERE x.key = ANY(" + args.add(ks) + ") ORDER BY x.not_after NULLS LAST"
		rows, err := s.pool.Query(ctx, sql, args...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var ignored int64
			e, err := scanEntry(rows, pol, s.now(), &ignored)
			if err != nil {
				rows.Close()
				return out, err
			}
			*set.dst = append(*set.dst, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	return out, nil
}
