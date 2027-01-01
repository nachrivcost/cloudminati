package agent

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// EnvPrefix prefixes every environment variable read by the agent.
const EnvPrefix = "CLOUDMINATI_"

// DefaultTokenFile is where the documented run command mounts the token.
const DefaultTokenFile = "/run/token"

// Config is the agent configuration, read from the environment.
type Config struct {
	Kind string
	// IngestURL is the base URL of the instance's agent endpoint.
	IngestURL *url.URL
	Token     string
	// CAFile adds a private CA bundle to the system roots.
	CAFile   string
	HostRoot string
	// Interval between two reports; each one is moved by up to ±Jitter.
	Interval time.Duration
	Jitter   time.Duration
	// StartDelay is the maximum random wait before the first report, to spread a fleet restart.
	StartDelay time.Duration
	// ReportPaths keeps package locations in the report (report.paths).
	ReportPaths bool
	// DockerDataRoot overrides Docker's data-root inside the host.
	DockerDataRoot string
	// Bucket, when set, is the mailbox the reports go to instead of IngestURL: s3://name or gs://name.
	Bucket *url.URL
	// BucketRegion is the S3 bucket's region when it differs from the instance's.
	BucketRegion string
	// Privileged uses the Docker socket: equivalent to root on the host.
	Privileged   bool
	DockerSocket string
	// ClusterID (ARN or self-link) and ClusterName identify the cluster of a cluster agent.
	ClusterID, ClusterName string
	// PullSecrets reads imagePullSecrets to scan images in the cluster; ScanTmpLimit bounds
	// the temporary space of one scan.
	PullSecrets  bool
	ScanTmpLimit int64
	// ScanMemory bounds the process that reads a host or an image; 0 sizes it from the container or
	// the machine.
	ScanMemory int64
	// PullAllowHTTP lets those scans use a registry without TLS.
	PullAllowHTTP bool
	// TLSSecrets reads the kubernetes.io/tls secrets of the cluster (certificates.readTLSSecrets).
	TLSSecrets bool
	// CertPaths are host paths searched for certificates besides CertDirs.
	CertPaths []string
}

