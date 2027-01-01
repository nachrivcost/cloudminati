package version

import "testing"

type cmpCase struct {
	a, b string
	want int
}

type matchCase struct {
	constraint, version string
	want                Result
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

func testCompare(t *testing.T, eco Ecosystem, cases []cmpCase) {
	t.Helper()
	for _, c := range cases {
		got, err := Compare(eco, c.a, c.b)
		if err != nil || sign(got) != c.want {
			t.Errorf("%s: %s vs %s = %d, %v; want %d", eco, c.a, c.b, got, err, c.want)
		}
	}
}

func testMatch(t *testing.T, eco Ecosystem, cases []matchCase) {
	t.Helper()
	for _, c := range cases {
		got, err := Match(eco, c.constraint, c.version)
		if err != nil || got != c.want {
			t.Errorf("%s: %q matches %s = %v, %v; want %v", eco, c.constraint, c.version, got, err, c.want)
		}
	}
}

// Expected results are those of each ecosystem's reference tool.
func TestDebian(t *testing.T) {
	testCompare(t, Debian, []cmpCase{
		{"1:1.0", "2.0", 1},    // epoch wins
		{"1.0~rc1", "1.0", -1}, // tilde sorts before everything
		{"1.0~~", "1.0~", -1},  // double tilde
		{"1.0+b1", "1.0", 1},   // binNMU
		{"2.30-0ubuntu1", "2.30-1", -1},
		{"7.4.33-1+deb11u1", "7.4.33-1", 1},
		{"1.2.3-1", "1.2.3-1", 0},
		{"0:1.0", "1.0", 0}, // explicit zero epoch
		{"1.0a", "1.0", 1},  // letters sort after the end
		{"3.0.2-0ubuntu1.10", "3.0.2-0ubuntu1.9", 1},
	})
}

func TestRPM(t *testing.T) {
	testCompare(t, RPM, []cmpCase{
		{"1:1.0", "2.0", 1},
		{"1.0", "1.0.1", -1},
		{"1.0a", "1.0", 1},
		{"1.0~rc1", "1.0", -1},
		{"1.0^git1", "1.0", 1},
		{"1.0^git1", "1.0.1", -1},
		{"5.4.16-48.el7", "5.4.16-49.el7", -1},
		{"2.17-326.el7_9", "2.17-325.el7_9", 1},
		{"1.0", "1.0", 0},
		{"1.010", "1.9", 1}, // numeric segments
	})
}

func TestPEP440(t *testing.T) {
	testCompare(t, PyPI, []cmpCase{
		{"1.0rc1", "1.0", -1},
		{"1.0.post1", "1.0", 1},
		{"1.0.dev1", "1.0a1", -1},
		{"1!1.0", "2.0", 1},
		{"1.0", "1.0.0", 0},
		{"1.0+local.1", "1.0", 1},
		{"3.12", "3.12.1", -1},
		{"1.0a1", "1.0b1", -1},
		{"1.0.0rc1", "1.0c1", 0}, // c is an alias of rc
	})
	testMatch(t, PyPI, []matchCase{
		{">=1.4,<2", "1.5", Yes},
		{"~=3.1", "3.2", Yes},
		{"~=3.1", "4.0", No},
		{"~=3.1.2", "3.2.0", No},
		{"==3.1.*", "3.1.9", Yes},
		{">=1.0", "1.1rc1", No}, // pre-releases excluded unless asked for
		{"!=4.2", "4.2.0", No},
		{">=1.0rc1", "1.1rc1", Yes}, // a specifier with a pre-release admits them
		{"3.12", "3.12.4", Yes},
	})
}

func TestMaven(t *testing.T) {
	testCompare(t, Maven, []cmpCase{
		{"1.0-alpha-1", "1.0", -1},
		{"1.0-SNAPSHOT", "1.0", -1},
		{"1.0-RC1", "1.0", -1},
		{"1.0.0", "1", 0},
		{"1.0-sp1", "1.0", 1},
		{"1.0-ga", "1.0", 0},
		{"1.0-final", "1.0", 0},
		{"5.3.20.RELEASE", "5.3.20", 0},
		{"1.0-beta-2", "1.0-rc-1", -1},
		{"1.0-alpha-1", "1.0-alpha-10", -1},
		{"2.0", "10.0", -1},
	})
	testMatch(t, Maven, []matchCase{
		{"< 6", "5.3.20.RELEASE", Yes},
		{"6.0", "6.0.11", Yes},
		{">= 2.17.1", "2.17.0", No},
	})
}

func TestGo(t *testing.T) {
	testCompare(t, Go, []cmpCase{
		{"v1.2.3", "v1.10.0", -1},
		{"v1.0.0-rc.1", "v1.0.0", -1},
		{"v2.0.0+incompatible", "v2.0.0", 0},
		{"v0.0.0-20231012003039-104605ab7028", "v0.1.0", -1}, // pseudo-version
		{"v1.2", "v1.2.0", 0},
		{"go1.22.3", "go1.22", 1},
		{"go1.22rc1", "go1.22.0", -1},
		{"go1.21", "go1.21rc1", -1}, // the language version sorts before its release candidates
		{"go1.9", "go1.10", -1},
		{"1.2.3", "v1.2.4", -1}, // module versions without v
	})
	testMatch(t, Go, []matchCase{
		{"1.22", "go1.22.3", Yes},
		{"< go1.22", "go1.21.9", Yes},
	})
}

func TestNpm(t *testing.T) {
	testMatch(t, Npm, []matchCase{
		{"^0.2.3", "0.2.9", Yes},
		{"^0.2.3", "0.3.0", No},
		{"~1.2.3", "1.2.9", Yes},
		{"~1.2.3", "1.3.0", No},
		{">1.2.3-beta.1", "1.2.3-beta.2", Yes},
		{"^1.2.3", "1.2.4-beta.1", No}, // pre-releases only within the same tuple
		{"1.x", "1.9.0", Yes},
		{">=1.0.0 <2.0.0 || >=3.0.0", "3.1.0", Yes},
		{"1.2.3 - 2.3.4", "2.3.4", Yes},
	})
}

func TestComposer(t *testing.T) {
	testMatch(t, Composer, []matchCase{
		{"^6.0", "6.4.1", Yes},
		{"~6.2", "6.9.0", Yes}, // Composer: >=6.2 <7.0
		{"~6.2.3", "6.3.0", No},
		{">=5.4 <6", "5.4.40", Yes},
		{"6.4.*", "6.4.12", Yes},
		{"^6.0", "v6.4.1", Yes}, // tags with v
		{"^6.0", "7.0.0", No},
		{">=5.4,<6", "5.4.40", Yes}, // comma means AND
		{"~6.2 || ^7.0", "7.1.0", Yes},
		{"^6.0", "dev-main", Unknown},
		{"^6.0@dev", "6.1.0", Unknown},
	})
}

// Managed services and runtimes: prefix by components and partial versions.
func TestDotted(t *testing.T) {
	testMatch(t, Dotted, []matchCase{
		{"1.35", "1.35", Yes},
		{"1.35", "1.35.2-gke.1234", Yes},
		{"1.3", "1.35", No}, // components, not text
		{"8.0", "8.0.35", Yes},
		{"8.0", "8.01", No},
		{"< 15", "14.9", Yes},
		{"< 15", "15.4", No},
		{"< 15", "15", No},
		{"< 15.5", "15", Unknown},
		{"< 16", "15", Yes},
		{"<= 15.5", "15.5.1", Yes},
		{">= 15.5", "15", Unknown},
		{">= 15.5", "16", Yes},
		{"> 15", "15.6", No}, // > 15 means 16 or later, like node-semver x-ranges
		{"> 15", "16.0", Yes},
		{"= 8.0.35", "8.0", Unknown},
		{"!= 8.0.35", "8.0", Unknown},
		{"!= 8.0.35", "8.0.34", Yes},
		{">= 13, < 15", "14.2", Yes},
		{">=13 <15", "15.0", No},
		{"3.12", "3.12", Yes},
		{"22", "22.x", Yes},
	})
	testCompare(t, Dotted, []cmpCase{
		{"1.9", "1.10", -1},
		{"v8.0.35", "8.0.4", 1},
	})
}

func TestParseDotted(t *testing.T) {
	for in, want := range map[string]int{"1.35.2-gke.1234": 3, "8.0.mysql_aurora.3.05.2": 2, "22.x": 1, "v15": 1, "provided.al2023": 0, "": 0} {
		if got := len(ParseDotted(in)); got != want {
			t.Errorf("%q: precision %d, want %d", in, got, want)
		}
	}
}

func TestInvalid(t *testing.T) {
	if _, err := Match(Dotted, "< abc", "1.0"); err == nil {
		t.Error("constraint without numbers accepted")
	}
	if _, err := Match(Dotted, "<", "1.0"); err == nil {
		t.Error("operator without version accepted")
	}
	if _, err := Compare(PyPI, "1.0", "not a version"); err == nil {
		t.Error("invalid PEP 440 version accepted")
	}
}
