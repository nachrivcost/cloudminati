package scanner

import (
	"regexp"
	"strings"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/syftproc"
	"github.com/nachrivcost/cloudminati/internal/version"
)

// Item kinds (inventory_items.kind).
const (
	KindOSPackage = agentapi.KindOSPackage
	KindRuntime   = agentapi.KindRuntime
	KindLibrary   = agentapi.KindLibrary
)

// Item is one package of an inventory, ready to store.
type Item struct {
	Ecosystem, Name, Display, Kind, Version, Location string
	Norm                                              []int
}

// toItem normalizes a package found in an image; ok is false without a version.
func toItem(p syftproc.Found) (Item, bool) {
	return Normalize(Item{Ecosystem: p.Ecosystem, Name: p.Name, Display: p.Display, Kind: p.Kind, Version: p.Version, Location: p.Location})
}

var pep503 = regexp.MustCompile(`[-_.]+`)

// Normalize applies the naming rules of the ecosystem to an item (lowercase names, PEP 503 for
// Python) and parses its version; ok is false for an item without version.
func Normalize(it Item) (Item, bool) {
	if it.Version == "" {
		return Item{}, false
	}
	if it.Kind != KindRuntime {
		it.Name = strings.ToLower(it.Name)
		if it.Ecosystem == "pypi" {
			it.Name = pep503.ReplaceAllString(it.Name, "-")
		}
	}
	it.Norm = version.ParseDotted(upstream(it.Ecosystem, it.Version))
	return it, true
}

// maxPerPackage bounds the items of one name in an inventory, whatever their ecosystem, as a search
// reads them: it multiplies them by the containers that run the image.
const maxPerPackage = 100

// LimitPerPackage keeps up to maxPerPackage items of each name, its different versions first.
func LimitPerPackage(items []Item) []Item {
	count := make(map[string]int, len(items))
	over := false
	for _, it := range items {
		k := it.Name
		count[k]++
		over = over || count[k] > maxPerPackage
	}
	if !over {
		return items
	}
	clear(count)
	keep, seen := make([]bool, len(items)), map[[2]string]bool{}
	for _, repeated := range []bool{false, true} {
		for i, it := range items {
			k, kv := it.Name, [2]string{Key(it), it.Version}
			if keep[i] || count[k] == maxPerPackage || (!repeated && seen[kv]) {
				continue
			}
			keep[i], seen[kv] = true, true
			count[k]++
		}
	}
	out := make([]Item, 0, len(items))
	for i, it := range items {
		if keep[i] {
			out = append(out, it)
		}
	}
	return out
}

// upstream drops the epoch and the package revision, so that the components are the upstream
// version: "1:3.0.2-0ubuntu1.10" → "3.0.2", "8.3.37" → "8.3.37".
func upstream(eco, v string) string {
	if _, rest, ok := strings.Cut(v, ":"); ok && (eco == "deb" || eco == "rpm") {
		v = rest
	}
	if eco == "deb" || eco == "rpm" || eco == "apk" {
		if i := strings.LastIndex(v, "-"); i > 0 {
			v = v[:i]
		}
	}
	return v
}
