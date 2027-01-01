// Package api serves the user REST API under /api.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/certificates"
	"github.com/nachrivcost/cloudminati/internal/clientip"
	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptography"
	"github.com/nachrivcost/cloudminati/internal/discovery"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/metadata"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/registries"
	"github.com/nachrivcost/cloudminati/internal/retention"
	"github.com/nachrivcost/cloudminati/internal/search"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// maxBody caps request bodies; no endpoint takes more.
const maxBody = 1 << 20

// Deps are the services behind the API.
type Deps struct {
	Auth *auth.Service
	// OIDC signs users in with an identity provider; nil disables single sign-on.
	OIDC        *auth.OIDC
	Hierarchy   *hierarchy.Service
	Pool        *pgxpool.Pool
	Queue       *queue.Client
	Registry    *provider.Registry
	Search      *search.Searcher
	Store       *store.Queries
	Connections *connections.Service
	// Discovery manages discovery sources; nil disables its routes.
	Discovery *discovery.Service
	// Registries stores third-party registry credentials; nil disables its routes.
	Registries *registries.Service
	// Agents registers agents; nil disables its routes.
	Agents *agents.Service
	// Metadata stores custom attributes, notes and links; nil disables its routes.
	Metadata *metadata.Service
	// Retention applies and configures the retention policy; nil disables its routes.
	Retention *retention.Service
	// Certificates serves the certificate inventory; nil disables its routes and overview figures.
	Certificates *certificates.Service
	// Crypto serves the cryptographic inventory and the CBOM; nil disables its routes and overview figures.
	Crypto *cryptography.Service
	// HubIdentity returns the hub principal of a connection; nil disables the endpoint.
	HubIdentity func(ctx context.Context, c store.CloudConnection) (string, error)
	// AWSRoleTemplate is the CloudFormation role template, served for download.
	AWSRoleTemplate []byte
	// AWSStackSetTemplate deploys the role to an organization, served for download.
	AWSStackSetTemplate []byte
	// AWSRoleTemplateURL is the S3 URL of that template for quick-create links; empty disables them.
	AWSRoleTemplateURL string
	Log                *slog.Logger
	// CookieSecure sets the Secure attribute of the session cookie.
	CookieSecure bool
	// ClientIP finds the client address behind trusted proxies, for sign-in rate limits and logs.
	ClientIP clientip.Resolver
	// OverviewCacheTTL keeps the whole-instance resource counts this long; 0 disables the cache.
	OverviewCacheTTL time.Duration
}

type api struct {
	Deps
	globalAggs *aggCache
	// router serves /api; the MCP tools call it in process.
	router    http.Handler
	passwords *ipLimiter
	sso       *ipLimiter
	// These bound what one user runs at once; cbomTurns, what one downloads.
	heavyTurns, mcpTurns, cbomTurns, assignTurns turns
	// cbomBuild builds one CBOM at a time: it holds the whole inventory of the scope in memory.
	cbomBuild chan struct{}
}

// access is who may call a route.
type access int

const (
	public access = iota
	anyUser
	adminOnly
)

type route struct {
	method, path string
	access       access
	handler      http.HandlerFunc
}

func (a *api) routes() []route {
	var rs []route
	rs = append(rs, a.authRoutes()...)
	rs = append(rs, a.hierarchyRoutes()...)
	rs = append(rs, a.connectionRoutes()...)
	rs = append(rs, a.catalogRoutes()...)
	rs = append(rs, a.syncRoutes()...)
	rs = append(rs, a.resourceRoutes()...)
	rs = append(rs, a.overviewRoutes()...)
	rs = append(rs, a.discoveryRoutes()...)
	rs = append(rs, a.retentionRoutes()...)
	rs = append(rs, a.registryRoutes()...)
	rs = append(rs, a.agentRoutes()...)
	rs = append(rs, a.attributeRoutes()...)
	rs = append(rs, a.noteRoutes()...)
	rs = append(rs, a.oidcRoutes()...)
	rs = append(rs, a.certificateRoutes()...)
	rs = append(rs, a.cryptoRoutes()...)
	rs = append(rs, a.tokenRoutes()...)
	return rs
}

// New returns the handler for /api/*.
func New(d Deps) http.Handler {
	h, _ := NewWithMCP(d)
	return h
}

// NewWithMCP returns the handler for /api/* and the one for /mcp, which shares its services.
func NewWithMCP(d Deps) (apiHandler, mcpHandler http.Handler) {
	a := newAPI(d)
	return a.router, a.mcpHandler()
}

func newAPI(d Deps) *api {
	a := &api{Deps: d, globalAggs: &aggCache{ttl: d.OverviewCacheTTL, now: time.Now},
		passwords: newIPLimiter(passwordEvery, passwordBurst), sso: newIPLimiter(ssoEvery, ssoBurst), cbomBuild: make(chan struct{}, 1)}
	a.router = a.newRouter()
	return a
}

func (a *api) newRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(a.requireJSON, a.authenticate)
	for _, rt := range a.routes() {
		r.Method(rt.method, "/api"+rt.path, a.authorize(rt.access, rt.handler))
	}
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	})
	return r
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		slog.Error("encode response", "err", err)
		http.Error(w, `{"error":"internal error"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

type errorBody struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorBody{Error: msg})
}

// fail maps a service error to its HTTP status. Unexpected errors are logged and hidden.
func (a *api) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrUnauthenticated), errors.Is(err, auth.ErrBadSetupToken):
		writeError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, auth.ErrLocked):
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, auth.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, auth.ErrConflict), errors.Is(err, auth.ErrSetupDone):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, auth.ErrInvalid), errors.Is(err, auth.ErrWrongPassword):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, connections.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, connections.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, connections.ErrInvalid), errors.Is(err, connections.ErrNoConnection):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, secrets.ErrNoKEK):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, hierarchy.ErrNotFound), errors.Is(err, errNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, hierarchy.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, metadata.ErrForbidden):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, metadata.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, metadata.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, hierarchy.ErrInvalid), errors.Is(err, metadata.ErrInvalid), errors.Is(err, errBadRequest):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, errBusy), outOfTime(err):
		a.Log.Warn("request out of time", "method", r.Method, "path", r.URL.Path)
		writeError(w, http.StatusServiceUnavailable, errBusy.Error())
	default:
		a.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

var errBadRequest = errors.New("bad request")

var errNotFound = errors.New("not found")

// notFound turns a missing row into a 404 with msg.
func notFound(err error, msg string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %s", errNotFound, msg)
	}
	return err
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", errBadRequest, err)
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: invalid %s", errBadRequest, name)
	}
	return id, nil
}

func queryID(r *http.Request, name string) (*int64, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid %s", errBadRequest, name)
	}
	return &id, nil
}

func queryString(r *http.Request, name string) *string {
	if v := r.URL.Query().Get(name); v != "" {
		return &v
	}
	return nil
}
