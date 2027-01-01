package provider

import (
	"fmt"
	"sort"
)

// BuiltinNormalizedTypes is the initial catalog.
var BuiltinNormalizedTypes = []NormalizedType{
	{ID: "vm", LabelES: "Máquina virtual"},
	{ID: "k8s_cluster", LabelES: "Cluster de Kubernetes"},
	{ID: "managed_db", LabelES: "Base de datos gestionada"},
	{ID: "load_balancer", LabelES: "Balanceador de carga"},
	{ID: "cdn", LabelES: "CDN"},
	{ID: "vpc", LabelES: "Red virtual"},
	{ID: "subnet", LabelES: "Subred"},
	{ID: "routes", LabelES: "Rutas"},
	{ID: "object_storage", LabelES: "Almacenamiento de objetos"},
	{ID: "serverless_function", LabelES: "Función serverless"},
	{ID: "serverless_container", LabelES: "Contenedor serverless"},
	{ID: "certificate", LabelES: "Certificado"},
	{ID: "crypto_key", LabelES: "Clave criptográfica"},
}

// Registry holds the providers compiled into the binary.
type Registry struct {
	providers       map[string]Provider
	types           map[string]ResourceType
	normalizedTypes map[string]NormalizedType
	// registeredBy is the provider that registered a non built-in normalized type.
	registeredBy map[string]string
}

// NewRegistry indexes the providers and rejects duplicate provider, resource or normalized types.
// Per-provider rules are checked by the conformance suite.
func NewRegistry(providers ...Provider) (*Registry, error) {
	r := &Registry{
		providers:       map[string]Provider{},
		types:           map[string]ResourceType{},
		normalizedTypes: map[string]NormalizedType{},
		registeredBy:    map[string]string{},
	}
	for _, nt := range BuiltinNormalizedTypes {
		r.normalizedTypes[nt.ID] = nt
	}
	for _, p := range providers {
		d := p.Descriptor()
		if _, dup := r.providers[d.ID]; dup {
			return nil, fmt.Errorf("provider %q registered twice", d.ID)
		}
		r.providers[d.ID] = p
		for _, nt := range d.NormalizedTypes {
			if _, dup := r.normalizedTypes[nt.ID]; dup {
				return nil, fmt.Errorf("provider %q: normalized type %q already exists", d.ID, nt.ID)
			}
			r.normalizedTypes[nt.ID] = nt
			r.registeredBy[nt.ID] = d.ID
		}
		for _, rt := range d.ResourceTypes {
			if _, dup := r.types[rt.ProviderType]; dup {
				return nil, fmt.Errorf("provider %q: resource type %q already registered", d.ID, rt.ProviderType)
			}
			r.types[rt.ProviderType] = rt
		}
	}
	for pt, rt := range r.types {
		if _, ok := r.normalizedTypes[rt.NormalizedType]; !ok {
			return nil, fmt.Errorf("resource type %q: unknown normalized type %q", pt, rt.NormalizedType)
		}
	}
	return r, nil
}

// Provider returns a registered provider by id.
func (r *Registry) Provider(id string) (Provider, bool) {
	p, ok := r.providers[id]
	return p, ok
}

// IDs returns the registered provider ids, sorted.
func (r *Registry) IDs() []string {
	ids := make([]string, 0, len(r.providers))
	for id := range r.providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ResourceType returns the declaration of a native resource type.
func (r *Registry) ResourceType(providerType string) (ResourceType, bool) {
	rt, ok := r.types[providerType]
	return rt, ok
}

// NormalizedTypes returns the built-in and registered normalized types, sorted by id.
func (r *Registry) NormalizedTypes() []NormalizedType {
	out := make([]NormalizedType, 0, len(r.normalizedTypes))
	for _, nt := range r.normalizedTypes {
		out = append(out, nt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// RegisteredBy returns the provider that registered a normalized type, or "" for built-in ones.
func (r *Registry) RegisteredBy(normalizedType string) string { return r.registeredBy[normalizedType] }

// ResourceTypes returns every native resource type, sorted by provider type.
func (r *Registry) ResourceTypes() []ResourceType {
	out := make([]ResourceType, 0, len(r.types))
	for _, rt := range r.types {
		out = append(out, rt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProviderType < out[j].ProviderType })
	return out
}
