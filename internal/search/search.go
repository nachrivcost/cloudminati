package search

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/version"
)

// Search limits.
const (
	DefaultLimit = 50
	MaxLimit     = 100
	CountCap     = 10000
	maxGroups    = 200
	// timeout bounds each statement of a search, searchTimeout all of it.
	timeout       = 5 * time.Second
	searchTimeout = 15 * time.Second
)

// Group-by levels.
const (
	GroupClient  = "client"
	GroupProject = "project"
	GroupAccount = "account"
)

// ErrBadCursor means the cursor was not produced by this query.
var ErrBadCursor = errors.New("invalid cursor")

// ErrTooSlow means the search did not finish in time, or that too many others were running.
var ErrTooSlow = errors.New("the search took too long, narrow it with a client, type or account filter")

func queryCanceled(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "57014"
}

// Ref names a level of the hierarchy.
type Ref struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// AccountRef is the account of a result.
type AccountRef struct {
	ID         int64  `json:"id"`
	ExternalID string `json:"external_id"`
	Name       string `json:"name"`
}

// Match is the IP or FQDN that matched, with its period.
type Match struct {
	Value     string     `json:"value"`
	IPKind    string     `json:"ip_kind,omitempty"`
	ValidFrom time.Time  `json:"valid_from"`
	ValidTo   *time.Time `json:"valid_to"`
}

// Result is one match with its hierarchy.
type Result struct {
	ResourceID     int64           `json:"resource_id"`
	Name           string          `json:"name"`
	NativeID       string          `json:"native_id"`
	Provider       string          `json:"provider"`
	ProviderType   string          `json:"provider_type"`
	NormalizedType string          `json:"normalized_type"`
	Region         string          `json:"region"`
	State          string          `json:"state"`
	DeletedAt      *time.Time      `json:"deleted_at"`
	Version        *string         `json:"version,omitempty"`
	Certificates   []CertMatch     `json:"certificates,omitempty"`
	Crypto         []CryptoMatch   `json:"crypto,omitempty"`
	Match          *Match          `json:"match,omitempty"`
	Software       []SoftwareMatch `json:"software,omitempty"`
	Client         Ref             `json:"client"`
	Project        Ref             `json:"project"`
	Account        AccountRef      `json:"account"`
}

// Group is a count of matches per client, project or account.
type Group struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Client  string `json:"client,omitempty"`
	Project string `json:"project,omitempty"`
	Count   int64  `json:"count"`
}

// Page is a page of results.
type Page struct {
	Query       Query    `json:"query"`
	Results     []Result `json:"results"`
	Total       int64    `json:"total"`
	TotalCapped bool     `json:"total_capped"`
	NextCursor  string   `json:"next_cursor,omitempty"`
	Groups      []Group  `json:"groups,omitempty"`
	// Indeterminate lists, for a version search, the resources whose version has fewer
	// components than the constraint needs.
	Indeterminate      []Result `json:"indeterminate,omitempty"`
	IndeterminateTotal int64    `json:"indeterminate_total,omitempty"`
	// NotInventoried and Software accompany software searches and one-word names.
	NotInventoried []InventoryGap `json:"not_inventoried,omitempty"`
	// Elements are the clients, projects and accounts with the attr: values.
	Elements       []Element     `json:"elements,omitempty"`
	ElementsCapped bool          `json:"elements_capped,omitempty"`
	Software       *SoftwareHint `json:"software,omitempty"`
	// Certificates hints, for a name search, the certificates that carry the name.
	Certificates *CertificateHint `json:"certificates,omitempty"`
	// CertificatesUnlinked counts, for a cert: search, the matches on agents not linked to a resource.
	CertificatesUnlinked int64 `json:"certificates_unlinked,omitempty"`
}

// Options are the paging and grouping of a search.
type Options struct {
	Limit   int
	Cursor  string
	GroupBy string
}

