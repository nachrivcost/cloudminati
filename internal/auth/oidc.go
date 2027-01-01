package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/oauth2"

	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// CallbackPath is where the IdP sends the browser back; the redirect URI is PublicURL + CallbackPath.
const CallbackPath = "/api/auth/oidc/callback"

const (
	oidcKey        = "oidc"
	oidcSecretKind = "oidc_client_secret" //nolint:gosec // G101: a credential kind, not a credential
	// oidcLoginTTL bounds the time between the redirect to the IdP and the callback.
	oidcLoginTTL     = 10 * time.Minute
	oidcTimeout      = 15 * time.Second
	discoveryTimeout = 5 * time.Second
	oidcProviderTTL  = time.Hour
	defaultGroupsKey = "groups"
)

// OIDC errors. ErrOIDCRejected wraps the reason a valid IdP user may not enter.
var (
	ErrOIDCDisabled    = errors.New("single sign-on is not enabled")
	ErrOIDCUnavailable = errors.New("the identity provider is not reachable")
	ErrOIDCState       = errors.New("the sign-in expired or did not start here")
	ErrOIDCRejected    = errors.New("sign-in rejected")
)

// OIDCConfig is the SSO configuration, stored in settings; the client secret lives in the vault.
type OIDCConfig struct {
	Enabled     bool     `json:"enabled"`
	Issuer      string   `json:"issuer"`
	ClientID    string   `json:"client_id"`
	SecretID    *int64   `json:"secret_id,omitempty"`
	Scopes      []string `json:"scopes"`
	GroupsClaim string   `json:"groups_claim"`
	AdminGroups []string `json:"admin_groups"`
	UserGroups  []string `json:"user_groups"`
	// DefaultRole is given when no group matches; empty rejects the user.
	DefaultRole string `json:"default_role"`
	PublicURL   string `json:"public_url"`
	ButtonLabel string `json:"button_label"`
}

// OIDCInput changes the configuration. Secret nil keeps the stored one; empty removes it.
type OIDCInput struct {
	OIDCConfig
	Secret *string
}

// Role maps the IdP groups of a user to a role, or "" if the user may not enter.
func (c OIDCConfig) Role(groups []string) string {
	has := func(want []string) bool {
		return slices.ContainsFunc(groups, func(g string) bool { return slices.Contains(want, g) })
	}
	switch {
	case has(c.AdminGroups):
		return RoleAdmin
	case has(c.UserGroups):
		return RoleUser
	}
	return c.DefaultRole
}

// OIDC signs users in with an OpenID Connect provider (Authorization Code + PKCE).
type OIDC struct {
	auth  *Service
	vault *secrets.Vault
	// Client is used for discovery, keys and token calls; nil uses idpClient.
	Client *http.Client

	mu       sync.Mutex
	provider *oidc.Provider
	issuer   string
	loadedAt time.Time
}

// NewOIDC returns the SSO service.
func NewOIDC(s *Service, v *secrets.Vault) *OIDC {
	return &OIDC{auth: s, vault: v}
}

func (o *OIDC) ctx(ctx context.Context) context.Context {
	if o.Client != nil {
		return oidc.ClientContext(ctx, o.Client)
	}
	return oidc.ClientContext(ctx, idpClient)
}

// idpClient stays on the identity provider's host and keeps the body of a failed GET out of the
// errors an administrator sees, so the issuer field cannot be used to read internal services.
var idpClient = &http.Client{
	Timeout:   discoveryTimeout,
	Transport: quietErrors{http.DefaultTransport},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme {
			return errors.New("the identity provider redirects to another address")
		}
		return nil
	},
}

type quietErrors struct{ next http.RoundTripper }

func (q quietErrors) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := q.next.RoundTrip(r)
	if err == nil && r.Method == http.MethodGet && resp.StatusCode >= 400 {
		_ = resp.Body.Close()
		resp.Body, resp.ContentLength = http.NoBody, 0
	}
	return resp, err
}

// Config returns the stored configuration, empty if there is none.
func (o *OIDC) Config(ctx context.Context) (OIDCConfig, error) {
	var c OIDCConfig
	var raw []byte
	err := o.auth.pool.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", oidcKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return OIDCConfig{
			GroupsClaim: defaultGroupsKey, Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
			AdminGroups: []string{}, UserGroups: []string{},
		}, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

