// Package provider defines the contract every cloud provider implements.
//
// A provider is a Go package that implements Provider and, optionally, Discoverer,
// RegistryAccessor and ProductCataloger. It is added to the distribution with one line in
// providers/all and must pass the conformance suite in provider/conformance. The core only
// knows this package, never a concrete provider.
//
// Contract version: v0. It may still change.
package provider

import (
	"context"
	"errors"
	"strings"
	"time"
)

// AuditOverlap is how far before its cursor each audit read starts, to catch late deliveries
// (CloudTrail: at most 2.6 min measured).
const AuditOverlap = 15 * time.Minute

// ErrNotSupported is returned by optional capabilities a provider does not offer, such as
// FetchAuditEvents without an audit source (the core then records audit_unavailable).
var ErrNotSupported = errors.New("not supported by this provider")

// ErrThrottled wraps errors caused by the provider's rate limits, so the core retries with
// backoff instead of failing the scope.
var ErrThrottled = errors.New("throttled by the provider")

// ErrNoAccess wraps errors that mean the instance cannot act in the account at all: the role
// cannot be assumed or the credentials are rejected. The core marks the account no_access.
var ErrNoAccess = errors.New("no access to the account")

// Provider is the required part of the contract.
type Provider interface {
	// Descriptor returns the static description of the provider. It must not do I/O.
	Descriptor() Descriptor

	// ValidateAccess checks the identity and one read per service, and reports each one.
	// An error means the check itself could not run; failed reads go in the report.
	ValidateAccess(ctx context.Context, account Account) (AccessReport, error)

	// ListScopes returns the scopes to collect for the account: enabled regions × collectors,
	// plus the global ones.
	ListScopes(ctx context.Context, account Account) ([]Scope, error)

	// Collect emits every resource of one scope, already normalized. A returned error marks
	// the scope as failed, so its resources are not considered deleted.
	Collect(ctx context.Context, account Account, scope Scope, emit func(Resource) error) error

	// FetchAuditEvents emits the audit events after the given cursors for a batch of accounts
	// and returns the new cursors. Each read starts AuditOverlap before its cursor, so events
	// can repeat; the core deduplicates them by EventID. A source without a cursor starts at the
	// account's oldest cursor, or AuditOverlap before now: there is no backfill.
	// On error it still returns the cursors of the sources read completely. It returns
	// ErrNotSupported if the provider has no audit source.
	FetchAuditEvents(ctx context.Context, accounts []Account, cursors []AuditCursor, emit func(AuditEvent) error) ([]AuditCursor, error)
}

// Discoverer lists the accounts of an organization or folder.
type Discoverer interface {
	Discover(ctx context.Context, source DiscoverySource) ([]DiscoveredAccount, error)
}

// RegistryAccessor resolves the account that owns an image and gives pull credentials.
type RegistryAccessor interface {
	RegistryAccess(ctx context.Context, image string, accounts []Account) (RegistryAccess, error)
}

// ProductCataloger translates the provider's product names to catalog products.
type ProductCataloger interface {
	ProductCatalog() []ProductAlias
}

// Registries is implemented by providers whose accounts host image registries: ECR, Artifact
// Registry.
type Registries interface {
	// RegistryOwner says whether host/repository is a registry of the provider and which account
	// owns it.
	RegistryOwner(host, repository string) (accountExternalID string, ok bool)
	// RegistryAccess returns pull credentials with the account's read-only access.
	RegistryAccess(ctx context.Context, a Account, host string) (RegistryAccess, error)
}

// Mailbox is implemented by providers whose accounts can hold agent reports in a bucket of their
// own, read with the account's access.
type Mailbox interface {
	// DefaultMailbox is the bucket an account's agents write to when none is configured.
	DefaultMailbox(a Account) string
	// MailboxObjects lists the reports under MailboxPrefix, up to MaxMailboxObjects: with more it
	// returns those and ErrMailboxFull. ErrNoMailbox means the bucket does not exist or the access
	// does not reach it.
	MailboxObjects(ctx context.Context, a Account, bucket string) ([]MailboxObject, error)
	// MailboxRead returns one report, failing if it is larger than limit bytes.
	MailboxRead(ctx context.Context, a Account, bucket, key string, limit int64) ([]byte, error)
}

// MailboxPrefix is where agents write their reports in the bucket: MailboxPrefix<agent>/report.json.gz.
const MailboxPrefix = "cloudminati/agents/"

// Limits of a mailbox listing: anything in the account may write to its bucket.
const (
	MaxMailboxObjects = 20_000
	// MaxMailboxListed counts every object under the prefix, reports or not.
	MaxMailboxListed = 200_000
)

// ErrMailboxFull means a mailbox holds more objects than Cloudminati lists.
var ErrMailboxFull = errors.New("the agent mailbox has too many objects")

// MailboxAgent returns the agent an object key belongs to, if it is a report.
func MailboxAgent(key string) (string, bool) {
	agent, ok := strings.CutPrefix(key, MailboxPrefix)
	if !ok {
		return "", false
	}
	agent, ok = strings.CutSuffix(agent, "/report.json.gz")
	return agent, ok && agent != "" && len(agent) <= 256 && !strings.Contains(agent, "/")
}

// MailboxObject is one report in a mailbox; ETag changes whenever the agent rewrites it.
type MailboxObject struct {
	Key, ETag string
	Size      int64
}

// ErrNoMailbox means the account has no agent mailbox Cloudminati can read.
var ErrNoMailbox = errors.New("no agent mailbox")

// Workloads is implemented by providers with serverless resources: what software runs in each
// one. It must not do I/O.
type Workloads interface {
	// WorkloadTypes lists the provider types that Workload describes.
	WorkloadTypes() []string
	// Workload describes a stored resource: only ProviderType, Attributes and Version are set.
	Workload(r Resource) Workload
}

// Workload is what runs in a serverless resource: images by digest, or only a runtime. Reason
// explains a runtime-only or uninventoried resource.
type Workload struct {
	Images  []WorkloadImage
	Runtime *Version
	Reason  string
}

// WorkloadImage is one container image; Ref is "registry/repository@sha256:…" and Tag the
// reference it was deployed with, if known.
type WorkloadImage struct {
	Container, Ref, Tag string
}
