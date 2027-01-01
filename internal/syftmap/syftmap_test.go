package syftmap

import (
	"fmt"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

func TestWithRuntimes(t *testing.T) {
	os := func(name, v string) agentapi.Package {
		return agentapi.Package{Ecosystem: "deb", Name: name, Version: v, Kind: agentapi.KindOSPackage}
	}
	in := []agentapi.Package{
		os("php8.4-cli", "8.4.28-1~deb13u1"), os("php", "2:8.4+96"), os("php8.4-common", "8.4.28-1~deb13u1"), os("php-cli", "8.0.30-1.el9"),
		os("php83", "8.3.36-r0"), os("nodejs", "20.19.2+dfsg-1+deb13u3"), os("python3.13", "3.13.5-2+deb13u5"),
		os("python3-flask", "3.1.0-1"), os("java-17-openjdk-headless", "1:17.0.13.0.11-3.el9"), os("openjdk-21-jre", "21.0.5+11-1"),
		os("golang-1.24-go", "1.24.4-1"), os("libpython3.13", "3.13.5-2"),
		{Ecosystem: "python", Name: "python", Version: "3.13.5", Kind: agentapi.KindRuntime},
	}
	got := map[string]bool{}
	for _, p := range WithRuntimes(in)[len(in):] {
		got[p.Name+" "+p.Version] = true
	}
	want := []string{"php 8.4.28", "php 8.0.30", "php 8.3.36", "nodejs 20.19.2", "java 17.0.13.0.11", "java 21.0.5", "go 1.24.4"}
	for _, w := range want {
		if !got[w] {
			t.Errorf("missing %s", w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %v", got)
	}
}

// TestNoDebArchives: deb-archive-cataloger reaches GO-2026-6905, accepted only while it stays off.
func TestNoDebArchives(t *testing.T) {
	for _, c := range Catalogers {
		if c == "deb-archive-cataloger" {
			t.Fatal("deb-archive-cataloger is selected: remove GO-2026-6905 from .github/govulncheck-ignore")
		}
	}
}

// TestWithRuntimesIsLinear: tens of thousands of packages named like a runtime do not take minutes.
func TestWithRuntimesIsLinear(t *testing.T) {
	in := make([]agentapi.Package, 50_000)
	for i := range in {
		in[i] = agentapi.Package{Ecosystem: "deb", Name: fmt.Sprintf("php%d-cli", i), Version: fmt.Sprintf("1.%d.0-1", i), Kind: agentapi.KindOSPackage}
	}
	start := time.Now()
	WithRuntimes(in)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
}
