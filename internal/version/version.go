// Package version compares versions and checks constraints per ecosystem. A check
// is three-valued: a partial version can be indeterminate. Rules follow
// each ecosystem's reference tool.
package version

import (
	"errors"
	"fmt"
	goversion "go/version"
	"strings"

	"github.com/Masterminds/semver/v3"
	pep440 "github.com/aquasecurity/go-pep440-version"
	deb "github.com/knqyf263/go-deb-version"
	rpm "github.com/knqyf263/go-rpm-version"
	mvn "github.com/masahiro331/go-mvn-version"
	modsemver "golang.org/x/mod/semver"
)

// Result is the outcome of a check.
type Result int8

// Check outcomes.
const (
	No Result = iota
	Yes
	// Unknown means the version has fewer components than the constraint needs.
	Unknown
)

func (r Result) String() string {
	switch r {
	case Yes:
		return "yes"
	case No:
		return "no"
	}
	return "unknown"
}

func not(r Result) Result {
	switch r {
	case Yes:
		return No
	case No:
		return Yes
	}
	return Unknown
}

// Ecosystem names a comparison scheme.
type Ecosystem string

// Ecosystems.
const (
	// Dotted is numeric components separated by dots: managed services and runtimes.
	Dotted   Ecosystem = "dotted"
	Debian   Ecosystem = "deb"
	RPM      Ecosystem = "rpm"
	PyPI     Ecosystem = "pypi"
	Maven    Ecosystem = "maven"
	Go       Ecosystem = "golang"
	Npm      Ecosystem = "npm"
	Composer Ecosystem = "composer"
)

// ErrInvalid is a version or constraint the ecosystem cannot parse.
var ErrInvalid = errors.New("invalid version")

// Compare orders two versions: -1, 0 or 1. Dotted versions compare on their common components.
func Compare(eco Ecosystem, a, b string) (int, error) {
	switch eco {
	case Debian:
		va, err := deb.NewVersion(a)
		if err != nil {
			return 0, invalid(a, err)
		}
		vb, err := deb.NewVersion(b)
		if err != nil {
			return 0, invalid(b, err)
		}
		return va.Compare(vb), nil
	case RPM:
		return rpm.NewVersion(a).Compare(rpm.NewVersion(b)), nil
	case PyPI:
		va, err := pep440.Parse(a)
		if err != nil {
			return 0, invalid(a, err)
		}
		vb, err := pep440.Parse(b)
		if err != nil {
			return 0, invalid(b, err)
		}
		return va.Compare(vb), nil
	case Maven:
		va, err := mvn.NewVersion(a)
		if err != nil {
			return 0, invalid(a, err)
		}
		vb, err := mvn.NewVersion(b)
		if err != nil {
			return 0, invalid(b, err)
		}
		return va.Compare(vb), nil
	case Go:
		return compareGo(a, b)
	case Npm, Composer:
		va, err := semver.NewVersion(a)
		if err != nil {
			return 0, invalid(a, err)
		}
		vb, err := semver.NewVersion(b)
		if err != nil {
			return 0, invalid(b, err)
		}
		return va.Compare(vb), nil
	}
	da, db := ParseDotted(a), ParseDotted(b)
	if len(da) == 0 || len(db) == 0 {
		return 0, invalid(a+" "+b, nil)
	}
	c, _ := compareParts(da, db)
	return c, nil
}

// compareGo handles module versions (v1.2.3) and toolchains (go1.22.3).
func compareGo(a, b string) (int, error) {
	if goversion.IsValid(a) && goversion.IsValid(b) {
		return goversion.Compare(a, b), nil
	}
	a, b = withV(a), withV(b)
	if !modsemver.IsValid(a) || !modsemver.IsValid(b) {
		return 0, invalid(a+" "+b, nil)
	}
	return modsemver.Compare(a, b), nil
}

func withV(s string) string {
	if strings.HasPrefix(s, "v") {
		return s
	}
	return "v" + s
}

