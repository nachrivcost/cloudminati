package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/nachrivcost/cloudminati/internal/certificates"
	"github.com/nachrivcost/cloudminati/internal/certs"
)

func (a *api) certificateRoutes() []route {
	if a.Certificates == nil {
		return nil
	}
	return []route{
		{"GET", "/certificates", anyUser, a.heavy(a.listCertificates)},
		{"GET", "/certificates/{key}", anyUser, a.heavy(a.getCertificate)},
		{"GET", "/resources/{id}/certificates", anyUser, a.heavy(a.resourceCertificates)},
		{"GET", "/certificate-policy", anyUser, a.getCertificatePolicy},
		{"PUT", "/certificate-policy", adminOnly, a.putCertificatePolicy},
	}
}

// scopeOf reads client_id, project_id and account_id.
func scopeOf(r *http.Request) (certificates.Scope, error) {
	var sc certificates.Scope
	for key, dst := range map[string]**int64{"client_id": &sc.ClientID, "project_id": &sc.ProjectID, "account_id": &sc.AccountID} {
		if v := r.URL.Query().Get(key); v != "" {
			id, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return sc, errors.Join(errBadRequest, errors.New(key+" must be a number"))
			}
			*dst = &id
		}
	}
	return sc, nil
}

func (a *api) listCertificates(w http.ResponseWriter, r *http.Request) {
	sc, err := scopeOf(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	page, err := a.Certificates.List(r.Context(), certificates.Filter{Scope: sc, Status: q.Get("status"), Query: q.Get("q"), Limit: limit, Offset: offset})
	if err != nil {
		var pgErr interface{ SQLState() string }
		if !errors.As(err, &pgErr) {
			err = errors.Join(errBadRequest, err)
		}
		a.fail(w, r, err)
		return
	}
	counts, err := a.Certificates.Counts(r.Context(), sc)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": page.Entries, "total": page.Total, "counts": counts})
}

func (a *api) getCertificate(w http.ResponseWriter, r *http.Request) {
	d, err := a.Certificates.Get(r.Context(), chi.URLParam(r, "key"))
	if errors.Is(err, certificates.ErrNotFound) {
		err = errors.Join(errNotFound, err)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (a *api) resourceCertificates(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	rc, err := a.Certificates.ForResource(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rc)
}

type certPolicyJSON struct {
	Policy      certs.Policy `json:"policy"`
	Default     certs.Policy `json:"default"`
	KnownHashes []string     `json:"known_hashes"`
}

func (a *api) getCertificatePolicy(w http.ResponseWriter, r *http.Request) {
	p, err := a.Certificates.Policy(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, certPolicyJSON{Policy: p, Default: certs.DefaultPolicy, KnownHashes: certs.KnownHashes})
}

func (a *api) putCertificatePolicy(w http.ResponseWriter, r *http.Request) {
	var p certs.Policy
	if err := decode(r, &p); err != nil {
		a.fail(w, r, err)
		return
	}
	if p.WeakHashes == nil {
		p.WeakHashes = []string{}
	}
	if err := a.Certificates.SetPolicy(r.Context(), p); err != nil {
		if errors.Is(err, certs.ErrInvalidPolicy) {
			err = errors.Join(errBadRequest, err)
		}
		a.fail(w, r, err)
		return
	}
	a.getCertificatePolicy(w, r)
}
