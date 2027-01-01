// Package audit reads the providers' audit logs into audit_events, with one cursor per account
// and source, so the changes found by the syncs can be attributed.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/storable"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// Retention is how long audit events wait for correlation before they are purged.
const Retention = 7 * 24 * time.Hour

// readTimeout leaves time in the job to store how far a long read got and to correlate it.
const readTimeout = 8 * time.Minute

// maxRef bounds a reference: an entry of the index on them holds 2.7 kB at most.
const maxRef = 1024

// Read outcomes (cloud_accounts.audit_status).
const (
	StatusOK = "ok"
	// StatusPartial means some sources failed; their cursors did not move.
	StatusPartial = "partial"
	// StatusUnavailable is a denied read: changes get the audit_unavailable reason.
	StatusUnavailable  = "unavailable"
	StatusNotSupported = "not_supported"
	StatusError        = "error"
)

// Service reads audit events.
type Service struct {
	pool        *pgxpool.Pool
	registry    *provider.Registry
	connections *connections.Service
	log         *slog.Logger
	now         func() time.Time
}

// New returns a Service.
func New(pool *pgxpool.Pool, registry *provider.Registry, conns *connections.Service, log *slog.Logger) *Service {
	return &Service{pool: pool, registry: registry, connections: conns, log: log, now: time.Now}
}

// Result is the outcome of one read.
type Result struct {
	Status string
	// Read counts the events emitted, New the ones not stored before (the overlap repeats some).
	Read, New   int
	Error       string
	Correlation Correlation
}

// dbError marks a failure to store an event, which is retried with the job.
type dbError struct{ err error }

func (e dbError) Error() string { return e.err.Error() }
func (e dbError) Unwrap() error { return e.err }

type principal struct {
	Type          provider.AuthorType    `json:"type"`
	ID            string                 `json:"id,omitempty"`
	Role          string                 `json:"role,omitempty"`
	Session       string                 `json:"session,omitempty"`
	RawType       string                 `json:"raw_type"`
	UnknownReason provider.UnknownReason `json:"unknown_reason,omitempty"`
}

// Run reads the new audit events of an account. Provider failures are recorded in the account;
// only database errors are returned.
func (s *Service) Run(ctx context.Context, accountID int64) (Result, error) {
	q := store.New(s.pool)
	acc, err := q.GetAccount(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, nil
	}
	if err != nil {
		return Result{}, err
	}
	if acc.Status != hierarchy.StatusActive {
		return Result{}, nil
	}
	p, ok := s.registry.Provider(acc.Provider)
	if !ok {
		return Result{}, nil
	}
	pa, err := s.connections.Account(ctx, acc)
	if errors.Is(err, connections.ErrNoConnection) {
		return s.record(ctx, q, acc.ID, Result{Status: StatusError, Error: err.Error()})
	}
	if err != nil {
		return Result{}, err
	}
	// An organization trail in S3 replaces LookupEvents for the accounts of its source.
	if tr, err := q.AccountTrail(ctx, acc.ID); err == nil {
		pa.Params[connections.ParamTrailURI], pa.Params[connections.ParamTrailOwner] = tr.TrailUri, tr.TrailAccountID
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Result{}, err
	}
	rows, err := q.AuditCursors(ctx, acc.ID)
	if err != nil {
		return Result{}, err
	}
	cursors := make([]provider.AuditCursor, 0, len(rows))
	for _, r := range rows {
		cursors = append(cursors, provider.AuditCursor{AccountExternalID: acc.ExternalID, Source: r.Source, Time: r.CursorTime, Token: r.CursorToken})
	}

	var res Result
	now := s.now()
	extract := extractors(p.Descriptor())
	rctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	next, ferr := p.FetchAuditEvents(rctx, []provider.Account{pa}, cursors, func(e provider.AuditEvent) error {
		if e.AccountExternalID != acc.ExternalID {
			return nil
		}
		pj, _ := json.Marshal(principal{
			Type: e.Author.Type, ID: e.Author.ID, Role: e.Author.Role, Session: e.Author.Session,
			RawType: e.Author.RawType, UnknownReason: e.Author.UnknownReason,
		})
		var raw []byte
		if json.Valid(e.Raw) {
			raw = storable.JSON(e.Raw)
		}
		pj = storable.JSON(pj)
		refs := slices.DeleteFunc(withExtracted(e, extract[e.EventName]), func(r string) bool { return len(r) > maxRef })
		for i := range refs {
			refs[i] = strings.ReplaceAll(strings.ToValidUTF8(refs[i], ""), "\x00", "")
		}
		n, err := q.InsertAuditEvent(ctx, store.InsertAuditEventParams{
			AccountID: acc.ID, Provider: acc.Provider, EventID: e.EventID, OccurredAt: e.OccurredAt,
			EventName: e.EventName, Region: e.Region, ResourceRefs: refs, Principal: pj, Raw: raw, Now: now,
		})
		if storable.Refused(err) {
			s.log.Warn("audit event refused by the database", "account_id", acc.ID, "event", e.EventID, "err", err)
			return nil
		}
		if err != nil {
			return dbError{err}
		}
		res.Read++
		res.New += int(n)
		return nil
	})
	var de dbError
	if errors.As(ferr, &de) {
		return res, de.err
	}
	if ferr != nil && ctx.Err() != nil {
		return res, ctx.Err()
	}
	// readTo is the time every source that answered has been read to.
	readTo := now
	for _, c := range next {
		if c.AccountExternalID != acc.ExternalID {
			continue
		}
		if c.Time.Before(readTo) {
			readTo = c.Time
		}
		if err := q.UpsertAuditCursor(ctx, store.UpsertAuditCursorParams{
			AccountID: acc.ID, Source: c.Source, CursorTime: c.Time, CursorToken: c.Token, Now: now,
		}); err != nil {
			return res, err
		}
	}
	switch {
	case errors.Is(ferr, provider.ErrNotSupported):
		res.Status = StatusNotSupported
	case ferr == nil:
		res.Status = StatusOK
	case len(next) > 0:
		res.Status, res.Error = StatusPartial, ferr.Error()
	case errors.Is(ferr, provider.ErrNoAccess):
		res.Status, res.Error = StatusUnavailable, ferr.Error()
	default:
		res.Status, res.Error = StatusError, ferr.Error()
	}
	if res, err = s.record(ctx, q, acc.ID, res); err != nil {
		return res, err
	}
	res.Correlation, err = s.correlate(ctx, q, acc, p.Descriptor(), res.Status, readTo)
	return res, err
}

