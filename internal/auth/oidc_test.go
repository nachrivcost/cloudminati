package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/auth/oidctest"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/secrets"
)

func ptr[T any](v T) *T { return &v }

// signIn runs the browser part: Start, the IdP authorization and back with the code.
func signIn(t *testing.T, o *auth.OIDC) (string, error) {
	t.Helper()
	ctx := context.Background()
	authURL, state, err := o.Start(ctx)
	if err != nil {
		return "", err
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize: %s", resp.Status)
	}
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if back.Path != auth.CallbackPath || back.Query().Get("state") != state {
		t.Fatalf("callback %s", back)
	}
	token, _, err := o.Finish(ctx, state, back.Query().Get("code"))
	return token, err
}

func TestOIDC(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	s, err := auth.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := secrets.ParseKeys(secrets.GenerateKey(), "")
	if err != nil {
		t.Fatal(err)
	}
	vault, err := secrets.Open(ctx, pool, keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, auth.NewUser{Email: "root@example.com", Role: auth.RoleAdmin, Password: "a long test password"}); err != nil {
		t.Fatal(err)
	}
	idp := oidctest.New("cloudminati", "s3cret")
	o := auth.NewOIDC(s, vault)

	if _, _, err := o.Start(ctx); !errors.Is(err, auth.ErrOIDCDisabled) {
		t.Fatalf("start while disabled: %v", err)
	}
	cfg := auth.OIDCConfig{
		Enabled: true, Issuer: idp.URL, ClientID: "cloudminati", PublicURL: "https://cm.example.com/",
		AdminGroups: []string{"cm-admins"}, UserGroups: []string{"cm-users"},
	}
	if _, err := o.SaveConfig(ctx, auth.OIDCInput{OIDCConfig: auth.OIDCConfig{Enabled: true, Issuer: idp.URL, ClientID: "x", PublicURL: "https://a"}}, nil); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("config without groups nor default role: %v", err)
	}
	if _, err := o.SaveConfig(ctx, auth.OIDCInput{OIDCConfig: cfg, Secret: ptr("wrong")}, nil); err != nil {
		t.Fatal(err)
	}
	idp.SignIn(map[string]any{"sub": "u1", "email": "Ana@Example.com", "name": "Ana", "groups": []string{"cm-admins"}})
	if _, err := signIn(t, o); err == nil {
		t.Fatal("sign-in with a wrong client secret worked")
	}
	saved, err := o.SaveConfig(ctx, auth.OIDCInput{OIDCConfig: cfg, Secret: ptr("s3cret")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if saved.PublicURL != "https://cm.example.com" || saved.Scopes[0] != "openid" || saved.GroupsClaim != "groups" {
		t.Errorf("normalized config: %+v", saved)
	}

	token, err := signIn(t, o)
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.Authenticate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "ana@example.com" || u.Role != auth.RoleAdmin || u.AuthSource != "oidc" || u.DisplayName != "Ana" {
		t.Errorf("provisioned user: %+v", u)
	}

	// The role follows the groups on every sign-in, and the user is the same.
	idp.SignIn(map[string]any{"sub": "u1", "email": "ana@example.com", "groups": "cm-users"})
	token, err = signIn(t, o)
	if err != nil {
		t.Fatal(err)
	}
	u2, _ := s.Authenticate(ctx, token)
	if u2.ID != u.ID || u2.Role != auth.RoleUser || u2.DisplayName != "Ana" {
		t.Errorf("second sign-in: %+v", u2)
	}
	if _, err := s.UpdateUser(ctx, u.ID, auth.UserUpdate{Password: ptr("a long test password")}); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("password for an SSO user: %v", err)
	}

	for name, claims := range map[string]map[string]any{
		"no matching group":      {"sub": "u2", "email": "bob@example.com", "groups": []string{"other"}},
		"unverified email":       {"sub": "u3", "email": "eve@example.com", "email_verified": false, "groups": []string{"cm-admins"}},
		"local user's email":     {"sub": "u4", "email": "root@example.com", "groups": []string{"cm-admins"}},
		"email_verified as text": {"sub": "u6", "email": "eve@example.com", "email_verified": "false", "groups": []string{"cm-admins"}},
		"no email":               {"sub": "u5", "groups": []string{"cm-admins"}},
	} {
		idp.SignIn(claims)
		if _, err := signIn(t, o); !errors.Is(err, auth.ErrOIDCRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Losing every group closes what was open.
	idp.SignIn(map[string]any{"sub": "u1", "email": "ana@example.com", "groups": []string{"other"}})
	if _, err := signIn(t, o); !errors.Is(err, auth.ErrOIDCRejected) {
		t.Errorf("sign-in without groups: %v", err)
	}
	if _, err := s.Authenticate(ctx, token); !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("the session of a user without groups survives: %v", err)
	}

	// The stored secret is not handed to another issuer.
	moved := cfg
	moved.Issuer = "https://idp.example.com"
	if _, err := o.SaveConfig(ctx, auth.OIDCInput{OIDCConfig: moved}, nil); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("new issuer with the stored secret: %v", err)
	}

	// A default role lets in users without a mapped group.
	cfg.DefaultRole = auth.RoleUser
	if _, err := o.SaveConfig(ctx, auth.OIDCInput{OIDCConfig: cfg}, nil); err != nil {
		t.Fatal(err)
	}
	idp.SignIn(map[string]any{"sub": "u2", "email": "bob@example.com"})
	if _, err := signIn(t, o); err != nil {
		t.Errorf("default role: %v", err)
	}

	if _, _, err := o.Finish(ctx, "made-up", "code"); !errors.Is(err, auth.ErrOIDCState) {
		t.Errorf("unknown state: %v", err)
	}
	authURL, state, err := o.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := o.Finish(ctx, state, "bad-code"); err == nil {
		t.Error("a bad code worked")
	}
	if _, _, err := o.Finish(ctx, state, "bad-code"); !errors.Is(err, auth.ErrOIDCState) {
		t.Errorf("state reused: %v", err)
	}
	if q, _ := url.Parse(authURL); q.Query().Get("redirect_uri") != "https://cm.example.com"+auth.CallbackPath {
		t.Errorf("redirect_uri in %s", authURL)
	}

	// With the IdP down, SSO fails cleanly and the local administrator still signs in.
	idp.Close()
	if _, _, err := o.Start(ctx); !errors.Is(err, auth.ErrOIDCUnavailable) {
		t.Errorf("start with the IdP down: %v", err)
	}
	if _, _, err := s.Login(ctx, "root@example.com", "a long test password"); err != nil {
		t.Errorf("local login with the IdP down: %v", err)
	}
	if err := o.Discover(ctx, cfg.Issuer); !errors.Is(err, auth.ErrOIDCUnavailable) {
		t.Errorf("discover: %v", err)
	}
}