// Searcher runs queries.
type Searcher struct {
	pool *pgxpool.Pool
	// GapsTTL keeps the inventory gap counts of a scope this long; 0 recounts on every search.
	GapsTTL   time.Duration
	gapCounts gapCache
	// slots leaves some connections of the pool to the rest of the application.
	slots chan struct{}
}

// New returns a Searcher.
func New(pool *pgxpool.Pool) *Searcher {
	return &Searcher{pool: pool, slots: make(chan struct{}, max(int(pool.Config().MaxConns)-2, 1))}
}

// Acquire takes the turn of one search for other work as heavy, and returns how to give it back.
func (s *Searcher) Acquire(ctx context.Context) (func(), error) {
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// UserSlots is how many turns one user may hold: half of them.
func (s *Searcher) UserSlots() int { return max(cap(s.slots)/2, 1) }

type cursor struct {
	Key string `json:"k,omitempty"`
	ID  int64  `json:"id"`
}

func encodeCursor(c cursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string) (*cursor, error) {
	if s == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrBadCursor
	}
	var c cursor
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, ErrBadCursor
	}
	return &c, nil
}

// plan is the SQL of one query: the driving table and the keyset order.
type plan struct {
	from    string
	where   []string
	args    []any
	order   []string
	keyExpr string // first keyset column when it is not the id
	keyCast string
	idExpr  string
	match   string // select list of the Match columns, or ""
}

