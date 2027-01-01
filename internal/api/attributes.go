package api

import (
	"encoding/json"
	"net/http"

	"github.com/nachrivcost/cloudminati/internal/metadata"
)

func (a *api) attributeRoutes() []route {
	if a.Metadata == nil {
		return nil
	}
	rs := []route{
		{"GET", "/attributes", anyUser, a.listAttributes},
		{"POST", "/attributes", adminOnly, a.createAttribute},
		{"PATCH", "/attributes/{id}", adminOnly, a.updateAttribute},
		{"DELETE", "/attributes/{id}", adminOnly, a.deleteAttribute},
	}
	for _, l := range metadata.Levels {
		base := "/" + l + "s/{id}/attributes"
		rs = append(rs,
			route{"GET", base, anyUser, a.attributeValues(l)},
			route{"PUT", base + "/{def}", anyUser, a.setAttributeValue(l)})
	}
	return rs
}

func (a *api) listAttributes(w http.ResponseWriter, r *http.Request) {
	ds, err := a.Metadata.ListDefinitions(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ds)
}

func (a *api) createAttribute(w http.ResponseWriter, r *http.Request) {
	var in metadata.DefinitionInput
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	d, err := a.Metadata.CreateDefinition(r.Context(), in)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

func (a *api) updateAttribute(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in metadata.DefinitionInput
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	d, err := a.Metadata.UpdateDefinition(r.Context(), id, in)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (a *api) deleteAttribute(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.Metadata.DeleteDefinition(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) attributeValues(level string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		if err != nil {
			a.fail(w, r, err)
			return
		}
		vs, err := a.Metadata.Values(r.Context(), metadata.Target{Level: level, ID: id})
		if err != nil {
			a.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, vs)
	}
}

func (a *api) setAttributeValue(level string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "id")
		if err != nil {
			a.fail(w, r, err)
			return
		}
		def, err := pathID(r, "def")
		if err != nil {
			a.fail(w, r, err)
			return
		}
		var in struct {
			Value json.RawMessage `json:"value"`
		}
		if err := decode(r, &in); err != nil {
			a.fail(w, r, err)
			return
		}
		t := metadata.Target{Level: level, ID: id}
		if err := a.Metadata.SetValue(r.Context(), t, def, in.Value, userID(r)); err != nil {
			a.fail(w, r, err)
			return
		}
		a.attributeValues(level)(w, r)
	}
}
