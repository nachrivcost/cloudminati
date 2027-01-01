package audit

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/store"
)

const (
	// Grace is how long a change waits for its audit event before it is unknown, and how long an
	// audit event waits for its change before it is recorded on its own.
	Grace = 2 * time.Hour
	// Window is how far back the audit log reaches (CloudTrail event history, https://docs.aws.amazon.com/awscloudtrail/latest/APIReference/API_LookupEvents.html).
	Window = 90 * 24 * time.Hour
	// clockSkew tolerates provider timestamps slightly after our detection.
	clockSkew = time.Minute
	// correlateBatch bounds the rows handled per run; the next run takes the rest.
	correlateBatch = 5000
)

// Correlation counts what one pass did.
type Correlation struct {
	Attributed, Unknown, AuditOnly, Reconstructed int
}

// mappings indexes a descriptor's event mappings both ways.
type mappings struct {
	// names[providerType][kind] are the events that can explain that change.
	names map[string]map[provider.ChangeKind][]string
	// kinds[eventName][providerType] are the changes an event can explain.
	kinds map[string]map[string][]provider.ChangeKind
}

func index(d provider.Descriptor) mappings {
	m := mappings{names: map[string]map[provider.ChangeKind][]string{}, kinds: map[string]map[string][]provider.ChangeKind{}}
	for _, em := range d.EventMappings {
		if m.names[em.ProviderType] == nil {
			m.names[em.ProviderType] = map[provider.ChangeKind][]string{}
		}
		for _, k := range em.ChangeKinds {
			m.names[em.ProviderType][k] = append(m.names[em.ProviderType][k], em.EventName)
		}
		if m.kinds[em.EventName] == nil {
			m.kinds[em.EventName] = map[string][]provider.ChangeKind{}
		}
		m.kinds[em.EventName][em.ProviderType] = em.ChangeKinds
	}
	return m
}