func (p *plan) arg(v any) string {
	p.args = append(p.args, v)
	return "$" + strconv.Itoa(len(p.args))
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func reverse(s string) string {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}

const hierarchyJoin = ` JOIN cloud_accounts a ON a.id = r.account_id JOIN projects p ON p.id = a.project_id JOIN clients c ON c.id = p.client_id`

// build turns a query into SQL. The page order is always the order of the driving index.
func build(q Query) *plan {
	p := &plan{}
	ipCols := "host(m.ip), m.kind, m.valid_from, m.valid_to"
	fqdnCols := "m.fqdn, ''::text, m.valid_from, m.valid_to"
	switch q.Kind {
	case KindIP:
		p.from = "resource_ips m JOIN resources r ON r.id = m.resource_id"
		p.where = append(p.where, "m.ip = "+p.arg(q.IP.String())+"::inet")
		p.keyExpr, p.keyCast, p.idExpr, p.match = "m.ip", "::inet", "m.id", ipCols
	case KindCIDR:
		p.from = "resource_ips m JOIN resources r ON r.id = m.resource_id"
		p.where = append(p.where, "m.ip <<= "+p.arg(q.Prefix.String())+"::inet")
		p.keyExpr, p.keyCast, p.idExpr, p.match = "m.ip", "::inet", "m.id", ipCols
	case KindFQDN:
		p.from = "resource_fqdns m JOIN resources r ON r.id = m.resource_id"
		p.where = append(p.where, "m.fqdn = "+p.arg(q.Term))
		p.idExpr, p.match = "m.id", fqdnCols
	case KindFQDNSuffix:
		p.from = "resource_fqdns m JOIN resources r ON r.id = m.resource_id"
		p.where = append(p.where, "reverse(m.fqdn) LIKE "+p.arg(likeEscape(reverse("."+q.Term))+"%"))
		p.keyExpr, p.idExpr, p.match = "reverse(m.fqdn)", "m.id", fqdnCols
	case KindFQDNPart:
		p.from = "resource_fqdns m JOIN resources r ON r.id = m.resource_id"
		p.where = append(p.where, "m.fqdn LIKE "+p.arg("%"+likeEscape(q.Term)+"%"))
		p.idExpr, p.match = "m.id", fqdnCols
	case KindVersion, KindSoftware, KindCertificate, KindCrypto:
		// The ids come from the comparators (versionIDs, softwareIDs); the filters below still apply.
		p.from = "resources r"
		p.where = append(p.where, "r.id = ANY("+p.arg(q.ids)+")")
		p.idExpr = "r.id"
	case KindText:
		p.from = "resources r"
		pattern := likeEscape(q.Term) + "%"
		if len([]rune(q.Term)) >= MinTrigram {
			pattern = "%" + pattern
		}
		ph := p.arg(pattern)
		p.where = append(p.where, "(lower(r.name) LIKE "+ph+" OR lower(r.native_id) LIKE "+ph+")")
		p.idExpr = "r.id"
	default:
		// Filters only. An attribute or a tag filter on active resources drives from its table (P5).
		if len(q.attrs) > 0 && slices.Contains(q.attrs[0].levels, "resource") {
			p.from = "attribute_values av JOIN resources r ON r.id = av.resource_id"
			p.where = append(p.where, "av.resource_id IS NOT NULL", attrSQL(p, "av", q.attrs[0]))
			p.idExpr = "av.resource_id"
			q.attrs = q.attrs[1:]
		} else if len(q.Tags) > 0 && q.Tags[0].Value != "" && !q.Deleted {
			p.from = "resource_tags m JOIN resources r ON r.id = m.resource_id"
			p.where = append(p.where, "m.key = "+p.arg(q.Tags[0].Key), "m.value = "+p.arg(q.Tags[0].Value))
			p.idExpr = "m.resource_id"
			q.Tags = q.Tags[1:]
		} else {
			p.from = "resources r"
			p.idExpr = "r.id"
		}
	}
	if !q.Deleted {
		if p.match != "" {
			p.where = append(p.where, "m.active")
		} else {
			p.where = append(p.where, "r.deleted_at IS NULL")
		}
	}
	if len(q.Types) > 0 {
		ph := p.arg(q.Types)
		p.where = append(p.where, "(r.normalized_type = ANY("+ph+") OR r.provider_type = ANY("+ph+"))")
	}
	if len(q.Provs) > 0 {
		p.where = append(p.where, "r.provider = ANY("+p.arg(q.Provs)+")")
	}
	if len(q.Regions) > 0 {
		p.where = append(p.where, "r.region = ANY("+p.arg(q.Regions)+")")
	}
	lowerAll := func(vs []string) []string {
		out := make([]string, len(vs))
		for i, v := range vs {
			out[i] = strings.ToLower(v)
		}
		return out
	}
	if len(q.Clients) > 0 {
		p.where = append(p.where, "lower(c.name) = ANY("+p.arg(lowerAll(q.Clients))+")")
	}
	if len(q.Projs) > 0 {
		p.where = append(p.where, "lower(p.name) = ANY("+p.arg(lowerAll(q.Projs))+")")
	}
	if len(q.Accts) > 0 {
		ph := p.arg(lowerAll(q.Accts))
		p.where = append(p.where, "(lower(a.name) = ANY("+ph+") OR a.external_id = ANY("+ph+"))")
	}
	if len(q.Prods) > 0 {
		p.where = append(p.where, "lower(r.version_product) = ANY("+p.arg(q.Prods)+")")
	}
	if len(q.Vers) > 0 {
		p.where = append(p.where, "r.version_raw = ANY("+p.arg(q.Vers)+")")
	}
	for _, t := range q.Tags {
		if t.Value == "" {
			p.where = append(p.where, "r.tags ? "+p.arg(t.Key))
			continue
		}
		b, _ := json.Marshal(map[string]string{t.Key: t.Value})
		p.where = append(p.where, "r.tags @> "+p.arg(string(b))+"::jsonb")
	}
	for _, c := range q.attrs {
		p.where = append(p.where, attrExists(p, "resource", "r.id", c))
	}
	if p.keyExpr != "" {
		p.order = []string{p.keyExpr, p.idExpr}
	} else {
		p.order = []string{p.idExpr}
	}
	return p
}

func (p *plan) whereSQL(extra ...string) string {
	all := append(append([]string(nil), p.where...), extra...)
	if len(all) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(all, " AND ")
}

// Search runs a parsed query.
func (s *Searcher) Search(ctx context.Context, q Query, o Options) (Page, error) {
	if o.Limit <= 0 {
		o.Limit = DefaultLimit
	}
	o.Limit = min(o.Limit, MaxLimit)
	cur, err := decodeCursor(o.Cursor)
	if err != nil {
		return Page{}, err
	}
	all := ctx
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	release, err := s.Acquire(ctx)
	if err != nil {
		return Page{}, slow(all, err)
	}
	defer release()
	page, err := s.run(ctx, q, o, cur)
	if err != nil {
		return page, slow(all, err)
	}
	// An exact FQDN without matches becomes a partial search.
	if q.Kind == KindFQDN && page.Total == 0 && cur == nil {
		q.Kind = KindFQDNPart
		q.Explain = nil
		q.explain()
		q.Explain = append([]Explain{{Key: "no_exact_fqdn"}}, q.Explain...)
		page, err = s.run(ctx, q, o, nil)
		return page, slow(all, err)
	}
	return page, nil
}

// slow tells a search that ran out of time from one its caller gave up.
func slow(ctx context.Context, err error) error {
	if ctx.Err() == nil && (queryCanceled(err) || errors.Is(err, context.DeadlineExceeded)) {
		return ErrTooSlow
	}
	return err
}

func (s *Searcher) run(ctx context.Context, q Query, o Options, cur *cursor) (Page, error) {
	page := Page{Query: q, Results: []Result{}}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", timeout.Milliseconds())); err != nil {
			return err
		}
		if err := resolveAttrs(ctx, tx, &q); err != nil {
			return err
		}
		if cur == nil && elementsApply(q) {
			if err := s.elements(ctx, tx, q, &page); err != nil {
				return err
			}
		}
		var details map[int64][]SoftwareMatch
		if q.Kind == KindVersion || q.Kind == KindSoftware {
			var yes, unknown []int64
			if q.Kind == KindVersion {
				var err error
				if yes, unknown, err = s.versionIDs(ctx, tx, q); err != nil {
					return err
				}
			}
			syes, sunknown, d, err := s.softwareIDs(ctx, tx, q)
			if err != nil {
				return err
			}
			inUse := true
			if q.guessed && len(syes)+len(sunknown) == 0 {
				if inUse, err = s.packageInUse(ctx, tx, q); err != nil {
					return err
				}
			}
			if !inUse {
				// "name 2" without such a package is a name search.
				q.Kind, q.Term, q.Product, q.Constraint, q.Explain = KindText, strings.ToLower(q.Term), "", "", nil
				q.explain()
				page.Query = q
			} else {
				details = d
				yes, unknown = union(yes, syes), union(unknown, sunknown)
				unknown = without(unknown, yes)
				if cur == nil && len(unknown) > 0 {
					uq := q
					uq.ids = unknown
					var up Page
					if err := s.page(ctx, tx, build(uq), Options{Limit: MaxLimit}, nil, &up); err != nil {
						return err
					}
					page.Indeterminate, page.IndeterminateTotal = up.Results, int64(len(unknown))
				}
				q.ids = yes
				if cur == nil {
					if err := s.gaps(ctx, tx, q, &page); err != nil {
						return err
					}
				}
			}
		}
		var certDetails map[int64][]CertMatch
		if q.Kind == KindCertificate {
			ids, d, unlinked, err := s.certificateIDs(ctx, tx, q)
			if err != nil {
				return err
			}
			q.ids, certDetails, page.CertificatesUnlinked = ids, d, unlinked
		}
		var cryptoDetails map[int64][]CryptoMatch
		if q.Kind == KindCrypto {
			ids, d, err := s.cryptoIDs(ctx, tx, q)
			if err != nil {
				return err
			}
			q.ids, cryptoDetails = ids, d
		}
		if (q.Kind == KindFQDN || q.Kind == KindFQDNPart || q.Kind == KindFQDNSuffix) && cur == nil {
			if err := s.certHint(ctx, tx, q, &page); err != nil {
				return err
			}
		}
		if q.Kind == KindText && cur == nil && !strings.Contains(q.Term, " ") {
			if err := s.hint(ctx, tx, q.Term, &page); err != nil {
				return err
			}
		}
		p := build(q)
		if err := s.page(ctx, tx, p, o, cur, &page); err != nil {
			return err
		}
		attach(page.Results, details)
		for i := range page.Results {
			page.Results[i].Certificates = certDetails[page.Results[i].ResourceID]
			page.Results[i].Crypto = cryptoDetails[page.Results[i].ResourceID]
		}
		if err := s.count(ctx, tx, p, &page); err != nil {
			return err
		}
		if o.GroupBy != "" {
			return s.group(ctx, tx, p, o.GroupBy, &page)
		}
		return nil
	})
	return page, err
}

