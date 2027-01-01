// Package discovery reads the accounts of organizations and folders and keeps cloud_accounts in
// step with them: new accounts enter as pending, the ones that leave are kept as
// removed_from_org with their data.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// Kinds of discovery source and the provider that serves each one.
var kinds = map[string]string{
	"aws_org":    "aws",
	"gcp_org":    "gcp",
	"gcp_folder": "gcp",
	// The synthetic provider serves one fake organization with all its accounts.
	"synthetic_org": "synthetic",
}

// Run outcomes (discovery_sources.last_status).
const (
	StatusOK     = "ok"
	StatusFailed = "failed"
)

// ErrFailed wraps a provider failure of a run, already recorded in the source.
var ErrFailed = errors.New("discovery failed")

// Service manages discovery sources and runs them.
type Service struct {
	pool     *pgxpool.Pool
	registry *provider.Registry
	conns    *connections.Service
	now      func() time.Time
}

// New returns the service.
func New(pool *pgxpool.Pool, registry *provider.Registry, conns *connections.Service) *Service {
	return &Service{pool: pool, registry: registry, conns: conns, now: time.Now}
}

// NewSource is the input of Create.
type NewSource struct {
	Kind         string
	ExternalID   string
	Name         string
	ConnectionID int64
	RoleARN      *string
	// TrailURI and TrailAccountID set the optional organization trail of an aws_org.
	TrailURI       *string
	TrailAccountID *string
}

// Create adds a source, due to run at once.
func (s *Service) Create(ctx context.Context, in NewSource) (store.DiscoverySource, error) {
	prov, ok := kinds[in.Kind]
	if !ok {
		return store.DiscoverySource{}, fmt.Errorf("%w: unknown discovery kind %q", hierarchy.ErrInvalid, in.Kind)
	}
	if _, err := s.discoverer(prov); err != nil {
		return store.DiscoverySource{}, err
	}
	in.ExternalID = strings.TrimSpace(in.ExternalID)
	if in.ExternalID == "" {
		return store.DiscoverySource{}, fmt.Errorf("%w: the organization account or id is required", hierarchy.ErrInvalid)
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name == "" {
		in.Name = in.ExternalID
	}
	if in.RoleARN != nil && strings.TrimSpace(*in.RoleARN) == "" {
		in.RoleARN = nil
	}
	trailURI, trailAccount, err := checkTrail(in.Kind, in.TrailURI, in.TrailAccountID)
	if err != nil {
		return store.DiscoverySource{}, err
	}
	q := store.New(s.pool)
	c, err := q.GetConnection(ctx, in.ConnectionID)
	if err != nil {
		return store.DiscoverySource{}, mapErr(err)
	}
	if c.Provider != prov {
		return store.DiscoverySource{}, fmt.Errorf("%w: connection %q is for %s", hierarchy.ErrInvalid, c.Name, c.Provider)
	}
	out, err := q.CreateDiscoverySource(ctx, store.CreateDiscoverySourceParams{
		Provider: prov, Kind: in.Kind, ExternalID: in.ExternalID, Name: in.Name,
		ConnectionID: in.ConnectionID, RoleArn: in.RoleARN, NextRunAt: s.now(),
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return out, fmt.Errorf("%w: %s %s is already a discovery source", hierarchy.ErrConflict, in.Kind, in.ExternalID)
	}
	if err != nil || trailURI == nil {
		return out, mapErr(err)
	}
	out, err = q.SetDiscoveryTrail(ctx, store.SetDiscoveryTrailParams{ID: out.ID, TrailUri: trailURI, TrailAccountID: trailAccount})
	return out, mapErr(err)
}

// SetTrail sets or, with an empty URI, removes the organization trail of a source. Its accounts
// read the trail from their next audit run on.
func (s *Service) SetTrail(ctx context.Context, id int64, uri, account *string) (store.DiscoverySource, error) {
	q := store.New(s.pool)
	src, err := q.GetDiscoverySource(ctx, id)
	if err != nil {
		return src, mapErr(err)
	}
	uri, account, err = checkTrail(src.Kind, uri, account)
	if err != nil {
		return src, err
	}
	src, err = q.SetDiscoveryTrail(ctx, store.SetDiscoveryTrailParams{ID: id, TrailUri: uri, TrailAccountID: account})
	return src, mapErr(err)
}

var awsAccountID = regexp.MustCompile(`^\d{12}$`)

// checkTrail normalizes the trail fields: both empty, or a logs prefix of an organization trail
// and the account that owns its bucket.
func checkTrail(kind string, uri, account *string) (*string, *string, error) {
	u, a := "", ""
	if uri != nil {
		u = strings.TrimSpace(*uri)
	}
	if account != nil {
		a = strings.TrimSpace(*account)
	}
	if u == "" && a == "" {
		return nil, nil, nil
	}
	if kind != "aws_org" {
		return nil, nil, fmt.Errorf("%w: only AWS organizations have an organization trail", hierarchy.ErrInvalid)
	}
	if !connections.TrailURI.MatchString(u) {
		return nil, nil, fmt.Errorf("%w: the trail must be s3://bucket/[prefix/]AWSLogs/<organization id>", hierarchy.ErrInvalid)
	}
	if !awsAccountID.MatchString(a) {
		return nil, nil, fmt.Errorf("%w: the account that owns the trail bucket must be a 12-digit id", hierarchy.ErrInvalid)
	}
	u = strings.TrimSuffix(u, "/")
	return &u, &a, nil
}

// List returns every source.
func (s *Service) List(ctx context.Context) ([]store.DiscoverySource, error) {
	return store.New(s.pool).ListDiscoverySources(ctx)
}

// Get returns one source.
func (s *Service) Get(ctx context.Context, id int64) (store.DiscoverySource, error) {
	src, err := store.New(s.pool).GetDiscoverySource(ctx, id)
	return src, mapErr(err)
}

// Delete removes a source; its accounts stay and lose the link.
func (s *Service) Delete(ctx context.Context, id int64) error {
	n, err := store.New(s.pool).DeleteDiscoverySource(ctx, id)
	if err == nil && n == 0 {
		return hierarchy.ErrNotFound
	}
	return err
}

func (s *Service) discoverer(prov string) (provider.Discoverer, error) {
	p, ok := s.registry.Provider(prov)
	if !ok {
		return nil, fmt.Errorf("%w: provider %s is not in this distribution", hierarchy.ErrInvalid, prov)
	}
	d, ok := p.(provider.Discoverer)
	if !ok {
		return nil, fmt.Errorf("%w: provider %s has no account discovery", hierarchy.ErrInvalid, prov)
	}
	return d, nil
}

// Result counts what a run changed.
type Result struct {
	Found, Added, Restored, Removed, Dropped int
}

// Run discovers the accounts of a source and reconciles them. A provider failure is recorded in
// the source and returned; nothing is removed then, since a failed read is not an empty one.
func (s *Service) Run(ctx context.Context, id int64) (Result, error) {
	q := store.New(s.pool)
	src, err := q.GetDiscoverySource(ctx, id)
	if err != nil {
		return Result{}, mapErr(err)
	}
	found, err := s.discover(ctx, src)
	if err != nil {
		msg := err.Error()
		if _, ferr := q.FinishDiscovery(ctx, store.FinishDiscoveryParams{ID: id, RanAt: s.now(), Status: StatusFailed, LastError: &msg}); ferr != nil {
			return Result{}, ferr
		}
		return Result{}, fmt.Errorf("%w: %w", ErrFailed, err)
	}
	var res Result
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if res, err = reconcile(ctx, store.New(tx), src, found); err != nil {
			return err
		}
		n := int32(res.Found) //nolint:gosec // an organization has far fewer accounts than MaxInt32
		_, err = store.New(tx).FinishDiscovery(ctx, store.FinishDiscoveryParams{ID: id, RanAt: s.now(), Status: StatusOK, LastFound: &n})
		return err
	})
	return res, err
}

