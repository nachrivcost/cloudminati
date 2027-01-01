package search

import (
	"context"
	"errors"
	"testing"
)

func TestParseAttr(t *testing.T) {
	for in, want := range map[string]AttrFilter{
		"CMS":                     {Name: "CMS"},
		"CMS=true":                {Name: "CMS", Op: "=", Value: "true"},
		"Coste>=1000":             {Name: "Coste", Op: ">=", Value: "1000"},
		"Tier!=gold":              {Name: "Tier", Op: "!=", Value: "gold"},
		"Nivel de soporte = Gold": {Name: "Nivel de soporte", Op: "=", Value: "Gold"},
	} {
		if got := parseAttr(in); got != want {
			t.Errorf("%q → %+v, want %+v", in, got, want)
		}
	}
	q, err := Parse(`attr:"Nivel de soporte=Gold" type:vm`)
	if err != nil || len(q.Attrs) != 1 || q.Attrs[0].Name != "Nivel de soporte" || q.Attrs[0].Value != "Gold" {
		t.Fatalf("quoted attr: %+v %v", q, err)
	}
}

// TestAttributeSearch: only the elements with the value.
func TestAttributeSearch(t *testing.T) {
	s, f := setup(t)
	ctx := context.Background()
	acme, globex := f.account("ACME", "111111111111"), f.account("Globex", "222222222222")
	web := f.resource(acme, "web", "i-1", "eu-west-1", nil)
	db := f.resource(acme, "db", "i-2", "eu-west-1", nil)
	f.resource(globex, "web-globex", "i-3", "eu-west-1", nil)
	cms := f.id(`INSERT INTO attribute_definitions (name, type, levels) VALUES ('CMS', 'bool', '{resource,account}')`)
	tier := f.id(`INSERT INTO attribute_definitions (name, type, levels, options) VALUES ('Tier', 'enum', '{client}', '{Gold,Silver}')`)
	cost := f.id(`INSERT INTO attribute_definitions (name, type, levels) VALUES ('Cost', 'number', '{resource}')`)
	stack := f.id(`INSERT INTO attribute_definitions (name, type, levels, options) VALUES ('Stack', 'multi_enum', '{resource}', '{php,go}')`)
	f.id(`INSERT INTO attribute_values (definition_id, resource_id, value_bool) VALUES ($1, $2, true)`, cms, web)
	f.id(`INSERT INTO attribute_values (definition_id, resource_id, value_bool) VALUES ($1, $2, false)`, cms, db)
	f.id(`INSERT INTO attribute_values (definition_id, account_id, value_bool) VALUES ($1, $2, true)`, cms, globex)
	f.id(`INSERT INTO attribute_values (definition_id, client_id, value_text) VALUES ($1, (SELECT c.id FROM clients c WHERE c.name = 'ACME'), 'Gold')`, tier)
	f.id(`INSERT INTO attribute_values (definition_id, resource_id, value_number) VALUES ($1, $2, 1500)`, cost, web)
	f.id(`INSERT INTO attribute_values (definition_id, resource_id, value_number) VALUES ($1, $2, 20)`, cost, db)
	f.id(`INSERT INTO attribute_values (definition_id, resource_id, value_options) VALUES ($1, $2, '{php,go}')`, stack, db)

	ids := func(p Page) (out []int64) {
		for _, r := range p.Results {
			out = append(out, r.ResourceID)
		}
		return out
	}
	p := search(t, s, "attr:cms=true", Options{})
	if got := ids(p); len(got) != 1 || got[0] != web {
		t.Errorf("CMS = true resources: %v", got)
	}
	if len(p.Elements) != 1 || p.Elements[0].Level != "account" || p.Elements[0].ID != globex || p.Elements[0].Value != "sí" {
		t.Errorf("CMS = true elements: %+v", p.Elements)
	}
	if got := ids(search(t, s, "attr:CMS", Options{})); len(got) != 2 {
		t.Errorf("CMS any value: %v", got)
	}
	if got := ids(search(t, s, "attr:CMS=no", Options{})); len(got) != 1 || got[0] != db {
		t.Errorf("CMS = no: %v", got)
	}
	if got := ids(search(t, s, "attr:Cost>100", Options{})); len(got) != 1 || got[0] != web {
		t.Errorf("Cost > 100: %v", got)
	}
	if got := ids(search(t, s, "web attr:Cost<=1500 attr:CMS=true", Options{})); len(got) != 1 || got[0] != web {
		t.Errorf("text with two attributes: %v", got)
	}
	if got := ids(search(t, s, "attr:Stack=PHP", Options{})); len(got) != 1 || got[0] != db {
		t.Errorf("multi option: %v", got)
	}
	p = search(t, s, "attr:Tier=gold", Options{})
	if len(p.Results) != 0 || len(p.Elements) != 1 || p.Elements[0].Name != "ACME" || p.Elements[0].Value != "Gold" {
		t.Errorf("client attribute is not inherited: %+v %+v", p.Results, p.Elements)
	}
	if p = search(t, s, "attr:cms=true type:vm", Options{}); p.Elements != nil {
		t.Errorf("elements with a resource filter: %+v", p.Elements)
	}
	if p = search(t, s, "attr:CMS=true client:Globex", Options{}); len(p.Results) != 0 || len(p.Elements) != 1 {
		t.Errorf("client filter: %+v %+v", p.Results, p.Elements)
	}
	for _, bad := range []string{"attr:Nope=1", "attr:Tier=Bronze", "attr:CMS>1", "attr:Cost=abc"} {
		q, _ := Parse(bad)
		if _, err := s.Search(ctx, q, Options{}); !errors.Is(err, ErrBadAttribute) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