func cleanList(in []string) []string {
	out := []string{}
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func checkURL(field, raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: %s must be an http or https URL", ErrInvalid, field)
	}
	return raw, nil
}

// checkIssuer also requires https except on loopback: the signing keys are fetched from the issuer.
// The issuer keeps its trailing slash, because it must match the one in the tokens exactly.
func checkIssuer(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if _, err := checkURL("issuer", raw); err != nil {
		return "", err
	}
	u, _ := url.Parse(raw)
	if u.Scheme == "http" {
		ip, err := netip.ParseAddr(u.Hostname())
		if u.Hostname() != "localhost" && (err != nil || !ip.IsLoopback()) {
			return "", fmt.Errorf("%w: the issuer must use https (http only on localhost)", ErrInvalid)
		}
	}
	return raw, nil
}

// SaveConfig validates and stores the configuration.
func (o *OIDC) SaveConfig(ctx context.Context, in OIDCInput, by *int64) (OIDCConfig, error) {
	c := in.OIDCConfig
	c.ClientID = strings.TrimSpace(c.ClientID)
	c.GroupsClaim = strings.TrimSpace(c.GroupsClaim)
	if c.GroupsClaim == "" {
		c.GroupsClaim = defaultGroupsKey
	}
	c.Scopes = cleanList(append([]string{oidc.ScopeOpenID}, c.Scopes...))
	c.AdminGroups = cleanList(c.AdminGroups)
	c.UserGroups = cleanList(c.UserGroups)
	c.ButtonLabel = strings.TrimSpace(c.ButtonLabel)
	if c.DefaultRole != "" && c.DefaultRole != RoleUser {
		return c, fmt.Errorf("%w: the default role can only be user or none", ErrInvalid)
	}
	var err error
	if c.Issuer != "" || c.Enabled {
		if c.Issuer, err = checkIssuer(c.Issuer); err != nil {
			return c, err
		}
	}
	if c.PublicURL != "" || c.Enabled {
		if c.PublicURL, err = checkURL("public URL", c.PublicURL); err != nil {
			return c, err
		}
	}
	if c.Enabled && c.ClientID == "" {
		return c, fmt.Errorf("%w: the client id is required", ErrInvalid)
	}
	if c.Enabled && c.DefaultRole == "" && len(c.AdminGroups)+len(c.UserGroups) == 0 {
		return c, fmt.Errorf("%w: map at least one group or give a default role, or nobody could sign in", ErrInvalid)
	}
	err = pgx.BeginFunc(ctx, o.auth.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('cloudminati:oidc'))"); err != nil {
			return err
		}
		cur, err := o.Config(ctx)
		if err != nil {
			return err
		}
		c.SecretID = cur.SecretID
		// The stored secret goes to the issuer's token endpoint: it never follows a change of issuer.
		if in.Secret == nil && c.SecretID != nil && c.Issuer != cur.Issuer {
			return fmt.Errorf("%w: enter the client secret again to change the issuer", ErrInvalid)
		}
		switch {
		case in.Secret == nil:
		case *in.Secret == "" && c.SecretID != nil:
			if err := o.vault.Delete(ctx, tx, *c.SecretID); err != nil {
				return err
			}
			c.SecretID = nil
		case *in.Secret == "":
		case c.SecretID != nil:
			if err := o.vault.Replace(ctx, tx, *c.SecretID, []byte(*in.Secret)); err != nil {
				return err
			}
		default:
			id, err := o.vault.Create(ctx, tx, oidcSecretKind, []byte(*in.Secret), by)
			if err != nil {
				return err
			}
			c.SecretID = &id
		}
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, oidcKey, raw)
		return err
	})
	if err != nil {
		return c, err
	}
	o.mu.Lock()
	o.provider = nil
	o.mu.Unlock()
	return c, nil
}

// Discover fetches the discovery document of an issuer, to check it before saving.
func (o *OIDC) Discover(ctx context.Context, issuer string) error {
	issuer, err := checkIssuer(issuer)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	if _, err := oidc.NewProvider(o.ctx(ctx), issuer); err != nil {
		return fmt.Errorf("%w: %v", ErrOIDCUnavailable, err)
	}
	return nil
}

