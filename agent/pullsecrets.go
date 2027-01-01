package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/imagescan"
	"github.com/nachrivcost/cloudminati/internal/syftmap"
)

// PullSecretScans scans in the cluster the workload images that need an imagePullSecret, with that
// secret. The secrets stay in memory for one report and never reach it;
// images without a matching secret are left to the instance.
type PullSecretScans struct {
	// TmpLimit bounds the space of one scan (layers plus extracted files): the compressed image may
	// take a third of it.
	TmpLimit int64
	// Memory bounds the process that reads one image; 0 sizes it from the container.
	Memory int64
	// Timeout bounds one image scan.
	Timeout time.Duration
	// Budget bounds the scans of one report, so slow registries cannot hold it back; the images left
	// are scanned for the next one. 0: no limit.
	Budget time.Duration
	// Transport reaches the registries; nil uses the default one.
	Transport http.RoundTripper
	Log       *slog.Logger

	// done keeps the scans of previous reports: a digest never changes.
	done map[string]agentapi.ImageScan
	// failed are the images whose last scan failed: they go after the others.
	failed map[string]bool
}

// scanJob is one image to scan with the credentials that match it.
type scanJob struct {
	ref      name.Digest
	platform string
	pull     *imagePull
	key      string
}

// Limits of what the agent holds in memory: pods and secrets of any user decide it.
const (
	maxHeldScans  = 64 << 20
	maxHeldCreds  = 8 << 20
	maxImageCreds = 20
	maxAuth       = 16 << 10
)

// scanSize is about what a scan takes in memory.
func scanSize(sc agentapi.ImageScan) int {
	n := 0
	for _, p := range sc.Packages {
		n += 128 + len(p.Name) + len(p.Version) + len(p.Location)
	}
	return n
}

// credCache keeps the credentials of the secrets read for one report, up to maxHeldCreds.
type credCache struct {
	creds map[[2]string][]registryCred
	size  int
}

func (c *credCache) put(name [2]string, creds []registryCred) {
	n := 128
	for _, cr := range creds {
		n += cr.size()
	}
	if c.size+n > maxHeldCreds {
		clear(c.creds)
		c.size = 0
	}
	c.creds[name] = creds
	c.size += n
}

// imagePull is what the pods say about pulling one image.
type imagePull struct {
	secrets   map[[2]string]bool // namespace, secret name
	platforms map[string]bool
}

type imagePulls map[string]*imagePull

func (p imagePulls) add(ref, namespace string, secrets []string, platform string) {
	ip := p[ref]
	if ip == nil {
		ip = &imagePull{secrets: map[[2]string]bool{}, platforms: map[string]bool{}}
		p[ref] = ip
	}
	for _, s := range secrets {
		ip.secrets[[2]string{namespace, s}] = true
	}
	if platform != "" {
		ip.platforms[platform] = true
	}
}