// Load reads the configuration. With dryRun, the endpoint and the token are optional.
func Load(getenv func(string) string, dryRun bool) (Config, error) {
	env := func(name string) string { return strings.TrimSpace(getenv(EnvPrefix + name)) }
	c := Config{
		Kind: agentapi.KindHost, HostRoot: "/host", Interval: 6 * time.Hour, StartDelay: 2 * time.Minute, ReportPaths: true,
		CAFile: env("CA_FILE"), DockerDataRoot: env("DOCKER_DATA_ROOT"), BucketRegion: env("BUCKET_REGION"),
		DockerSocket: "/var/run/docker.sock", ClusterID: env("CLUSTER_ID"), ClusterName: env("CLUSTER_NAME"),
		ScanTmpLimit: 6 << 30,
	}
	if v := env("AGENT_KIND"); v != "" {
		c.Kind = v
	}
	if c.Kind != agentapi.KindHost && c.Kind != agentapi.KindCluster {
		return Config{}, fmt.Errorf("%sAGENT_KIND must be host or cluster", EnvPrefix)
	}
	if v := env("HOST_ROOT"); v != "" {
		c.HostRoot = v
	}
	var errs []error
	for name, d := range map[string]*time.Duration{"REPORT_INTERVAL": &c.Interval, "START_DELAY": &c.StartDelay} {
		if v := env(name); v != "" {
			p, err := time.ParseDuration(v)
			if err != nil || p < 0 {
				errs = append(errs, fmt.Errorf("%s%s: %q is not a duration", EnvPrefix, name, v))
			}
			*d = p
		}
	}
	if c.Interval < 10*time.Minute {
		errs = append(errs, fmt.Errorf("%sREPORT_INTERVAL must be at least 10m (the instance rate limit)", EnvPrefix))
	}
	c.Jitter = c.Interval / 10
	if v := env("REPORT_PATHS"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%sREPORT_PATHS: %q is not a boolean", EnvPrefix, v))
		}
		c.ReportPaths = b
	}
	if v := env("PRIVILEGED"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%sPRIVILEGED: %q is not a boolean", EnvPrefix, v))
		}
		c.Privileged = b
	}
	if v := env("PULL_SECRETS"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%sPULL_SECRETS: %q is not a boolean", EnvPrefix, v))
		}
		if b && c.Kind != agentapi.KindCluster {
			errs = append(errs, fmt.Errorf("%sPULL_SECRETS is only for cluster agents", EnvPrefix))
		}
		c.PullSecrets = b
	}
	if v := env("PULL_SECRETS_ALLOW_HTTP"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%sPULL_SECRETS_ALLOW_HTTP: %q is not a boolean", EnvPrefix, v))
		}
		c.PullAllowHTTP = b
	}
	if v := env("TLS_SECRETS"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%sTLS_SECRETS: %q is not a boolean", EnvPrefix, v))
		}
		if b && c.Kind != agentapi.KindCluster {
			errs = append(errs, fmt.Errorf("%sTLS_SECRETS is only for cluster agents", EnvPrefix))
		}
		c.TLSSecrets = b
	}
	if v := env("SCAN_MEMORY_LIMIT"); v != "" {
		n, err := parseQuantity(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%sSCAN_MEMORY_LIMIT: %w", EnvPrefix, err))
		}
		c.ScanMemory = n
	}
	if v := env("SCAN_TMP_LIMIT"); v != "" {
		n, err := parseQuantity(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%sSCAN_TMP_LIMIT: %w", EnvPrefix, err))
		}
		c.ScanTmpLimit = n
	}
	for _, p := range strings.Split(env("CERT_PATHS"), ",") {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if !filepath.IsAbs(p) || strings.Contains(p, "..") {
			errs = append(errs, fmt.Errorf("%sCERT_PATHS: %q is not an absolute path", EnvPrefix, p))
			continue
		}
		c.CertPaths = append(c.CertPaths, filepath.Clean(p))
	}
	if v := env("DOCKER_SOCKET"); v != "" {
		c.DockerSocket = v
	}
	if raw := env("BUCKET"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "s3" && u.Scheme != "gs") || u.Host == "" || strings.Trim(u.Path, "/") != "" {
			errs = append(errs, fmt.Errorf("%sBUCKET must be s3://name or gs://name", EnvPrefix))
		}
		c.Bucket = u
		return c, errors.Join(errs...) // the bucket transport uses the machine's identity: no endpoint, no token
	}
	if raw := env("INGEST_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			errs = append(errs, fmt.Errorf("%sINGEST_URL: %q is not a URL", EnvPrefix, raw))
		} else if u.Scheme != "https" && (u.Scheme != "http" || !loopback(u.Hostname())) {
			errs = append(errs, fmt.Errorf("%sINGEST_URL must use https (http only for localhost)", EnvPrefix))
		}
		c.IngestURL = u
	} else if !dryRun {
		errs = append(errs, fmt.Errorf("%sINGEST_URL is required", EnvPrefix))
	}
	token, err := readToken(env)
	if err != nil && !dryRun {
		errs = append(errs, err)
	}
	c.Token = token
	return c, errors.Join(errs...)
}

func loopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// readToken takes CLOUDMINATI_AGENT_TOKEN_FILE, then the default file; the token is never logged.
func readToken(env func(string) string) (string, error) {
	file := env("AGENT_TOKEN_FILE")
	if file == "" {
		file = DefaultTokenFile
	}
	b, err := os.ReadFile(file) //nolint:gosec // the path is the operator's configuration
	if err != nil {
		return "", fmt.Errorf("read the agent token: %w (set %sAGENT_TOKEN_FILE)", err, EnvPrefix)
	}
	t := strings.TrimSpace(string(b))
	if !strings.HasPrefix(t, "coa_") {
		return "", fmt.Errorf("%s does not hold an agent token (coa_…)", file)
	}
	return t, nil
}

// parseQuantity reads a size as Kubernetes writes it for an emptyDir: 6Gi, 512Mi or bytes.
func parseQuantity(v string) (int64, error) {
	mult := int64(1)
	for suffix, m := range map[string]int64{"Ki": 1 << 10, "Mi": 1 << 20, "Gi": 1 << 30, "Ti": 1 << 40} {
		if strings.HasSuffix(v, suffix) {
			v, mult = strings.TrimSuffix(v, suffix), m
			break
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 || n > (1<<62)/mult {
		return 0, fmt.Errorf("%q is not a size such as 6Gi", v)
	}
	return n * mult, nil
}
