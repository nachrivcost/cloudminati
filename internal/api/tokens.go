package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/nachrivcost/cloudminati/internal/auth"
)

// Personal tokens for MCP clients: each user manages only their own.
func (a *api) tokenRoutes() []route {
	return []route{
		{"GET", "/auth/tokens", anyUser, a.listTokens},
		{"POST", "/auth/tokens", anyUser, a.createToken},
		{"DELETE", "/auth/tokens/{id}", anyUser, a.revokeToken},
	}
}

func (a *api) listTokens(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r)
	ts, err := a.Auth.ListAPITokens(r.Context(), u.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ts)
}

type createTokenBody struct {
	Name          string `json:"name"`
	ExpiresInDays int    `json:"expires_in_days"`
}

type createdTokenJSON struct {
	auth.APIToken
	// Token is shown once; only its hash is kept.
	Token string `json:"token"`
}

func (a *api) createToken(w http.ResponseWriter, r *http.Request) {
	var b createTokenBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	u, _ := currentUser(r)
	t, secret, err := a.Auth.CreateAPIToken(r.Context(), u.ID, sessionToken(r), b.Name, time.Duration(b.ExpiresInDays)*24*time.Hour)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.Log.Info("api token created", "user", u.Email, "token_id", t.ID, "expires_at", t.ExpiresAt)
	writeJSON(w, http.StatusCreated, createdTokenJSON{APIToken: t, Token: secret})
}

func (a *api) revokeToken(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	u, _ := currentUser(r)
	if err := a.Auth.RevokeAPIToken(r.Context(), u.ID, id); errors.Is(err, auth.ErrTokenNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	} else if err != nil {
		a.fail(w, r, err)
		return
	}
	a.Log.Info("api token revoked", "user", u.Email, "token_id", id)
	w.WriteHeader(http.StatusNoContent)
}
