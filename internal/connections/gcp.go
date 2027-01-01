package connections

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Endpoints a GCP credential may use, from Google's checklist for credential configurations from
// external sources (https://docs.cloud.google.com/docs/authentication/external/externally-sourced-credentials). Anything else is rejected before the credential is stored.
const (
	gcpOAuthTokenURL = "https://oauth2.googleapis.com/token" //nolint:gosec // G101: an endpoint, not a credential
	gcpSTSTokenURL   = "https://sts.googleapis.com/v1/token" //nolint:gosec // G101: an endpoint, not a credential
	gcpUniverse      = "googleapis.com"
)

var (
	gcpImpersonationURL = regexp.MustCompile(`^https://iamcredentials\.googleapis\.com/v1/projects/-/serviceAccounts/[^/:?#]+:generateAccessToken$`)
	gcpAudience         = regexp.MustCompile(`^//iam\.googleapis\.com/(projects/\d+|locations/global/workforcePools/[^/]+)/`)
	awsIMDSURLs         = map[string][]string{
		"url":                      {"http://169.254.169.254/latest/meta-data/iam/security-credentials", "http://[fd00:ec2::254]/latest/meta-data/iam/security-credentials"},
		"region_url":               {"http://169.254.169.254/latest/meta-data/placement/availability-zone", "http://[fd00:ec2::254]/latest/meta-data/placement/availability-zone"},
		"imdsv2_session_token_url": {"http://169.254.169.254/latest/api/token", "http://[fd00:ec2::254]/latest/api/token"},
	}
)

// GCPServiceAccountKey is the part of a service account key JSON that is checked.
type GCPServiceAccountKey struct {
	Type           string `json:"type"`
	ClientEmail    string `json:"client_email"`
	PrivateKey     string `json:"private_key"`
	TokenURI       string `json:"token_uri"`
	UniverseDomain string `json:"universe_domain"`
}

// GCPExternalAccount is the part of a Workload Identity Federation configuration that is checked.
type GCPExternalAccount struct {
	Type                           string                     `json:"type"`
	Audience                       string                     `json:"audience"`
	SubjectTokenType               string                     `json:"subject_token_type"`
	TokenURL                       string                     `json:"token_url"`
	ServiceAccountImpersonationURL string                     `json:"service_account_impersonation_url"`
	UniverseDomain                 string                     `json:"universe_domain"`
	CredentialSource               map[string]json.RawMessage `json:"credential_source"`
}

// ImpersonatedServiceAccount returns the email in the impersonation URL, or "" if there is none.
func (e GCPExternalAccount) ImpersonatedServiceAccount() string {
	if e.ServiceAccountImpersonationURL == "" {
		return ""
	}
	s := strings.TrimPrefix(e.ServiceAccountImpersonationURL, "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/")
	return strings.TrimSuffix(s, ":generateAccessToken")
}

