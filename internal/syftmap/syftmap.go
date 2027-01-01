// Package syftmap turns what Syft finds into inventory packages. The instance's image
// scanner and the host agent share it, so both report the same names and kinds.
package syftmap

import (
	"regexp"
	"strings"

	"github.com/anchore/syft/syft"
	"github.com/anchore/syft/syft/cataloging"
	"github.com/anchore/syft/syft/pkg"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// Catalogers are the installed-software catalogers: OS packages and the
// runtimes and libraries.
var Catalogers = []string{
	"dpkg-db-cataloger", "rpm-db-cataloger", "apk-db-cataloger", "binary-classifier-cataloger",
	"java-archive-cataloger", "java-jvm-cataloger", "javascript-package-cataloger",
	"php-composer-installed-cataloger", "php-interpreter-cataloger", "python-installed-package-cataloger",
	"go-module-binary-cataloger",
}

// SBOMConfig is the Syft configuration of every inventory: the catalogers above, no file
// catalogers and no license texts. Binaries owned by an OS package are kept, so that a
// distribution's PHP, Python or Node.js shows as a runtime besides its package.
func SBOMConfig() *syft.CreateSBOMConfig {
	return syft.DefaultCreateSBOMConfig().WithoutFiles().
		WithLicenseConfig(cataloging.LicenseConfig{IncludeContent: cataloging.LicenseContentExcludeAll}).
		WithRelationshipsConfig(cataloging.DefaultRelationshipsConfig().WithExcludeBinaryPackagesWithFileOwnershipOverlap(false)).
		WithCatalogerSelection(cataloging.NewSelectionRequest().WithDefaults(Catalogers...))
}

// ecosystems maps Syft package types to the ecosystems; other types are not
// inventoried in v1.
var ecosystems = map[pkg.Type]string{
	pkg.DebPkg:         "deb",
	pkg.RpmPkg:         "rpm",
	pkg.ApkPkg:         "apk",
	pkg.PhpComposerPkg: "composer",
	pkg.JavaPkg:        "maven",
	pkg.NpmPkg:         "npm",
	pkg.PythonPkg:      "pypi",
	pkg.GoModulePkg:    "golang",
}

// runtimes maps the binary packages Syft reports for interpreters to catalog products.
var runtimes = map[string]string{
	"php-cli": "php", "libphp": "php", "php-fpm": "php", "php": "php",
	"node": "nodejs", "python": "python", "openjdk": "java", "java": "java", "jdk": "java", "jre": "java",
}

// Map translates a Syft package, keeping its name as found; ok is false for packages outside v1.
func Map(p pkg.Package) (agentapi.Package, bool) {
	out := agentapi.Package{Name: p.Name, Version: p.Version}
	if locs := p.Locations.ToSlice(); len(locs) > 0 {
		out.Location = locs[0].RealPath
	}
	switch {
	case p.Type == pkg.BinaryPkg:
		product, ok := runtimes[strings.ToLower(p.Name)]
		if !ok {
			return agentapi.Package{}, false // PHP extensions and other binaries
		}
		out.Ecosystem, out.Name, out.Kind = product, product, agentapi.KindRuntime
	case p.Type == pkg.GoModulePkg && p.Name == "stdlib":
		// The compiler a Go binary was built with.
		out.Ecosystem, out.Name, out.Kind = "go", "go", agentapi.KindRuntime
		out.Version = strings.TrimPrefix(out.Version, "go")
	case p.Type == pkg.RpmPkg && p.Name == "gpg-pubkey":
		return agentapi.Package{}, false // an imported signing key, not a package
	default:
		eco, ok := ecosystems[p.Type]
		if !ok {
			return agentapi.Package{}, false
		}
		out.Ecosystem, out.Kind = eco, agentapi.KindLibrary
		if eco == "deb" || eco == "rpm" || eco == "apk" {
			out.Kind = agentapi.KindOSPackage
		}
	}
	if out.Version == "" {
		return agentapi.Package{}, false
	}
	return out, true
}

// systemDBs are the package databases that only root writes. Syft reads one in any directory, and a
// user can leave another in their home.
var systemDBs = []string{
	"/var/lib/dpkg/status", "/var/lib/rpm/", "/usr/lib/sysimage/rpm/", "/usr/share/rpm/", "/var/lib/rpmmanifest/",
	"/lib/apk/db/", "/usr/lib/apk/db/",
}

// InSystemDB tells whether an OS package comes from the package database of the system.
func InSystemDB(p pkg.Package) bool {
	for _, l := range p.Locations.ToSlice() {
		for _, db := range systemDBs {
			if strings.HasPrefix("/"+strings.TrimPrefix(l.RealPath, "/"), db) {
				return true
			}
		}
	}
	return false
}

// osRuntimes recognizes the OS packages of the runtimes by distribution naming:
// php8.4-cli, php-cli, php83; nodejs; python3.13, python3, python311; openjdk-21-jre, java-17-openjdk.
var osRuntimes = []struct {
	product string
	name    *regexp.Regexp
}{
	{"php", regexp.MustCompile(`^php(\d[\d.]*)?(-cli)?$`)},
	{"nodejs", regexp.MustCompile(`^nodejs(\d+|-current)?$`)},
	{"python", regexp.MustCompile(`^python3(\.?\d+)?$`)},
	{"java", regexp.MustCompile(`^(openjdk-\d+-(jre|jdk)(-headless)?|java-\d+-openjdk(-headless)?|openjdk\d+(-jre)?)$`)},
	{"go", regexp.MustCompile(`^(golang(-\d[\d.]*-go)?|go)$`)},
}

// upstreamVersion drops the epoch, the package revision and distribution suffixes:
// "1:8.0.30-1.el9" → "8.0.30", "20.19.2+dfsg-1+deb13u3" → "20.19.2".
func upstreamVersion(v string) string {
	if _, rest, ok := strings.Cut(v, ":"); ok {
		v = rest
	}
	if i := strings.LastIndex(v, "-"); i > 0 {
		v = v[:i]
	}
	if i := strings.IndexAny(v, "+~"); i > 0 {
		v = v[:i]
	}
	return v
}

// WithRuntimes adds a runtime for each OS package of PHP, Node.js, Python, Java or Go that Syft's
// binary classifiers missed, so that "php 8.4" finds a distribution's PHP.
func WithRuntimes(pkgs []agentapi.Package) []agentapi.Package {
	type key struct{ product, version string }
	have := map[key]bool{}
	for _, p := range pkgs {
		if p.Kind == agentapi.KindRuntime {
			have[key{p.Name, p.Version}] = true
		}
	}
	var added []agentapi.Package
	for _, p := range pkgs {
		if p.Kind != agentapi.KindOSPackage {
			continue
		}
		for _, r := range osRuntimes {
			if !r.name.MatchString(p.Name) {
				continue
			}
			v := upstreamVersion(p.Version)
			if k := (key{r.product, v}); v != "" && !have[k] {
				have[k] = true
				added = append(added, agentapi.Package{Ecosystem: r.product, Name: r.product, Version: v, Kind: agentapi.KindRuntime, Location: p.Location})
			}
			break
		}
	}
	// The versions that a more precise one starts with.
	prefixes := map[key]bool{}
	for k := range have {
		for i, c := range k.version {
			if c == '.' {
				prefixes[key{k.product, k.version[:i]}] = true
			}
		}
	}
	out := pkgs
	for _, a := range added {
		// A metapackage's short version ("php-cli 2:8.4+96") repeats a more precise one.
		if !prefixes[key{a.Name, a.Version}] {
			out = append(out, a)
		}
	}
	return out
}