// providerFor returns the provider of the issuer; fresh discovers it again, so a sign-in never
// starts by sending the browser to an IdP that is down.
func (o *OIDC) providerFor(ctx context.Context, issuer string, fresh bool) (*oidc.Provider, error) {
	o.mu.Lock()
	p, ok := o.provider, !fresh && o.provider != nil && o.issuer == issuer && time.Since(o.loadedAt) < oidcProviderTTL
	o.mu.Unlock()
	if ok {
		return p, nil
	}
	// Without the lock: a slow IdP must not queue the other sign-ins.
	tctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	p, err := oidc.NewProvider(o.ctx(tctx), issuer)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOIDCUnavailable, err)
	}
	o.mu.Lock()
	o.provider, o.issuer, o.loadedAt = p, issuer, time.Now()
	o.mu.Unlock()
	return p, nil
}

func (o *OIDC) oauth(ctx context.Context, c OIDCConfig, p *oidc.Provider) (*oauth2.Config, error) {
	oc := &oauth2.Config{
		ClientID: c.ClientID, Endpoint: p.Endpoint(), Scopes: c.Scopes, RedirectURL: c.PublicURL + CallbackPath,
	}
	if c.SecretID != nil {
		secret, err := o.vault.Decrypt(ctx, *c.SecretID)
		if err != nil {
			return nil, err
		}
		oc.ClientSecret = string(secret)
	}
	return oc, nil
}

func (o *OIDC) enabled(ctx context.Context) (OIDCConfig, error) {
	c, err := o.Config(ctx)
	if err == nil && !c.Enabled {
		err = ErrOIDCDisabled
	}
	return c, err
}

// Start begins a sign-in: it returns the IdP URL and the state the browser must bring back.
func (o *OIDC) Start(ctx context.Context) (authURL, state string, err error) {
	c, err := o.enabled(ctx)
	if err != nil {
		return "", "", err
	}
	p, err := o.providerFor(ctx, c.Issuer, true)
	if err != nil {
		return "", "", err
	}
	oc, err := o.oauth(ctx, c, p)
	if err != nil {
		return "", "", err
	}
	state, nonce, verifier := newToken(), newToken(), oauth2.GenerateVerifier()
	if _, err := o.auth.pool.Exec(ctx, "DELETE FROM oidc_logins WHERE created_at < now() - $1::interval",
		oidcLoginTTL.String()); err != nil {
		return "", "", err
	}
	if _, err := o.auth.pool.Exec(ctx, "INSERT INTO oidc_logins (state_hash, nonce, verifier) VALUES ($1, $2, $3)",
		hashToken(state), nonce, verifier); err != nil {
		return "", "", err
	}
	return oc.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), state, nil
}

// Identity is what Cloudminati takes from the ID token.
type Identity struct {
	Subject string
	Email   string
	Name    string
	Groups  []string
}

// Finish completes a sign-in with the code from the callback: it checks the ID token, provisions or
// updates the user with the role of their groups and opens a session.
func (o *OIDC) Finish(ctx context.Context, state, code string) (string, store.User, error) {
	var nonce, verifier string
	var fresh bool
	err := o.auth.pool.QueryRow(ctx, `DELETE FROM oidc_logins WHERE state_hash = $1 RETURNING nonce, verifier,
		created_at > now() - $2::interval`, hashToken(state), oidcLoginTTL.String()).Scan(&nonce, &verifier, &fresh)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !fresh) {
		return "", store.User{}, ErrOIDCState
	}
	if err != nil {
		return "", store.User{}, err
	}
	c, err := o.enabled(ctx)
	if err != nil {
		return "", store.User{}, err
	}
	id, err := o.verify(ctx, c, code, nonce, verifier)
	if err != nil {
		return "", store.User{}, err
	}
	return o.provision(ctx, c, id)
}

