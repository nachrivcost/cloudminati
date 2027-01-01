package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/nachrivcost/cloudminati/internal/cbom"
	"github.com/nachrivcost/cloudminati/internal/cryptography"
	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

func (a *api) cryptoRoutes() []route {
	if a.Crypto == nil {
		return nil
	}
	return []route{
		{"GET", "/resources/{id}/crypto", anyUser, a.resourceCrypto},
		{"GET", "/crypto-policy", anyUser, a.getCryptoPolicy},
		{"PUT", "/crypto-policy", adminOnly, a.putCryptoPolicy},
		{"GET", "/cbom", anyUser, a.getCBOM},
	}
}

func cryptoScope(r *http.Request) (cryptography.Scope, error) {
	sc, err := scopeOf(r)
	return cryptography.Scope{ClientID: sc.ClientID, ProjectID: sc.ProjectID, AccountID: sc.AccountID}, err
}

func (a *api) resourceCrypto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		a.fail(w, r, errors.Join(errBadRequest, errors.New("id must be a number")))
		return
	}
	entries, err := a.Crypto.ForResource(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

type cryptoPolicyJSON struct {
	Policy    cryptoinv.Policy `json:"policy"`
	Default   cryptoinv.Policy `json:"default"`
	Protocols []string         `json:"protocols"`
}

func (a *api) getCryptoPolicy(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, cryptoPolicyJSON{Policy: a.Crypto.Policy(r.Context()), Default: cryptoinv.DefaultPolicy, Protocols: cryptoinv.Protocols})
}

func (a *api) putCryptoPolicy(w http.ResponseWriter, r *http.Request) {
	var p cryptoinv.Policy
	if err := decode(r, &p); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.Crypto.SetPolicy(r.Context(), p); err != nil {
		if errors.Is(err, cryptoinv.ErrInvalidPolicy) {
			err = errors.Join(errBadRequest, err)
		}
		a.fail(w, r, err)
		return
	}
	a.getCryptoPolicy(w, r)
}

func (a *api) getCBOM(w http.ResponseWriter, r *http.Request) {
	sc, err := cryptoScope(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), cbomTimeout)
	defer cancel()
	u, _ := currentUser(r)
	// Until it is sent: a slow client keeps its copy in memory.
	done, err := a.cbomTurns.take(ctx, u.ID, 1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer done()
	doc, scope, err := a.buildCBOM(ctx, sc)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	zr, err := gzip.NewReader(doc)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	name := "cbom"
	if scope != "" {
		name += "-" + fileSafe(scope)
	}
	w.Header().Set("Content-Type", cbom.MediaType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.cdx.json"`)
	_, _ = io.Copy(w, zr) //nolint:gosec // G110: it is the document just compressed
}

// buildCBOM returns the CBOM of a scope compressed, a fraction of its size, and the name of the scope.
func (a *api) buildCBOM(ctx context.Context, sc cryptography.Scope) (*bytes.Buffer, string, error) {
	select {
	case a.cbomBuild <- struct{}{}:
		defer func() { <-a.cbomBuild }()
	case <-ctx.Done():
		return nil, "", errBusy
	}
	release, err := a.Search.Acquire(ctx)
	if err != nil {
		return nil, "", errBusy
	}
	inv, err := a.Crypto.Inventory(ctx, sc)
	release()
	if errors.Is(err, cryptography.ErrNotFound) {
		return nil, "", errors.Join(errNotFound, err)
	}
	if err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err := cbom.Write(zw, cbom.Build(inv)); err != nil {
		return nil, "", err
	}
	return &buf, inv.Scope, zw.Close()
}

// fileSafe keeps letters, digits, dots and dashes of a file name.
func fileSafe(s string) string {
	return strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
			return r
		}
		return '-'
	}, s), "-")
}