func compactJSON(raw json.RawMessage) ([]byte, error) {
	if err := uniqueKeys(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// uniqueKeys rejects a JSON value with a repeated key, in any case: this package and the Google library
// would not read the same one.
func uniqueKeys(dec *json.Decoder) error {
	t, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%w: the credential is not valid JSON", ErrInvalid)
	}
	d, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	for dec.More() {
		if d == '{' {
			k, err := dec.Token()
			if err != nil {
				return fmt.Errorf("%w: the credential is not valid JSON", ErrInvalid)
			}
			key := strings.ToLower(fmt.Sprint(k))
			if seen[key] {
				return fmt.Errorf("%w: the credential repeats the field %q", ErrInvalid, key)
			}
			seen[key] = true
		}
		if err := uniqueKeys(dec); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

// checkGCPServiceAccountKey accepts only a service_account key that talks to Google's token endpoint.
func checkGCPServiceAccountKey(raw json.RawMessage) ([]byte, error) {
	var k GCPServiceAccountKey
	if err := json.Unmarshal(raw, &k); err != nil {
		return nil, fmt.Errorf("%w: the credential is not a JSON key", ErrInvalid)
	}
	switch {
	case k.Type != "service_account":
		return nil, fmt.Errorf("%w: the key type is %q, expected service_account", ErrInvalid, k.Type)
	case k.ClientEmail == "" || k.PrivateKey == "":
		return nil, fmt.Errorf("%w: the key needs client_email and private_key", ErrInvalid)
	case k.TokenURI != "" && k.TokenURI != gcpOAuthTokenURL:
		return nil, fmt.Errorf("%w: token_uri must be %s", ErrInvalid, gcpOAuthTokenURL)
	case k.UniverseDomain != "" && k.UniverseDomain != gcpUniverse:
		return nil, fmt.Errorf("%w: universe_domain must be %s", ErrInvalid, gcpUniverse)
	}
	return compactJSON(raw)
}

// checkGCPExternalAccount accepts a Workload Identity Federation configuration whose endpoints are
// Google's and whose token source is a file, a URL or the AWS metadata service; executables are refused.
func checkGCPExternalAccount(raw json.RawMessage) ([]byte, error) {
	var e GCPExternalAccount
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, fmt.Errorf("%w: the credential is not a JSON configuration", ErrInvalid)
	}
	switch {
	case e.Type != "external_account":
		return nil, fmt.Errorf("%w: the configuration type is %q, expected external_account", ErrInvalid, e.Type)
	case !gcpAudience.MatchString(e.Audience) || e.SubjectTokenType == "":
		return nil, fmt.Errorf("%w: the configuration needs a Workload Identity pool audience and subject_token_type", ErrInvalid)
	case e.TokenURL != gcpSTSTokenURL:
		return nil, fmt.Errorf("%w: token_url must be %s", ErrInvalid, gcpSTSTokenURL)
	case e.ServiceAccountImpersonationURL != "" && !gcpImpersonationURL.MatchString(e.ServiceAccountImpersonationURL):
		return nil, fmt.Errorf("%w: service_account_impersonation_url must be https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/EMAIL:generateAccessToken", ErrInvalid)
	case e.UniverseDomain != "" && e.UniverseDomain != gcpUniverse:
		return nil, fmt.Errorf("%w: universe_domain must be %s", ErrInvalid, gcpUniverse)
	}
	if err := checkCredentialSource(e.CredentialSource); err != nil {
		return nil, err
	}
	return compactJSON(raw)
}

// credentialSourceFields are those of the file, URL and AWS sources (https://docs.cloud.google.com/docs/authentication/external/externally-sourced-credentials).
var credentialSourceFields = []string{"file", "url", "headers", "format", "environment_id", "region_url",
	"regional_cred_verification_url", "cred_verification_url", "imdsv2_session_token_url"}

func checkCredentialSource(cs map[string]json.RawMessage) error {
	// The Google library matches keys without case, so "URL" would skip the checks below.
	for k := range cs {
		if k == "executable" {
			return fmt.Errorf("%w: executable credential sources are not allowed", ErrInvalid)
		}
		if !slices.Contains(credentialSourceFields, k) {
			return fmt.Errorf("%w: credential_source has an unknown field %q", ErrInvalid, k)
		}
	}
	str := func(k string) string {
		var s string
		_ = json.Unmarshal(cs[k], &s)
		return s
	}
	if env := str("environment_id"); env != "" {
		if !strings.HasPrefix(strings.ToLower(env), "aws") {
			return fmt.Errorf("%w: unsupported environment_id %q", ErrInvalid, env)
		}
		for k, allowed := range awsIMDSURLs {
			if v := str(k); v != "" && !slices.Contains(allowed, v) {
				return fmt.Errorf("%w: credential_source.%s must be the AWS metadata endpoint", ErrInvalid, k)
			}
		}
		return nil
	}
	if (str("file") == "") == (str("url") == "") {
		return fmt.Errorf("%w: credential_source needs exactly one of file, url or environment_id", ErrInvalid)
	}
	return nil
}
