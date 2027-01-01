package agent_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// TestPackagesOfAHome: a package database in a home does not take the place of the system's.
func TestPackagesOfAHome(t *testing.T) {
	root := t.TempDir()
	put := func(p, prefix string, n int) {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "Package: %s%06d\nStatus: install ok installed\nVersion: 1.0-1\nArchitecture: amd64\n\n", prefix, i)
		}
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("var/lib/dpkg/status", "real", 50)
	put("home/bob/var/lib/dpkg/status", "fake", 200)
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=debian\nVERSION_ID=\"13\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var r agentapi.Report
	if err := (agent.HostInventory{Root: root, Memory: 1500 << 20, Log: slog.New(slog.DiscardHandler)}).Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Packages) != 250 {
		t.Fatalf("%d packages, want 250", len(r.Packages))
	}
	for i, p := range r.Packages[:50] {
		if !strings.HasPrefix(p.Name, "real") {
			t.Fatalf("package %d is %s, before those of the system", i, p.Name)
		}
	}
}
