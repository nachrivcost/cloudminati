package server_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/config"
	"github.com/nachrivcost/cloudminati/internal/server"
)

func testConfig(roles ...string) config.Config {
	cfg := config.Default()
	cfg.Roles = roles
	cfg.Web.Addr = "127.0.0.1:0"
	cfg.Ingest.Addr = "127.0.0.1:0"
	cfg.Metrics.Addr = "127.0.0.1:0"
	return cfg
}

func start(t *testing.T, cfg config.Config) *server.Server {
	t.Helper()
	srv, err := server.New(cfg, slog.New(slog.DiscardHandler), server.Handlers{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not shut down")
		}
	})
	return srv
}

func get(t *testing.T, addr, path string) (int, string) {
	t.Helper()
	resp, err := http.Get("http://" + addr + path) //nolint:noctx // test helper
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestNoStore(t *testing.T) {
	srv := start(t, testConfig("web", "ingest"))
	for _, l := range []string{server.ListenerWeb, server.ListenerIngest} {
		resp, err := http.Get("http://" + srv.Addr(l) + "/healthz") //nolint:noctx // test helper
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control %q", l, got)
		}
	}
}

func TestRoleCombinations(t *testing.T) {
	combos := [][]string{
		{"web"}, {"ingest"}, {"worker"},
		{"web", "ingest"}, {"web", "worker"}, {"ingest", "worker"},
		{"web", "ingest", "worker"},
	}
	for _, roles := range combos {
		t.Run(strings.Join(roles, ","), func(t *testing.T) {
			cfg := testConfig(roles...)
			srv := start(t, cfg)

			want := map[string]bool{
				server.ListenerWeb:     cfg.Has(config.RoleWeb),
				server.ListenerIngest:  cfg.Has(config.RoleIngest),
				server.ListenerMetrics: true,
			}
			for name, running := range want {
				addr := srv.Addr(name)
				if (addr != "") != running {
					t.Fatalf("listener %s running = %v, want %v", name, addr != "", running)
				}
				if running {
					if code, _ := get(t, addr, "/healthz"); code != http.StatusOK {
						t.Errorf("%s /healthz = %d", name, code)
					}
				}
			}
		})
	}
}

func TestListenerRoutes(t *testing.T) {
	srv := start(t, testConfig("web", "ingest"))
	web, ingest, metrics := srv.Addr(server.ListenerWeb), srv.Addr(server.ListenerIngest), srv.Addr(server.ListenerMetrics)

	tests := []struct {
		addr, path string
		want       int
	}{
		{web, "/api/v1/search", http.StatusNotImplemented},
		{web, "/agent/v1/report", http.StatusNotFound},
		{web, "/metrics", http.StatusNotFound},
		{ingest, "/agent/v1/report", http.StatusNotImplemented},
		{ingest, "/api/v1/search", http.StatusNotFound},
		{ingest, "/metrics", http.StatusNotFound},
		{metrics, "/metrics", http.StatusOK},
		{metrics, "/api/v1/search", http.StatusNotFound},
		{metrics, "/agent/v1/report", http.StatusNotFound},
	}
	for _, tc := range tests {
		if code, _ := get(t, tc.addr, tc.path); code != tc.want {
			t.Errorf("GET %s on %s = %d, want %d", tc.path, tc.addr, code, tc.want)
		}
	}

	if _, body := get(t, metrics, "/metrics"); !strings.Contains(body, "go_goroutines") {
		t.Error("metrics output lacks go_goroutines")
	}
}

// TestAgentOnUIAddress: the SPA answers any path, and an agent would take that 200 as delivered.
func TestAgentOnUIAddress(t *testing.T) {
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) })
	srv, err := server.New(testConfig("web"), slog.New(slog.DiscardHandler), server.Handlers{UI: ui})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	addr := srv.Addr(server.ListenerWeb)
	if code, _ := get(t, addr, "/clients"); code != http.StatusOK {
		t.Errorf("UI path = %d", code)
	}
	if code, body := get(t, addr, "/agent/v1/report"); code != http.StatusNotFound || !strings.Contains(body, "agent endpoint") {
		t.Errorf("agent path on the UI = %d %q", code, body)
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestListenError(t *testing.T) {
	first := start(t, testConfig("web"))
	cfg := testConfig("web")
	cfg.Web.Addr = first.Addr(server.ListenerWeb)
	if _, err := server.New(cfg, slog.New(slog.DiscardHandler), server.Handlers{}); err == nil {
		t.Fatal("expected an error binding a port in use")
	}
}

func TestTaskErrorStopsServer(t *testing.T) {
	srv, err := server.New(testConfig("worker"), slog.New(slog.DiscardHandler), server.Handlers{})
	if err != nil {
		t.Fatal(err)
	}
	srv.Go("failing", func(context.Context) error { return errors.New("boom") })
	err = srv.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "failing: boom") {
		t.Fatalf("err = %v", err)
	}
}
