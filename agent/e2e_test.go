package agent_test

import (
	"context"
	"encoding/pem"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/scanner"
)

// TestAgainstIngest sends a real report to the instance's agent API over TLS with a private CA.
func TestAgainstIngest(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	a, token, err := svc.Create(ctx, agents.KindHost, "web-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(agents.Handler(svc, slog.New(slog.DiscardHandler)))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(srv.URL)
	ag, err := agent.New(agent.Config{Kind: "host", IngestURL: u, Token: token, CAFile: ca, Interval: 6 * time.Hour, ReportPaths: true},
		pkgs, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	r, err := ag.Build(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Send(ctx, r); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := pool.QueryRow(ctx, "SELECT report->'packages'->0->>'name' FROM agent_snapshots WHERE agent_id = $1", a.ID).Scan(&stored); err != nil || stored != "openssl" {
		t.Fatalf("snapshot: %q %v", stored, err)
	}
	if _, err := svc.Revoke(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	r2, _ := ag.Build(ctx)
	if wait, err := ag.Send(ctx, r2); err == nil || wait != 0 {
		t.Fatalf("revoked agent: wait %v err %v", wait, err)
	}
}
