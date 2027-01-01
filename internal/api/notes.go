package api

import (
	"net/http"

	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/metadata"
)

func (a *api) noteRoutes() []route {
	if a.Metadata == nil {
		return nil
	}
	rs := []route{
		{"PATCH", "/notes/{id}", anyUser, a.updateNote},
		{"DELETE", "/notes/{id}", anyUser, a.deleteNote},
		{"DELETE", "/links/{id}", anyUser, a.deleteLink},
	}
	for _, l := range metadata.Levels {
		base := "/" + l + "s/{id}"
		rs = append(rs,
			route{"GET", base + "/notes", anyUser, a.listNotes(l)},
			route{"POST", base + "/notes", anyUser, a.addNote(l)},
			route{"GET", base + "/links", anyUser, a.listLinks(l)},
			route{"POST", base + "/links", anyUser, a.addLink(l)})
	}
	return rs
}

func actor(r *http.Request) metadata.Actor {
	u, _ := currentUser(r)
	return metadata.Actor{UserID: u.ID, Admin: u.Role == auth.RoleAdmin}
}

func (a *api) target(r *http.Request, level string) (metadata.Target, error) {
	id, err := pathID(r, "id")
	return metadata.Target{Level: level, ID: id}, err
}

func (a *api) listNotes(level string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, err := a.target(r, level)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		ns, err := a.Metadata.Notes(r.Context(), t)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, ns)
	}
}

type noteInput struct {
	Body string `json:"body"`
}

func (a *api) addNote(level string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, err := a.target(r, level)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		var in noteInput
		if err := decode(r, &in); err != nil {
			a.fail(w, r, err)
			return
		}
		n, err := a.Metadata.AddNote(r.Context(), t, in.Body, actor(r))
		if err != nil {
			a.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, n)
	}
}

func (a *api) updateNote(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in noteInput
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	n, err := a.Metadata.UpdateNote(r.Context(), id, in.Body, actor(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, n)
}

func (a *api) deleteNote(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.Metadata.DeleteNote(r.Context(), id, actor(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) listLinks(level string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, err := a.target(r, level)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		ls, err := a.Metadata.Links(r.Context(), t)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, ls)
	}
}

func (a *api) addLink(level string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, err := a.target(r, level)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		var in struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		}
		if err := decode(r, &in); err != nil {
			a.fail(w, r, err)
			return
		}
		l, err := a.Metadata.AddLink(r.Context(), t, in.Title, in.URL, actor(r))
		if err != nil {
			a.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, l)
	}
}

func (a *api) deleteLink(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.Metadata.DeleteLink(r.Context(), id, actor(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
