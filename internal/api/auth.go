package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"mime"
	"net/http"
	"time"

	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/store"
)

const (
	sessionCookie = "cloudminati_session"
	csrfHeader    = "X-CSRF-Token"
)

type ctxKey int

const (
	userKey ctxKey = iota
	tokenKey
)

func currentUser(r *http.Request) (store.User, bool) {
	u, ok := r.Context().Value(userKey).(store.User)
	return u, ok
}

func userID(r *http.Request) *int64 {
	if u, ok := currentUser(r); ok {
		return &u.ID
	}
	return nil
}

func sessionToken(r *http.Request) string {
	t, _ := r.Context().Value(tokenKey).(string)
	return t
}

func unsafeMethod(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

// requireJSON rejects bodies that are not JSON, which a cross-site form cannot send.
func (a *api) requireJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
			if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
				writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// authenticate loads the session user, if any, into the context.
func (a *api) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		u, err := a.Auth.Authenticate(r.Context(), c.Value)
		if errors.Is(err, auth.ErrUnauthenticated) {
			a.clearCookie(w)
			next.ServeHTTP(w, r)
			return
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		ctx := context.WithValue(r.Context(), userKey, u)
		ctx = context.WithValue(ctx, tokenKey, c.Value)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authorize enforces the access level of a route and the CSRF token on authenticated changes.
func (a *api) authorize(level access, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if level == public {
			h(w, r)
			return
		}
		u, ok := currentUser(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "not authenticated")
			return
		}
		if unsafeMethod(r.Method) {
			want := auth.CSRFToken(sessionToken(r))
			if subtle.ConstantTimeCompare([]byte(r.Header.Get(csrfHeader)), []byte(want)) != 1 {
				writeError(w, http.StatusForbidden, "missing or invalid "+csrfHeader+" header")
				return
			}
		}
		if level == adminOnly && u.Role != auth.RoleAdmin {
			writeError(w, http.StatusForbidden, "this action needs the administrator role")
			return
		}
		h(w, r)
	}
}

func (a *api) setCookie(w http.ResponseWriter, token string) {
	// Secure is configurable for plain-HTTP installs (COOKIE_SECURE).
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: see above
		Name: sessionCookie, Value: token, Path: "/", MaxAge: int(auth.MaxAge / time.Second),
		HttpOnly: true, Secure: a.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
}

func (a *api) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is configurable, as in setCookie
		Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: a.CookieSecure, SameSite: http.SameSiteLaxMode,
	})
}

func (a *api) authRoutes() []route {
	return []route{
		{"GET", "/auth/status", public, a.authStatus},
		{"POST", "/auth/setup", public, a.limited(a.passwords, a.setup)},
		{"POST", "/auth/login", public, a.limited(a.passwords, a.login)},
		{"POST", "/auth/logout", anyUser, a.logout},
		{"GET", "/auth/me", anyUser, a.me},
		{"POST", "/auth/password", anyUser, a.changePassword},

		{"GET", "/users", adminOnly, a.listUsers},
		{"POST", "/users", adminOnly, a.createUser},
		{"GET", "/users/{id}", adminOnly, a.getUser},
		{"PATCH", "/users/{id}", adminOnly, a.updateUser},
		{"DELETE", "/users/{id}/sessions", adminOnly, a.revokeSessions},
	}
}

type userJSON struct {
	ID          int64      `json:"id"`
	Email       string     `json:"email"`
	DisplayName string     `json:"display_name"`
	Role        string     `json:"role"`
	AuthSource  string     `json:"auth_source"`
	Disabled    bool       `json:"disabled"`
	LastLoginAt *time.Time `json:"last_login_at"`
	CreatedAt   time.Time  `json:"created_at"`
}

func toUser(u store.User) userJSON {
	return userJSON{
		ID: u.ID, Email: u.Email, DisplayName: u.DisplayName, Role: u.Role, AuthSource: u.AuthSource,
		Disabled: u.Disabled, LastLoginAt: u.LastLoginAt, CreatedAt: u.CreatedAt,
	}
}

