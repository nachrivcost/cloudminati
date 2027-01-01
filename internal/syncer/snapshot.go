package syncer

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/netip"
	"sort"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/storable"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// Fields of the resource itself; any other tracked field is a key of attributes.
const (
	fieldName    = "name"
	fieldState   = "state"
	fieldTags    = "tags"
	fieldIPs     = "ips"
	fieldFQDNs   = "fqdns"
	fieldVersion = "version"
)

// ipValue is how an IP is stored in events and hashed.
type ipValue struct {
	IP   string `json:"ip"`
	Kind string `json:"kind"`
}

// snapshot is a resource in the form that is hashed and compared, whatever its origin.
type snapshot struct {
	name    string
	state   string
	tags    map[string]string
	attrs   map[string]any
	version *string
	ips     []ipValue
	fqdns   []string
	// versionMeta is the product, ecosystem and components of an emitted version.
	versionMeta string
	// cryptoMeta is the emitted crypto data: not a tracked field, but it rewrites the row and its
	// crypto rows when it changes.
	cryptoMeta []byte
}

// normalizeAttrs round-trips attributes through JSON so emitted values compare equal to stored ones.
func normalizeAttrs(a map[string]any) (map[string]any, []byte, error) {
	if a == nil {
		a = map[string]any{}
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return nil, nil, err
	}
	raw = storable.JSON(raw)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, nil, err
	}
	return out, raw, nil
}

func sortedIPs(ips []provider.IP) []ipValue {
	out := make([]ipValue, 0, len(ips))
	seen := map[netip.Addr]bool{}
	for _, ip := range ips {
		if seen[ip.Addr] {
			continue
		}
		seen[ip.Addr] = true
		out = append(out, ipValue{IP: ip.Addr.String(), Kind: string(ip.Kind)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

func sortedFQDNs(fs []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range fs {
		if f != "" && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// maxFQDN is the longest name DNS allows (RFC 1035).
const maxFQDN = 253

// clean makes the strings of an emitted resource storable; normalizeAttrs does it for its attributes.
func clean(r provider.Resource) provider.Resource {
	for _, s := range []*string{&r.NativeID, &r.ARNOrSelfLink, &r.Name, &r.State, &r.Region} {
		*s = storable.Text(*s)
	}
	if r.Tags != nil {
		tags := make(map[string]string, len(r.Tags))
		for k, v := range r.Tags {
			tags[storable.Text(k)] = storable.Text(v)
		}
		r.Tags = tags
	}
	fqdns := make([]string, 0, len(r.FQDNs))
	for _, f := range r.FQDNs {
		if f = storable.Text(f); len(f) <= maxFQDN {
			fqdns = append(fqdns, f)
		}
	}
	r.FQDNs = fqdns
	if r.Version != nil {
		v := *r.Version
		v.Raw, v.Product = storable.Clip(v.Raw, 256), storable.Clip(v.Product, 256)
		r.Version = &v
	}
	return r
}

func fromEmitted(r provider.Resource) (snapshot, []byte, error) {
	attrs, raw, err := normalizeAttrs(r.Attributes)
	if err != nil {
		return snapshot{}, nil, err
	}
	s := snapshot{name: r.Name, state: r.State, tags: r.Tags, attrs: attrs, ips: sortedIPs(r.IPs), fqdns: sortedFQDNs(r.FQDNs)}
	if s.tags == nil {
		s.tags = map[string]string{}
	}
	if v := r.Version; v != nil {
		s.version = &v.Raw
		s.versionMeta = fmt.Sprint(v.Product, "|", v.Ecosystem, "|", v.Norm)
	}
	if len(r.Crypto) > 0 {
		s.cryptoMeta = encode(r.Crypto)
	}
	return s, raw, nil
}

func fromStored(r store.Resource, ips []store.OpenIPsRow, fqdns []store.OpenFQDNsRow) (snapshot, error) {
	s := snapshot{name: r.Name, state: r.State, version: r.VersionRaw}
	if err := json.Unmarshal(r.Tags, &s.tags); err != nil {
		return s, err
	}
	if err := json.Unmarshal(r.Attributes, &s.attrs); err != nil {
		return s, err
	}
	for _, ip := range ips {
		s.ips = append(s.ips, ipValue{IP: ip.Ip.String(), Kind: ip.Kind})
	}
	sort.Slice(s.ips, func(i, j int) bool { return s.ips[i].IP < s.ips[j].IP })
	for _, f := range fqdns {
		s.fqdns = append(s.fqdns, f.Fqdn)
	}
	s.fqdns = sortedFQDNs(s.fqdns)
	return s, nil
}

func (s snapshot) value(field string) any {
	switch field {
	case fieldName:
		return s.name
	case fieldState:
		return s.state
	case fieldTags:
		return s.tags
	case fieldIPs:
		if s.ips == nil {
			return []ipValue{}
		}
		return s.ips
	case fieldFQDNs:
		if s.fqdns == nil {
			return []string{}
		}
		return s.fqdns
	case fieldVersion:
		return s.version
	default:
		return s.attrs[field]
	}
}

func encode(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// hash covers the tracked fields only, so untracked attributes never cause writes.
func (s snapshot) hash(tracked []string) []byte {
	fields := append([]string(nil), tracked...)
	sort.Strings(fields)
	h := sha256.New()
	for _, f := range fields {
		h.Write([]byte(f))
		h.Write([]byte{0})
		h.Write(encode(s.value(f)))
		h.Write([]byte{0})
	}
	// The normalized version is not a tracked field, but rewrites the row when it changes.
	h.Write([]byte(s.versionMeta))
	// Resources without crypto data keep the hash they had before it was collected.
	if len(s.cryptoMeta) > 0 {
		h.Write([]byte{0})
		h.Write(s.cryptoMeta)
	}
	// Rewrites the row when the TLS settings become readable or stop being so.
	if _, ok := s.attrs[provider.AttrTLSUnavailable]; ok {
		h.Write([]byte(provider.AttrTLSUnavailable))
	}
	return h.Sum(nil)
}

// change is one differing tracked field.
type change struct {
	field    string
	kind     provider.ChangeKind
	old, new []byte
}

func diff(old, cur snapshot, rt provider.ResourceType) []change {
	var out []change
	fields := append([]string(nil), rt.TrackedFields...)
	sort.Strings(fields)
	for _, f := range fields {
		o, n := encode(old.value(f)), encode(cur.value(f))
		if bytes.Equal(o, n) {
			continue
		}
		kind, ok := rt.FieldChangeKinds[f]
		if !ok {
			kind = provider.ChangeOther
		}
		out = append(out, change{field: f, kind: kind, old: o, new: n})
	}
	return out
}
