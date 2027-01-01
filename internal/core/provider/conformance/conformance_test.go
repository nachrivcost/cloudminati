package conformance_test

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/core/provider/conformance"
)

// empty implements the interface and nothing else, as a new provider would on day one.
type empty struct{}

func (empty) Descriptor() provider.Descriptor { return provider.Descriptor{} }
func (empty) ValidateAccess(context.Context, provider.Account) (provider.AccessReport, error) {
	return provider.AccessReport{}, nil
}
func (empty) ListScopes(context.Context, provider.Account) ([]provider.Scope, error) { return nil, nil }
func (empty) Collect(context.Context, provider.Account, provider.Scope, func(provider.Resource) error) error {
	return nil
}
func (empty) FetchAuditEvents(context.Context, []provider.Account, []provider.AuditCursor, func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	return nil, errors.New("TODO")
}

var testAccount = provider.Account{ExternalID: "111111111111", Name: "lab"}

func messages(fs []conformance.Failure) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString(f.String() + "\n")
	}
	return b.String()
}

func TestEmptyProviderFailsUsefully(t *testing.T) {
	got := messages(conformance.Check(t.Context(), empty{}, conformance.Options{Account: &testAccount}))
	for _, want := range []string{
		`descriptor: ID "" must be lowercase letters and digits`,
		"descriptor: Name is empty",
		"descriptor: declares no ResourceTypes",
		"ValidateAccess: the report has no service checks",
		"ListScopes: returned no scopes",
		"FetchAuditEvents: returned an error (use provider.ErrNotSupported if there is no audit source): TODO",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing failure %q in:\n%s", want, got)
		}
	}
}

// fake is a small provider that conforms; tests break one rule at a time.
type fake struct {
	desc      provider.Descriptor
	resources map[provider.Scope][]provider.Resource
	events    []provider.AuditEvent
	auditErr  error
	// Contract breakers.
	ignoreCtx, ignoreEmitErr, emptyUnknown bool
	collects                               int
	drift                                  func(n int, r *provider.Resource)
}

func newFake() *fake {
	created := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	vm := provider.ResourceType{
		ProviderType:     "fake.compute.instance",
		NormalizedType:   "vm",
		Placement:        provider.PlacementRegional,
		TrackedFields:    []string{"name", "state", "size", "tags"},
		FieldChangeKinds: map[string]provider.ChangeKind{"name": provider.ChangeRename, "state": provider.ChangeState, "size": provider.ChangeSize, "tags": provider.ChangeTags},
		Reconstruction: &provider.Reconstruction{
			CreateEvents: []string{"RunInstance"},
			DeleteEvents: []string{"TerminateInstance"},
			Extract: func(e provider.AuditEvent) ([]provider.Resource, error) {
				return []provider.Resource{{ProviderType: "fake.compute.instance", NativeID: e.ResourceRefs[0]}}, nil
			},
		},
	}
	bucket := provider.ResourceType{
		ProviderType:           "fake.storage.bucket",
		NormalizedType:         "object_storage",
		Placement:              provider.PlacementGlobal,
		TrackedFields:          []string{"tags"},
		NoReconstructionReason: "test: buckets are never ephemeral",
	}
	queue := provider.ResourceType{
		ProviderType:           "fake.mq.queue",
		NormalizedType:         "message_queue",
		Placement:              provider.PlacementRegional,
		TrackedFields:          []string{"name"},
		NoReconstructionReason: "test",
	}
	return &fake{
		desc: provider.Descriptor{
			ID:              "fake",
			Name:            "Fake Cloud",
			ResourceTypes:   []provider.ResourceType{vm, bucket, queue},
			NormalizedTypes: []provider.NormalizedType{{ID: "message_queue", LabelES: "Cola de mensajes"}},
			EventMappings: []provider.EventMapping{
				{EventName: "RunInstance", ProviderType: "fake.compute.instance", ChangeKinds: []provider.ChangeKind{provider.ChangeCreate}},
				{EventName: "TerminateInstance", ProviderType: "fake.compute.instance", ChangeKinds: []provider.ChangeKind{provider.ChangeDelete}},
				{EventName: "StopInstance", ProviderType: "fake.compute.instance", ChangeKinds: []provider.ChangeKind{provider.ChangeState}},
			},
		},
		resources: map[provider.Scope][]provider.Resource{
			{Region: "eu-west-1", Collector: "compute"}: {{
				ProviderType: "fake.compute.instance", NativeID: "i-1", Name: "web-1", Region: "eu-west-1", State: "running",
				Version:   &provider.Version{Product: "ubuntu", Raw: "24.04", Ecosystem: "os", Precision: 2},
				IPs:       []provider.IP{{Addr: netip.MustParseAddr("10.0.0.10"), Kind: provider.IPPrivate}},
				FQDNs:     []string{"web-1.example.com"},
				CreatedAt: &created,
			}},
			{Region: provider.Global, Collector: "storage"}: {{ProviderType: "fake.storage.bucket", NativeID: "logs", Region: provider.Global}},
		},
		events: []provider.AuditEvent{{
			EventID: "e-1", AccountExternalID: testAccount.ExternalID, OccurredAt: created, EventName: "StopInstance",
			ResourceRefs: []string{"i-1"},
			Author:       provider.Author{Type: provider.AuthorPerson, ID: "alice", RawType: "IAMUser"},
		}},
	}
}

