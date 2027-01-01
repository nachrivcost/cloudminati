// Package server runs the roles of the cloudminati binary and their HTTP listeners.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/nachrivcost/cloudminati/internal/clientip"
	"github.com/nachrivcost/cloudminati/internal/config"
)

// Listener names, used in logs and by Addr.
const (
	ListenerWeb     = "web"
	ListenerIngest  = "ingest"
	ListenerMetrics = "metrics"
)

const shutdownTimeout = 15 * time.Second

// Server holds the bound listeners of one process.
type Server struct {
	reg       *prometheus.Registry
	cfg       config.Config
	log       *slog.Logger
	listeners []*listener
	tasks     []task
}

type task struct {
	name string
	run  func(ctx context.Context) error
}

type listener struct {
	name string
	ln   net.Listener
	srv  *http.Server
	tls  bool
}

// Handlers are the application handlers mounted on the listeners; nil ones answer 501.
type Handlers struct {
	// API serves /api/* on the web listener.
	API http.Handler
	// UI serves the single-page application on the web listener.
	UI http.Handler
	// MCP serves /mcp on the web listener for AI agents.
	MCP http.Handler
	// Agent serves /agent/v1/* on the ingest listener.
	Agent http.Handler
}

// New binds the listeners required by the configured roles. The metrics listener is always bound.
func New(cfg config.Config, log *slog.Logger, h Handlers) (*Server, error) {
	reg := prometheus.NewRegistry()
	s := &Server{cfg: cfg, log: log, reg: reg}

	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	type spec struct {
		name    string
		addr    string
		handler http.Handler
	}
	specs := []spec{{ListenerMetrics, cfg.Metrics.Addr, metricsMux(reg)}}
	proxies, err := clientip.Parse(cfg.TrustedProxies)
	if err != nil {
		return nil, err
	}
	if cfg.Has(config.RoleWeb) {
		specs = append(specs, spec{ListenerWeb, cfg.Web.Addr, securityHeaders(proxies, bodyDeadline(webBodyTimeout, webMux(h)))})
	}
	if cfg.Has(config.RoleIngest) {
		specs = append(specs, spec{ListenerIngest, cfg.Ingest.Addr, ingestHeaders(proxies, bodyDeadline(ingestBodyTimeout, ingestMux(h)))})
	}

	for _, sp := range specs {
		ln, err := net.Listen("tcp", sp.addr)
		if err != nil {
			s.close()
			return nil, fmt.Errorf("listen %s on %s: %w", sp.name, sp.addr, err)
		}
		s.listeners = append(s.listeners, &listener{
			name: sp.name,
			ln:   ln,
			tls:  cfg.TLS.CertFile != "" && sp.name != ListenerMetrics,
			srv: &http.Server{
				Handler:           sp.handler,
				ReadHeaderTimeout: 10 * time.Second,
				IdleTimeout:       2 * time.Minute,
				ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
			},
		})
	}
	return s, nil
}

// Metrics is where application metrics are registered; they are served on the metrics listener.
func (s *Server) Metrics() prometheus.Registerer { return s.reg }

// Addr returns the bound address of a listener, or "" if it is not running.
func (s *Server) Addr(name string) string {
	for _, l := range s.listeners {
		if l.name == name {
			return l.ln.Addr().String()
		}
	}
	return ""
}

// Go registers a background task, such as the scheduler, to run alongside the listeners.
// A task that returns an error stops the server. Call it before Run.
func (s *Server) Go(name string, run func(ctx context.Context) error) {
	s.tasks = append(s.tasks, task{name: name, run: run})
}

// Run serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	s.log.Info("starting", "config", s.cfg)

	errc := make(chan error, len(s.listeners)+len(s.tasks))
	taskCtx, stopTasks := context.WithCancel(ctx)
	defer stopTasks()
	var wg sync.WaitGroup
	for _, l := range s.listeners {
		wg.Go(func() {
			s.log.Info("listening", "listener", l.name, "addr", l.ln.Addr().String(), "tls", l.tls)
			var err error
			if l.tls {
				err = l.srv.ServeTLS(l.ln, s.cfg.TLS.CertFile, s.cfg.TLS.KeyFile)
			} else {
				err = l.srv.Serve(l.ln)
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("%s listener: %w", l.name, err)
			}
		})
	}
	for _, t := range s.tasks {
		wg.Go(func() {
			if err := t.run(taskCtx); err != nil && taskCtx.Err() == nil {
				errc <- fmt.Errorf("%s: %w", t.name, err)
			}
		})
	}

	var err error
	select {
	case <-ctx.Done():
	case err = <-errc:
	}

	s.log.Info("shutting down")
	stopTasks()
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	for _, l := range s.listeners {
		if serr := l.srv.Shutdown(sctx); serr != nil {
			err = errors.Join(err, fmt.Errorf("shutdown %s: %w", l.name, serr))
		}
	}
	wg.Wait()
	return err
}

func (s *Server) close() {
	for _, l := range s.listeners {
		_ = l.ln.Close()
	}
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

func notImplemented(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "not implemented", http.StatusNotImplemented)
}

// webMux serves the SPA and the user API.
func webMux(h Handlers) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	if h.API != nil {
		mux.Handle("/api/", h.API)
	} else {
		mux.HandleFunc("/api/", notImplemented)
	}
	if h.MCP != nil {
		mux.Handle("/mcp", h.MCP)
	}
	if h.UI != nil {
		mux.Handle("/", h.UI)
		// Without this the SPA answers 200 to an agent pointed at the UI.
		mux.HandleFunc("/agent/", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "this is the UI address: agents report to the agent endpoint", http.StatusNotFound)
		})
	}
	return mux
}

// ingestMux exposes only the agent API.
func ingestMux(h Handlers) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	if h.Agent != nil {
		mux.Handle("/agent/v1/", h.Agent)
	} else {
		mux.HandleFunc("/agent/v1/", notImplemented)
	}
	return mux
}

func metricsMux(reg *prometheus.Registry) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg}))
	return mux
}

// csp allows only same-origin resources; Mantine needs inline style attributes.
const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

// securityHeaders sets the security headers on every response of the web listener.
func securityHeaders(proxies clientip.Resolver, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		// The UI sets its own; nothing else may be kept by browsers or shared proxies.
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		if proxies.HTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// ingestHeaders sets the headers that apply to the JSON-only agent listener.
func ingestHeaders(proxies clientip.Resolver, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		if proxies.HTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}