func (s *Searcher) page(ctx context.Context, tx pgx.Tx, p *plan, o Options, cur *cursor, page *Page) error {
	pp := *p
	pp.args = append([]any(nil), p.args...)
	var extra []string
	if cur != nil {
		if pp.keyExpr != "" {
			extra = append(extra, fmt.Sprintf("(%s, %s) > (%s%s, %s)", pp.keyExpr, pp.idExpr, pp.arg(cur.Key), pp.keyCast, pp.arg(cur.ID)))
		} else {
			extra = append(extra, fmt.Sprintf("%s > %s", pp.idExpr, pp.arg(cur.ID)))
		}
	}
	match := "NULL::text, NULL::text, NULL::timestamptz, NULL::timestamptz"
	if pp.match != "" {
		match = pp.match
	}
	key := "''::text"
	if pp.keyExpr != "" {
		key = pp.keyExpr + "::text"
	}
	sql := `SELECT r.id, r.name, r.native_id, r.provider, r.provider_type, r.normalized_type, r.region, r.state, r.deleted_at, r.version_raw, ` +
		match + `, c.id, c.name, p.id, p.name, a.id, a.external_id, a.name, ` + key + `, ` + pp.idExpr +
		` FROM ` + pp.from + hierarchyJoin + pp.whereSQL(extra...) +
		` ORDER BY ` + strings.Join(pp.order, ", ") + ` LIMIT ` + pp.arg(o.Limit+1)
	rows, err := tx.Query(ctx, sql, pp.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var last cursor
	for rows.Next() {
		var r Result
		var mv, mk *string
		var from, to *time.Time
		var k string
		var id int64
		if err := rows.Scan(&r.ResourceID, &r.Name, &r.NativeID, &r.Provider, &r.ProviderType, &r.NormalizedType, &r.Region,
			&r.State, &r.DeletedAt, &r.Version, &mv, &mk, &from, &to, &r.Client.ID, &r.Client.Name, &r.Project.ID, &r.Project.Name,
			&r.Account.ID, &r.Account.ExternalID, &r.Account.Name, &k, &id); err != nil {
			return err
		}
		if len(page.Results) == o.Limit {
			page.NextCursor = encodeCursor(last)
			break
		}
		if mv != nil {
			m := &Match{Value: *mv, ValidTo: to}
			if mk != nil {
				m.IPKind = *mk
			}
			if from != nil {
				m.ValidFrom = *from
			}
			r.Match = m
		}
		page.Results = append(page.Results, r)
		last = cursor{Key: k, ID: id}
	}
	return rows.Err()
}

func (s *Searcher) count(ctx context.Context, tx pgx.Tx, p *plan, page *Page) error {
	pp := *p
	pp.args = append([]any(nil), p.args...)
	sql := `SELECT count(*) FROM (SELECT 1 FROM ` + pp.from + hierarchyJoin + pp.whereSQL() + ` LIMIT ` + pp.arg(CountCap+1) + `) x`
	if err := tx.QueryRow(ctx, sql, pp.args...).Scan(&page.Total); err != nil {
		return err
	}
	if page.Total > CountCap {
		page.Total, page.TotalCapped = CountCap, true
	}
	return nil
}

// group counts the matches per level; it is a separate GROUP BY, never the page order.
func (s *Searcher) group(ctx context.Context, tx pgx.Tx, p *plan, by string, page *Page) error {
	var cols, groupBy string
	switch by {
	case GroupClient:
		cols, groupBy = "c.id, c.name, ''::text, ''::text", "c.id, c.name"
	case GroupProject:
		cols, groupBy = "p.id, p.name, c.name, ''::text", "p.id, p.name, c.name"
	case GroupAccount:
		cols, groupBy = "a.id, a.name, c.name, p.name", "a.id, a.name, c.name, p.name"
	default:
		return fmt.Errorf("group_by must be client, project or account")
	}
	pp := *p
	pp.args = append([]any(nil), p.args...)
	sql := `SELECT ` + cols + `, count(*) FROM ` + pp.from + hierarchyJoin + pp.whereSQL() +
		` GROUP BY ` + groupBy + ` ORDER BY count(*) DESC, 2 LIMIT ` + pp.arg(maxGroups)
	rows, err := tx.Query(ctx, sql, pp.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	page.Groups = []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.Client, &g.Project, &g.Count); err != nil {
			return err
		}
		page.Groups = append(page.Groups, g)
	}
	return rows.Err()
}

