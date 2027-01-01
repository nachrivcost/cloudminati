package agent

import "testing"

// TestRegistryCredMatch follows the examples of the Kubernetes documentation on config.json (https://kubernetes.io/docs/concepts/containers/images/#config-json).
func TestRegistryCredMatch(t *testing.T) {
	cases := []struct {
		key, registry, repo string
		want                bool
	}{
		{"my-registry.example/images", "my-registry.example", "images", true},
		{"my-registry.example/images", "my-registry.example", "images/my-image", true},
		{"my-registry.example/images", "my-registry.example", "imagesx/my-image", false},
		{"my-registry.example/images", "my-registry.example", "other/my-image", false},
		{"*.my-registry.example/images", "sub.my-registry.example", "images/my-image", true},
		{"*.my-registry.example/images", "a.sub.my-registry.example", "images/my-image", false},
		{"*.kubernetes.io", "kubernetes.io", "x", false},
		{"*.kubernetes.io", "abc.kubernetes.io", "x", true},
		{"*.*.kubernetes.io", "abc.kubernetes.io", "x", false},
		{"*.*.kubernetes.io", "abc.def.kubernetes.io", "x", true},
		{"prefix.*.io", "prefix.kubernetes.io", "x", true},
		{"*-good.kubernetes.io", "prefix-good.kubernetes.io", "x", true},
		{"https://registry.example:5000/v2/", "registry.example:5000", "team/app", true},
		{"registry.example:5000", "registry.example", "team/app", false},
		{"registry.example", "registry.example:5000", "team/app", false},
		{"https://index.docker.io/v1/", "index.docker.io", "library/nginx", true},
		{"docker.io", "index.docker.io", "acme/api", true},
		{"10.43.0.12:5000", "10.43.0.12:5000", "app", true},
		{"10.43.0.12:5000", "10.43.0.13:5000", "app", false},
	}
	for _, c := range cases {
		creds := parseAuths(map[string]dockerAuth{c.key: {Username: "u", Password: "p"}})
		if len(creds) != 1 {
			t.Fatalf("%s: not parsed", c.key)
		}
		if got := creds[0].matches(c.registry, c.repo); got != c.want {
			t.Errorf("%s vs %s/%s = %v, want %v", c.key, c.registry, c.repo, got, c.want)
		}
	}
}

func TestParseAuthsDecodesAuth(t *testing.T) {
	creds := parseAuths(map[string]dockerAuth{"r.example": {Auth: "dXNlcjpwYTpzcw=="}}) // user:pa:ss
	if len(creds) != 1 || creds[0].auth.Username != "user" || creds[0].auth.Password != "pa:ss" {
		t.Errorf("creds = %+v", creds)
	}
}

func TestParseQuantity(t *testing.T) {
	for in, want := range map[string]int64{"6Gi": 6 << 30, "512Mi": 512 << 20, "1048576": 1 << 20} {
		if got, err := parseQuantity(in); err != nil || got != want {
			t.Errorf("%s = %d, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "6G", "-1Gi", "Gi", "1.5Gi"} {
		if _, err := parseQuantity(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}
