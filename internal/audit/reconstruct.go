package audit

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// sameDeletion is how close two deletion events of one id must be to be the same deletion: some
// APIs log a call twice, e.g. Cloud Functions v1 (the call and its operation).
const sameDeletion = 5 * time.Minute

// reconstruct rebuilds the resources that the uncorrelated deletion events name and no sync ever
// saw: created and deleted between two syncs. It returns the events it used.
func (s *Service) reconstruct(ctx context.Context, q *store.Queries, acc store.CloudAccount, d provider.Descriptor, events []store.UncorrelatedAuditEventsRow) (int, map[int64]bool, error) {
	deletes := map[string][]provider.ResourceType{}
	for _, rt := range d.ResourceTypes {
		if r := rt.Reconstruction; r != nil && r.Extract != nil {
			for _, n := range r.DeleteEvents {
				deletes[n] = append(deletes[n], rt)
			}
		}
	}
	var ids []int64
	for _, ev := range events {
		if deletes[ev.EventName] != nil {
			ids = append(ids, ev.ID)
		}
	}
	used := map[int64]bool{}
	rebuilt := map[[2]string]bool{}
	if len(ids) == 0 {
		return 0, used, nil
	}
	rows, err := q.AuditEventsByID(ctx, ids)
	if err != nil {
		return 0, used, err
	}
	n := 0
	for _, row := range rows {
		del := toEvent(acc, row.EventID, row.OccurredAt, row.EventName, row.Region, row.ResourceRefs, row.Raw)
		for _, rt := range deletes[row.EventName] {
			rs, err := rt.Reconstruction.Extract(del)
			if err != nil {
				s.log.WarnContext(ctx, "reconstruction: cannot read deletion event", "account_id", acc.ID, "event", row.EventID, "error", err)
				continue
			}
			for _, r := range rs {
				if r.ProviderType != rt.ProviderType || r.NativeID == "" {
					continue
				}
				r.Region = placeRegion(r.Region, row.Region, rt)
				if key := [2]string{rt.ProviderType, r.NativeID}; rebuilt[key] {
					used[row.ID] = true
					continue
				}
				// Only ids: names repeat (EC2 Name tags, Lambda redeploys).
				seen, err := q.ResourcesByRefs(ctx, store.ResourcesByRefsParams{
					AccountID: acc.ID, Types: []string{rt.ProviderType}, Refs: refs(r.NativeID, r.ARNOrSelfLink), Region: r.Region,
					SeenBefore: row.OccurredAt.Add(Grace), At: row.OccurredAt.Add(-sameDeletion),
				})
				if err != nil {
					return n, used, err
				}
				if len(seen) > 0 {
					continue
				}
				created, cev, err := s.creation(ctx, q, acc, rt, r, row.OccurredAt)
				if errors.Is(err, errOtherType) {
					used[row.ID] = true
					continue
				}
				if err != nil {
					return n, used, err
				}
				if err := s.rebuild(ctx, q, acc, rt, merge(created, r), cev, row.EventID, row.OccurredAt, decode(row.Principal)); err != nil {
					return n, used, err
				}
				used[row.ID] = true
				rebuilt[[2]string{rt.ProviderType, r.NativeID}] = true
				if cev != nil {
					used[cev.ID] = true
				}
				n++
			}
		}
	}
	if len(used) > 0 {
		if err := q.MarkAuditEventsCorrelated(ctx, slices.Collect(maps.Keys(used))); err != nil {
			return n, used, err
		}
	}
	return n, used, nil
}

// errOtherType means the creation of the deleted id made a resource of another type, e.g. a
// Cloud Functions v2 call on a 1st gen function.
var errOtherType = errors.New("created as another type")

// creation finds the event that created r before it was deleted at until, if still kept.
func (s *Service) creation(ctx context.Context, q *store.Queries, acc store.CloudAccount, rt provider.ResourceType, r provider.Resource, until time.Time) (*provider.Resource, *store.ReconstructionCreatesRow, error) {
	rows, err := q.ReconstructionCreates(ctx, store.ReconstructionCreatesParams{
		AccountID: acc.ID, Names: rt.Reconstruction.CreateEvents, Refs: refs(r.NativeID, r.ARNOrSelfLink, r.Name),
		Since: until.Add(-Retention), Until: until,
	})
	if err != nil {
		return nil, nil, err
	}
	for i, row := range rows {
		rs, err := rt.Reconstruction.Extract(toEvent(acc, row.EventID, row.OccurredAt, row.EventName, row.Region, row.ResourceRefs, row.Raw))
		if err != nil {
			s.log.WarnContext(ctx, "reconstruction: cannot read creation event", "account_id", acc.ID, "event", row.EventID, "error", err)
			continue
		}
		for _, c := range rs {
			if c.NativeID != r.NativeID && (c.ARNOrSelfLink == "" || c.ARNOrSelfLink != r.ARNOrSelfLink) {
				continue
			}
			if c.ProviderType != r.ProviderType {
				return nil, nil, errOtherType
			}
			c.Region = placeRegion(c.Region, row.Region, rt)
			return &c, &rows[i], nil
		}
	}
	return nil, nil, nil
}

