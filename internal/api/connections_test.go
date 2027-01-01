package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/store"
)

func TestConnectionSecretIsWriteOnly(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	const secret = "wJalrXUtnFEMI-very-secret"
	body := map[string]any{
		"provider": "aws", "name": "hub", "credential_mode": "access_key",
		"credential": map[string]string{"access_key_id": "AKIAHUB", "secret_access_key": secret},
	}
	code, resp := admin.raw("POST", "/api/connections", body)
	if code != 201 {
		t.Fatalf("create: %d %s", code, resp)
	}
	var conn connectionJSON
	admin.do("GET", "/api/connections", nil, &[]connectionJSON{})
	admin.do("GET", "/api/connections/1", nil, &conn)
	if !conn.HasCredential || conn.DefaultRoleName == nil || *conn.DefaultRoleName != "CloudminatiReadOnly" {
		t.Errorf("connection = %+v", conn)
	}

	code, resp = admin.raw("PATCH", "/api/connections/1", map[string]any{
		"credential": map[string]string{"access_key_id": "AKIAHUB2", "secret_access_key": secret + "2"},
	})
	if code != 200 {
		t.Fatalf("rotate key: %d %s", code, resp)
	}

	// Every read endpoint: no response contains the secret or the key id.
	for _, path := range []string{"/api/connections", "/api/connections/1", "/api/aws/external-id"} {
		_, out := admin.raw("GET", path, nil)
		if strings.Contains(out, secret) || strings.Contains(out, "AKIAHUB") {
			t.Errorf("%s leaks the credential: %s", path, out)
		}
	}
}

func TestConnectionRules(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	cases := []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"provider": "aws", "name": "x", "credential_mode": "sa_key", "credential": map[string]string{}}, 400},
		{map[string]any{"provider": "aws", "name": "x", "credential_mode": "access_key", "credential": map[string]string{"access_key_id": "A"}}, 400},
		{map[string]any{"provider": "aws", "name": "x", "credential_mode": "ambient", "credential": map[string]string{"a": "b"}}, 400},
		{map[string]any{"provider": "aws", "name": "x", "credential_mode": "ambient", "default_role_name": "bad role"}, 400},
		{map[string]any{"provider": "aws", "name": "ambient", "credential_mode": "ambient"}, 201},
		{map[string]any{"provider": "aws", "name": "AMBIENT", "credential_mode": "ambient"}, 409},
	}
	for i, tc := range cases {
		if code, out := admin.raw("POST", "/api/connections", tc.body); code != tc.want {
			t.Errorf("case %d: %d, want %d (%s)", i, code, tc.want, out)
		}
	}

	var c clientJSON
	admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, &c)
	var p projectJSON
	admin.do("POST", fmt.Sprintf("/api/clients/%d/projects", c.ID), map[string]string{"name": "web"}, &p)
	var acc accountJSON
	if code, out := admin.raw("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111122223333", "project_id": p.ID, "connection_id": 1}); code != 201 {
		t.Fatalf("account with connection: %d %s", code, out)
	}
	admin.do("GET", "/api/accounts", nil, &[]accountJSON{})
	if code := admin.do("DELETE", "/api/connections/1", nil, nil); code != 409 {
		t.Errorf("delete a connection in use: %d", code)
	}
	admin.do("GET", "/api/accounts/1", nil, &acc)
	if code := admin.do("PATCH", "/api/accounts/1", map[string]any{"connection_id": 0}, &acc); code != 200 || acc.ConnectionID != nil {
		t.Errorf("unlink: %d %+v", code, acc)
	}
	// The account still uses it: it is the only one of its provider.
	if code := admin.do("DELETE", "/api/connections/1", nil, nil); code != 409 {
		t.Errorf("delete the only connection of an account: %d", code)
	}
	if code := admin.do("DELETE", "/api/accounts/1", nil, nil); code != 204 {
		t.Errorf("delete the account: %d", code)
	}
	if code := admin.do("DELETE", "/api/connections/1", nil, nil); code != 204 {
		t.Errorf("delete an unused connection: %d", code)
	}
}

func TestAWSOnboarding(t *testing.T) {
	ta := newTestAPI(t)
	ta.api.HubIdentity = func(context.Context, store.CloudConnection) (string, error) {
		return "arn:aws:sts::999999999999:assumed-role/cloudminati-hub/i-123", nil
	}
	ta.api.AWSRoleTemplateURL = "https://s3.eu-west-1.amazonaws.com/bucket/cloudminati-role.yaml"
	ta.api.AWSRoleTemplate = []byte("AWSTemplateFormatVersion: x")
	ta.api.AWSStackSetTemplate = []byte("AWSTemplateFormatVersion: y")
	ta.srv.Config.Handler = New(ta.api.Deps)
	admin := ta.login(t, "admin@example.com")
	admin.do("POST", "/api/connections", map[string]any{"provider": "aws", "name": "hub", "credential_mode": "ambient"}, nil)

	var ob onboardingJSON
	admin.do("GET", "/api/aws/onboarding?connection_id=1", nil, &ob)
	if ob.TrustedPrincipalARN != "arn:aws:iam::999999999999:role/cloudminati-hub" || len(ob.Problems) != 0 {
		t.Fatalf("onboarding = %+v", ob)
	}
	if !strings.Contains(ob.QuickCreateURL, "param_ExternalId="+ob.ExternalID) {
		t.Errorf("quick-create url %s lacks the external id", ob.QuickCreateURL)
	}
	if code, body := admin.raw("GET", "/api/aws/role-template", nil); code != 200 || body != "AWSTemplateFormatVersion: x" {
		t.Errorf("template: %d %q", code, body)
	}
	if !strings.Contains(ob.StackSetQuickCreateURL, "cloudminati-stackset.yaml") {
		t.Errorf("stackset quick-create url = %q", ob.StackSetQuickCreateURL)
	}
	if code, body := admin.raw("GET", "/api/aws/stackset-template", nil); code != 200 || body != "AWSTemplateFormatVersion: y" {
		t.Errorf("stackset template: %d %q", code, body)
	}
}

func TestValidateWithoutConnection(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	admin.do("POST", "/api/accounts", map[string]any{"provider": "aws", "external_id": "111122223333"}, nil)
	var v validationJSON
	if code := admin.do("POST", "/api/accounts/1/validate", map[string]any{}, &v); code != 200 {
		t.Fatalf("validate: %d", code)
	}
	if v.OK || !strings.Contains(v.Error, "no connection") || v.Onboarding == nil || v.Onboarding.ExternalID == "" {
		t.Errorf("validation = %+v", v)
	}
}
