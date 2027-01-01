// Package config loads the server configuration from defaults, an optional YAML file,
// environment variables and flags, in that order of precedence.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nachrivcost/cloudminati/internal/clientip"
)

// EnvPrefix prefixes every environment variable read by the server.
const EnvPrefix = "CLOUDMINATI_"

// Roles a server process can run.
const (
	RoleWeb    = "web"
	RoleIngest = "ingest"
	RoleWorker = "worker"
)

var allRoles = []string{RoleWeb, RoleIngest, RoleWorker}

// Config is the deployment configuration. Business settings live in the database.
type Config struct {
	Roles    []string `yaml:"roles"`
	Web      Listener `yaml:"web"`
	Ingest   Listener `yaml:"ingest"`
	Metrics  Listener `yaml:"metrics"`
	Database Database `yaml:"database"`
	Log      Log      `yaml:"log"`
	Auth     Auth     `yaml:"auth"`
	Keys     Keys     `yaml:"-"`
	AWS      AWS      `yaml:"aws"`
	Worker   Worker   `yaml:"worker"`
	Scanner  Scanner  `yaml:"scanner"`
	TLS      TLS      `yaml:"tls"`
	// TrustedProxies may set X-Forwarded-For and X-Forwarded-Proto: addresses or CIDR prefixes.
	TrustedProxies []string `yaml:"trusted_proxies"`
	// SyntheticProvider registers the synthetic provider, for demos and load tests.
	SyntheticProvider bool `yaml:"synthetic_provider"`
	// SyntheticLoad serves the reference volume instead of the demo one.
	SyntheticLoad bool `yaml:"synthetic_load"`
}

// Worker sizes the worker role.
type Worker struct {
	// Concurrency is the number of jobs run at once by this process.
	Concurrency int `yaml:"concurrency"`
	// SyncInterval is the time between two scheduled syncs of an account.
	SyncInterval time.Duration `yaml:"sync_interval"`
}

// Scanner limits the image scans of the worker role.
type Scanner struct {
	// Concurrency is the number of scans run at once by this process.
	Concurrency int `yaml:"concurrency"`
	// MaxImageSize and TmpDirLimit are in bytes; the env vars also take KiB, MiB and GiB.
	MaxImageSize int64 `yaml:"max_image_size"`
	TmpDirLimit  int64 `yaml:"tmp_dir_limit"`
	// MemoryLimit bounds the process that reads one image; 0 sizes it from the container or the machine.
	MemoryLimit int64         `yaml:"memory_limit"`
	Timeout     time.Duration `yaml:"timeout"`
	// Dir holds the layers during a scan (TMPDIR); empty uses the system temporary directory.
	Dir      string `yaml:"dir"`
	Platform string `yaml:"platform"`
	// AllowedNetworks are internal networks (CIDR prefixes) where registries may be reached.
	AllowedNetworks []string `yaml:"allowed_networks"`
	// AllowHTTP lets the scanner use registries without TLS, credentials included.
	AllowHTTP bool `yaml:"allow_http"`
}

