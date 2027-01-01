package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// applier writes one scope inside its transaction.
type applier struct {
	q        *store.Queries
	registry *provider.Registry
	account  store.CloudAccount
	scope    provider.Scope
	now      time.Time
	// baseline is the first successful collection of the scope: its resources were already there
	// and their create events are not attributed.
	baseline bool
}

func (a *applier) apply(ctx context.Context, emitted []provider.Resource, res *ScopeResult) error {
	stored, err := a.q.ScopeResources(ctx, store.ScopeResourcesParams{AccountID: a.account.ID, ScopeRegion: a.scope.Region, Collector: a.scope.Collector})
	if err != nil {
		return err
	}
	existing := make(map[string]store.ScopeResourcesRow, len(stored))
	for _, r := range stored {
		existing[key(r.ProviderType, r.NativeID)] = r
	}
	seen := map[string]bool{}
	for _, r := range emitted {
		rt, ok := a.registry.ResourceType(r.ProviderType)
		if !ok {
			return invalid("emitted undeclared type %q", r.ProviderType)
		}
		if r.NativeID == "" {
			return invalid("emitted a %s without NativeID", r.ProviderType)
		}
		k := key(r.ProviderType, r.NativeID)
		if seen[k] {
			continue
		}
		seen[k] = true
		cert, err := certificate(&r)
		if err != nil {
			return err
		}
		if err := checkCrypto(r); err != nil {
			return err
		}
		if old, ok := existing[k]; ok {
			changed, err := a.update(ctx, old, r, rt, cert)
			if err != nil {
				return err
			}
			if changed {
				res.Updated++
			}
			continue
		}
		if err := a.create(ctx, r, rt, cert); err != nil {
			return err
		}
		res.Created++
	}
	// Only a scope collected without error reaches here, so missing means deleted.
	for k, old := range existing {
		if seen[k] {
			continue
		}
		if err := a.delete(ctx, old.ID); err != nil {
			return err
		}
		res.Deleted++
	}
	return nil
}

