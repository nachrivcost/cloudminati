package agent

import (
	"context"
	"io"
	"io/fs"
	"net"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/certs"
)

// CertDirs are the host paths searched for certificates.
var CertDirs = []string{"/etc/ssl", "/etc/pki", "/etc/letsencrypt", "/etc/nginx", "/etc/apache2", "/etc/httpd", "/etc/haproxy", "/opt", "/srv"}

// Limits of the certificate search.
const (
	maxCertFile    = 1 << 20
	maxCertEntries = 200_000
	maxHostCerts   = 2_000
	// maxCertBytes bounds the memory of the certificates of one report.
	maxCertBytes = 8 << 20
	// certTimeout bounds the search: reading a file full of certificates takes long.
	certTimeout = 5 * time.Minute
)

var (
	certExts = map[string]bool{".pem": true, ".crt": true, ".cer": true, ".der": true}
	// skippedCertDirs hold CA stores, old Let's Encrypt versions, private keys or third-party test data.
	skippedCertDirs = map[string]bool{
		"private": true, "archive": true, "ca-trust": true, "java": true, "node_modules": true, ".git": true,
		"site-packages": true, "dist-packages": true, "vendor": true, "test": true, "tests": true, "testdata": true,
	}
	// rhsmDirs hold the Red Hat subscription certificates, which are not TLS certificates.
	rhsmDirs = map[string]bool{"/etc/pki/product-default": true, "/etc/pki/product": true, "/etc/pki/entitlement": true, "/etc/pki/consumer": true}
	// caStoreFiles are the system CA bundles of Debian, RHEL, Alpine and SUSE.
	caStoreFiles = map[string]bool{
		"/etc/ssl/certs/ca-certificates.crt": true, "/etc/ssl/certs/ca-bundle.crt": true, "/etc/ssl/ca-bundle.pem": true,
		"/etc/ssl/cert.pem": true, "/etc/pki/tls/cert.pem": true, "/etc/pki/tls/certs/ca-bundle.crt": true,
		"/etc/pki/tls/certs/ca-bundle.trust.crt": true,
	}
	// hashLink is the c_rehash name of a CA in /etc/ssl/certs.
	hashLink = regexp.MustCompile(`^[0-9a-f]{8}\.r?[0-9]+$`)
	keyName  = regexp.MustCompile(`(?i)(^|[._-])(priv)?key([._-]|$)|privkey`)
	caLinkTo = []string{"/usr/share/ca-certificates", "/usr/share/pki", "/etc/pki/ca-trust", "/usr/local/share/ca-certificates"}
)

// HostCertificates finds the TLS certificates installed on the host. Only metadata leaves
// the machine: keys are never opened, and a key block in a combined PEM is dropped.
type HostCertificates struct {
	Root string
	// Extra are added host paths (CLOUDMINATI_CERT_PATHS).
	Extra []string
}

// Collect implements Collector.
func (h HostCertificates) Collect(ctx context.Context, r *agentapi.Report) error {
	root := filepath.Clean(h.Root)
	skip := map[string]bool{}
	for _, m := range mountExclusions("/proc/self/mountinfo", root) {
		skip["/"+strings.TrimPrefix(m, "./")] = true
	}
	for _, e := range excluded {
		if strings.HasPrefix(e, "./") {
			skip["/"+strings.TrimPrefix(e, "./")] = true
		}
	}
	seen := map[string]bool{}
	byDir := map[string]bool{}
	entries := 0
	read := &certCache{files: map[fileID]*agentapi.Certificate{}}
	deadline := time.Now().Add(certTimeout)
	for _, dir := range append(append([]string{}, CertDirs...), h.Extra...) {
		dir = filepath.Clean("/" + dir)
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if entries++; entries > maxCertEntries || len(r.Certificates) >= maxHostCerts || read.size > maxCertBytes || time.Now().After(deadline) {
				return filepath.SkipAll
			}
			host := "/" + strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
			if err != nil {
				// Unreadable without CAP_DAC_READ_SEARCH or gone: the rest of the walk goes on.
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if skip[host] || rhsmDirs[host] || (host != dir && skippedCertDirs[d.Name()]) {
					return filepath.SkipDir
				}
				return nil
			}
			if seen[host] || !certCandidate(host) {
				return nil
			}
			seen[host] = true
			c, ok := readHostCert(root, host, d, skip, read)
			if !ok {
				return nil
			}
			// fullchain.pem and cert.pem of one Let's Encrypt name are the same certificate.
			key := filepath.Dir(host) + "\x00" + c.SHA256
			if byDir[key] {
				return nil
			}
			byDir[key] = true
			read.size += certSize(c)
			c.Path = host
			r.Certificates = append(r.Certificates, c)
			return nil
		})
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
	}
	sort.Slice(r.Certificates, func(i, j int) bool { return r.Certificates[i].Path < r.Certificates[j].Path })
	return nil
}

