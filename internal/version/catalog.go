package version

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// Product is an entry of the product catalog.
type Product struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Kind      string   `json:"kind"` // managed or runtime
	Ecosystem string   `json:"ecosystem"`
	Aliases   []string `json:"aliases,omitempty"`
	// Runtime is the prefix of function runtime names ("python3.12", "python312").
	Runtime string `json:"runtime,omitempty"`
	// Compact says how to read runtimes without dots: major1 ("python312" = 3.12), whole
	// ("nodejs22" = 22) or go ("go122" = 1.22).
	Compact string `json:"compact,omitempty"`
}

//go:embed products.json
var productsJSON []byte

var catalog = func() []Product {
	var c struct {
		Products []Product `json:"products"`
	}
	if err := json.Unmarshal(productsJSON, &c); err != nil {
		panic("version: invalid products.json: " + err.Error())
	}
	// Longest runtime prefix first, so that a prefix never hides a longer one.
	slices.SortStableFunc(c.Products, func(a, b Product) int { return len(b.Runtime) - len(a.Runtime) })
	return c.Products
}()

// Products returns the catalog.
func Products() []Product { return slices.Clone(catalog) }

// Lookup finds a product by id or alias, ignoring case.
func Lookup(name string) (Product, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, p := range catalog {
		if p.ID == name || slices.Contains(p.Aliases, name) {
			return p, true
		}
	}
	return Product{}, false
}

// Scheme is the comparator of a stored ecosystem: package ecosystems compare with their own
// rules, managed services and runtimes as dotted numbers.
func Scheme(ecosystem string) Ecosystem {
	switch e := Ecosystem(ecosystem); e {
	case Debian, RPM, PyPI, Maven, Go, Npm, Composer:
		return e
	}
	return Dotted
}

// Managed is the version of a managed service: "1.35.2-gke.1234" of kubernetes, or Aurora's
// "8.0.mysql_aurora.3.05.2" of mysql (MySQL 8.0). Nil if raw has no numbers.
func Managed(product, raw string) *provider.Version {
	norm := ParseDotted(raw)
	if len(norm) == 0 {
		return nil
	}
	eco := product
	if p, ok := Lookup(product); ok {
		product, eco = p.ID, p.Ecosystem
	}
	return &provider.Version{Product: product, Raw: raw, Ecosystem: eco, Precision: len(norm), Norm: norm}
}

// Runtime is the version of a function runtime: "python3.12" (Lambda), "python312" (Cloud
// Functions), "nodejs22.x". Custom runtimes ("provided.al2023") and unknown ones keep only the
// raw name.
func Runtime(raw string) *provider.Version {
	if raw == "" {
		return nil
	}
	for _, p := range catalog {
		if p.Runtime == "" || !strings.HasPrefix(raw, p.Runtime) {
			continue
		}
		norm := runtimeNumbers(p, strings.TrimLeft(raw[len(p.Runtime):], "abcdefghijklmnopqrstuvwxyz"))
		if len(norm) == 0 {
			break
		}
		return &provider.Version{Product: p.ID, Raw: raw, Ecosystem: p.Ecosystem, Precision: len(norm), Norm: norm}
	}
	return &provider.Version{Raw: raw}
}

func runtimeNumbers(p Product, rest string) []int {
	if strings.Contains(rest, ".") {
		return ParseDotted(rest)
	}
	end := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' })
	if end >= 0 {
		rest = rest[:end]
	}
	if rest == "" {
		return nil
	}
	n, err := strconv.Atoi(rest)
	if err != nil {
		return nil
	}
	switch {
	case p.Compact == "major1" && len(rest) > 1:
		minor, _ := strconv.Atoi(rest[1:])
		return []int{int(rest[0] - '0'), minor}
	case p.Compact == "go" && len(rest) > 1 && rest[0] == '1':
		minor, _ := strconv.Atoi(rest[1:])
		return []int{1, minor}
	}
	return []int{n}
}
