package connections

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckGCPServiceAccountKey(t *testing.T) {
	ok := `{"type":"service_account","client_email":"hub@p.iam.gserviceaccount.com","private_key":"k","token_uri":"https://oauth2.googleapis.com/token"}`
	if _, err := checkCredential(ModeSAKey, []byte(ok)); err != nil {
		t.Fatalf("valid key: %v", err)
	}
	for name, raw := range map[string]string{
		"authorized user": `{"type":"authorized_user","client_id":"x","refresh_token":"y"}`,
		"external":        `{"type":"external_account"}`,
		"no private key":  `{"type":"service_account","client_email":"a@b"}`,
		"foreign token":   `{"type":"service_account","client_email":"a@b","private_key":"k","token_uri":"https://evil.example/token"}`,
		"other universe":  `{"type":"service_account","client_email":"a@b","private_key":"k","universe_domain":"example.com"}`,
		"not json":        `"key"`,
		"empty":           ``,
	} {
		if _, err := checkCredential(ModeSAKey, []byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestCheckGCPExternalAccount(t *testing.T) {
	const aud = `"audience":"//iam.googleapis.com/projects/123/locations/global/workloadIdentityPools/pool/providers/aws"`
	const base = `"type":"external_account",` + aud + `,"subject_token_type":"urn:ietf:params:aws:token-type:aws4_request","token_url":"https://sts.googleapis.com/v1/token"`
	const imp = `"service_account_impersonation_url":"https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/hub@p.iam.gserviceaccount.com:generateAccessToken"`
	const aws = `"credential_source":{"environment_id":"aws1","region_url":"http://169.254.169.254/latest/meta-data/placement/availability-zone","url":"http://169.254.169.254/latest/meta-data/iam/security-credentials","regional_cred_verification_url":"https://sts.{region}.amazonaws.com?Action=GetCallerIdentity&Version=2011-06-15"}`
	valid := map[string]string{
		"aws with impersonation": `{` + base + `,` + imp + `,` + aws + `}`,
		"file":                   `{` + base + `,"credential_source":{"file":"/var/run/secrets/token"}}`,
		"url":                    `{` + base + `,"credential_source":{"url":"http://169.254.169.254/metadata/identity/oauth2/token","headers":{"Metadata":"True"}}}`,
	}
	for name, raw := range valid {
		if _, err := checkCredential(ModeWIFConfig, []byte(raw)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	invalid := map[string]string{
		"service account":   `{"type":"service_account","client_email":"a@b","private_key":"k"}`,
		"executable":        `{` + base + `,"credential_source":{"executable":{"command":"/bin/sh -c id"}}}`,
		"foreign sts":       strings.Replace(`{`+base+`,`+aws+`}`, "https://sts.googleapis.com/v1/token", "https://evil.example/token", 1),
		"foreign imp":       `{` + base + `,"service_account_impersonation_url":"https://evil.example/x:generateAccessToken",` + aws + `}`,
		"foreign imds":      strings.Replace(`{`+base+`,`+aws+`}`, "http://169.254.169.254/latest/meta-data/iam", "http://10.0.0.1/latest/meta-data/iam", 1),
		"imds other case":   strings.Replace(`{`+base+`,`+aws+`}`, `"url":"http://169.254.169.254/latest/meta-data/iam`, `"URL":"http://10.0.0.1/latest/meta-data/iam`, 1),
		"folded field":      `{` + base + `,"credential_source":{"environment_id":"aws1","imdſv2_session_token_url":"http://10.0.0.1/"}}`,
		"repeated field":    `{` + base + `,"credential_source":{"executable":{"command":"id"}},"credential_source":null,"Credential_Source":{"file":"/a"}}`,
		"two sources":       `{` + base + `,"credential_source":{"file":"/a","url":"http://b"}}`,
		"no source":         `{` + base + `,"credential_source":{}}`,
		"bad audience":      strings.Replace(`{`+base+`,`+aws+`}`, "//iam.googleapis.com/projects/123", "//evil.example/projects/123", 1),
		"azure environment": `{` + base + `,"credential_source":{"environment_id":"azure1"}}`,
	}
	for name, raw := range invalid {
		if _, err := checkCredential(ModeWIFConfig, []byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestImpersonatedServiceAccount(t *testing.T) {
	e := GCPExternalAccount{ServiceAccountImpersonationURL: "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/hub@p.iam.gserviceaccount.com:generateAccessToken"}
	if got := e.ImpersonatedServiceAccount(); got != "hub@p.iam.gserviceaccount.com" {
		t.Errorf("got %q", got)
	}
}