// Networks parses AllowedNetworks.
func (s Scanner) Networks() ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, v := range s.AllowedNetworks {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		p, err := netip.ParsePrefix(v)
		if err != nil {
			return nil, fmt.Errorf("invalid scanner allowed network %q: use a CIDR prefix such as 10.0.0.0/8", v)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// AWS holds AWS onboarding settings.
type AWS struct {
	// RoleTemplateURL is the S3 URL of the role template used in quick-create links.
	RoleTemplateURL string `yaml:"role_template_url"`
}

// DefaultKEKFile is read when no KEK variable is set: the usual mount of a Kubernetes or Compose secret.
const DefaultKEKFile = "/run/secrets/cloudminati-kek"

// Keys holds the key-encryption keys in base64. They are only read from the environment or files.
type Keys struct {
	KEK     string
	Retired string
}

// Auth configures local authentication.
type Auth struct {
	// BootstrapAdminEmail and BootstrapAdminPassword create the first administrator when there are no users.
	BootstrapAdminEmail    string `yaml:"bootstrap_admin_email"`
	BootstrapAdminPassword string `yaml:"-"`
	// CookieSecure marks the session cookie Secure; disable it only to serve plain HTTP.
	CookieSecure bool `yaml:"cookie_secure"`
}

// Listener is an HTTP listen address.
type Listener struct {
	Addr string `yaml:"addr"`
}

// TLS enables HTTPS on the web and ingest listeners when both files are set.
type TLS struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

// Database holds the PostgreSQL connection settings.
type Database struct {
	URL string `yaml:"url"`
	// Password, if set, replaces the password of URL, so it can come from a secret file.
	Password string `yaml:"-"`
}

// Log configures the structured logger.
type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// Default returns the configuration used when nothing else is set.
func Default() Config {
	return Config{
		Roles:   slices.Clone(allRoles),
		Web:     Listener{Addr: ":8080"},
		Ingest:  Listener{Addr: ":8081"},
		Metrics: Listener{Addr: ":9464"},
		Log:     Log{Level: "info", Format: "json"},
		Auth:    Auth{CookieSecure: true},
		Worker:  Worker{Concurrency: 64, SyncInterval: 50 * time.Minute},
		Scanner: Scanner{Concurrency: 1, MaxImageSize: 4 << 30, TmpDirLimit: 10 << 30, Timeout: 10 * time.Minute, Platform: "linux/amd64"},
	}
}

type envVar struct {
	name   string
	secret bool
	set    func(*Config, string)
}

var envVars = []envVar{
	{name: "ROLES", set: func(c *Config, v string) { c.Roles = splitRoles(v) }},
	{name: "WEB_ADDR", set: func(c *Config, v string) { c.Web.Addr = v }},
	{name: "INGEST_ADDR", set: func(c *Config, v string) { c.Ingest.Addr = v }},
	{name: "METRICS_ADDR", set: func(c *Config, v string) { c.Metrics.Addr = v }},
	{name: "DATABASE_URL", secret: true, set: func(c *Config, v string) { c.Database.URL = v }},
	{name: "DATABASE_PASSWORD", secret: true, set: func(c *Config, v string) { c.Database.Password = v }},
	{name: "TLS_CERT_FILE", set: func(c *Config, v string) { c.TLS.CertFile = v }},
	{name: "TLS_KEY_FILE", set: func(c *Config, v string) { c.TLS.KeyFile = v }},
	{name: "TRUSTED_PROXIES", set: func(c *Config, v string) { c.TrustedProxies = strings.Split(v, ",") }},
	{name: "SYNTHETIC_PROVIDER", set: func(c *Config, v string) {
		c.SyntheticProvider, c.SyntheticLoad = v == "true" || v == "1" || v == "load", v == "load"
	}},
	{name: "LOG_LEVEL", set: func(c *Config, v string) { c.Log.Level = v }},
	{name: "LOG_FORMAT", set: func(c *Config, v string) { c.Log.Format = v }},
	{name: "BOOTSTRAP_ADMIN_EMAIL", set: func(c *Config, v string) { c.Auth.BootstrapAdminEmail = v }},
	{name: "BOOTSTRAP_ADMIN_PASSWORD", secret: true, set: func(c *Config, v string) { c.Auth.BootstrapAdminPassword = v }},
	{name: "KEK", secret: true, set: func(c *Config, v string) { c.Keys.KEK = v }},
	{name: "KEK_RETIRED", secret: true, set: func(c *Config, v string) { c.Keys.Retired = v }},
	{name: "AWS_ROLE_TEMPLATE_URL", set: func(c *Config, v string) { c.AWS.RoleTemplateURL = v }},
	{name: "WORKER_CONCURRENCY", set: func(c *Config, v string) { c.Worker.Concurrency, _ = strconv.Atoi(v) }},
	{name: "SYNC_INTERVAL", set: func(c *Config, v string) { c.Worker.SyncInterval, _ = time.ParseDuration(v) }},
	{name: "SCANNER_CONCURRENCY", set: func(c *Config, v string) { c.Scanner.Concurrency, _ = strconv.Atoi(v) }},
	{name: "SCANNER_MAX_IMAGE_SIZE", set: func(c *Config, v string) { c.Scanner.MaxImageSize = parseBytes(v) }},
	{name: "SCANNER_TMP_DIR_LIMIT", set: func(c *Config, v string) { c.Scanner.TmpDirLimit = parseBytes(v) }},
	{name: "SCANNER_MEMORY_LIMIT", set: func(c *Config, v string) { c.Scanner.MemoryLimit = parseBytes(v) }},
	{name: "SCANNER_TIMEOUT", set: func(c *Config, v string) { c.Scanner.Timeout, _ = time.ParseDuration(v) }},
	{name: "SCANNER_DIR", set: func(c *Config, v string) { c.Scanner.Dir = v }},
	{name: "SCANNER_PLATFORM", set: func(c *Config, v string) { c.Scanner.Platform = v }},
	{name: "SCANNER_ALLOWED_NETWORKS", set: func(c *Config, v string) { c.Scanner.AllowedNetworks = strings.Split(v, ",") }},
	{name: "SCANNER_ALLOW_HTTP", set: func(c *Config, v string) { c.Scanner.AllowHTTP = v == "true" || v == "1" }},
	{name: "COOKIE_SECURE", set: func(c *Config, v string) { c.Auth.CookieSecure = v != "false" && v != "0" }},
}

// Load builds the configuration for the server subcommand. getenv is os.Getenv in production.
func Load(args []string, getenv func(string) string) (Config, error) {
	fs := flag.NewFlagSet("server", flag.ContinueOnError)
	configPath := fs.String("config", "", "path to an optional YAML configuration file (env "+EnvPrefix+"CONFIG)")
	roles := fs.String("roles", "", "comma-separated roles: web, ingest, worker (env "+EnvPrefix+"ROLES)")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	cfg := Default()

	path := *configPath
	if path == "" {
		path = getenv(EnvPrefix + "CONFIG")
	}
	if path != "" {
		if err := loadFile(&cfg, path); err != nil {
			return Config{}, err
		}
	}

	for _, ev := range envVars {
		v, ok, err := lookup(ev, getenv)
		if err != nil {
			return Config{}, err
		}
		if ok {
			ev.set(&cfg, v)
		}
	}

	if *roles != "" {
		cfg.Roles = splitRoles(*roles)
	}
	if cfg.Database.Password != "" && cfg.Database.URL != "" {
		u, err := url.Parse(cfg.Database.URL)
		if err != nil {
			return Config{}, errors.New("invalid database URL")
		}
		user := "cloudminati"
		if u.User != nil {
			user = u.User.Username()
		}
		u.User = url.UserPassword(user, cfg.Database.Password)
		cfg.Database.URL = u.String()
	}
	if cfg.Keys.KEK == "" {
		if b, err := os.ReadFile(DefaultKEKFile); err == nil {
			cfg.Keys.KEK = strings.TrimSpace(string(b))
		}
	}

	return cfg, cfg.Validate()
}

func loadFile(cfg *Config, path string) error {
	f, err := os.Open(path) //nolint:gosec // path comes from the operator
	if err != nil {
		return fmt.Errorf("read config file: %w", err)
	}
	defer func() { _ = f.Close() }()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("parse config file %s: %w", path, err)
	}
	return nil
}

// lookup reads NAME or, for secrets, NAME_FILE. Setting both is an error.
func lookup(ev envVar, getenv func(string) string) (string, bool, error) {
	name := EnvPrefix + ev.name
	v := getenv(name)
	if !ev.secret {
		return v, v != "", nil
	}
	file := getenv(name + "_FILE")
	switch {
	case v != "" && file != "":
		return "", false, fmt.Errorf("set either %s or %s_FILE, not both", name, name)
	case file != "":
		b, err := os.ReadFile(file) //nolint:gosec // path comes from the operator
		if err != nil {
			return "", false, fmt.Errorf("read %s_FILE: %w", name, err)
		}
		return strings.TrimRight(string(b), "\r\n"), true, nil
	default:
		return v, v != "", nil
	}
}

func splitRoles(s string) []string {
	var roles []string
	for r := range strings.SplitSeq(s, ",") {
		if r = strings.TrimSpace(r); r != "" {
			roles = append(roles, r)
		}
	}
	return roles
}

// Validate checks the configuration is usable.
func (c Config) Validate() error {
	if len(c.Roles) == 0 {
		return errors.New("at least one role is required")
	}
	seen := map[string]bool{}
	for _, r := range c.Roles {
		if !slices.Contains(allRoles, r) {
			return fmt.Errorf("unknown role %q (valid: %s)", r, strings.Join(allRoles, ", "))
		}
		if seen[r] {
			return fmt.Errorf("duplicate role %q", r)
		}
		seen[r] = true
	}
	if c.Worker.Concurrency < 1 {
		return errors.New("worker concurrency must be a positive integer")
	}
	if c.Worker.SyncInterval < time.Minute {
		return errors.New("sync interval must be a duration of at least 1m, e.g. 50m")
	}
	if c.Scanner.Concurrency < 1 {
		return errors.New("scanner concurrency must be a positive integer")
	}
	if c.Scanner.MaxImageSize < 0 || c.Scanner.TmpDirLimit < 0 || c.Scanner.MemoryLimit < 0 {
		return errors.New("scanner sizes must be bytes or a number with KiB, MiB or GiB, e.g. 4GiB")
	}
	if c.Scanner.Timeout < time.Minute {
		return errors.New("scanner timeout must be a duration of at least 1m, e.g. 10m")
	}
	if _, err := clientip.Parse(c.TrustedProxies); err != nil {
		return err
	}
	if _, err := c.Scanner.Networks(); err != nil {
		return err
	}
	if (c.TLS.CertFile == "") != (c.TLS.KeyFile == "") {
		return errors.New("set both TLS_CERT_FILE and TLS_KEY_FILE, or neither")
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("invalid log level %q", c.Log.Level)
	}
	switch c.Log.Format {
	case "json", "text":
	default:
		return fmt.Errorf("invalid log format %q", c.Log.Format)
	}
	return nil
}

// Has reports whether the role is enabled.
func (c Config) Has(role string) bool { return slices.Contains(c.Roles, role) }

// Secrets returns the configured secret values, for log redaction.
func (c Config) Secrets() []string {
	var s []string
	for _, v := range []string{c.Auth.BootstrapAdminPassword, c.Keys.KEK, c.Database.Password, url.QueryEscape(c.Database.Password)} {
		if v != "" {
			s = append(s, v)
		}
	}
	for _, k := range strings.FieldsFunc(c.Keys.Retired, func(r rune) bool { return r == '\n' || r == ',' }) {
		if k = strings.TrimSpace(k); k != "" {
			s = append(s, k)
		}
	}
	if c.Database.URL != "" {
		s = append(s, c.Database.URL)
		if u, err := url.Parse(c.Database.URL); err == nil {
			if p, ok := u.User.Password(); ok && p != "" {
				s = append(s, p)
			}
		}
	}
	return s
}

// LogValue logs the configuration without secrets.
func (c Config) LogValue() slog.Value {
	db := ""
	if c.Database.URL != "" {
		db = "[REDACTED]"
	}
	return slog.GroupValue(
		slog.String("roles", strings.Join(c.Roles, ",")),
		slog.String("web_addr", c.Web.Addr),
		slog.String("ingest_addr", c.Ingest.Addr),
		slog.String("metrics_addr", c.Metrics.Addr),
		slog.String("database_url", db),
		slog.String("log_level", c.Log.Level),
		slog.String("log_format", c.Log.Format),
		slog.String("bootstrap_admin_email", c.Auth.BootstrapAdminEmail),
		slog.Bool("cookie_secure", c.Auth.CookieSecure),
		slog.Bool("kek_configured", c.Keys.KEK != ""),
		slog.String("aws_role_template_url", c.AWS.RoleTemplateURL),
		slog.Int("worker_concurrency", c.Worker.Concurrency),
		slog.Duration("sync_interval", c.Worker.SyncInterval),
		slog.Int("scanner_concurrency", c.Scanner.Concurrency),
		slog.Bool("tls", c.TLS.CertFile != ""),
		slog.String("trusted_proxies", strings.Join(c.TrustedProxies, ",")),
		slog.Bool("synthetic_provider", c.SyntheticProvider),
		slog.Bool("synthetic_load", c.SyntheticLoad),
	)
}

// parseBytes reads "4GiB", "512MiB", "64KiB" or plain bytes; invalid values give -1, which
// Validate rejects.
func parseBytes(v string) int64 {
	v = strings.TrimSpace(v)
	mult := int64(1)
	for suffix, m := range map[string]int64{"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30} {
		if n, ok := strings.CutSuffix(v, suffix); ok {
			v, mult = strings.TrimSpace(n), m
			break
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return -1
	}
	return n * mult
}
