package version

import (
	"slices"
	"testing"
)

func TestRuntime(t *testing.T) {
	for raw, want := range map[string]struct {
		product string
		norm    []int
	}{
		"python3.12":      {"python", []int{3, 12}}, // Lambda
		"python312":       {"python", []int{3, 12}}, // Cloud Functions
		"python38":        {"python", []int{3, 8}},
		"nodejs22.x":      {"nodejs", []int{22}},
		"nodejs22":        {"nodejs", []int{22}},
		"java8.al2":       {"java", []int{8}},
		"java21":          {"java", []int{21}},
		"dotnet8":         {"dotnet", []int{8}},
		"dotnetcore3.1":   {"dotnet", []int{3, 1}},
		"ruby3.3":         {"ruby", []int{3, 3}},
		"ruby33":          {"ruby", []int{3, 3}},
		"go1.x":           {"go", []int{1}},
		"go122":           {"go", []int{1, 22}},
		"php83":           {"php", []int{8, 3}},
		"provided.al2023": {"", nil}, // no product
		"provided":        {"", nil},
	} {
		v := Runtime(raw)
		if v == nil || v.Product != want.product || !slices.Equal(v.Norm, want.norm) || v.Precision != len(want.norm) || v.Raw != raw {
			t.Errorf("%s: %+v", raw, v)
		}
	}
	if Runtime("") != nil {
		t.Error("empty runtime gave a version")
	}
}

func TestManaged(t *testing.T) {
	for _, c := range []struct {
		product, raw, wantProduct, wantEco string
		norm                               []int
	}{
		{"mysql", "8.0.mysql_aurora.3.05.2", "mysql", "mysql", []int{8, 0}}, // Aurora MySQL 8.0 is MySQL 8.0
		{"postgres", "15.4", "postgresql", "postgresql", []int{15, 4}},
		{"kubernetes", "1.36.5-gke.1982000", "kubernetes", "k8s", []int{1, 36, 5}},
		{"kubernetes", "1.35", "kubernetes", "k8s", []int{1, 35}},
		{"oracle", "19.0.0.0.ru-2024-01.rur-2024-01.r1", "oracle", "oracle", []int{19, 0, 0, 0}},
		{"newdb", "3.1", "newdb", "newdb", []int{3, 1}}, // outside the catalog: kept as is
	} {
		v := Managed(c.product, c.raw)
		if v == nil || v.Product != c.wantProduct || v.Ecosystem != c.wantEco || !slices.Equal(v.Norm, c.norm) || v.Precision != len(c.norm) {
			t.Errorf("%s %s: %+v", c.product, c.raw, v)
		}
	}
	if Managed("mysql", "latest") != nil {
		t.Error("a version without numbers gave a version")
	}
}

func TestLookup(t *testing.T) {
	for alias, want := range map[string]string{"EKS": "kubernetes", "postgres": "postgresql", "node": "nodejs", "MySQL": "mysql", "golang": "go"} {
		if p, ok := Lookup(alias); !ok || p.ID != want {
			t.Errorf("%s: %+v %v", alias, p, ok)
		}
	}
	if _, ok := Lookup("cobol"); ok {
		t.Error("unknown product found")
	}
	if Scheme("k8s") != Dotted || Scheme("deb") != Debian || Scheme("python") != Dotted {
		t.Error("schemes")
	}
}