// merge completes the creation view of a resource with what its deletion event adds.
func merge(created *provider.Resource, deleted provider.Resource) provider.Resource {
	if created == nil {
		return deleted
	}
	r := *created
	r.NativeID = deleted.NativeID
	r.ARNOrSelfLink = first(r.ARNOrSelfLink, deleted.ARNOrSelfLink)
	r.Name = first(r.Name, deleted.Name)
	r.State = first(deleted.State, r.State)
	if r.Version == nil {
		r.Version = deleted.Version
	}
	if len(r.Tags) == 0 {
		r.Tags = deleted.Tags
	}
	for _, ip := range deleted.IPs {
		if !slices.Contains(r.IPs, ip) {
			r.IPs = append(r.IPs, ip)
		}
	}
	for _, f := range deleted.FQDNs {
		if !slices.Contains(r.FQDNs, f) {
			r.FQDNs = append(r.FQDNs, f)
		}
	}
	attrs := maps.Clone(deleted.Attributes)
	if attrs == nil {
		attrs = map[string]any{}
	}
	maps.Copy(attrs, r.Attributes)
	r.Attributes = attrs
	if r.CreatedAt == nil {
		r.CreatedAt = deleted.CreatedAt
	}
	return r
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// placeRegion is the region a rebuilt resource is stored in, as the syncer would store it.
func placeRegion(extracted, event string, rt provider.ResourceType) string {
	switch {
	case rt.Placement == provider.PlacementGlobal:
		return provider.Global
	case extracted != "":
		return extracted
	case event != "":
		return event
	}
	return provider.Global
}

// rebuild stores a deleted, reconstructed resource with its creation (if found) and deletion.
func (s *Service) rebuild(ctx context.Context, q *store.Queries, acc store.CloudAccount, rt provider.ResourceType, r provider.Resource,
	cev *store.ReconstructionCreatesRow, delID string, deletedAt time.Time, delBy principal) error {
	born := deletedAt
	if cev != nil {
		born = cev.OccurredAt
	}
	tags := r.Tags
	if tags == nil {
		tags = map[string]string{}
	}
	tj, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	attrs := r.Attributes
	if attrs == nil {
		attrs = map[string]any{}
	}
	aj, err := json.Marshal(attrs)
	if err != nil {
		return err
	}
	// Deleted resources are never diffed again; the hash only fills the column.
	h := sha256.Sum256(append(tj, aj...))
	p := store.InsertReconstructedResourceParams{
		AccountID: acc.ID, Provider: acc.Provider, ProviderType: r.ProviderType, NormalizedType: rt.NormalizedType,
		NativeID: r.NativeID, ArnOrSelfLink: r.ARNOrSelfLink, Name: r.Name, Region: r.Region, State: r.State,
		Tags: tj, Attributes: aj, ContentHash: h[:], FirstSeenAt: born, CreatedAtProvider: r.CreatedAt, DeletedAt: deletedAt,
	}
	if v := r.Version; v != nil {
		prec := int32(v.Precision) //nolint:gosec // precision is a small component count
		p.VersionProduct, p.VersionRaw, p.VersionEcosystem, p.VersionPrecision = nullable(v.Product), &v.Raw, nullable(v.Ecosystem), &prec
		for _, n := range v.Norm {
			p.VersionNorm = append(p.VersionNorm, int32(n)) //nolint:gosec // version components are small
		}
	}
	id, err := q.InsertReconstructedResource(ctx, p)
	if err != nil {
		return err
	}
	for _, ip := range r.IPs {
		if !ip.Addr.IsValid() {
			continue
		}
		if err := q.InsertClosedIP(ctx, store.InsertClosedIPParams{
			ResourceID: id, AccountID: acc.ID, Ip: ip.Addr, Kind: string(ip.Kind), ValidFrom: born, ValidTo: deletedAt,
		}); err != nil {
			return err
		}
	}
	for _, f := range r.FQDNs {
		if err := q.InsertClosedFQDN(ctx, store.InsertClosedFQDNParams{ResourceID: id, AccountID: acc.ID, Fqdn: f, ValidFrom: born, ValidTo: deletedAt}); err != nil {
			return err
		}
	}
	now := s.now()
	if cev != nil {
		name, _ := json.Marshal(map[string]string{"name": r.Name})
		if err := change(ctx, q, id, acc.ID, provider.ChangeCreate, born, now, name, decode(cev.Principal), cev.EventID); err != nil {
			return err
		}
	}
	return change(ctx, q, id, acc.ID, provider.ChangeDelete, deletedAt, now, nil, delBy, delID)
}

func change(ctx context.Context, q *store.Queries, resourceID, accountID int64, kind provider.ChangeKind, at, now time.Time, value []byte, p principal, ref string) error {
	return q.InsertReconstructedChange(ctx, store.InsertReconstructedChangeParams{
		ResourceID: resourceID, AccountID: accountID, OccurredAt: at, Now: now, ChangeKind: string(kind), NewValue: value,
		AuthorType: nullable(string(p.Type)), AuthorID: nullable(p.ID), AuthorRole: nullable(p.Role), AuthorSession: nullable(p.Session),
		AuthorRawType: nullable(p.RawType), UnknownReason: nullable(string(p.UnknownReason)), AuditEventRef: &ref,
	})
}

func toEvent(acc store.CloudAccount, id string, at time.Time, name, region string, refs []string, raw []byte) provider.AuditEvent {
	return provider.AuditEvent{EventID: id, AccountExternalID: acc.ExternalID, OccurredAt: at, EventName: name, Region: region, ResourceRefs: refs, Raw: raw}
}