// scan returns the scans of the images of workloads that have a pull secret for their registry.
func (s *PullSecretScans) scan(ctx context.Context, k *KubeCluster, workloads []agentapi.Workload, pulls imagePulls) []agentapi.ImageScan {
	if s.done == nil {
		s.done, s.failed = map[string]agentapi.ImageScan{}, map[string]bool{}
	}
	var jobs []scanJob
	secrets := &credCache{creds: map[[2]string][]registryCred{}}
	seen := map[string]bool{}
	held, used := 0, map[string]bool{}
	start := time.Now()
	var out []agentapi.ImageScan
	for _, w := range workloads {
		for _, c := range w.Containers {
			if seen[c.Image] {
				continue
			}
			seen[c.Image] = true
			p := pulls[c.Image]
			if p == nil || len(p.secrets) == 0 {
				continue
			}
			ref, err := name.NewDigest(c.Image)
			if err != nil {
				continue
			}
			if s.Budget > 0 && time.Since(start) > s.Budget {
				continue
			}
			if len(s.credentials(ctx, k, p, ref, secrets)) == 0 {
				continue
			}
			platform := pickPlatform(p.platforms)
			key := c.Image + " " + platform
			if sc, ok := s.done[key]; ok {
				out = append(out, sc)
				used[key] = true
				held += scanSize(sc)
				continue
			}
			jobs = append(jobs, scanJob{ref: ref, platform: platform, pull: p, key: key})
		}
	}
	sort.SliceStable(jobs, func(i, j int) bool { return !s.failed[jobs[i].key] && s.failed[jobs[j].key] })
	for i, j := range jobs {
		if s.Budget > 0 && time.Since(start) > s.Budget {
			s.log().Warn("the scans of this report took too long; the rest go with the next one", "left", len(jobs)-i)
			break
		}
		sc, err := s.scanImage(ctx, j.ref, j.platform, s.credentials(ctx, k, j.pull, j.ref, secrets))
		if err == nil && held+scanSize(sc) > maxHeldScans {
			err = errors.New("the scans of this report already take all the memory they may")
		}
		if err != nil {
			s.failed[j.key] = true
			s.log().Warn("image not scanned in the cluster", "image", j.ref.String(), "err", err)
			continue
		}
		delete(s.failed, j.key)
		s.done[j.key] = sc
		used[j.key] = true
		held += scanSize(sc)
		out = append(out, sc)
	}
	gone := func(key string) bool { img, _, _ := strings.Cut(key, " "); return !seen[img] }
	// Those this report did not use stay while they fit in what the agent may hold.
	maps.DeleteFunc(s.done, func(key string, sc agentapi.ImageScan) bool {
		if used[key] {
			return false
		}
		if gone(key) || held+scanSize(sc) > maxHeldScans {
			return true
		}
		held += scanSize(sc)
		return false
	})
	maps.DeleteFunc(s.failed, func(key string, _ bool) bool { return gone(key) })
	sort.Slice(out, func(i, j int) bool { return out[i].Image < out[j].Image })
	return out
}

func (s *PullSecretScans) log() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}

// pickPlatform takes the platform of the nodes that run the image; linux/amd64 when unknown.
func pickPlatform(ps map[string]bool) string {
	if len(ps) == 0 {
		return "linux/amd64"
	}
	all := make([]string, 0, len(ps))
	for p := range ps {
		all = append(all, p)
	}
	sort.Strings(all)
	return all[0]
}

// credentials returns the credentials of the image's pull secrets that match its registry, the
// most specific first, as the kubelet tries them.
func (s *PullSecretScans) credentials(ctx context.Context, k *KubeCluster, p *imagePull, ref name.Digest, cache *credCache) []registryCred {
	names := make([][2]string, 0, len(p.secrets))
	for n := range p.secrets {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return names[i][0]+"/"+names[i][1] < names[j][0]+"/"+names[j][1] })
	byNS := map[string][]registryCred{}
	var spaces []string
	for _, n := range names {
		creds, ok := cache.creds[n]
		if !ok {
			var err error
			if creds, err = k.pullSecret(ctx, n[0], n[1]); err != nil {
				s.log().Warn("pull secret not read", "namespace", n[0], "secret", n[1], "err", err)
			}
			cache.put(n, creds)
		}
		for _, c := range creds {
			if len(byNS[n[0]]) < maxImageCreds && c.matches(ref.RegistryStr(), ref.RepositoryStr()) {
				if byNS[n[0]] == nil {
					spaces = append(spaces, n[0])
				}
				byNS[n[0]] = append(byNS[n[0]], c)
			}
		}
	}
	// One of each namespace in turn, so that none takes every try.
	var out []registryCred
	for i := range maxImageCreds {
		for _, ns := range spaces {
			if len(out) < maxImageCreds && i < len(byNS[ns]) {
				out = append(out, byNS[ns][i])
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].specificity() > out[j].specificity() })
	return out
}

