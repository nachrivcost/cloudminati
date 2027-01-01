package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// fakeSTS answers AssumeRole only with the expected ExternalId, and GetCallerIdentity.
type fakeSTS struct {
	externalID string
	assumes    atomic.Int32
	lastKey    atomic.Value
}

func (f *fakeSTS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	// The access key id is the first field of the SigV4 Credential scope.
	if auth := r.Header.Get("Authorization"); strings.Contains(auth, "Credential=") {
		f.lastKey.Store(strings.SplitN(strings.SplitN(auth, "Credential=", 2)[1], "/", 2)[0])
	}
	w.Header().Set("Content-Type", "text/xml")
	switch r.Form.Get("Action") {
	case "AssumeRole":
		f.assumes.Add(1)
		if r.Form.Get("ExternalId") != f.externalID || r.Form.Get("RoleSessionName") != sessionName {
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `<ErrorResponse><Error><Type>Sender</Type><Code>AccessDenied</Code><Message>not authorized to perform sts:AssumeRole</Message></Error><RequestId>1</RequestId></ErrorResponse>`)
			return
		}
		_, _ = fmt.Fprintf(w, `<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleResult>
<Credentials><AccessKeyId>ASIATEMP</AccessKeyId><SecretAccessKey>temp</SecretAccessKey><SessionToken>token</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials>
<AssumedRoleUser><Arn>%s/cloudminati</Arn><AssumedRoleId>AROA:cloudminati</AssumedRoleId></AssumedRoleUser>
</AssumeRoleResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></AssumeRoleResponse>`, r.Form.Get("RoleArn"))
	case "GetCallerIdentity":
		_, _ = fmt.Fprint(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult>
<Arn>arn:aws:iam::999999999999:user/cloudminati-hub</Arn><UserId>AIDA</UserId><Account>999999999999</Account>
</GetCallerIdentityResult><ResponseMetadata><RequestId>1</RequestId></ResponseMetadata></GetCallerIdentityResponse>`)
	default:
		http.Error(w, "unexpected action "+r.Form.Get("Action"), http.StatusBadRequest)
	}
}

func setup(t *testing.T, externalID string) (*Provider, *fakeSTS) {
	t.Helper()
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/nonexistent")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAAMBIENT")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "ambient")
	t.Setenv("AWS_REGION", "eu-west-1")
	f := &fakeSTS{externalID: externalID}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return New(Config{Endpoint: srv.URL}), f
}

func account(mode, externalID string, cred []byte) provider.Account {
	return provider.Account{
		ExternalID: "111122223333",
		Params: map[string]string{
			connections.ParamCredentialMode: mode,
			connections.ParamRoleARN:        "arn:aws:iam::111122223333:role/CloudminatiReadOnly",
			connections.ParamExternalID:     externalID,
		},
		Credential: cred,
	}
}

func TestAssumeRoleWithExternalID(t *testing.T) {
	ctx := context.Background()
	p, f := setup(t, "cloudminati-EXT")
	cfg, err := p.accountConfig(ctx, account(connections.ModeAmbient, "cloudminati-EXT", nil), "eu-central-1")
	if err != nil {
		t.Fatal(err)
	}
	creds, err := cfg.Credentials.Retrieve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if creds.AccessKeyID != "ASIATEMP" || cfg.Region != "eu-central-1" {
		t.Errorf("credentials %s, region %s", creds.AccessKeyID, cfg.Region)
	}
	if got := f.lastKey.Load(); got != "AKIAAMBIENT" {
		t.Errorf("AssumeRole signed with %v, want the ambient key", got)
	}

	// Cached in memory: a second config for the same account does not call STS again.
	cfg2, _ := p.accountConfig(ctx, account(connections.ModeAmbient, "cloudminati-EXT", nil), "us-east-1")
	if _, err := cfg2.Credentials.Retrieve(ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.assumes.Load(); n != 1 {
		t.Errorf("AssumeRole called %d times, want 1", n)
	}
}

func TestWrongExternalIDFails(t *testing.T) {
	ctx := context.Background()
	p, _ := setup(t, "cloudminati-EXT")
	cfg, err := p.accountConfig(ctx, account(connections.ModeAmbient, "other", nil), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Credentials.Retrieve(ctx); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Errorf("wrong ExternalId: %v", err)
	}
}

func TestAccessKeyMode(t *testing.T) {
	ctx := context.Background()
	p, f := setup(t, "cloudminati-EXT")
	key, _ := json.Marshal(connections.AccessKey{AccessKeyID: "AKIAHUB", SecretAccessKey: "hub-secret"})
	a := account(connections.ModeAccessKey, "cloudminati-EXT", key)
	cfg, err := p.accountConfig(ctx, a, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.lastKey.Load(); got != "AKIAHUB" {
		t.Errorf("AssumeRole signed with %v, want the connection key", got)
	}
	arn, err := p.HubIdentity(ctx, a)
	if err != nil || arn != "arn:aws:iam::999999999999:user/cloudminati-hub" {
		t.Errorf("hub identity %q %v", arn, err)
	}
}