// region is where a resource lives. A regional scope fixes it; a global scope can hold regional
// resources (GCP aggregated lists), which then carry their own region.
func region(r provider.Resource, s provider.Scope, rt provider.ResourceType) (string, error) {
	switch {
	case s.Region != provider.Global:
		return s.Region, nil
	case rt.Placement == provider.PlacementGlobal:
		return provider.Global, nil
	case r.Region == "" || r.Region == provider.Global:
		return "", invalid("regional %s %s from a global scope has no region", r.ProviderType, r.NativeID)
	}
	return r.Region, nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// certificate analyses the certificate of a certificate resource and adds its fields to the
// attributes, so they are hashed and their changes recorded.
func certificate(r *provider.Resource) (*certs.Info, error) {
	if len(r.Certificate) == 0 {
		return nil, nil
	}
	in, err := certs.Parse(r.Certificate)
	if err != nil {
		return nil, invalid("%s %s: %v", r.ProviderType, r.NativeID, err)
	}
	attrs := make(map[string]any, len(r.Attributes)+12)
	for k, v := range r.Attributes {
		attrs[k] = v
	}
	for k, v := range in.Attributes() {
		attrs[k] = v
	}
	r.Attributes = attrs
	return &in, nil
}

// checkCrypto rejects crypto data the core cannot store or search.
func checkCrypto(r provider.Resource) error {
	for _, c := range r.Crypto {
		if c.Name == "" {
			return invalid("%s %s: crypto entry without name", r.ProviderType, r.NativeID)
		}
		switch c.Kind {
		case provider.CryptoKey:
			if !slices.Contains(cryptoinv.Families, c.Algorithm) {
				return invalid("%s %s: unknown key algorithm %q", r.ProviderType, r.NativeID, c.Algorithm)
			}
		case provider.CryptoTLS:
			for _, p := range c.Protocols {
				if cryptoinv.Protocol(p) == "" {
					return invalid("%s %s: unknown protocol version %q", r.ProviderType, r.NativeID, p)
				}
			}
		default:
			return invalid("%s %s: unknown crypto kind %q", r.ProviderType, r.NativeID, c.Kind)
		}
	}
	return nil
}

// writeCrypto replaces the crypto rows of a resource; keepTLS leaves the stored TLS rows alone
// (provider.AttrTLSUnavailable).
func (a *applier) writeCrypto(ctx context.Context, resourceID int64, cs []provider.Crypto, replace, keepTLS bool) error {
	if replace {
		var err error
		if keepTLS {
			err = a.q.DeleteResourceCryptoKind(ctx, store.DeleteResourceCryptoKindParams{ResourceID: resourceID, Kind: provider.CryptoKey})
		} else {
			err = a.q.DeleteResourceCrypto(ctx, resourceID)
		}
		if err != nil {
			return err
		}
	}
	for _, c := range cs {
		if keepTLS && c.Kind == provider.CryptoTLS {
			continue
		}
		p := store.InsertResourceCryptoParams{
			ResourceID: resourceID, Kind: c.Kind, Name: c.Name, Algorithm: nullable(c.Algorithm), KeyBits: keyBits(c.Bits),
			KeyCurve: nullable(c.Curve), Parameter: nullable(c.Parameter), Usage: nullable(c.Usage), ManagedBy: nullable(c.ManagedBy),
			Policy: nullable(c.Policy), Protocols: cryptoinv.SortProtocols(c.Protocols), Ciphers: cryptoinv.Ciphers(c.Ciphers),
		}
		if p.Protocols == nil {
			p.Protocols = []string{}
		}
		switch c.Kind {
		case provider.CryptoKey:
			if v, ok := cryptoinv.QuantumVulnerable(c.Algorithm); ok {
				p.QuantumVulnerable = pgtype.Bool{Bool: v, Valid: true}
			}
		case provider.CryptoTLS:
			p.PqKeyExchange = pgtype.Bool{Bool: c.PQ, Valid: true}
		}
		if err := a.q.InsertResourceCrypto(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// keepStoredTLS puts the stored "tls" attribute back on a resource whose TLS settings the provider
// could not read, so it is neither lost nor recorded as a change.
func keepStoredTLS(r provider.Resource, stored store.Resource) (provider.Resource, error) {
	var old map[string]any
	if err := json.Unmarshal(stored.Attributes, &old); err != nil {
		return r, err
	}
	attrs := make(map[string]any, len(r.Attributes)+1)
	for k, v := range r.Attributes {
		attrs[k] = v
	}
	if v, ok := old[attrTLS]; ok {
		attrs[attrTLS] = v
	} else {
		delete(attrs, attrTLS)
	}
	r.Attributes = attrs
	return r, nil
}

// attrTLS is the tracked attribute with the TLS settings of load balancers and CDNs.
const attrTLS = "tls"

func (a *applier) writeCertificate(ctx context.Context, resourceID int64, in *certs.Info) error {
	if in == nil {
		return nil
	}
	bits := keyBits(in.KeyBits)
	id, err := a.q.UpsertCertificate(ctx, store.UpsertCertificateParams{
		Sha256: in.SHA256, Subject: in.Subject, Issuer: in.Issuer, Serial: in.Serial, Sans: in.SANs, NotBefore: in.NotBefore,
		NotAfter: in.NotAfter, KeyAlgorithm: in.KeyAlgorithm, KeyBits: bits, KeyCurve: nullable(in.KeyCurve),
		SignatureAlgorithm: in.SignatureAlgorithm, SelfSigned: in.SelfSigned, Now: a.now,
	})
	if err != nil {
		return err
	}
	return a.q.UpsertResourceCertificateLocation(ctx, store.UpsertResourceCertificateLocationParams{
		CertificateID: &id, ResourceID: &resourceID, NotAfter: &in.NotAfter, KeyAlgorithm: &in.KeyAlgorithm, KeyBits: bits, Now: a.now,
	})
}

func keyBits(n int) *int32 {
	if n <= 0 {
		return nil
	}
	b := int32(n) //nolint:gosec // key sizes are small
	return &b
}

func (a *applier) create(ctx context.Context, r provider.Resource, rt provider.ResourceType, cert *certs.Info) error {
	snap, attrs, err := fromEmitted(r)
	if err != nil {
		return invalid("%s %s: attributes: %v", r.ProviderType, r.NativeID, err)
	}
	if _, unavailable := snap.attrs[provider.AttrTagsUnavailable]; unavailable {
		snap.tags = map[string]string{}
	}
	reg, err := region(r, a.scope, rt)
	if err != nil {
		return err
	}
	p := store.InsertResourceParams{
		AccountID: a.account.ID, Provider: a.account.Provider, ProviderType: r.ProviderType, NormalizedType: rt.NormalizedType,
		NativeID: r.NativeID, ArnOrSelfLink: r.ARNOrSelfLink, Name: r.Name, Region: reg, ScopeRegion: a.scope.Region, Collector: a.scope.Collector,
		State: r.State, Tags: encode(snap.tags), Attributes: attrs, ContentHash: snap.hash(rt.TrackedFields), Now: a.now,
		CreatedAtProvider: r.CreatedAt,
	}
	if v := r.Version; v != nil {
		p.VersionProduct, p.VersionRaw, p.VersionEcosystem, p.VersionPrecision, p.VersionNorm = versionColumns(v)
	}
	id, err := a.q.InsertResource(ctx, p)
	if err != nil {
		return err
	}
	for _, ip := range snap.ips {
		if err := a.q.InsertIP(ctx, store.InsertIPParams{ResourceID: id, AccountID: a.account.ID, Ip: netip.MustParseAddr(ip.IP), Kind: ip.Kind, Now: a.now}); err != nil {
			return err
		}
	}
	for _, f := range snap.fqdns {
		if err := a.q.InsertFQDN(ctx, store.InsertFQDNParams{ResourceID: id, AccountID: a.account.ID, Fqdn: f, Now: a.now}); err != nil {
			return err
		}
	}
	if err := a.writeTags(ctx, id, snap.tags); err != nil {
		return err
	}
	if err := a.writeCertificate(ctx, id, cert); err != nil {
		return err
	}
	_, keepTLS := r.Attributes[provider.AttrTLSUnavailable]
	if err := a.writeCrypto(ctx, id, r.Crypto, false, keepTLS); err != nil {
		return err
	}
	return a.event(ctx, id, provider.ChangeCreate, nil, nil, encode(map[string]string{"name": r.Name}))
}

func (a *applier) update(ctx context.Context, old store.ScopeResourcesRow, r provider.Resource, rt provider.ResourceType, cert *certs.Info) (bool, error) {
	var stored *store.Resource
	_, keepTLS := r.Attributes[provider.AttrTLSUnavailable]
	if keepTLS {
		row, err := a.q.GetResource(ctx, old.ID)
		if err != nil {
			return false, err
		}
		stored = &row
		if r, err = keepStoredTLS(r, row); err != nil {
			return false, err
		}
	}
	snap, attrs, err := fromEmitted(r)
	if err != nil {
		return false, invalid("%s %s: attributes: %v", r.ProviderType, r.NativeID, err)
	}
	_, tagsUnavailable := snap.attrs[provider.AttrTagsUnavailable]
	if tagsUnavailable {
		// The provider could not read the tags: keep the stored ones (provider.AttrTagsUnavailable).
		if stored == nil {
			row, err := a.q.GetResource(ctx, old.ID)
			if err != nil {
				return false, err
			}
			stored = &row
		}
		if err := json.Unmarshal(stored.Tags, &snap.tags); err != nil {
			return false, err
		}
	}
	h := snap.hash(rt.TrackedFields)
	if bytes.Equal(h, old.ContentHash) {
		return false, nil
	}
	if stored == nil {
		row, err := a.q.GetResource(ctx, old.ID)
		if err != nil {
			return false, err
		}
		stored = &row
	}
	openIPs, err := a.q.OpenIPs(ctx, old.ID)
	if err != nil {
		return false, err
	}
	openFQDNs, err := a.q.OpenFQDNs(ctx, old.ID)
	if err != nil {
		return false, err
	}
	prev, err := fromStored(*stored, openIPs, openFQDNs)
	if err != nil {
		return false, err
	}

	changes := diff(prev, snap, rt)
	if _, unread := prev.attrs[provider.AttrTLSUnavailable]; unread && !keepTLS && prev.attrs[attrTLS] == nil {
		// The first TLS settings read after a denial are not a change of the resource.
		changes = slices.DeleteFunc(changes, func(c change) bool { return c.field == attrTLS })
	}
	// A new hash without changes (e.g. a version normalized differently) is not a change.
	p := store.UpdateResourceParams{
		ID: old.ID, ArnOrSelfLink: r.ARNOrSelfLink, Name: r.Name, State: r.State, Tags: encode(snap.tags),
		Attributes: attrs, ContentHash: h, Now: a.now, CreatedAtProvider: r.CreatedAt, Changed: len(changes) > 0,
	}
	if v := r.Version; v != nil {
		p.VersionProduct, p.VersionRaw, p.VersionEcosystem, p.VersionPrecision, p.VersionNorm = versionColumns(v)
	}
	if err := a.q.UpdateResource(ctx, p); err != nil {
		return false, err
	}
	if err := a.syncIPs(ctx, old.ID, openIPs, snap.ips); err != nil {
		return false, err
	}
	if err := a.syncFQDNs(ctx, old.ID, openFQDNs, snap.fqdns); err != nil {
		return false, err
	}
	if err := a.q.DeleteResourceTags(ctx, old.ID); err != nil {
		return false, err
	}
	if err := a.writeTags(ctx, old.ID, snap.tags); err != nil {
		return false, err
	}
	if err := a.writeCertificate(ctx, old.ID, cert); err != nil {
		return false, err
	}
	if err := a.writeCrypto(ctx, old.ID, r.Crypto, true, keepTLS); err != nil {
		return false, err
	}
	for _, c := range changes {
		f := c.field
		if err := a.event(ctx, old.ID, c.kind, &f, c.old, c.new); err != nil {
			return false, err
		}
	}
	return true, nil
}

// syncIPs closes the periods of addresses that left and opens periods for new ones.
func (a *applier) syncIPs(ctx context.Context, resourceID int64, open []store.OpenIPsRow, cur []ipValue) error {
	want := map[string]string{}
	for _, ip := range cur {
		want[ip.IP] = ip.Kind
	}
	have := map[string]bool{}
	for _, o := range open {
		s := o.Ip.String()
		if k, ok := want[s]; ok && k == o.Kind {
			have[s] = true
			continue
		}
		if err := a.q.CloseIP(ctx, store.CloseIPParams{ID: o.ID, Now: a.now}); err != nil {
			return err
		}
	}
	for _, ip := range cur {
		if have[ip.IP] {
			continue
		}
		if err := a.q.InsertIP(ctx, store.InsertIPParams{ResourceID: resourceID, AccountID: a.account.ID, Ip: netip.MustParseAddr(ip.IP), Kind: ip.Kind, Now: a.now}); err != nil {
			return err
		}
	}
	return nil
}

func (a *applier) syncFQDNs(ctx context.Context, resourceID int64, open []store.OpenFQDNsRow, cur []string) error {
	want := map[string]bool{}
	for _, f := range cur {
		want[f] = true
	}
	have := map[string]bool{}
	for _, o := range open {
		if want[o.Fqdn] {
			have[o.Fqdn] = true
			continue
		}
		if err := a.q.CloseFQDN(ctx, store.CloseFQDNParams{ID: o.ID, Now: a.now}); err != nil {
			return err
		}
	}
	for _, f := range cur {
		if have[f] {
			continue
		}
		if err := a.q.InsertFQDN(ctx, store.InsertFQDNParams{ResourceID: resourceID, AccountID: a.account.ID, Fqdn: f, Now: a.now}); err != nil {
			return err
		}
	}
	return nil
}

func (a *applier) writeTags(ctx context.Context, resourceID int64, tags map[string]string) error {
	if len(tags) == 0 {
		return nil
	}
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	values := make([]string, len(keys))
	for i, k := range keys {
		values[i] = tags[k]
	}
	return a.q.InsertResourceTags(ctx, store.InsertResourceTagsParams{ResourceID: resourceID, AccountID: a.account.ID, Keys: keys, TagValues: values})
}

func (a *applier) delete(ctx context.Context, id int64) error {
	if err := a.q.MarkResourceDeleted(ctx, store.MarkResourceDeletedParams{ID: id, Now: a.now}); err != nil {
		return err
	}
	if err := a.q.CloseResourceIPs(ctx, store.CloseResourceIPsParams{ResourceID: id, Now: a.now}); err != nil {
		return err
	}
	if err := a.q.CloseResourceFQDNs(ctx, store.CloseResourceFQDNsParams{ResourceID: id, Now: a.now}); err != nil {
		return err
	}
	if err := a.q.DeleteResourceTags(ctx, id); err != nil {
		return err
	}
	if err := a.q.DeleteResourceCertificateLocation(ctx, &id); err != nil {
		return err
	}
	if err := a.q.DeleteResourceCrypto(ctx, id); err != nil {
		return err
	}
	return a.event(ctx, id, provider.ChangeDelete, nil, nil, nil)
}

func (a *applier) event(ctx context.Context, resourceID int64, kind provider.ChangeKind, field *string, old, cur []byte) error {
	attribution := "pending"
	if a.baseline && kind == provider.ChangeCreate {
		attribution = "none"
	}
	return a.q.InsertChangeEvent(ctx, store.InsertChangeEventParams{
		ResourceID: resourceID, AccountID: a.account.ID, Now: a.now, ChangeKind: string(kind), Field: field, OldValue: old, NewValue: cur,
		Attribution: attribution,
	})
}

func versionColumns(v *provider.Version) (product, raw, ecosystem *string, precision *int32, norm []int32) {
	prec := int32(v.Precision) //nolint:gosec // precision is a small component count
	for _, n := range v.Norm {
		norm = append(norm, int32(n)) //nolint:gosec // version components are small
	}
	return nullable(v.Product), &v.Raw, nullable(v.Ecosystem), &prec, norm
}