// scanImage downloads the image with the first credential the registry accepts and catalogs it.
func (s *PullSecretScans) scanImage(ctx context.Context, ref name.Digest, platform string, creds []registryCred) (agentapi.ImageScan, error) {
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}
	p, err := v1.ParsePlatform(platform)
	if err != nil {
		return agentapi.ImageScan{}, err
	}
	tr := s.Transport
	if tr == nil {
		tr = remote.DefaultTransport
	}
	tr = imagescan.Limited(tr)
	var img v1.Image
	for _, c := range creds {
		img, err = remote.Image(ref, remote.WithContext(ctx), remote.WithPlatform(*p), remote.WithTransport(tr),
			remote.WithAuth(authn.FromConfig(c.auth)))
		if err == nil || !denied(err) {
			break
		}
	}
	if err != nil {
		return agentapi.ImageScan{}, err
	}
	m, err := img.Manifest()
	if err != nil {
		return agentapi.ImageScan{}, err
	}
	size, err := imagescan.CompressedSize(m)
	if err != nil {
		return agentapi.ImageScan{}, err
	}
	if s.TmpLimit > 0 && size > s.TmpLimit/3 {
		return agentapi.ImageScan{}, fmt.Errorf("the image takes %d MiB compressed; the scan needs about three times that and the limit is %d MiB",
			size>>20, s.TmpLimit>>20)
	}
	cfg, err := imagescan.ConfigFile(img)
	if err != nil {
		return agentapi.ImageScan{}, err
	}
	if cp := cfg.Platform(); cp != nil && cp.OS != "" && cp.Architecture != "" {
		platform = cp.String() // a single-platform digest keeps its own
	}
	if !agentapi.ValidPlatform(platform) {
		return agentapi.ImageScan{}, fmt.Errorf("unsupported platform %.100q", platform)
	}
	res, err := imagescan.Catalog(ctx, img, platform, imagescan.Limits{MaxUncompressed: s.TmpLimit, Memory: s.Memory, Parallelism: 1})
	if err != nil {
		return agentapi.ImageScan{}, err
	}
	if res.Dropped > 0 {
		s.log().Warn("packages over the limits of an inventory were left out", "image", ref.String(), "count", res.Dropped)
	}
	out := agentapi.ImageScan{Image: ref.String(), Platform: platform, OSName: res.OSName, OSVersion: res.OSVersion, Packages: []agentapi.Package{}}
	for _, pk := range res.Packages {
		out.Packages = append(out.Packages, pk.Package)
	}
	out.Packages = syftmap.WithRuntimes(out.Packages)
	sort.Slice(out.Packages, func(i, j int) bool {
		a, b := out.Packages[i], out.Packages[j]
		return a.Ecosystem+"\x00"+a.Name+"\x00"+a.Location < b.Ecosystem+"\x00"+b.Name+"\x00"+b.Location
	})
	return out, nil
}

// cloudLocal holds the IPv6 address of the EC2 metadata service (https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/configuring-IMDS-new-instances.html).
var cloudLocal = netip.MustParsePrefix("fd00:ec2::/32")

// RegistryTransport reaches the registries of the pull secrets. Private networks are what this mode
// is for, but nothing in the pod itself or link-local, such as the metadata server; and without
// allowHTTP a credential never travels in the clear, which the client would do for a private
// address whose HTTPS port does not answer.
func RegistryTransport(allowHTTP bool) http.RoundTripper {
	t := remote.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			if a := ap.Addr().Unmap(); a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() || cloudLocal.Contains(a) {
				return fmt.Errorf("the registry resolves to %s, which is not a registry address", a)
			}
			return nil
		}}).DialContext
	if allowHTTP {
		return t
	}
	return imagescan.HTTPSOnly(t, "set imageScan.pullSecrets.allowHTTP to use HTTP")
}

// denied is a refusal worth trying the next credential for.
func denied(err error) bool {
	var te *transport.Error
	return errors.As(err, &te) && (te.StatusCode == http.StatusUnauthorized || te.StatusCode == http.StatusForbidden)
}

