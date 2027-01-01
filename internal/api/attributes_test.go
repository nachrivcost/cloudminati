package api

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/metadata"
)

func TestAttributesAPI(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")

	var acme clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &acme)
	var web projectJSON
	admin.do("POST", fmt.Sprintf("/api/clients/%d/projects", acme.ID), map[string]string{"name": "web"}, &web)
	var acc accountJSON
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111122223333", "name": "prod", "project_id": web.ID}, &acc)
	var res int64
	if err := ta.api.Pool.QueryRow(context.Background(), `INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, region, scope_region, collector, content_hash)
		VALUES ($1, 'aws', 'aws.ec2.instance', 'vm', 'i-1', 'eu-west-1', 'eu-west-1', 'c', '\x00') RETURNING id`, acc.ID).Scan(&res); err != nil {
		t.Fatal(err)
	}

	create := func(in metadata.DefinitionInput) metadata.Definition {
		t.Helper()
		var d metadata.Definition
		if code := admin.do("POST", "/api/attributes", in, &d); code != 201 {
			t.Fatalf("create %s: %d", in.Name, code)
		}
		return d
	}
	cms := create(metadata.DefinitionInput{Name: "CMS", Type: "bool", Levels: []string{"resource"}})
	tier := create(metadata.DefinitionInput{Name: "Tier", Type: "enum", Levels: []string{"project", "account"}, Options: []string{"gold", "silver"}})
	stack := create(metadata.DefinitionInput{Name: "Stack", Type: "multi_enum", Levels: []string{"resource", "client"}, Options: []string{"php", "go", "java"}})
	cost := create(metadata.DefinitionInput{Name: "Cost", Type: "number", Levels: []string{"account"}})
	review := create(metadata.DefinitionInput{Name: "Review", Type: "date", Levels: []string{"client"}})

	set := func(c *client, path string, def int64, value any) (int, []metadata.Value) {
		t.Helper()
		var out []metadata.Value
		code, body := c.raw("PUT", fmt.Sprintf("%s/attributes/%d", path, def), map[string]any{"value": value})
		if code == 200 {
			if err := json.Unmarshal([]byte(body), &out); err != nil {
				t.Fatal(err)
			}
		}
		return code, out
	}
	valueOf := func(vs []metadata.Value, def int64) any {
		for _, v := range vs {
			if v.Definition.ID == def {
				return v.Value
			}
		}
		t.Fatalf("attribute %d not listed", def)
		return nil
	}
	clientPath := fmt.Sprintf("/api/clients/%d", acme.ID)
	projectPath := fmt.Sprintf("/api/projects/%d", web.ID)
	accountPath := fmt.Sprintf("/api/accounts/%d", acc.ID)
	resourcePath := fmt.Sprintf("/api/resources/%d", res)

	if code, _ := set(user, clientPath, cms.ID, true); code != 400 {
		t.Errorf("resource-only attribute on a client: %d", code)
	}
	if code, vs := set(user, resourcePath, cms.ID, true); code != 200 || valueOf(vs, cms.ID) != true {
		t.Errorf("set CMS on resource: %d %+v", code, vs)
	}
	if code, vs := set(user, projectPath, tier.ID, "gold"); code != 200 || valueOf(vs, tier.ID) != "gold" {
		t.Errorf("set tier on project: %d %+v", code, vs)
	}
	var vs []metadata.Value
	user.do("GET", accountPath+"/attributes", nil, &vs)
	if v := valueOf(vs, tier.ID); v != nil {
		t.Errorf("project value inherited by account: %v", v)
	}
	if len(vs) != 2 {
		t.Errorf("account attributes: %+v", vs)
	}

	for _, bad := range []struct {
		path  string
		def   int64
		value any
	}{
		{projectPath, tier.ID, "bronze"},
		{resourcePath, cms.ID, "yes"},
		{accountPath, cost.ID, "12"},
		{clientPath, review.ID, "31/12/2026"},
		{clientPath, stack.ID, []string{"rust"}},
	} {
		if code, _ := set(user, bad.path, bad.def, bad.value); code != 400 {
			t.Errorf("invalid value %v: %d", bad.value, code)
		}
	}
	if code, vs := set(user, accountPath, cost.ID, json.Number("1234.50")); code != 200 || valueOf(vs, cost.ID) != 1234.5 {
		t.Errorf("number: %d %+v", code, vs)
	}
	if code, vs := set(user, clientPath, review.ID, "2026-12-31"); code != 200 || valueOf(vs, review.ID) != "2026-12-31" {
		t.Errorf("date: %d %+v", code, vs)
	}
	if code, vs := set(user, clientPath, stack.ID, []string{"java", "php"}); code != 200 || fmt.Sprint(valueOf(vs, stack.ID)) != "[php java]" {
		t.Errorf("multi: %d %+v", code, vs)
	}
	if code, _ := set(user, "/api/clients/999999", review.ID, "2026-12-31"); code != 404 {
		t.Errorf("missing client: %d", code)
	}

	if code := user.do("POST", "/api/attributes", metadata.DefinitionInput{Name: "x", Type: "bool", Levels: []string{"client"}}, nil); code != 403 {
		t.Errorf("user creates attribute: %d", code)
	}
	if code := admin.do("POST", "/api/attributes", metadata.DefinitionInput{Name: "cms", Type: "text", Levels: []string{"client"}}, nil); code != 409 {
		t.Errorf("duplicate name: %d", code)
	}
	if code := admin.do("POST", "/api/attributes", metadata.DefinitionInput{Name: "y", Type: "enum", Levels: []string{"client"}}, nil); code != 400 {
		t.Errorf("enum without options: %d", code)
	}

	patch := func(d metadata.Definition, in metadata.DefinitionInput) int {
		return admin.do("PATCH", fmt.Sprintf("/api/attributes/%d", d.ID), in, nil)
	}
	if code := patch(tier, metadata.DefinitionInput{Name: "Tier", Type: "enum", Levels: []string{"account"}, Options: []string{"gold", "silver"}}); code != 409 {
		t.Errorf("remove level in use: %d", code)
	}
	if code := patch(tier, metadata.DefinitionInput{Name: "Tier", Type: "enum", Levels: []string{"project", "account"}, Options: []string{"silver"}}); code != 409 {
		t.Errorf("remove option in use: %d", code)
	}
	if code := patch(stack, metadata.DefinitionInput{Name: "Stack", Type: "multi_enum", Levels: []string{"client", "resource"}, Options: []string{"php", "java"}}); code != 200 {
		t.Errorf("remove unused option: %d", code)
	}
	if code := patch(stack, metadata.DefinitionInput{Name: "Stack", Type: "multi_enum", Levels: []string{"client"}, Options: []string{"php"}}); code != 409 {
		t.Errorf("remove used multi option: %d", code)
	}
	if code := patch(cms, metadata.DefinitionInput{Name: "CMS", Type: "text", Levels: []string{"resource"}}); code != 409 {
		t.Errorf("change type: %d", code)
	}
	if code := patch(cms, metadata.DefinitionInput{Name: "Has CMS", Type: "bool", Levels: []string{"resource", "account"}}); code != 200 {
		t.Errorf("rename and add level: %d", code)
	}

	if code, vs := set(user, projectPath, tier.ID, nil); code != 200 || valueOf(vs, tier.ID) != nil {
		t.Errorf("clear value: %d %+v", code, vs)
	}
	if code := patch(tier, metadata.DefinitionInput{Name: "Tier", Type: "enum", Levels: []string{"account"}, Options: []string{"silver"}}); code != 200 {
		t.Errorf("remove level after clearing: %d", code)
	}

	if code := admin.do("DELETE", fmt.Sprintf("/api/attributes/%d", cms.ID), nil, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	var n int
	_ = ta.api.Pool.QueryRow(context.Background(), `SELECT count(*) FROM attribute_values WHERE definition_id = $1`, cms.ID).Scan(&n)
	if n != 0 {
		t.Errorf("values left after delete: %d", n)
	}
	var defs []metadata.Definition
	user.do("GET", "/api/attributes", nil, &defs)
	if len(defs) != 4 {
		t.Errorf("definitions: %+v", defs)
	}
}
