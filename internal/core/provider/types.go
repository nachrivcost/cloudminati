package provider

import (
	"net/netip"
	"time"
)

// Descriptor declares what a provider inventories. The core and the UI rely only on it.
type Descriptor struct {
	// ID is the provider's stable identifier, lowercase letters and digits (e.g. "aws").
	ID string
	// Name is shown in the UI (e.g. "Amazon Web Services").
	Name string
	// ResourceTypes lists every native type the provider collects.
	ResourceTypes []ResourceType
	// NormalizedTypes registers normalized types beyond the built-in catalog.
	NormalizedTypes []NormalizedType
	// EventMappings maps audit event names to the resources and changes they affect.
	EventMappings []EventMapping
}

// ResourceType describes one native resource type.
type ResourceType struct {
	// ProviderType is "<provider id>.<service>.<kind>", e.g. "aws.ec2.instance".
	ProviderType string
	// NormalizedType is a built-in or registered normalized type id, e.g. "vm".
	NormalizedType string
	Placement      Placement
	// TrackedFields are the fields hashed to detect changes.
	TrackedFields []string
	// FieldChangeKinds classifies a change in a tracked field; unlisted fields are ChangeOther.
	FieldChangeKinds map[string]ChangeKind
	// Reconstruction rebuilds resources created and deleted between two syncs.
	// Exactly one of Reconstruction and NoReconstructionReason must be set.
	Reconstruction         *Reconstruction
	NoReconstructionReason string
}

// Placement tells whether a resource type lives in a region or is global to the account.
type Placement string

// Placements.
const (
	PlacementRegional Placement = "regional"
	PlacementGlobal   Placement = "global"
)

// ChangeKind classifies a change event.
type ChangeKind string

// Change kinds, as stored in change_events.change_kind.
const (
	ChangeCreate  ChangeKind = "create"
	ChangeDelete  ChangeKind = "delete"
	ChangeRename  ChangeKind = "rename"
	ChangeTags    ChangeKind = "tags"
	ChangeState   ChangeKind = "state"
	ChangeSize    ChangeKind = "size"
	ChangeVersion ChangeKind = "version"
	ChangeNetwork ChangeKind = "network"
	ChangeOther   ChangeKind = "other"
)

// ChangeKinds lists every valid change kind.
var ChangeKinds = []ChangeKind{ChangeCreate, ChangeDelete, ChangeRename, ChangeTags, ChangeState, ChangeSize, ChangeVersion, ChangeNetwork, ChangeOther}

// Reconstruction declares the audit events that create and delete a resource type.
type Reconstruction struct {
	CreateEvents []string
	DeleteEvents []string
	// Extract returns the partial resources a create or delete event describes; one event can
	// create or delete several (RunInstances, TerminateInstances).
	Extract func(AuditEvent) ([]Resource, error)
}

// NormalizedType is a cross-provider resource category.
type NormalizedType struct {
	ID      string
	LabelES string
}

// EventMapping links an audit event to a resource type and the change kinds it can explain.
type EventMapping struct {
	EventName    string
	ProviderType string
	ChangeKinds  []ChangeKind
}

// Account is one cloud account or project to collect from.
type Account struct {
	// ExternalID is the provider's id: AWS account id, GCP project id.
	ExternalID string
	Name       string
	// Params holds provider-specific, non-secret settings (e.g. role ARN, external id).
	Params map[string]string
	// Credential is the decrypted credential of the connection, if any. Never log it.
	Credential []byte
}

// Scope is a unit of collection: a region (or Global) times a collector, e.g. "eu-west-1/ec2.instances".
type Scope struct {
	Region    string
	Collector string
}

// Global is the Region of scopes that are not regional.
const Global = "global"

func (s Scope) String() string { return s.Region + "/" + s.Collector }

// AccessReport is the result of ValidateAccess, shown when an account is linked.
type AccessReport struct {
	// Identity is the principal the instance acts as in the account.
	Identity string
	Services []ServiceCheck
}

// OK reports whether every service check passed.
func (r AccessReport) OK() bool {
	for _, s := range r.Services {
		if !s.OK {
			return false
		}
	}
	return len(r.Services) > 0
}

// ServiceCheck is one read attempted on a service.
type ServiceCheck struct {
	Service string
	OK      bool
	Error   string
}