func TestOIDCRole(t *testing.T) {
	c := auth.OIDCConfig{AdminGroups: []string{"a"}, UserGroups: []string{"u"}}
	for _, tc := range []struct {
		groups []string
		def    string
		want   string
	}{
		{[]string{"u", "a"}, "", auth.RoleAdmin},
		{[]string{"u"}, "", auth.RoleUser},
		{[]string{"x"}, "", ""},
		{nil, auth.RoleUser, auth.RoleUser},
	} {
		c.DefaultRole = tc.def
		if got := c.Role(tc.groups); got != tc.want {
			t.Errorf("Role(%v, default %q) = %q, want %q", tc.groups, tc.def, got, tc.want)
		}
	}
}

// TestOIDCProviders signs in with the claims Google and Dex send.
func TestOIDCProviders(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	s, err := auth.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := secrets.ParseKeys(secrets.GenerateKey(), "")
	if err != nil {
		t.Fatal(err)
	}
	vault, err := secrets.Open(ctx, pool, keys)
	if err != nil {
		t.Fatal(err)
	}
	google := func(sub, email, hd string) map[string]any {
		c := map[string]any{"sub": sub, "email": email, "email_verified": true, "name": "G", "azp": "cloudminati"}
		if hd != "" {
			c["hd"] = hd
		}
		return c
	}
	for _, tc := range []struct {
		name          string
		claim         string
		admins, users []string
		def           string
		slash         bool
		claims        map[string]any
		role, email   string
	}{
		{name: "google domain", claim: "hd", users: []string{"example.com"}, claims: google("g1", "a@example.com", "example.com"), role: "user", email: "a@example.com"},
		{name: "google other domain", claim: "hd", users: []string{"example.com"}, claims: google("g2", "a@evil.com", "evil.com")},
		{name: "google personal account", claim: "hd", users: []string{"example.com"}, claims: google("g3", "a@gmail.com", "")},
		{name: "google admin by email", claim: "email", admins: []string{"boss@example.com"}, def: "user", claims: google("g4", "boss@example.com", "example.com"), role: "admin", email: "boss@example.com"},
		{name: "google user by default", claim: "email", admins: []string{"boss@example.com"}, def: "user", claims: google("g5", "b@example.com", "example.com"), role: "user", email: "b@example.com"},
		{name: "dex, issuer with a slash", claim: "groups", users: []string{"org:team"}, slash: true, claims: map[string]any{"sub": "d1", "email": "d1@example.com", "email_verified": true, "groups": []string{"org:team"}}, role: "user", email: "d1@example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idp := oidctest.New("cloudminati", "s3cret")
			t.Cleanup(idp.Close)
			if tc.slash {
				idp.Issuer += "/"
			}
			o := auth.NewOIDC(s, vault)
			if _, err := o.SaveConfig(ctx, auth.OIDCInput{Secret: ptr("s3cret"), OIDCConfig: auth.OIDCConfig{
				Enabled: true, Issuer: idp.Issuer, ClientID: "cloudminati", PublicURL: "https://cm.example.com",
				Scopes: []string{"profile", "email"}, GroupsClaim: tc.claim, AdminGroups: tc.admins, UserGroups: tc.users, DefaultRole: tc.def,
			}}, nil); err != nil {
				t.Fatal(err)
			}
			idp.SignIn(tc.claims)
			token, err := signIn(t, o)
			if tc.role == "" {
				if !errors.Is(err, auth.ErrOIDCRejected) {
					t.Fatalf("not rejected: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			u, err := s.Authenticate(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			if u.Role != tc.role || u.Email != tc.email {
				t.Errorf("signed in as %s, %s; want %s, %s", u.Email, u.Role, tc.email, tc.role)
			}
		})
	}
}
