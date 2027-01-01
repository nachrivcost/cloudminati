package search

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/version"
)

// SoftwareMatch is a package of the internal inventory that matched, and where it comes from.
type SoftwareMatch struct {
	Package   string `json:"package"`
	Ecosystem string `json:"ecosystem"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	// Source is agent (host), registry (image) or runtime (only the runtime is known).
	Source   string `json:"source"`
	Location string `json:"location,omitempty"`
	// Via and Detail say how the resource runs the image: container, workload or serverless.
	Via    string `json:"via,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Image is "registry/repository@sha256:…".
	Image string `json:"image,omitempty"`
}

// InventoryGap counts the resources of the search scope without a full internal inventory, by
// status.
type InventoryGap struct {
	Status string `json:"status"`
	Count  int64  `json:"count"`
}

// SoftwareHint says that a name search is also an installed package.
type SoftwareHint struct {
	Package   string `json:"package"`
	Resources int64  `json:"resources"`
}

// maxSoftwarePerResource bounds the matches shown on one result.
const maxSoftwarePerResource = 5

// schemeOf is the comparator of an inventory ecosystem; runtimes and apk compare by components.
func schemeOf(eco string) version.Ecosystem {
	switch e := version.Ecosystem(eco); e {
	case version.Debian, version.RPM, version.PyPI, version.Maven, version.Go, version.Npm, version.Composer:
		return e
	}
	return version.Dotted
}

// matcher compares versions with one constraint, once each: an inventory repeats them.
type matcher struct {
	constraint string
	seen       map[[2]string]version.Result
}

func newMatcher(constraint string) *matcher {
	return &matcher{constraint: constraint, seen: map[[2]string]version.Result{}}
}

// match takes a version the comparator cannot read as a No.
func (m *matcher) match(eco version.Ecosystem, v string) version.Result {
	k := [2]string{string(eco), v}
	r, ok := m.seen[k]
	if !ok {
		var err error
		if r, err = version.Match(eco, m.constraint, v); err != nil {
			r = version.No
		}
		m.seen[k] = r
	}
	return r
}

// dotted is the version to compare by components, when the inventory has them.
func dotted(raw string, norm []int32) string {
	if len(norm) == 0 {
		return raw
	}
	parts := make([]string, len(norm))
	for i, c := range norm {
		parts[i] = strconv.Itoa(int(c))
	}
	return strings.Join(parts, ".")
}

// found is what a package search has seen of one host or image.
type found struct {
	state   version.Result
	matches []SoftwareMatch
}

func (f *found) add(r version.Result, ms ...SoftwareMatch) {
	if f.state != version.Yes {
		f.state = r
	}
	if r == version.Yes {
		f.matches = append(f.matches, ms[:min(len(ms), maxSoftwarePerResource-len(f.matches))]...)
	}
}

// softwareIDs is the first phase of a software search: the items of the package, reached through
// host inventories and image usages, checked with the ecosystem's comparator.
// A version search limits it to runtime items, for catalog products ("php 7.4").
func (s *Searcher) softwareIDs(ctx context.Context, tx pgx.Tx, q Query) (yes, unknown []int64, details map[int64][]SoftwareMatch, err error) {
	hosts, err := s.softwareItems(ctx, tx, q, false)
	if err != nil {
		return nil, nil, nil, err
	}
	images, err := s.softwareItems(ctx, tx, q, true)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := s.imageHosts(ctx, tx, q, images, hosts); err != nil {
		return nil, nil, nil, err
	}
	details = map[int64][]SoftwareMatch{}
	for id, f := range hosts {
		if f.state == version.Yes {
			yes, details[id] = append(yes, id), f.matches
		} else {
			unknown = append(unknown, id)
		}
	}
	return yes, unknown, details, nil
}

// inScope limits column to the resources that pass the filters of q.
func inScope(p *plan, column string) string {
	return " AND " + column + " IN (SELECT r.id FROM " + p.from + hierarchyJoin + p.whereSQL() + ")"
}

// scopePlan is the plan of the filters of q alone.
func scopePlan(q Query) *plan {
	q.Kind, q.ids = KindAll, nil
	return build(q)
}

// softwareItems matches the items of the package by host, or by image: the containers of an image
// are not joined here, since an item may be in thousands of them. The filters of the search apply
// later, or here when there are too many items without them.
func (s *Searcher) softwareItems(ctx context.Context, tx pgx.Tx, q Query, images bool) (map[int64]*found, error) {
	out, err := s.softwareItemsIn(ctx, tx, q, images, wholeInstance)
	if !errors.Is(err, ErrTooManyCandidates) {
		return out, err
	}
	if q.HasFilters() {
		return s.softwareItemsIn(ctx, tx, q, images, onlyScope)
	}
	// Images nobody runs do not count, and no agent fills the search with its own.
	if images {
		return s.softwareItemsIn(ctx, tx, q, images, onlyUsed)
	}
	return out, err
}

