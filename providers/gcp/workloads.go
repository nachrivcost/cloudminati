package gcp

import (
	"strings"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// WorkloadTypes implements provider.Workloads.
func (p *Provider) WorkloadTypes() []string {
	return []string{typeRunService, typeRunFunction, typeFunctionGen1}
}

// Workload implements provider.Workloads: Cloud Run services and 2nd gen functions run the
// digests of their revisions with traffic, 1st gen functions only their runtime.
func (p *Provider) Workload(r provider.Resource) provider.Workload {
	if r.ProviderType == typeFunctionGen1 {
		if r.Version == nil || r.Version.Product == "" {
			rt, _ := r.Attributes["runtime"].(string)
			return provider.Workload{Reason: "runtime without a product in the catalog (" + rt + ")"}
		}
		return provider.Workload{Runtime: r.Version, Reason: "Cloud Functions 1st gen: only the runtime is known"}
	}
	var w provider.Workload
	seen := map[string]bool{}
	for _, im := range imageList(r.Attributes["images"]) {
		ref := im["image_digest"]
		if !strings.Contains(ref, "@sha256:") {
			continue
		}
		container := strings.Trim(im["revision"]+"/"+im["container"], "/")
		if seen[container] {
			continue
		}
		seen[container] = true
		tag := ""
		if !strings.Contains(im["image"], "@") {
			tag = im["image"]
		}
		w.Images = append(w.Images, provider.WorkloadImage{Container: container, Ref: ref, Tag: tag})
	}
	if len(w.Images) == 0 {
		w.Reason = "no revision with traffic has an image digest"
	}
	return w
}

// imageList reads the images attribute as collected or as decoded from the database.
func imageList(v any) []map[string]string {
	switch l := v.(type) {
	case []map[string]string:
		return l
	case []any:
		out := make([]map[string]string, 0, len(l))
		for _, e := range l {
			m, _ := e.(map[string]any)
			im := map[string]string{}
			for k, x := range m {
				im[k], _ = x.(string)
			}
			out = append(out, im)
		}
		return out
	}
	return nil
}