type ssoJSON struct {
	Enabled bool   `json:"enabled"`
	Label   string `json:"label"`
}

type statusJSON struct {
	NeedsSetup    bool    `json:"needs_setup"`
	Authenticated bool    `json:"authenticated"`
	SSO           ssoJSON `json:"sso"`
}

func (a *api) authStatus(w http.ResponseWriter, r *http.Request) {
	needs, err := a.Auth.NeedsSetup(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	_, ok := currentUser(r)
	st := statusJSON{NeedsSetup: needs, Authenticated: ok}
	if a.OIDC != nil {
		c, err := a.OIDC.Config(r.Context())
		if err != nil {
			a.fail(w, r, err)
			return
		}
		st.SSO = ssoJSON{Enabled: c.Enabled, Label: c.ButtonLabel}
	}
	writeJSON(w, http.StatusOK, st)
}

type setupBody struct {
	Token       string `json:"token"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

func (a *api) setup(w http.ResponseWriter, r *http.Request) {
	var b setupBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	u, err := a.Auth.Setup(r.Context(), b.Token, auth.NewUser{Email: b.Email, DisplayName: b.DisplayName, Password: b.Password})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.Log.Info("first administrator created with the setup token", "email", u.Email)
	writeJSON(w, http.StatusCreated, toUser(u))
}

type loginBody struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type meJSON struct {
	User      userJSON `json:"user"`
	CSRFToken string   `json:"csrf_token"`
}

func (a *api) login(w http.ResponseWriter, r *http.Request) {
	var b loginBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	token, u, err := a.Auth.Login(r.Context(), b.Email, b.Password)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, auth.ErrLocked) {
			a.Log.Warn("login failed", "email", b.Email, "remote", a.ClientIP.IP(r).String(), "reason", err.Error())
			// The same answer for both: a lock would tell which emails have an account.
			writeError(w, http.StatusUnauthorized, "invalid email or password; after several failed attempts, wait a few minutes")
			return
		}
		a.fail(w, r, err)
		return
	}
	a.setCookie(w, token)
	writeJSON(w, http.StatusOK, meJSON{User: toUser(u), CSRFToken: auth.CSRFToken(token)})
}

func (a *api) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.Auth.Logout(r.Context(), sessionToken(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	a.clearCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) me(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	writeJSON(w, http.StatusOK, meJSON{User: toUser(u), CSRFToken: auth.CSRFToken(sessionToken(r))})
}

type passwordBody struct {
	Current string `json:"current_password"`
	New     string `json:"new_password"`
}

func (a *api) changePassword(w http.ResponseWriter, r *http.Request) {
	var b passwordBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	u, _ := currentUser(r)
	if err := a.Auth.ChangePassword(r.Context(), u, b.Current, b.New, sessionToken(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) listUsers(w http.ResponseWriter, r *http.Request) {
	us, err := a.Auth.ListUsers(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mapAll(us, toUser))
}

type createUserBody struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Password    string `json:"password"`
}

func (a *api) createUser(w http.ResponseWriter, r *http.Request) {
	var b createUserBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	u, err := a.Auth.CreateUser(r.Context(), auth.NewUser(b))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toUser(u))
}

func (a *api) getUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	u, err := a.Auth.GetUser(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUser(u))
}

type updateUserBody struct {
	DisplayName *string `json:"display_name"`
	Role        *string `json:"role"`
	Disabled    *bool   `json:"disabled"`
	Password    *string `json:"password"`
}

func (a *api) updateUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var b updateUserBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	u, err := a.Auth.UpdateUser(r.Context(), id, auth.UserUpdate(b))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUser(u))
}

func (a *api) revokeSessions(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.Auth.GetUser(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.Auth.RevokeSessions(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
