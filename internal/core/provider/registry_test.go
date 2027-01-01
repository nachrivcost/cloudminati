package provider_test

import (
	"context"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/providers/all"
)

type stub struct{ d provider.Descriptor }

func (s stub) Descriptor() provider.Descriptor { return s.d }
func (stub) ValidateAccess(context.Context, provider.Account) (provider.AccessReport, error) {
	return provider.AccessReport{}, nil
}
func (stub) ListScopes(context.Context, provider.Account) ([]provider.Scope, error) { return nil, nil }
func (stub) Collect(context.Context, provider.Account, provider.Scope, func(provider.Resource) error) error {
	return nil
}
func (stub) FetchAuditEvents(context.Context, []provider.Account, []provider.AuditCursor, func(provider.AuditEvent) error) ([]provider.AuditCursor, error) {
	return nil, provider.ErrNotSupported
}

func withTypes(id string, normalized []provider.NormalizedType, types ...provider.ResourceType) stub {
	return stub{provider.Descriptor{ID: id, Name: id, ResourceTypes: types, NormalizedTypes: normalized}}
}

func TestRegistry(t *testing.T) {
	r, err := provider.NewRegistry(
		withTypes("a", nil, provider.ResourceType{ProviderType: "a.x.vm", NormalizedType: "vm"}),
		withTypes("b", []provider.NormalizedType{{ID: "queue", LabelES: "Cola"}}, provider.ResourceType{ProviderType: "b.x.q", NormalizedType: "queue"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.IDs(), ","); got != "a,b" {
		t.Errorf("IDs = %s", got)
	}
	if _, ok := r.ResourceType("b.x.q"); !ok {
		t.Error("registered type not found")
	}
	if n := len(r.NormalizedTypes()); n != len(provider.BuiltinNormalizedTypes)+1 {
		t.Errorf("normalized types = %d", n)
	}
}

func TestRegistryRejects(t *testing.T) {
	vm := provider.ResourceType{ProviderType: "a.x.vm", NormalizedType: "vm"}
	tests := map[string]struct {
		providers []provider.Provider
		want      string
	}{
		"duplicate provider":   {[]provider.Provider{withTypes("a", nil), withTypes("a", nil)}, `provider "a" registered twice`},
		"duplicate type":       {[]provider.Provider{withTypes("a", nil, vm), withTypes("b", nil, vm)}, `resource type "a.x.vm" already registered`},
		"unknown normalized":   {[]provider.Provider{withTypes("a", nil, provider.ResourceType{ProviderType: "a.x.q", NormalizedType: "queue"})}, `unknown normalized type "queue"`},
		"duplicate normalized": {[]provider.Provider{withTypes("a", []provider.NormalizedType{{ID: "vm"}})}, `normalized type "vm" already exists`},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := provider.NewRegistry(tc.providers...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDistributionList(t *testing.T) {
	if _, err := provider.NewRegistry(all.Providers()...); err != nil {
		t.Fatal(err)
	}
}