func (o *OIDC) verify(ctx context.Context, c OIDCConfig, code, nonce, verifier string) (Identity, error) {
	p, err := o.providerFor(ctx, c.Issuer, false)
	if err != nil {
		return Identity{}, err
	}
	oc, err := o.oauth(ctx, c, p)
	if err != nil {
		return Identity{}, err
	}
	tctx, cancel := context.WithTimeout(o.ctx(ctx), oidcTimeout)
	defer cancel()
	if o.Client != nil {
		tctx = context.WithValue(tctx, oauth2.HTTPClient, o.Client)
	}
	tok, err := oc.Exchange(tctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Identity{}, fmt.Errorf("exchange the code: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return Identity{}, errors.New("the token response has no id_token")
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: c.ClientID}).Verify(tctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("verify the ID token: %w", err)
	}
	if idt.Nonce != nonce {
		return Identity{}, errors.New("the ID token nonce does not match")
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		return Identity{}, err
	}
	id := Identity{Subject: idt.Subject, Groups: groupsOf(claims[c.GroupsClaim])}
	email, _ := claims["email"].(string)
	// Some IdPs send the claim as a string.
	if v := claims["email_verified"]; v != nil && v != true && v != "true" {
		return id, fmt.Errorf("%w: the IdP says the email %s is not verified", ErrOIDCRejected, email)
	}
	if id.Email, err = normalizeEmail(email); err != nil {
		return id, fmt.Errorf("%w: the ID token has no valid email claim", ErrOIDCRejected)
	}
	for _, k := range []string{"name", "preferred_username"} {
		if n, _ := claims[k].(string); strings.TrimSpace(n) != "" {
			id.Name = strings.TrimSpace(n)
			break
		}
	}
	return id, nil
}

// groupsOf reads a groups claim, a list or a single string.
func groupsOf(v any) []string {
	switch g := v.(type) {
	case string:
		return []string{g}
	case []any:
		out := make([]string, 0, len(g))
		for _, x := range g {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// provision creates or updates the user of an identity and opens their session.
func (o *OIDC) provision(ctx context.Context, c OIDCConfig, id Identity) (string, store.User, error) {
	role := c.Role(id.Groups)
	if role == "" {
		// The IdP took the access away: what the user already has open goes too.
		if u, err := o.auth.q.GetUserByOIDC(ctx, store.GetUserByOIDCParams{Issuer: &c.Issuer, Subject: &id.Subject}); err == nil {
			if err := o.auth.RevokeSessions(ctx, u.ID); err != nil {
				return "", store.User{}, err
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", store.User{}, err
		}
		return "", store.User{}, fmt.Errorf("%w: %s is not in any group that grants access (groups: %s)",
			ErrOIDCRejected, id.Email, strings.Join(id.Groups, ", "))
	}
	var u store.User
	var token string
	err := pgx.BeginFunc(ctx, o.auth.pool, func(tx pgx.Tx) error {
		q := o.auth.q.WithTx(tx)
		if _, err := tx.Exec(ctx, "LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		cur, err := q.GetUserByOIDC(ctx, store.GetUserByOIDCParams{Issuer: &c.Issuer, Subject: &id.Subject})
		if errors.Is(err, pgx.ErrNoRows) {
			u, err = q.CreateOIDCUser(ctx, store.CreateOIDCUserParams{
				Email: id.Email, DisplayName: id.Name, Role: role, Issuer: &c.Issuer, Subject: &id.Subject,
			})
			if err != nil {
				return emailTaken(err, id.Email)
			}
			token, err = o.auth.openSession(ctx, q, u.ID)
			return err
		}
		if err != nil {
			return err
		}
		if cur.Disabled {
			return fmt.Errorf("%w: the user %s is disabled", ErrOIDCRejected, cur.Email)
		}
		// The groups decide the role on every sign-in, but never leave the instance without an administrator.
		if cur.Role == RoleAdmin && role != RoleAdmin {
			n, err := q.CountActiveAdmins(ctx)
			if err != nil {
				return err
			}
			if n <= 1 {
				role = RoleAdmin
			}
		}
		name := id.Name
		if name == "" {
			name = cur.DisplayName
		}
		u, err = q.UpdateOIDCUser(ctx, store.UpdateOIDCUserParams{ID: cur.ID, Email: id.Email, DisplayName: name, Role: role})
		if err != nil {
			return emailTaken(err, id.Email)
		}
		token, err = o.auth.openSession(ctx, q, u.ID)
		return err
	})
	if err != nil {
		return "", store.User{}, err
	}
	return token, u, nil
}

// emailTaken rejects an IdP user whose email belongs to another user, local or from another IdP:
// linking by email would let whoever controls that email at the IdP take the account.
func emailTaken(err error, email string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return fmt.Errorf("%w: another user already has the email %s", ErrOIDCRejected, email)
	}
	return err
}
