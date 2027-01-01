package api

import (
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/auth/oidctest"
)

func TestOIDCAPI(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	idp := oidctest.New("cloudminati", "s3cret")
	t.Cleanup(idp.Close)

	var st statusJSON
	ta.anonymous(t).do("GET", "/api/auth/status", nil, &st)
	if st.SSO.Enabled {
		t.Error("SSO enabled by default")
	}
	// The settings form iterates over the lists: they are never null.
	if _, raw := admin.raw("GET", "/api/settings/oidc", nil); strings.Contains(raw, "null") {
		t.Errorf("settings without a saved configuration: %s", raw)
	}
	body := map[string]any{
		"enabled": true, "issuer": idp.URL, "client_id": "cloudminati", "client_secret": "s3cret",
		"public_url": ta.srv.URL, "admin_groups": []string{"cm-admins"}, "user_groups": []string{"cm-users"},
		"button_label": "Entrar con Dex",
	}
	if code := user.do("PUT", "/api/settings/oidc", body, nil); code != 403 {
		t.Errorf("user configures SSO: %d", code)
	}
	var cfg oidcJSON
	if code, raw := admin.raw("PUT", "/api/settings/oidc", body); code != 200 || strings.Contains(raw, "s3cret") {
		t.Fatalf("save: %d %s", code, raw)
	}
	admin.do("GET", "/api/settings/oidc", nil, &cfg)
	if !cfg.HasSecret || cfg.CallbackURL != ta.srv.URL+"/api/auth/oidc/callback" {
		t.Errorf("config: %+v", cfg)
	}
	ta.anonymous(t).do("GET", "/api/auth/status", nil, &st)
	if !st.SSO.Enabled || st.SSO.Label != "Entrar con Dex" {
		t.Errorf("status: %+v", st.SSO)
	}
	var probe oidcTestJSON
	if admin.do("POST", "/api/settings/oidc/test", map[string]string{"issuer": idp.URL}, &probe); !probe.OK {
		t.Errorf("test issuer: %+v", probe)
	}
	if admin.do("POST", "/api/settings/oidc/test", map[string]string{"issuer": idp.URL + "/nope"}, &probe); probe.OK {
		t.Error("test of a wrong issuer passed")
	}

	// The whole browser flow: start, IdP, callback, session.
	idp.SignIn(map[string]any{"sub": "dex-1", "email": "sso@example.com", "groups": []string{"cm-users"}})
	jar, _ := cookiejar.New(nil)
	browser := &client{t: t, base: ta.srv.URL, http: &http.Client{Jar: jar}}
	resp, err := browser.http.Get(ta.srv.URL + "/api/auth/oidc/start")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.Request.URL.Path != "/" || resp.Request.URL.RawQuery != "" {
		t.Fatalf("landed on %s", resp.Request.URL)
	}
	var me meJSON
	if code := browser.do("GET", "/api/auth/me", nil, &me); code != 200 || me.User.Email != "sso@example.com" || me.User.Role != "user" || me.User.AuthSource != "oidc" {
		t.Errorf("me after SSO: %d %+v", code, me.User)
	}

	// A callback that did not start in this browser is refused (login CSRF).
	idp.SignIn(map[string]any{"sub": "dex-2", "email": "other@example.com", "groups": []string{"cm-admins"}})
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = noFollow.Get(ta.srv.URL + "/api/auth/oidc/start")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	resp, err = noFollow.Get(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	victim := ta.anonymous(t)
	resp, err = (&http.Client{Jar: victim.http.Jar, CheckRedirect: noFollow.CheckRedirect}).Get(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if loc := resp.Header.Get("Location"); loc != "/login?sso_error=state" {
		t.Errorf("foreign callback went to %q", loc)
	}

	resp, err = noFollow.Get(ta.srv.URL + "/api/auth/oidc/callback?error=access_denied")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if loc := resp.Header.Get("Location"); loc != "/login?sso_error=idp" {
		t.Errorf("IdP error went to %q", loc)
	}

	// With the IdP down, start sends the user back and the local administrator still signs in.
	idp.Close()
	delete(body, "client_secret")
	if code := admin.do("PUT", "/api/settings/oidc", body, &cfg); code != 200 || !cfg.HasSecret {
		t.Fatalf("save without secret: %d %+v", code, cfg)
	}
	resp, err = noFollow.Get(ta.srv.URL + "/api/auth/oidc/start")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if loc := resp.Header.Get("Location"); loc != "/login?sso_error=unavailable" {
		t.Errorf("start with the IdP down went to %q", loc)
	}
	ta.login(t, "admin@example.com")
}
