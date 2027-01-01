package gcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"cloud.google.com/go/compute/metadata"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// scope is the OAuth scope of every call; the IAM role of the hub limits it to reads.
const scope = "https://www.googleapis.com/auth/cloud-platform"

const userinfoURL = "https://openidconnect.googleapis.com/v1/userinfo"

func cacheKey(a provider.Account) string {
	h := sha256.New()
	h.Write([]byte(a.Params[connections.ParamCredentialMode]))
	h.Write([]byte{0})
	h.Write(a.Credential)
	return hex.EncodeToString(h.Sum(nil))
}

// credentials loads the hub identity of a connection. Stored credentials are loaded by their
// expected type, so a configuration of another type is never used (https://docs.cloud.google.com/docs/authentication/external/externally-sourced-credentials).
func (p *Provider) credentials(ctx context.Context, a provider.Account) (*google.Credentials, error) {
	if p.cfg.HTTPClient != nil {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, p.cfg.HTTPClient)
	}
	switch mode := a.Params[connections.ParamCredentialMode]; mode {
	case connections.ModeAmbient:
		return google.FindDefaultCredentials(ctx, scope)
	case connections.ModeSAKey:
		return google.CredentialsFromJSONWithType(ctx, a.Credential, google.ServiceAccount, scope)
	case connections.ModeWIFConfig:
		return google.CredentialsFromJSONWithType(ctx, a.Credential, google.ExternalAccount, scope)
	default:
		return nil, fmt.Errorf("unsupported credential mode %q", mode)
	}
}

// tokenSource returns the cached token source of the connection, kept only in memory.
func (p *Provider) tokenSource(ctx context.Context, a provider.Account) (oauth2.TokenSource, error) {
	key := cacheKey(a)
	p.mu.Lock()
	defer p.mu.Unlock()
	if ts, ok := p.tokens[key]; ok {
		return ts, nil
	}
	c, err := p.credentials(context.WithoutCancel(ctx), a)
	if err != nil {
		return nil, err
	}
	ts := oauth2.ReuseTokenSource(nil, quietSource{c.TokenSource})
	p.tokens[key] = ts
	return ts, nil
}

// quietSource drops from the error of a URL credential source the answer of the URL, which the
// library copies: it would show pages of the internal network.
type quietSource struct{ oauth2.TokenSource }

var urlSourceError = regexp.MustCompile(`(?s)(oauth2/google/externalaccount: status code \d+): .*`)

func (s quietSource) Token() (*oauth2.Token, error) {
	tok, err := s.TokenSource.Token()
	if err != nil {
		if msg := err.Error(); urlSourceError.MatchString(msg) {
			return nil, errors.New(urlSourceError.ReplaceAllString(msg, "$1"))
		}
	}
	return tok, err
}

// HubIdentity obtains a token with the connection's credential and returns the principal it acts as.
func (p *Provider) HubIdentity(ctx context.Context, a provider.Account) (string, error) {
	ts, err := p.tokenSource(ctx, a)
	if err != nil {
		return "", err
	}
	tok, err := ts.Token()
	if err != nil {
		return "", err
	}
	raw := a.Credential
	if a.Params[connections.ParamCredentialMode] == connections.ModeAmbient {
		c, err := p.credentials(ctx, a)
		if err != nil {
			return "", err
		}
		if raw = c.JSON; raw == nil {
			return metadata.EmailWithContext(ctx, "default")
		}
	}
	return p.principal(ctx, raw, tok)
}

// principal names the identity of a credential file without exposing any secret.
func (p *Provider) principal(ctx context.Context, raw []byte, tok *oauth2.Token) (string, error) {
	var f struct {
		Type        string `json:"type"`
		ClientEmail string `json:"client_email"`
		connections.GCPExternalAccount
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return "", errors.New("unreadable credential")
	}
	switch f.Type {
	case "service_account":
		return f.ClientEmail, nil
	case "external_account", "impersonated_service_account":
		if sa := f.ImpersonatedServiceAccount(); sa != "" {
			return sa, nil
		}
		return "federated principal of " + f.Audience, nil
	case "authorized_user":
		return p.userEmail(ctx, tok)
	default:
		return f.Type, nil
	}
}

// userEmail reads the email of an authorized_user token (local ADC of a developer).
func (p *Provider) userEmail(ctx context.Context, tok *oauth2.Token) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userinfoURL, nil)
	if err != nil {
		return "", err
	}
	tok.SetAuthHeader(req)
	hc := http.DefaultClient
	if p.cfg.HTTPClient != nil {
		hc = p.cfg.HTTPClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var u struct {
		Email string `json:"email"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&u) != nil || u.Email == "" {
		return "authorized user", nil
	}
	return u.Email, nil
}