// pullSecret reads the registry credentials of a docker-registry Secret; other types hold none.
func (k *KubeCluster) pullSecret(ctx context.Context, namespace, secret string) ([]registryCred, error) {
	var s struct {
		Type string            `json:"type"`
		Data map[string][]byte `json:"data"`
	}
	if err := k.get(ctx, "/api/v1/namespaces/"+url.PathEscape(namespace)+"/secrets/"+url.PathEscape(secret), &s); err != nil {
		return nil, err
	}
	switch s.Type {
	case "kubernetes.io/dockerconfigjson":
		var cfg struct {
			Auths map[string]dockerAuth `json:"auths"`
		}
		if err := json.Unmarshal(s.Data[".dockerconfigjson"], &cfg); err != nil {
			return nil, errors.New("the .dockerconfigjson key is not a Docker config")
		}
		return parseAuths(cfg.Auths), nil
	case "kubernetes.io/dockercfg":
		var auths map[string]dockerAuth
		if err := json.Unmarshal(s.Data[".dockercfg"], &auths); err != nil {
			return nil, errors.New("the .dockercfg key is not a Docker config")
		}
		return parseAuths(auths), nil
	}
	return nil, nil
}

type dockerAuth struct {
	Username      string `json:"username"`
	Password      string `json:"password"`
	Auth          string `json:"auth"`
	IdentityToken string `json:"identitytoken"`
	RegistryToken string `json:"registrytoken"`
}

// registryCred is one entry of a Docker config: the registry pattern it applies to and its auth.
type registryCred struct {
	host, port, path string
	auth             authn.AuthConfig
}

func (c registryCred) specificity() int { return len(c.path) }

func (c registryCred) size() int {
	return 256 + len(c.host) + len(c.path) + len(c.auth.Username) + len(c.auth.Password) + len(c.auth.IdentityToken) + len(c.auth.RegistryToken)
}

func parseAuths(auths map[string]dockerAuth) []registryCred {
	var out []registryCred
	for key, a := range auths {
		host, port, p, ok := parseRegistryKey(key)
		if !ok {
			continue
		}
		cfg := authn.AuthConfig{Username: a.Username, Password: a.Password, IdentityToken: a.IdentityToken, RegistryToken: a.RegistryToken}
		if cfg.Username == "" && a.Auth != "" {
			if b, err := base64.StdEncoding.DecodeString(a.Auth); err == nil {
				cfg.Username, cfg.Password, _ = strings.Cut(string(b), ":")
			}
		}
		if c := (registryCred{host: host, port: port, path: p, auth: cfg}); c.size() <= maxAuth {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].host+out[i].path < out[j].host+out[j].path })
	return out
}

// parseRegistryKey reads a key of "auths" as the kubelet does: with or without scheme, /v1/ and
// /v2/ standing for the registry root, Docker Hub under its index host.
func parseRegistryKey(key string) (host, port, p string, ok bool) {
	if !strings.Contains(key, "://") {
		key = "https://" + key
	}
	u, err := url.Parse(key)
	if err != nil || u.Host == "" {
		return "", "", "", false
	}
	p = strings.Trim(u.Path, "/")
	for _, v := range []string{"v1", "v2"} {
		if p == v {
			p = ""
		} else if strings.HasPrefix(p, v+"/") {
			p = p[len(v)+1:]
		}
	}
	return dockerHub(strings.ToLower(u.Hostname())), u.Port(), p, true
}

func dockerHub(host string) string {
	switch host {
	case "docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		return name.DefaultRegistry
	}
	return host
}

// matches applies the kubelet's rules: same port, one glob per DNS label, and a path that is a
// prefix of the repository by whole segments (https://kubernetes.io/docs/concepts/containers/images/#config-json).
func (c registryCred) matches(registry, repository string) bool {
	host, port, _ := strings.Cut(registry, ":")
	if port != c.port {
		return false
	}
	pl, hl := strings.Split(c.host, "."), strings.Split(dockerHub(strings.ToLower(host)), ".")
	if len(pl) != len(hl) {
		return false
	}
	for i := range pl {
		if ok, err := path.Match(pl[i], hl[i]); err != nil || !ok {
			return false
		}
	}
	return c.path == "" || repository == c.path || strings.HasPrefix(repository, c.path+"/")
}
