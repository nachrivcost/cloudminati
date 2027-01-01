package agent

import (
	"fmt"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// TestFit: libraries anyone can add give way to the OS packages when the report is too big.
func TestFit(t *testing.T) {
	r := agentapi.Report{Kind: agentapi.KindHost, Host: &agentapi.Host{Hostname: "h"}}
	for i := range 20_000 {
		r.Packages = append(r.Packages, agentapi.Package{Ecosystem: "composer", Name: fmt.Sprintf("a/%d", i), Version: "1", Kind: agentapi.KindLibrary})
	}
	for i := range 500 {
		r.Packages = append(r.Packages, agentapi.Package{Ecosystem: "deb", Name: fmt.Sprintf("p%d", i), Version: "1", Kind: agentapi.KindOSPackage})
	}
	for name, limit := range map[string][2]int{"compressed": {40 << 10, 64 << 20}, "uncompressed": {8 << 20, 200 << 10}} {
		c := r
		c.Packages = append([]agentapi.Package(nil), r.Packages...)
		dropped, err := fit(&c, limit[0], limit[1])
		if err != nil {
			t.Fatal(err)
		}
		system := 0
		for _, p := range c.Packages {
			if p.Kind == agentapi.KindOSPackage {
				system++
			}
		}
		size, gz, _ := encodedSize(&c)
		if system != 500 || size > limit[1] || gz > limit[0] || dropped != len(r.Packages)-len(c.Packages) || dropped == 0 {
			t.Errorf("%s: %d OS packages, %d bytes, %d compressed, %d dropped", name, system, size, gz, dropped)
		}
	}
	if _, err := fit(&agentapi.Report{Host: &agentapi.Host{Hostname: "h"}}, 1, 1); err == nil {
		t.Error("an impossible limit must fail")
	}
}