func (s *Service) discover(ctx context.Context, src store.DiscoverySource) ([]provider.DiscoveredAccount, error) {
	d, err := s.discoverer(src.Provider)
	if err != nil {
		return nil, err
	}
	account, err := s.conns.Account(ctx, store.CloudAccount{
		Provider: src.Provider, ExternalID: src.ExternalID, Name: src.Name,
		ConnectionID: &src.ConnectionID, RoleArn: src.RoleArn,
	})
	if err != nil {
		return nil, err
	}
	return d.Discover(ctx, provider.DiscoverySource{Kind: src.Kind, ExternalID: src.ExternalID, Account: account})
}

// reconcile applies one discovery: new accounts become pending; known ones get the link to the
// source and leave removed_from_org; the source's accounts not found are removed_from_org, or
// deleted while pending, since a pending account has never been synced.
func reconcile(ctx context.Context, q *store.Queries, src store.DiscoverySource, found []provider.DiscoveredAccount) (Result, error) {
	res := Result{Found: len(found)}
	ids := make([]string, 0, len(found))
	for _, f := range found {
		ids = append(ids, f.ExternalID)
	}
	known, err := q.AccountsByExternalIDs(ctx, store.AccountsByExternalIDsParams{Provider: src.Provider, ExternalIds: ids})
	if err != nil {
		return res, err
	}
	byID := map[string]store.CloudAccount{}
	for _, a := range known {
		byID[a.ExternalID] = a
	}
	for _, f := range found {
		a, ok := byID[f.ExternalID]
		if !ok {
			name := f.Name
			if name == "" {
				name = f.ExternalID
			}
			_, err := q.InsertDiscoveredAccount(ctx, store.InsertDiscoveredAccountParams{
				Provider: src.Provider, ExternalID: f.ExternalID, Name: name, ConnectionID: &src.ConnectionID, SourceID: &src.ID,
			})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
			case err != nil:
				return res, err
			default:
				res.Added++
			}
			continue
		}
		status := a.Status
		if status == hierarchy.StatusRemovedFromOrg {
			status = hierarchy.StatusActive
			res.Restored++
		}
		if status == a.Status && a.DiscoverySourceID != nil && *a.DiscoverySourceID == src.ID {
			continue
		}
		if err := q.SetAccountDiscovered(ctx, store.SetAccountDiscoveredParams{
			ID: a.ID, SourceID: &src.ID, Status: status, Name: a.Name, ConnectionID: &src.ConnectionID,
		}); err != nil {
			return res, err
		}
	}

	mine, err := q.SourceAccounts(ctx, &src.ID)
	if err != nil {
		return res, err
	}
	for _, a := range mine {
		if slices.Contains(ids, a.ExternalID) {
			continue
		}
		switch a.Status {
		case hierarchy.StatusPending:
			if _, err := q.DeleteAccount(ctx, a.ID); err != nil {
				return res, err
			}
			res.Dropped++
		case hierarchy.StatusRemovedFromOrg, hierarchy.StatusDisabled:
		default:
			if _, err := q.SetAccountStatus(ctx, store.SetAccountStatusParams{ID: a.ID, Status: hierarchy.StatusRemovedFromOrg}); err != nil {
				return res, err
			}
			res.Removed++
		}
	}
	return res, nil
}

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return hierarchy.ErrNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == "23505" || pg.Code == "23503") {
		return fmt.Errorf("%w: %s", hierarchy.ErrConflict, pg.Message)
	}
	return err
}
