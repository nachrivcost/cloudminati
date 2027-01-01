package config_test

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/config"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaults(t *testing.T) {
	cfg, err := config.Load(nil, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Roles, []string{"web", "ingest", "worker"}) {
		t.Errorf("roles = %v", cfg.Roles)
	}
	if cfg.Web.Addr != ":8080" || cfg.Ingest.Addr != ":8081" || cfg.Metrics.Addr != ":9464" {
		t.Errorf("addrs = %s %s %s", cfg.Web.Addr, cfg.Ingest.Addr, cfg.Metrics.Addr)
	}
}

func TestPrecedence(t *testing.T) {
	file := writeFile(t, "c.yaml", "roles: [worker]\nweb:\n  addr: \":1000\"\ningest:\n  addr: \":2000\"\n")
	cfg, err := config.Load([]string{"--config", file, "--roles", "web, ingest"}, env(map[string]string{
		"CLOUDMINATI_INGEST_ADDR": ":3000",
		"CLOUDMINATI_ROLES":       "worker",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Roles, []string{"web", "ingest"}) {
		t.Errorf("flag should win over env and file: roles = %v", cfg.Roles)
	}
	if cfg.Web.Addr != ":1000" {
		t.Errorf("file should win over default: web addr = %s", cfg.Web.Addr)
	}
	if cfg.Ingest.Addr != ":3000" {
		t.Errorf("env should win over file: ingest addr = %s", cfg.Ingest.Addr)
	}
}

func TestConfigFromEnv(t *testing.T) {
	file := writeFile(t, "c.yaml", "roles: [ingest]\n")
	cfg, err := config.Load(nil, env(map[string]string{"CLOUDMINATI_CONFIG": file}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Roles, []string{"ingest"}) {
		t.Errorf("roles = %v", cfg.Roles)
	}
}

func TestSecretFile(t *testing.T) {
	file := writeFile(t, "db", "postgres://u:p4ss@db/x\n")
	cfg, err := config.Load(nil, env(map[string]string{"CLOUDMINATI_DATABASE_URL_FILE": file}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.URL != "postgres://u:p4ss@db/x" {
		t.Errorf("database url = %q", cfg.Database.URL)
	}
	if !slices.Contains(cfg.Secrets(), "p4ss") {
		t.Errorf("secrets %v should include the password", cfg.Secrets())
	}
}

func TestErrors(t *testing.T) {
	tests := map[string]struct {
		args []string
		env  map[string]string
		file string
		want string
	}{
		"unknown role":    {args: []string{"--roles", "web,scheduler"}, want: "unknown role"},
		"duplicate role":  {args: []string{"--roles", "web,web"}, want: "duplicate role"},
		"empty roles":     {env: map[string]string{"CLOUDMINATI_ROLES": " , "}, want: "at least one role"},
		"value and file":  {env: map[string]string{"CLOUDMINATI_DATABASE_URL": "x", "CLOUDMINATI_DATABASE_URL_FILE": "/y"}, want: "not both"},
		"unknown field":   {file: "rols: [web]\n", want: "field rols not found"},
		"bad log level":   {env: map[string]string{"CLOUDMINATI_LOG_LEVEL": "loud"}, want: "invalid log level"},
		"extra arguments": {args: []string{"web"}, want: "unexpected arguments"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			args := tc.args
			if tc.file != "" {
				args = append(args, "--config", writeFile(t, "c.yaml", tc.file))
			}
			_, err := config.Load(args, env(tc.env))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestDatabasePasswordFromFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(file, []byte("s3cr:t/pw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"CLOUDMINATI_DATABASE_URL":           "postgres://cloudminati@db:5432/cloudminati?sslmode=disable",
		"CLOUDMINATI_DATABASE_PASSWORD_FILE": file,
	}
	cfg, err := config.Load(nil, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(cfg.Database.URL)
	if p, _ := u.User.Password(); p != "s3cr:t/pw" || u.User.Username() != "cloudminati" {
		t.Errorf("url = %s", cfg.Database.URL)
	}
	if !slices.Contains(cfg.Secrets(), "s3cr:t/pw") {
		t.Error("password not redacted")
	}
}
