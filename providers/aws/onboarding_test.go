package aws

import (
	"net/url"
	"strings"
	"testing"
)

func TestQuickCreateURL(t *testing.T) {
	u := QuickCreateURL("https://s3.eu-west-1.amazonaws.com/bucket/cloudminati-role.yaml", "cloudminati-ABC",
		"arn:aws:iam::999999999999:user/hub", "CloudminatiReadOnly")
	prefix := "https://us-east-1.console.aws.amazon.com/cloudformation/home?region=us-east-1#/stacks/create/review?"
	if !strings.HasPrefix(u, prefix) {
		t.Fatalf("url = %s", u)
	}
	q, err := url.ParseQuery(strings.TrimPrefix(u, prefix))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"templateURL":               "https://s3.eu-west-1.amazonaws.com/bucket/cloudminati-role.yaml",
		"stackName":                 "CloudminatiReadOnly",
		"param_ExternalId":          "cloudminati-ABC",
		"param_TrustedPrincipalArn": "arn:aws:iam::999999999999:user/hub",
		"param_RoleName":            "CloudminatiReadOnly",
	}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
}

func TestTrustPrincipal(t *testing.T) {
	cases := map[string]string{
		"arn:aws:sts::123456789012:assumed-role/cloudminati-hub/i-0abc": "arn:aws:iam::123456789012:role/cloudminati-hub",
		"arn:aws-cn:sts::123456789012:assumed-role/hub/session":         "arn:aws-cn:iam::123456789012:role/hub",
		"arn:aws:iam::123456789012:user/cloudminati":                    "arn:aws:iam::123456789012:user/cloudminati",
	}
	for in, want := range cases {
		if got := TrustPrincipal(in); got != want {
			t.Errorf("TrustPrincipal(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestStackSetQuickCreateURL(t *testing.T) {
	role := "https://bucket.s3.eu-west-1.amazonaws.com/onboarding/aws/cloudminati-role.yaml"
	u := StackSetQuickCreateURL(role, "cloudminati-ABC", "arn:aws:iam::999999999999:user/hub", "CloudminatiReadOnly")
	_, query, ok := strings.Cut(u, "#/stacks/create/review?")
	if !ok {
		t.Fatalf("url = %s", u)
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"templateURL":           "https://bucket.s3.eu-west-1.amazonaws.com/onboarding/aws/cloudminati-stackset.yaml",
		"param_RoleTemplateURL": role,
		"param_ExternalId":      "cloudminati-ABC",
		"param_RoleName":        "CloudminatiReadOnly",
	}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
}
