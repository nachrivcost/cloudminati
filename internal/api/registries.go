package api

import (
	"errors"
	"net/http"

	"github.com/nachrivcost/cloudminati/internal/registries"
)

func (a *api) registryRoutes() []route {
	if a.Registries == nil {
		return nil
	}
	return []route{
		{"GET", "/registry-credentials", adminOnly, a.listRegistryCredentials},
		{"POST", "/registry-credentials", adminOnly, a.createRegistryCredential},
		{"DELETE", "/registry-credentials/{id}", adminOnly, a.deleteRegistryCredential},
	}
}

func (a *api) listRegistryCredentials(w http.ResponseWriter, r *http.Request) {
	list, err := a.Registries.List(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if list == nil {
		list = []registries.Credential{}
	}
	writeJSON(w, http.StatusOK, list)
}

// createRegistryCredential stores a third-party registry login; the password never comes back.
func (a *api) createRegistryCredential(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Host     string `json:"host"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	var by *int64
	if u, ok := currentUser(r); ok {
		by = &u.ID
	}
	c, err := a.Registries.Create(r.Context(), in.Host, in.Username, in.Password, by)
	if errors.Is(err, registries.ErrInvalid) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (a *api) deleteRegistryCredential(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.Registries.Delete(r.Context(), id); errors.Is(err, registries.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	} else if err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
