package search

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		kind string
		term string
	}{
		{"10.0.3.15", KindIP, "10.0.3.15"},
		{"2001:db8::1", KindIP, "2001:db8::1"},
		{"10.0.3.7/16", KindCIDR, "10.0.0.0/16"},
		{"api.Cliente.com", KindFQDN, "api.cliente.com"},
		{"api.cliente.com.", KindFQDN, "api.cliente.com"},
		{"*.rds.amazonaws.com", KindFQDNSuffix, "rds.amazonaws.com"},
		{"Web-Prod", KindText, "web-prod"},
		{"i-0abc", KindText, "i-0abc"},
		{"web 1", KindSoftware, "web 1"}, // searched as text if there is no package "web"
		{"symfony/http-kernel < 6", KindSoftware, "symfony/http-kernel < 6"},
		{"Django ~=5.1", KindSoftware, "django ~=5.1"},
		{"software:OpenSSL", KindSoftware, "openssl"},
		{"sw:express ^4.21", KindSoftware, "express ^4.21"},
		{"php 7.4", KindVersion, "php 7.4"},
		{"web prod", KindText, "web prod"},
		{"*", KindAll, "*"},
	}
	for _, tc := range cases {
		q, err := Parse(tc.in)
		if err != nil {
			t.Errorf("%q: %v", tc.in, err)
			continue
		}
		if q.Kind != tc.kind || q.Term != tc.term {
			t.Errorf("%q → %s %q, want %s %q", tc.in, q.Kind, q.Term, tc.kind, tc.term)
		}
	}
}

func TestParseFilters(t *testing.T) {
	q, err := Parse(`type:k8s_cluster provider:GCP region:europe-west1 client:"ACME Corp" project:web tag:env=prod tag:owner deleted:true`)
	if err != nil {
		t.Fatal(err)
	}
	if q.Kind != KindNone || !slices.Equal(q.Types, []string{"k8s_cluster"}) || !slices.Equal(q.Provs, []string{"gcp"}) ||
		!slices.Equal(q.Clients, []string{"ACME Corp"}) || !q.Deleted || len(q.Tags) != 2 || q.Tags[1].Value != "" {
		t.Errorf("query = %+v", q)
	}
	if !slices.ContainsFunc(q.Explain, func(e Explain) bool { return e.Key == "deleted" }) ||
		!slices.ContainsFunc(q.Explain, func(e Explain) bool { return e.Key == "filter_client" && slices.Equal(e.Args, []string{"ACME Corp"}) }) {
		t.Errorf("explain = %v", q.Explain)
	}
	if _, err := Parse("   "); err != ErrEmpty {
		t.Errorf("empty: %v", err)
	}
	if q, _ := Parse("ab"); q.Explain[0].Key != "text_prefix" || !slices.Equal(q.Explain[0].Args, []string{"ab"}) {
		t.Errorf("short term explain = %v", q.Explain)
	}
}

// TestParseLimits: a constraint is compared with every candidate version, so its length is bounded.
func TestParseLimits(t *testing.T) {
	for name, in := range map[string]string{
		"query":       strings.Repeat("a", maxQueryBytes+1),
		"filters":     strings.Repeat("type:vm ", maxFilters+1),
		"comparisons": "software:php " + strings.Repeat(">1 ", maxComparisons+1),
		"constraint":  "software:php 1." + strings.Repeat("0", maxConstraintBytes),
	} {
		if _, err := Parse(in); !errors.Is(err, ErrTooLong) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if q, err := Parse("software:php >=7.4 <8.2"); err != nil || q.Constraint == "" {
		t.Errorf("a normal constraint: %+v %v", q, err)
	}
	if q, err := Parse("software:php " + strings.TrimSuffix(strings.Repeat(">= 1, ", maxComparisons), ", ")); err != nil || q.Kind != KindSoftware {
		t.Errorf("as many comparisons as allowed, with spaces: %s %v", q.Kind, err)
	}
	if q, err := Parse("php " + strings.Repeat(">1 ", 50)); err != nil || q.Kind != KindText {
		t.Errorf("a long guess is a name search: %s %v", q.Kind, err)
	}
}