// certCandidate tells whether a host path may hold a certificate, without opening it.
func certCandidate(host string) bool {
	name := filepath.Base(host)
	if caStoreFiles[host] || keyName.MatchString(name) {
		return false
	}
	if strings.HasPrefix(host, "/etc/ssl/certs/") && hashLink.MatchString(name) {
		return false
	}
	return certExts[strings.ToLower(filepath.Ext(name))] || strings.Contains(host, "/letsencrypt/live/")
}

// fileID is a file whatever its name: any number of links may lead to one.
type fileID struct{ dev, ino uint64 }

// certCache keeps what each file read holds, nil for no certificate; size is about the memory of
// what it keeps and of the report.
type certCache struct {
	files map[fileID]*agentapi.Certificate
	size  int
}

// readHostCert reads the end-entity certificate of one host file, or false for anything else.
func readHostCert(root, host string, d fs.DirEntry, skip map[string]bool, read *certCache) (agentapi.Certificate, bool) {
	link := d.Type()&fs.ModeSymlink != 0
	if !link && !d.Type().IsRegular() {
		return agentapi.Certificate{}, false
	}
	f, target, err := openHost(root, host)
	if err != nil {
		return agentapi.Certificate{}, false
	}
	defer func() { _ = f.Close() }()
	if link && !certTarget(target, skip) {
		return agentapi.Certificate{}, false
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > maxCertFile {
		return agentapi.Certificate{}, false
	}
	id, known := identify(st)
	if done, ok := read.files[id]; known && ok {
		if done == nil {
			return agentapi.Certificate{}, false
		}
		return *done, true
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCertFile))
	if err != nil {
		return agentapi.Certificate{}, false
	}
	c, ok := hostCert(data)
	if known {
		read.files[id] = nil
		if ok {
			read.files[id] = &c
			read.size += certSize(c)
		}
	}
	return c, ok
}

func identify(st fs.FileInfo) (fileID, bool) {
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{uint64(s.Dev), s.Ino}, true //nolint:gosec,unconvert // the type of Dev depends on the system
}

func hostCert(data []byte) (agentapi.Certificate, bool) {
	blocks := certs.ParsePEM(data)
	if len(blocks) == 0 {
		if in, err := certs.Parse(data); err == nil {
			blocks = []certs.Block{{Info: in, DER: data}}
		}
	}
	leaf, err := certs.Leaf(blocks)
	// CA certificates are not inventoried, and a self-signed "leaf" inside a bundle is an old root
	// without the CA flag.
	if err != nil || (leaf.Info.IsCA && !serverSelfSigned(leaf.Info)) || (leaf.Info.SelfSigned && len(blocks) > 1) {
		return agentapi.Certificate{}, false
	}
	return toAPI(leaf.Info, agentapi.CertHostFile), true
}

// certTarget tells whether a link may be followed: not to a CA store nor to an excluded path, such
// as a pseudo file of /proc or /sys that blocks the reader.
func certTarget(target string, skip map[string]bool) bool {
	for _, store := range caLinkTo {
		if strings.HasPrefix(target, store+"/") {
			return false
		}
	}
	for p := range skip {
		if target == p || strings.HasPrefix(target, p+"/") {
			return false
		}
	}
	return true
}

// hostName is a DNS name or wildcard; a root CA is named like "ISRG Root X1".
var hostName = regexp.MustCompile(`^(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)+$`)

// serverSelfSigned tells a self-signed server certificate, which openssl req -x509 marks as a CA,
// from a root CA: it is named after a host.
func serverSelfSigned(in certs.Info) bool {
	if !in.SelfSigned || len(in.SANs) == 0 {
		return false
	}
	n := in.SANs[0]
	return hostName.MatchString(n) || net.ParseIP(n) != nil
}

func toAPI(in certs.Info, source string) agentapi.Certificate {
	return agentapi.Certificate{
		Source: source, SHA256: in.SHA256, Subject: in.Subject, Issuer: in.Issuer, Serial: in.Serial, SANs: in.SANs,
		NotBefore: in.NotBefore, NotAfter: in.NotAfter, KeyAlgorithm: in.KeyAlgorithm, KeyBits: in.KeyBits, KeyCurve: in.KeyCurve,
		SignatureAlgorithm: in.SignatureAlgorithm, SelfSigned: in.SelfSigned,
	}
}
