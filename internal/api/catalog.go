package api

import (
	"net/http"
	"strings"
)

func (a *api) catalogRoutes() []route {
	return []route{
		{"GET", "/providers", anyUser, a.listProviders},
		{"GET", "/types", anyUser, a.listTypes},
	}
}

type providerJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a *api) listProviders(w http.ResponseWriter, _ *http.Request) {
	out := []providerJSON{}
	for _, id := range a.Registry.IDs() {
		p, _ := a.Registry.Provider(id)
		out = append(out, providerJSON{ID: id, Name: p.Descriptor().Name})
	}
	writeJSON(w, http.StatusOK, out)
}

type nativeTypeJSON struct {
	Provider     string `json:"provider"`
	ProviderType string `json:"provider_type"`
}

type typeJSON struct {
	ID           string           `json:"id"`
	LabelES      string           `json:"label_es"`
	RegisteredBy *string          `json:"registered_by_provider"`
	NativeTypes  []nativeTypeJSON `json:"native_types"`
}

// listTypes returns the normalized type catalog with the native types mapped to each.
func (a *api) listTypes(w http.ResponseWriter, r *http.Request) {
	nts, err := a.Store.ListNormalizedTypes(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	native := map[string][]nativeTypeJSON{}
	for _, rt := range a.Registry.ResourceTypes() {
		prov, _, _ := strings.Cut(rt.ProviderType, ".")
		native[rt.NormalizedType] = append(native[rt.NormalizedType], nativeTypeJSON{Provider: prov, ProviderType: rt.ProviderType})
	}
	out := make([]typeJSON, 0, len(nts))
	for _, nt := range nts {
		nativeTypes := native[nt.ID]
		if nativeTypes == nil {
			nativeTypes = []nativeTypeJSON{}
		}
		out = append(out, typeJSON{ID: nt.ID, LabelES: nt.LabelEs, RegisteredBy: nt.RegisteredByProvider, NativeTypes: nativeTypes})
	}
	writeJSON(w, http.StatusOK, out)
}