func invalid(s string, err error) error {
	if err != nil {
		return fmt.Errorf("%w %q: %v", ErrInvalid, s, err)
	}
	return fmt.Errorf("%w %q", ErrInvalid, s)
}

// Match checks a version against a constraint. A bare version is a prefix by components ("8.0"
// matches 8.0.35, not 8.01). Npm and Composer take their native ranges, PyPI its specifiers;
// the others take operators (=, !=, <, <=, >, >=) joined by spaces or commas (AND).
func Match(eco Ecosystem, constraint, v string) (Result, error) {
	constraint = strings.TrimSpace(constraint)
	if constraint == "" {
		return Yes, nil
	}
	switch eco {
	case Npm:
		return matchSemver(constraint, v)
	case Composer:
		if strings.HasPrefix(v, "dev-") || strings.Contains(constraint, "@") {
			return Unknown, nil
		}
		return matchSemver(composerTilde(constraint), v)
	case PyPI:
		return matchPEP440(constraint, v)
	}
	terms, err := parseTerms(constraint)
	if err != nil {
		return No, err
	}
	res := Yes
	for _, t := range terms {
		r, err := matchTerm(eco, t, v)
		if err != nil {
			return No, err
		}
		if r == No {
			return No, nil
		}
		if r == Unknown {
			res = Unknown
		}
	}
	return res, nil
}

func matchSemver(constraint, v string) (Result, error) {
	c, err := semver.NewConstraint(constraint)
	if err != nil {
		return No, invalid(constraint, err)
	}
	vv, err := semver.NewVersion(v)
	if err != nil {
		return No, invalid(v, err)
	}
	if c.Check(vv) {
		return Yes, nil
	}
	return No, nil
}

// composerTilde rewrites ~X.Y as >=X.Y <X+1: in Composer it allows the next minor versions, in
// npm only patches. ~X.Y.Z means the same in both.
func composerTilde(constraint string) string {
	fields := strings.Fields(constraint)
	for i, f := range fields {
		rest, ok := strings.CutPrefix(f, "~")
		if !ok {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(rest, "v"), ".")
		if len(parts) != 2 {
			continue
		}
		major := ParseDotted(parts[0])
		if len(major) != 1 {
			continue
		}
		fields[i] = fmt.Sprintf(">=%s <%d", rest, major[0]+1)
	}
	return strings.Join(fields, " ")
}

// matchPEP440 excludes pre-releases unless the specifier names one, like pip.
func matchPEP440(constraint, v string) (Result, error) {
	if bare(constraint) {
		constraint = "==" + constraint + ".*"
	}
	s, err := pep440.NewSpecifiers(constraint)
	if err != nil {
		return No, invalid(constraint, err)
	}
	vv, err := pep440.Parse(v)
	if err != nil {
		return No, invalid(v, err)
	}
	if vv.IsPreRelease() && !mentionsPreRelease(constraint) {
		return No, nil
	}
	if s.Check(vv) {
		return Yes, nil
	}
	return No, nil
}

func mentionsPreRelease(constraint string) bool {
	for _, p := range strings.FieldsFunc(constraint, func(r rune) bool { return r == ',' || r == ' ' }) {
		p = strings.TrimLeft(p, "<>=!~")
		if v, err := pep440.Parse(strings.TrimSuffix(p, ".*")); err == nil && v.IsPreRelease() {
			return true
		}
	}
	return false
}

func bare(constraint string) bool {
	return !strings.ContainsAny(constraint, "<>=!~^*, ")
}

type term struct {
	op, v string
}

var ops = []string{">=", "<=", "!=", "==", ">", "<", "="}