// maxPerAgent bounds, in a search over the limit, the items from the images of one agent.
var maxPerAgent = 20_000

// reach is where softwareItemsIn looks.
type reach int

const (
	wholeInstance reach = iota
	onlyUsed
	onlyScope
)

func (s *Searcher) softwareItemsIn(ctx context.Context, tx pgx.Tx, q Query, images bool, in reach) (map[int64]*found, error) {
	p, scope := &plan{}, ""
	owner, image, join := "inv.host_resource_id", "''", ""
	if images {
		owner, image = "inv.image_id", "img.registry || '/' || img.repository || '@' || img.digest"
		join = " JOIN images img ON img.id = inv.image_id"
	}
	switch in {
	case wholeInstance:
	case onlyUsed:
		scope = " AND inv.image_id IN (SELECT u.image_id FROM image_usages u WHERE u.resource_id IS NOT NULL)"
		image += ", coalesce(img.agent_id, img.requested_by)"
	case onlyScope:
		p = scopePlan(q)
		if images {
			scope = " AND inv.image_id IN (SELECT u.image_id FROM image_usages u WHERE true" + inScope(p, "u.resource_id") + ")"
		} else {
			scope = inScope(p, owner)
		}
	}
	if q.Kind == KindVersion {
		scope += " AND ii.kind = 'runtime'"
	}
	sql := `SELECT ` + owner + `, sp.name_display, sp.ecosystem, ii.version_raw, ii.version_norm,
			ii.kind, inv.source, coalesce(ii.location, ''), ` + image + `
		FROM software_packages sp
		JOIN inventory_items ii ON ii.package_id = sp.id
		JOIN inventories inv ON inv.id = ii.inventory_id AND ` + owner + ` IS NOT NULL` + join + `
		WHERE sp.name = ` + p.arg(q.Product) + scope
	if in == onlyUsed {
		sql = `SELECT id, display, eco, raw, norm, kind, source, location, image FROM (SELECT x.*, row_number() OVER (PARTITION BY who ORDER BY id) AS n
			FROM (` + sql + `) x (id, display, eco, raw, norm, kind, source, location, image, who)) y WHERE who IS NULL OR n <= ` + p.arg(maxPerAgent)
	}
	rows, err := tx.Query(ctx, sql+` LIMIT `+p.arg(maxVersionCandidates+1), p.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cmp := newMatcher(q.Constraint)
	out := map[int64]*found{}
	for n := 1; rows.Next(); n++ {
		var id int64
		var m SoftwareMatch
		var norm []int32
		if err := rows.Scan(&id, &m.Package, &m.Ecosystem, &m.Version, &norm, &m.Kind, &m.Source, &m.Location, &m.Image); err != nil {
			return nil, err
		}
		if n > maxVersionCandidates {
			return nil, ErrTooManyCandidates
		}
		eco, v := schemeOf(m.Ecosystem), m.Version
		if eco == version.Dotted {
			v = dotted(v, norm)
		}
		r := cmp.match(eco, v)
		if r == version.No {
			continue
		}
		if out[id] == nil {
			out[id] = &found{state: r}
		}
		out[id].add(r, m)
	}
	return out, rows.Err()
}

// imageHosts adds to hosts the resources that run the matched images, and how.
func (s *Searcher) imageHosts(ctx context.Context, tx pgx.Tx, q Query, images, hosts map[int64]*found) error {
	if len(images) == 0 {
		return nil
	}
	ids := slices.Collect(maps.Keys(images))
	// With each, a resource counts once for each match shown: a cluster can run an image in
	// hundreds of thousands of containers.
	read := func(scoped, each bool) error {
		p, scope := &plan{}, ""
		if scoped {
			p = scopePlan(q)
			scope = inScope(p, "u.resource_id")
		}
		sql := `SELECT u.image_id, u.resource_id, u.via, coalesce(u.detail, '') FROM image_usages u
			WHERE u.resource_id IS NOT NULL AND u.image_id = ANY(` + p.arg(ids) + `)` + scope
		if each {
			sql = `SELECT image, res, via, detail FROM (SELECT x.*, row_number() OVER (PARTITION BY image, res ORDER BY detail) AS n
				FROM (` + sql + `) x (image, res, via, detail)) y WHERE n <= ` + p.arg(maxSoftwarePerResource)
		}
		rows, err := tx.Query(ctx, sql+` LIMIT `+p.arg(maxVersionCandidates+1), p.args...)
		if err != nil {
			return err
		}
		type usage struct {
			image, resource int64
			via, detail     string
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (u usage, err error) {
			return u, r.Scan(&u.image, &u.resource, &u.via, &u.detail)
		})
		if err != nil {
			return err
		}
		if len(list) > maxVersionCandidates {
			return ErrTooManyCandidates
		}
		for _, u := range list {
			img := images[u.image]
			h := hosts[u.resource]
			if h == nil {
				h = &found{state: img.state}
				hosts[u.resource] = h
			}
			if len(h.matches) == maxSoftwarePerResource {
				continue
			}
			ms := slices.Clone(img.matches)
			for i := range ms {
				ms[i].Via, ms[i].Detail = u.via, u.detail
			}
			h.add(img.state, ms...)
		}
		return nil
	}
	err := read(false, false)
	if errors.Is(err, ErrTooManyCandidates) {
		return read(q.HasFilters(), true)
	}
	return err
}

// packageInUse tells whether some resource has the package, whatever its version.
func (s *Searcher) packageInUse(ctx context.Context, tx pgx.Tx, q Query) (bool, error) {
	kind := ""
	if q.Kind == KindVersion {
		kind = " AND ii.kind = 'runtime'"
	}
	var in bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM software_packages sp JOIN inventory_items ii ON ii.package_id = sp.id
		JOIN inventories inv ON inv.id = ii.inventory_id
		WHERE sp.name = $1`+kind+` AND (inv.host_resource_id IS NOT NULL
			OR EXISTS (SELECT 1 FROM image_usages u WHERE u.image_id = inv.image_id AND u.resource_id IS NOT NULL)))`, q.Product).Scan(&in)
	return in, err
}

// gaps counts the resources in the scope of q without a full internal inventory. A runtime
// search ("python 3.12") is fully answered for runtime-only resources.
func (s *Searcher) gaps(ctx context.Context, tx pgx.Tx, q Query, page *Page) error {
	cq := q
	cq.Kind, cq.ids = KindAll, nil
	p := build(cq)
	known := "st.status <> 'ok'"
	if q.Kind == KindVersion {
		known = "st.status NOT IN ('ok', 'runtime_only')"
	}
	sql := `SELECT st.status, count(*) FROM ` + p.from + hierarchyJoin +
		` JOIN resource_inventory_status st ON st.resource_id = r.id` + p.whereSQL(known) +
		` GROUP BY st.status ORDER BY count(*) DESC`
	key := fmt.Sprint(sql, p.args)
	if g, ok := s.gapCounts.get(key, s.GapsTTL); ok {
		page.NotInventoried = g
		return nil
	}
	rows, err := tx.Query(ctx, sql, p.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var out []InventoryGap
	for rows.Next() {
		var g InventoryGap
		if err := rows.Scan(&g.Status, &g.Count); err != nil {
			return err
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.gapCounts.put(key, out, s.GapsTTL)
	page.NotInventoried = out
	return nil
}

// maxGapScopes bounds the scopes whose gap counts are kept; the cache is emptied when full.
const maxGapScopes = 256

// gapCache keeps gap counts by query: they depend on the scope, not on the package searched, and
// recounting them scans every resource of the scope.
type gapCache struct {
	mu      sync.Mutex
	entries map[string]gapEntry
}

type gapEntry struct {
	gaps []InventoryGap
	at   time.Time
}

func (c *gapCache) get(key string, ttl time.Duration) ([]InventoryGap, bool) {
	if ttl <= 0 {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.at) >= ttl {
		return nil, false
	}
	return e.gaps, true
}

func (c *gapCache) put(key string, gaps []InventoryGap, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= maxGapScopes {
		c.entries = map[string]gapEntry{}
	}
	c.entries[key] = gapEntry{gaps: gaps, at: time.Now()}
}

// hint counts the active resources that have a package named like a one-word name search. It is an
// extra: a package that takes long to count gets none.
func (s *Searcher) hint(ctx context.Context, tx pgx.Tx, term string, page *Page) error {
	sub, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	// It only reads: the rollback restores the timeout too.
	defer func() { _ = sub.Rollback(ctx) }()
	if _, err := sub.Exec(ctx, "SET LOCAL statement_timeout = 500"); err != nil {
		return err
	}
	var n int64
	err = sub.QueryRow(ctx, `SELECT count(DISTINCT rid) FROM (
		SELECT inv.host_resource_id AS rid
		FROM software_packages sp JOIN inventory_items ii ON ii.package_id = sp.id
		JOIN inventories inv ON inv.id = ii.inventory_id AND inv.host_resource_id IS NOT NULL
		WHERE sp.name = $1
		UNION ALL
		SELECT u.resource_id
		FROM software_packages sp JOIN inventory_items ii ON ii.package_id = sp.id JOIN inventories inv ON inv.id = ii.inventory_id
		JOIN image_usages u ON u.image_id = inv.image_id
		WHERE sp.name = $1 AND u.resource_id IS NOT NULL) x`, term).Scan(&n)
	if queryCanceled(err) {
		return nil
	}
	if err == nil && n > 0 {
		page.Software = &SoftwareHint{Package: term, Resources: n}
	}
	return err
}

func attach(results []Result, details map[int64][]SoftwareMatch) {
	for i := range results {
		results[i].Software = details[results[i].ResourceID]
	}
}