// correlate attributes the pending changes of an account to its audit events and records the
// audit events that explain no detected change. A change detected after readTo
// waits for the read to get there, as long as audit events are kept.
func (s *Service) correlate(ctx context.Context, q *store.Queries, acc store.CloudAccount, d provider.Descriptor, auditStatus string, readTo time.Time) (Correlation, error) {
	var out Correlation
	m := index(d)
	now := s.now()
	readable := auditStatus == StatusOK || auditStatus == StatusPartial

	pending, err := q.PendingChanges(ctx, store.PendingChangesParams{AccountID: acc.ID, Lim: correlateBatch})
	if err != nil {
		return out, err
	}
	for _, ch := range pending {
		names := m.names[ch.ProviderType][provider.ChangeKind(ch.ChangeKind)]
		var reason provider.UnknownReason
		switch {
		case !readable:
			reason = provider.UnknownAuditUnavailable
		case ch.WindowFrom.Before(now.Add(-Window)):
			reason = provider.UnknownAuditOutOfWindow
		case len(names) == 0:
			reason = provider.UnknownNoMatchingEvent
		case ch.DetectedAt.After(readTo.Add(clockSkew)) && ch.DetectedAt.After(now.Add(-Retention)):
			continue
		}
		if reason == "" {
			evs, err := q.MatchingAuditEvents(ctx, store.MatchingAuditEventsParams{
				AccountID: acc.ID, Since: ch.WindowFrom.Add(-clockSkew), Until: ch.DetectedAt.Add(clockSkew),
				Names: names, Refs: refs(ch.NativeID, ch.ArnOrSelfLink, nameInID(ch.Name, ch.NativeID, ch.ArnOrSelfLink)), Region: ch.Region,
			})
			if err != nil {
				return out, err
			}
			if len(evs) > 0 {
				// The closest to the detection; the others are recorded on their own later.
				ev := evs[0]
				if err := attribute(ctx, q, ch, "diff+audit", ev.OccurredAt, decode(ev.Principal), "", &ev.EventID); err != nil {
					return out, err
				}
				if err := q.MarkAuditEventsCorrelated(ctx, []int64{ev.ID}); err != nil {
					return out, err
				}
				out.Attributed++
				continue
			}
			if ch.DetectedAt.After(now.Add(-Grace)) {
				continue
			}
			reason = provider.UnknownNoMatchingEvent
		}
		if err := attribute(ctx, q, ch, "diff", ch.OccurredAt, principal{Type: provider.AuthorUnknown}, reason, nil); err != nil {
			return out, err
		}
		out.Unknown++
	}

	events, err := q.UncorrelatedAuditEvents(ctx, store.UncorrelatedAuditEventsParams{AccountID: acc.ID, Before: now.Add(-Grace), Lim: correlateBatch})
	if err != nil {
		return out, err
	}
	n, used, err := s.reconstruct(ctx, q, acc, d, events)
	if err != nil {
		return out, err
	}
	out.Reconstructed = n
	done := make([]int64, 0, len(events))
	for _, ev := range events {
		if used[ev.ID] {
			continue
		}
		done = append(done, ev.ID)
		byType := m.kinds[ev.EventName]
		types := make([]string, 0, len(byType))
		for t, kinds := range byType {
			if auditOnlyKind(kinds) != "" {
				types = append(types, t)
			}
		}
		if len(types) == 0 {
			continue
		}
		slices.Sort(types)
		rs, err := q.ResourcesByRefs(ctx, store.ResourcesByRefsParams{
			AccountID: acc.ID, Types: types, Refs: ev.ResourceRefs, Region: ev.Region,
			SeenBefore: ev.OccurredAt.Add(Grace), At: ev.OccurredAt,
		})
		if err != nil {
			return out, err
		}
		p := decode(ev.Principal)
		for _, r := range rs {
			if err := q.InsertAuditChange(ctx, store.InsertAuditChangeParams{
				ResourceID: r.ID, AccountID: acc.ID, OccurredAt: ev.OccurredAt, Now: now,
				ChangeKind: string(auditOnlyKind(byType[r.ProviderType])), AuthorType: nullable(string(p.Type)),
				AuthorID: nullable(p.ID), AuthorRole: nullable(p.Role), AuthorSession: nullable(p.Session),
				AuthorRawType: nullable(p.RawType), UnknownReason: nullable(string(p.UnknownReason)), AuditEventRef: &ev.EventID,
			}); err != nil {
				return out, err
			}
			out.AuditOnly++
		}
	}
	if len(done) > 0 {
		if err := q.MarkAuditEventsCorrelated(ctx, done); err != nil {
			return out, err
		}
	}
	return out, nil
}

// auditOnlyKind is the change recorded for an event without a detected change. Creations and
// deletions without a diff are ephemeral resources, rebuilt by reconstruction.
func auditOnlyKind(kinds []provider.ChangeKind) provider.ChangeKind {
	for _, k := range kinds {
		if k != provider.ChangeCreate && k != provider.ChangeDelete {
			return k
		}
	}
	return ""
}

func attribute(ctx context.Context, q *store.Queries, ch store.PendingChangesRow, source string, at time.Time, p principal, reason provider.UnknownReason, ref *string) error {
	if p.Type == provider.AuthorUnknown && reason == "" {
		reason = p.UnknownReason
	}
	return q.AttributeChange(ctx, store.AttributeChangeParams{
		ID: ch.ID, OccurredAt: ch.OccurredAt, NewOccurredAt: at, Source: source, AuthorType: nullable(string(p.Type)),
		AuthorID: nullable(p.ID), AuthorRole: nullable(p.Role), AuthorSession: nullable(p.Session),
		AuthorRawType: nullable(p.RawType), UnknownReason: nullable(string(reason)), AuditEventRef: ref,
	})
}

// nameInID is the name if it is part of the identifier, as in EKS or Lambda, and "" if it is only a
// label, as the Name tag of EC2: whoever sets it could give it the id of another resource.
func nameInID(name string, ids ...string) string {
	for _, id := range ids {
		if slices.Contains(strings.FieldsFunc(id, func(r rune) bool { return r == '/' || r == ':' }), name) {
			return name
		}
	}
	return ""
}

func refs(ids ...string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func decode(b []byte) principal {
	var p principal
	if err := json.Unmarshal(b, &p); err != nil || p.Type == "" {
		return principal{Type: provider.AuthorUnknown, UnknownReason: provider.UnknownProviderUnknown}
	}
	return p
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