func (f *fake) Descriptor() provider.Descriptor { return f.desc }
func (f *fake) ValidateAccess(context.Context, provider.Account) (provider.AccessReport, error) {
	return provider.AccessReport{Identity: "arn:fake:role/reader", Services: []provider.ServiceCheck{{Service: "compute", OK: true}}}, nil
}
func (f *fake) ListScopes(context.Context, provider.Account) ([]provider.Scope, error) {
	return []provider.Scope{{Region: "eu-west-1", Collector: "compute"}, {Region: provider.Global, Collector: "storage"}}, nil
}
func (f *fake) Collect(ctx context.Context, _ provider.Account, s provider.Scope, emit func(provider.Resource) error) error {
	rs, ok := f.resources[s]
	if !ok && !f.emptyUnknown {
		return errors.New("unknown scope")
	}
	if err := ctx.Err(); err != nil && !f.ignoreCtx {
		return err
	}
	f.collects++
	for _, r := range rs {
		if f.drift != nil {
			f.drift(f.collects, &r)
		}
		if err := emit(r); err != nil && !f.ignoreEmitErr {
			return err
		}
	}
	return nil
}
func (f *fake) FetchAuditEvents(_ context.Context, _ []provider.Account, _ []provider.AuditCursor, emit func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	if f.auditErr != nil {
		return nil, f.auditErr
	}
	for _, e := range f.events {
		if err := emit(e); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func TestConformingProvider(t *testing.T) {
	conformance.Run(t, newFake(), conformance.Options{
		Account: &testAccount,
		ReconstructionSamples: map[string][]provider.AuditEvent{
			"fake.compute.instance": {{EventName: "RunInstance", ResourceRefs: []string{"i-2"}}},
		},
	})
}

func TestNotSupportedAuditIsAccepted(t *testing.T) {
	f := newFake()
	f.auditErr = provider.ErrNotSupported
	if fs := conformance.Check(t.Context(), f, conformance.Options{Account: &testAccount}); len(fs) > 0 {
		t.Fatal(messages(fs))
	}
}

func TestBrokenRules(t *testing.T) {
	tests := map[string]struct {
		breakIt func(f *fake)
		want    string
	}{
		"type outside provider namespace": {
			func(f *fake) { f.desc.ResourceTypes[0].ProviderType = "compute.instance" },
			`resource type compute.instance: ProviderType must be "fake.<service>.<kind>"`,
		},
		"unknown normalized type": {
			func(f *fake) { f.desc.ResourceTypes[1].NormalizedType = "bucket" },
			`NormalizedType "bucket" is not built-in nor registered`,
		},
		"normalized type clashes with built-in": {
			func(f *fake) {
				f.desc.NormalizedTypes = append(f.desc.NormalizedTypes, provider.NormalizedType{ID: "vm", LabelES: "VM"})
			},
			"normalized type vm: already exists",
		},
		"no reconstruction declared": {
			func(f *fake) { f.desc.ResourceTypes[1].NoReconstructionReason = "" },
			"resource type fake.storage.bucket: declares neither Reconstruction nor NoReconstructionReason",
		},
		"reconstruction event without mapping": {
			func(f *fake) { f.desc.EventMappings = f.desc.EventMappings[1:] },
			`reconstruction event "RunInstance" has no EventMapping with change kind "create"`,
		},
		"field change kind not tracked": {
			func(f *fake) { f.desc.ResourceTypes[0].FieldChangeKinds["owner"] = provider.ChangeOther },
			`FieldChangeKinds has "owner", which is not in TrackedFields`,
		},
		"mapping to undeclared type": {
			func(f *fake) { f.desc.EventMappings[2].ProviderType = "fake.compute.disk" },
			`ProviderType "fake.compute.disk" is not one of the declared ResourceTypes`,
		},
		"emits undeclared type": {
			func(f *fake) {
				f.resources[provider.Scope{Region: provider.Global, Collector: "storage"}][0].ProviderType = "fake.storage.object"
			},
			`emitted type "fake.storage.object", which the descriptor does not declare`,
		},
		"global resource with a region": {
			func(f *fake) {
				f.resources[provider.Scope{Region: provider.Global, Collector: "storage"}][0].Region = "eu-west-1"
			},
			`global type must have Region "global"`,
		},
		"regional resource from a global scope without region": {
			func(f *fake) {
				s := provider.Scope{Region: provider.Global, Collector: "storage"}
				f.resources[s] = append(f.resources[s], provider.Resource{ProviderType: "fake.compute.instance", NativeID: "i-9", Region: provider.Global})
			},
			"regional type from a global scope must carry its own Region",
		},
		"uppercase fqdn": {
			func(f *fake) {
				f.resources[provider.Scope{Region: "eu-west-1", Collector: "compute"}][0].FQDNs = []string{"Web-1.example.com."}
			},
			`FQDN "Web-1.example.com." must be lowercase and without a trailing dot`,
		},
		"version without ecosystem": {
			func(f *fake) {
				f.resources[provider.Scope{Region: "eu-west-1", Collector: "compute"}][0].Version.Ecosystem = ""
			},
			"Version needs Raw and Ecosystem",
		},
		"unknown author without reason": {
			func(f *fake) { f.events[0].Author = provider.Author{Type: provider.AuthorUnknown, RawType: "Unknown"} },
			"unknown author without UnknownReason",
		},
		"tracked field not snake_case": {
			func(f *fake) {
				f.desc.ResourceTypes[0].TrackedFields = append(f.desc.ResourceTypes[0].TrackedFields, "instanceType")
			},
			`tracked field "instanceType" must be snake_case`,
		},
		"unknown collector returns nothing": {
			func(f *fake) { f.emptyUnknown = true },
			"Collect global/conformance.unknown: an unknown collector must return an error",
		},
		"cancelled context ignored": {
			func(f *fake) { f.ignoreCtx = true },
			"returned nil with a cancelled context",
		},
		"emit error swallowed": {
			func(f *fake) {
				s := provider.Scope{Region: "eu-west-1", Collector: "compute"}
				f.resources[s] = append(f.resources[s], provider.Resource{ProviderType: "fake.compute.instance", NativeID: "i-3", Region: "eu-west-1"})
				f.ignoreEmitErr = true
			},
			"must return the error of emit",
		},
		"tracked field changes between runs": {
			func(f *fake) {
				f.drift = func(n int, r *provider.Resource) {
					if r.NativeID == "i-1" {
						r.State = map[bool]string{true: "running", false: "pending"}[n == 1]
					}
				}
			},
			"stable: fake.compute.instance/i-1 tracked fields changed between two collections",
		},
		"native id changes between runs": {
			func(f *fake) {
				f.drift = func(n int, r *provider.Resource) {
					if r.NativeID == "logs" && n > 2 {
						r.NativeID = "logs-2"
					}
				}
			},
			"stable: fake.storage.bucket/logs missing from a second collection",
		},
		"untracked attribute may change": {
			func(f *fake) {
				f.drift = func(n int, r *provider.Resource) { r.Attributes = map[string]any{"seen": n} }
			},
			"",
		},
		"mapped event without resource refs": {
			func(f *fake) { f.events[0].ResourceRefs = nil },
			`mapped event "StopInstance" has no ResourceRefs`,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			tc.breakIt(f)
			got := messages(conformance.Check(t.Context(), f, conformance.Options{Account: &testAccount}))
			if tc.want == "" && got != "" {
				t.Fatalf("want no failures, got:\n%s", got)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("want failure containing %q, got:\n%s", tc.want, got)
			}
		})
	}
}