func (s *Service) record(ctx context.Context, q *store.Queries, accountID int64, res Result) (Result, error) {
	var msg *string
	if res.Error != "" {
		m := res.Error
		if len(m) > 2000 {
			m = strings.ToValidUTF8(m[:2000], "")
		}
		msg = &m
	}
	if res.Status != StatusOK && res.Status != StatusNotSupported {
		s.log.Warn("audit read", "account_id", accountID, "status", res.Status, "err", res.Error)
	}
	return res, q.SetAccountAudit(ctx, store.SetAccountAuditParams{ID: accountID, Status: &res.Status, Error: msg, Now: s.now()})
}

// Purge deletes the audit events older than the retention.
func (s *Service) Purge(ctx context.Context) (int64, error) {
	return store.New(s.pool).PurgeAuditEvents(ctx, s.now().Add(-Retention))
}

// extractors lists, per creation or deletion event, the reconstruction extractors that read it.
func extractors(d provider.Descriptor) map[string][]func(provider.AuditEvent) ([]provider.Resource, error) {
	m := map[string][]func(provider.AuditEvent) ([]provider.Resource, error){}
	for _, rt := range d.ResourceTypes {
		if r := rt.Reconstruction; r != nil && r.Extract != nil {
			for _, n := range slices.Concat(r.CreateEvents, r.DeleteEvents) {
				m[n] = append(m[n], r.Extract)
			}
		}
	}
	return m
}

// withExtracted adds to the event refs the ids its extractors read, for events whose provider
// lists no resources.
func withExtracted(e provider.AuditEvent, extract []func(provider.AuditEvent) ([]provider.Resource, error)) []string {
	refs := slices.Clone(e.ResourceRefs)
	if refs == nil {
		refs = []string{}
	}
	for _, x := range extract {
		rs, err := x(e)
		if err != nil {
			continue
		}
		for _, r := range rs {
			for _, ref := range []string{r.NativeID, r.ARNOrSelfLink, r.Name} {
				if ref != "" && !slices.Contains(refs, ref) {
					refs = append(refs, ref)
				}
			}
		}
	}
	return refs
}