// maxVersionCandidates bounds the resources of one product compared in Go (a few
// thousand in the reference volume).
var maxVersionCandidates = 200000

// ErrTooManyCandidates asks for a narrower version search.
var ErrTooManyCandidates = errors.New("too many resources of this product, add a client or type filter")

// versionIDs is the first phase of a version search: SQL takes the resources of the product with
// the other filters, and the ecosystem's comparator splits them into matches and indeterminate.
func (s *Searcher) versionIDs(ctx context.Context, tx pgx.Tx, q Query) (yes, unknown []int64, err error) {
	cq := q
	cq.Kind, cq.ids = KindAll, nil
	cq.Prods = append(append([]string(nil), q.Prods...), q.Product)
	p := build(cq)
	sql := `SELECT r.id, coalesce(r.version_ecosystem, ''), r.version_norm, coalesce(r.version_raw, '') FROM ` + p.from + hierarchyJoin +
		p.whereSQL() + ` LIMIT ` + p.arg(maxVersionCandidates+1)
	rows, err := tx.Query(ctx, sql, p.args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	cmp := newMatcher(q.Constraint)
	n := 0
	for rows.Next() {
		var id int64
		var eco, raw string
		var norm []int32
		if err := rows.Scan(&id, &eco, &norm, &raw); err != nil {
			return nil, nil, err
		}
		if n++; n > maxVersionCandidates {
			return nil, nil, ErrTooManyCandidates
		}
		switch cmp.match(version.Scheme(eco), dotted(raw, norm)) {
		case version.Yes:
			yes = append(yes, id)
		case version.Unknown:
			unknown = append(unknown, id)
		}
	}
	return yes, unknown, rows.Err()
}

func union(a, b []int64) []int64 {
	seen := make(map[int64]bool, len(a))
	for _, id := range a {
		seen[id] = true
	}
	for _, id := range b {
		if !seen[id] {
			a, seen[id] = append(a, id), true
		}
	}
	return a
}

func without(a, b []int64) []int64 {
	drop := make(map[int64]bool, len(b))
	for _, id := range b {
		drop[id] = true
	}
	out := a[:0:0]
	for _, id := range a {
		if !drop[id] {
			out = append(out, id)
		}
	}
	return out
}
