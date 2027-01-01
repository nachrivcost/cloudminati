package api

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"

	"github.com/nachrivcost/cloudminati/internal/auth"
)

const oidcStateCookie = "cloudminati_oidc"

func (a *api) oidcRoutes() []route {
	if a.OIDC == nil {
		return nil
	}
	return []route{
		{"GET", "/auth/oidc/start", public, a.limited(a.sso, a.oidcStart)},
		{"GET", "/auth/oidc/callback", public, a.limited(a.sso, a.oidcCallback)},
		{"GET", "/settings/oidc", adminOnly, a.getOIDC},
		{"PUT", "/settings/oidc", adminOnly, a.putOIDC},
		{"POST", "/settings/oidc/test", adminOnly, a.testOIDC},
	}
}

// loginRedirect sends the browser back to the login page with an error code the SPA translates.
func loginRedirect(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/login?sso_error="+url.QueryEscape(code), http.StatusFound)
}

func (a *api) stateCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is configurable, as in setCookie
		Name: oidcStateCookie, Value: value, Path: "/api/auth/oidc", MaxAge: maxAge,
		HttpOnly: true, Secure: a.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
}

func (a *api) oidcStart(w http.ResponseWriter, r *http.Request) {
	authURL, state, err := a.OIDC.Start(r.Context())
	if err != nil {
		a.Log.Warn("single sign-on could not start", "err", err)
		code := "failed"
		switch {
		case errors.Is(err, auth.ErrOIDCDisabled):
			code = "disabled"
		case errors.Is(err, auth.ErrOIDCUnavailable):
			code = "unavailable"
		}
		loginRedirect(w, r, code)
		return
	}
	a.stateCookie(w, state, 600)
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (a *api) oidcCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	a.stateCookie(w, "", -1)
	if e := q.Get("error"); e != "" {
		a.Log.Warn("the identity provider returned an error", "error", e, "description", q.Get("error_description"))
		loginRedirect(w, r, "idp")
		return
	}
	// The state must come back in the same browser that started the sign-in (login CSRF).
	c, err := r.Cookie(oidcStateCookie)
	state := q.Get("state")
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(state)) != 1 {
		loginRedirect(w, r, "state")
		return
	}
	token, u, err := a.OIDC.Finish(r.Context(), state, q.Get("code"))
	if err != nil {
		code := "failed"
		switch {
		case errors.Is(err, auth.ErrOIDCState):
			code = "state"
		case errors.Is(err, auth.ErrOIDCRejected):
			code = "rejected"
		case errors.Is(err, auth.ErrOIDCUnavailable):
			code = "unavailable"
		case errors.Is(err, auth.ErrOIDCDisabled):
			code = "disabled"
		}
		a.Log.Warn("single sign-on failed", "remote", a.ClientIP.IP(r).String(), "err", err)
		loginRedirect(w, r, code)
		return
	}
	if old, err := r.Cookie(sessionCookie); err == nil && old.Value != "" {
		_ = a.Auth.Logout(r.Context(), old.Value)
	}
	a.Log.Info("signed in with single sign-on", "email", u.Email, "role", u.Role)
	a.setCookie(w, token)
	http.Redirect(w, r, "/", http.StatusFound)
}

type oidcJSON struct {
	Enabled     bool     `json:"enabled"`
	Issuer      string   `json:"issuer"`
	ClientID    string   `json:"client_id"`
	HasSecret   bool     `json:"has_secret"`
	Scopes      []string `json:"scopes"`
	GroupsClaim string   `json:"groups_claim"`
	AdminGroups []string `json:"admin_groups"`
	UserGroups  []string `json:"user_groups"`
	DefaultRole string   `json:"default_role"`
	PublicURL   string   `json:"public_url"`
	ButtonLabel string   `json:"button_label"`
	CallbackURL string   `json:"callback_url"`
}

func toOIDC(c auth.OIDCConfig) oidcJSON {
	j := oidcJSON{
		Enabled: c.Enabled, Issuer: c.Issuer, ClientID: c.ClientID, HasSecret: c.SecretID != nil, Scopes: c.Scopes,
		GroupsClaim: c.GroupsClaim, AdminGroups: c.AdminGroups, UserGroups: c.UserGroups, DefaultRole: c.DefaultRole,
		PublicURL: c.PublicURL, ButtonLabel: c.ButtonLabel,
	}
	if c.PublicURL != "" {
		j.CallbackURL = c.PublicURL + auth.CallbackPath
	}
	return j
}

func (a *api) getOIDC(w http.ResponseWriter, r *http.Request) {
	c, err := a.OIDC.Config(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toOIDC(c))
}

type oidcBody struct {
	Enabled      bool     `json:"enabled"`
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"client_id"`
	ClientSecret *string  `json:"client_secret"`
	Scopes       []string `json:"scopes"`
	GroupsClaim  string   `json:"groups_claim"`
	AdminGroups  []string `json:"admin_groups"`
	UserGroups   []string `json:"user_groups"`
	DefaultRole  string   `json:"default_role"`
	PublicURL    string   `json:"public_url"`
	ButtonLabel  string   `json:"button_label"`
}

func (a *api) putOIDC(w http.ResponseWriter, r *http.Request) {
	var b oidcBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.OIDC.SaveConfig(r.Context(), auth.OIDCInput{Secret: b.ClientSecret, OIDCConfig: auth.OIDCConfig{
		Enabled: b.Enabled, Issuer: b.Issuer, ClientID: b.ClientID, Scopes: b.Scopes, GroupsClaim: b.GroupsClaim,
		AdminGroups: b.AdminGroups, UserGroups: b.UserGroups, DefaultRole: b.DefaultRole, PublicURL: b.PublicURL,
		ButtonLabel: b.ButtonLabel,
	}}, userID(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toOIDC(c))
}

type oidcTestBody struct {
	Issuer string `json:"issuer"`
}

type oidcTestJSON struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func (a *api) testOIDC(w http.ResponseWriter, r *http.Request) {
	var b oidcTestBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	err := a.OIDC.Discover(r.Context(), b.Issuer)
	if errors.Is(err, auth.ErrInvalid) {
		a.fail(w, r, err)
		return
	}
	res := oidcTestJSON{OK: err == nil}
	if err != nil {
		res.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, res)
}
