package aws

import (
	"strings"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// WorkloadTypes implements provider.Workloads.
func (p *Provider) WorkloadTypes() []string { return []string{typeFunction} }

// Workload implements provider.Workloads: a Lambda with an image runs Code.ResolvedImageUri, a
// .zip one only its runtime.
func (p *Provider) Workload(r provider.Resource) provider.Workload {
	if r.Attributes["package_type"] == "Image" {
		uri, _ := r.Attributes["image_uri"].(string)
		if !strings.Contains(uri, "@sha256:") {
			return provider.Workload{Reason: "the function has no image resolved by digest"}
		}
		return provider.Workload{Images: []provider.WorkloadImage{{Ref: uri}}}
	}
	if r.Version == nil || r.Version.Product == "" {
		rt, _ := r.Attributes["runtime"].(string)
		return provider.Workload{Reason: "custom runtime (" + rt + "): no product in the catalog"}
	}
	return provider.Workload{Runtime: r.Version, Reason: ".zip package: only the runtime is known"}
}