// parseTerms splits "< 15, >= 13" or ">=13 <15" into operator terms; a bare version is a prefix.
func parseTerms(s string) ([]term, error) {
	var out []term
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		op := ""
		for _, o := range ops {
			if strings.HasPrefix(f, o) {
				op = o
				break
			}
		}
		v := strings.TrimPrefix(f, op)
		if v == "" { // "< 15": the version is the next field
			if i+1 >= len(fields) {
				return nil, invalid(s, errors.New("operator without version"))
			}
			i++
			v = fields[i]
		}
		if op == "==" {
			op = "="
		}
		out = append(out, term{op, v})
	}
	return out, nil
}

func matchTerm(eco Ecosystem, t term, v string) (Result, error) {
	if eco == Dotted || t.op == "" {
		return matchDotted(eco, t, v)
	}
	c, err := Compare(eco, v, t.v)
	if err != nil {
		return No, err
	}
	ok := false
	switch t.op {
	case "=":
		ok = c == 0
	case "!=":
		ok = c != 0
	case "<":
		ok = c < 0
	case "<=":
		ok = c <= 0
	case ">":
		ok = c > 0
	case ">=":
		ok = c >= 0
	}
	if ok {
		return Yes, nil
	}
	return No, nil
}

// matchDotted applies a term with prefix semantics on numeric components: "< 15" means below
// 15.x, "> 15" means 16 or later, like node-semver x-ranges. A version with fewer components
// than the constraint that agrees on them is Unknown.
func matchDotted(eco Ecosystem, t term, v string) (Result, error) {
	c := ParseDotted(t.v)
	if len(c) == 0 {
		return No, invalid(t.v, nil)
	}
	pv := ParseDotted(upstream(eco, v))
	if len(pv) == 0 {
		return No, invalid(v, nil)
	}
	cmp, short := compareParts(pv, c)
	switch t.op {
	case "", "=":
		return prefixResult(cmp, short), nil
	case "!=":
		return not(prefixResult(cmp, short)), nil
	case "<":
		return order(cmp, short, -1, No), nil
	case "<=":
		return order(cmp, short, -1, Yes), nil
	case ">":
		return order(cmp, short, 1, No), nil
	case ">=":
		return order(cmp, short, 1, Yes), nil
	}
	return No, invalid(t.op, nil)
}

func prefixResult(cmp int, short bool) Result {
	switch {
	case cmp != 0:
		return No
	case short:
		return Unknown
	}
	return Yes
}

// order resolves an inequality: dir is the side that satisfies it, onEqual what a version within
// the constraint's prefix gives.
func order(cmp int, short bool, dir int, onEqual Result) Result {
	switch {
	case cmp == dir:
		return Yes
	case cmp != 0:
		return No
	case short:
		return Unknown
	}
	return onEqual
}

// compareParts compares the components both versions have; short reports that v agrees with c
// but has fewer components.
func compareParts(v, c []int) (int, bool) {
	n := min(len(v), len(c))
	for i := range n {
		switch {
		case v[i] < c[i]:
			return -1, false
		case v[i] > c[i]:
			return 1, false
		}
	}
	return 0, len(v) < len(c)
}

// ParseDotted returns the leading numeric components: "1.35.2-gke.1234" → [1 35 2],
// "v8.0" → [8 0], "22.x" → [22]. Its length is the precision.
func ParseDotted(s string) []int {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	var out []int
	for _, part := range strings.Split(s, ".") {
		n, digits := 0, 0
		for _, r := range part {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
			digits++
		}
		if digits == 0 {
			break
		}
		out = append(out, n)
		if digits < len(part) {
			break
		}
	}
	return out
}

// upstream is the part of a package version a prefix like "7.4" refers to: without epoch and
// Debian or RPM revision.
func upstream(eco Ecosystem, v string) string {
	switch eco {
	case Debian, RPM:
		if _, rest, ok := strings.Cut(v, ":"); ok {
			v = rest
		}
		if i := strings.LastIndex(v, "-"); i > 0 {
			v = v[:i]
		}
	case Go:
		v = strings.TrimPrefix(v, "go")
	}
	return v
}