// Resource is a collected resource, already normalized by the provider.
type Resource struct {
	ProviderType  string
	NativeID      string
	ARNOrSelfLink string
	Name          string
	// Region is the scope region, or Global for global types. A global scope may emit regional
	// types (an aggregated list); each then carries its own region.
	Region     string
	State      string
	Version    *Version
	IPs        []IP
	FQDNs      []string
	Tags       map[string]string
	Attributes map[string]any
	// CreatedAt is the creation time reported by the provider, if any.
	CreatedAt *time.Time
	// Certificate is the DER of the end-entity certificate of a "certificate" resource. The core
	// analyses it, adds its fields to Attributes and records it by fingerprint.
	Certificate []byte
	// Crypto is the cryptography of the resource, normalized with internal/cryptoinv: the key of a
	// "crypto_key" resource or the TLS settings of each listener or proxy. The core stores it
	// apart for searches and the CBOM.
	Crypto []Crypto
}

// Crypto kinds.
const (
	CryptoKey = "key"
	CryptoTLS = "tls"
)

// Crypto is one key or one TLS listener or proxy of a resource.
type Crypto struct {
	Kind string
	// Name is the key id, or the listener or proxy ("HTTPS:443", a proxy name).
	Name string
	// Key: family, size in bits, curve, parameter set of post-quantum algorithms ("65" in
	// ML-DSA-65), usage and who manages it, all as internal/cryptoinv names them.
	Algorithm, Curve, Parameter, Usage, ManagedBy string
	Bits                                          int
	// TLS: policy, accepted versions ("1.2"), IANA suite names and whether it offers a hybrid
	// post-quantum key exchange.
	Policy    string
	Protocols []string
	Ciphers   []string
	PQ        bool
}

// AttrTLSUnavailable is set in Resource.Attributes, with the reason, when the provider could not
// read the TLS settings (a role without those permissions). The core then keeps the stored
// "tls" attribute and TLS rows.
const AttrTLSUnavailable = "tls_unavailable"

// AttrTagsUnavailable is set in Resource.Attributes, with the reason, when the provider could not
// read the tags (e.g. a bucket policy denies it). The core then keeps the stored tags.
const AttrTagsUnavailable = "tags_unavailable"

// Version is a product version with its ecosystem and precision.
type Version struct {
	Product   string
	Raw       string
	Ecosystem string
	// Precision is the number of known components: "python3.12" has precision 2.
	Precision int
	// Norm is the numeric components compared by managed services and runtimes ([3 12]).
	Norm []int
}

// IP is an address of a resource.
type IP struct {
	Addr netip.Addr
	Kind IPKind
}

// IPKind tells public from private addresses.
type IPKind string

// IP kinds.
const (
	IPPublic  IPKind = "public"
	IPPrivate IPKind = "private"
)

// AuditCursor marks how far a source (e.g. "cloudtrail:eu-west-1") has been read for an account.
type AuditCursor struct {
	AccountExternalID string
	Source            string
	Time              time.Time
	Token             string
}

// AuditEvent is a normalized audit log entry.
type AuditEvent struct {
	EventID           string
	AccountExternalID string
	OccurredAt        time.Time
	EventName         string
	// Region is where the event happened, or empty if the provider does not say. It narrows the
	// match when ResourceRefs holds names, which are only unique per region.
	Region string
	// ResourceRefs are the native ids, ARNs or names of the affected resources.
	ResourceRefs []string
	Author       Author
	// Raw is the original event, for extractors and troubleshooting.
	Raw []byte
}

// Author is who made a change.
type Author struct {
	Type AuthorType
	ID   string
	// Role and Session are set for assumed roles and impersonation.
	Role    string
	Session string
	// RawType is the provider's original identity type, always kept.
	RawType       string
	UnknownReason UnknownReason
}

// AuthorType is the normalized author type.
type AuthorType string

// Author types.
const (
	AuthorPerson          AuthorType = "person"
	AuthorMachine         AuthorType = "machine"
	AuthorProviderService AuthorType = "provider_service"
	AuthorUnknown         AuthorType = "unknown"
)

// UnknownReason explains an unknown author.
type UnknownReason string

// Unknown reasons. Providers report provider_unknown and audit_unavailable; the core adds the rest.
const (
	UnknownProviderUnknown  UnknownReason = "provider_unknown"
	UnknownAuditUnavailable UnknownReason = "audit_unavailable"
	UnknownAuditOutOfWindow UnknownReason = "audit_out_of_window"
	UnknownNoMatchingEvent  UnknownReason = "no_matching_event"
)

// DiscoverySource is an organization or folder to discover accounts from.
type DiscoverySource struct {
	Kind       string
	ExternalID string
	Account    Account
}

// DiscoveredAccount is an account found by Discover.
type DiscoveredAccount struct {
	ExternalID string
	Name       string
	Params     map[string]string
}

// RegistryAccess is how to pull from a registry of an account.
type RegistryAccess struct {
	AccountExternalID string
	Username          string
	Password          []byte
}

// ProductAlias translates a provider's product and version naming.
type ProductAlias struct {
	// Match is the provider's name, e.g. "aurora-mysql" or "python3.12".
	Match     string
	Product   string
	Ecosystem string
}
