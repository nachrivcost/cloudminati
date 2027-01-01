package agents

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/scanner"
)

// SchemaVersion is the report schema this instance accepts.
const SchemaVersion = agentapi.SchemaVersion

// Limits of one report.
const (
	MaxCompressed   = agentapi.MaxCompressed
	MaxUncompressed = agentapi.MaxUncompressed
	maxPackages     = agentapi.MaxPackages
	maxContainers   = agentapi.MaxContainers
	maxWorkloads    = agentapi.MaxWorkloads
	maxPodImages    = agentapi.MaxPodImages
	maxScanPackages = agentapi.MaxScanPackages
	maxIPs          = agentapi.MaxIPs
	maxNodes        = 5_000
	maxText         = agentapi.MaxText
	maxPath         = agentapi.MaxPath
	maxClockSkew    = 5 * time.Minute
)

// Report is the schema shared with the agent (agentapi).
type Report = agentapi.Report

// ErrInvalid rejects a report; the message says why.
var ErrInvalid = errors.New("invalid report")

// maxReason bounds the text of a rejection: it quotes values of the report, and it is logged, sent
// back and stored.
const maxReason = 300

func invalid(format string, a ...any) error {
	msg := fmt.Sprintf(format, a...)
	if len(msg) > maxReason {
		msg = strings.ToValidUTF8(msg[:maxReason], "") + "…"
	}
	return fmt.Errorf("%w: %s", ErrInvalid, msg)
}

// ecosystems are the package ecosystems of v1; runtimes use the product name.
var ecosystems = map[string]bool{
	"deb": true, "rpm": true, "apk": true, "composer": true, "maven": true, "npm": true, "pypi": true, "golang": true,
	"php": true, "nodejs": true, "python": true, "java": true, "go": true,
}

var (
	kinds         = map[string]bool{scanner.KindOSPackage: true, scanner.KindRuntime: true, scanner.KindLibrary: true}
	workloadKinds = map[string]bool{"Deployment": true, "StatefulSet": true, "DaemonSet": true, "Job": true, "CronJob": true, "ReplicaSet": true, "Pod": true}
	reportID      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	containerID   = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
	localImageID  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	ec2InstanceID = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)
)

// Decode reads a report, gzip-compressed when gzipped is true, with the size limits applied
// before and after decompression.
func Decode(r io.Reader, gzipped bool) (Report, error) {
	lr, sh, err := open(r, gzipped)
	if err != nil {
		return Report{}, err
	}
	dec := json.NewDecoder(sh)
	dec.DisallowUnknownFields()
	var rep Report
	if err := dec.Decode(&rep); err != nil {
		return Report{}, refused(lr, sh, err)
	}
	if dec.More() {
		return Report{}, invalid("trailing data")
	}
	return rep, nil
}

// open applies the limits on size and shape to a report as it is read.
func open(r io.Reader, gzipped bool) (*limited, *shape, error) {
	r = io.LimitReader(r, MaxCompressed+1)
	if gzipped {
		zr, err := gzip.NewReader(r)
		if err != nil {
			return nil, nil, invalid("not gzip: %v", err)
		}
		r = zr
	}
	lr := &limited{r: r, n: MaxUncompressed}
	return lr, &shape{r: lr}, nil
}

func refused(lr *limited, sh *shape, err error) error {
	switch {
	case lr.over:
		return invalid("larger than %d bytes", MaxUncompressed)
	case sh.err != nil:
		return sh.err
	}
	return invalid("%v", err)
}

// measure reads a report without keeping it: its bytes and elements tell what decoding it takes.
func measure(body []byte, gzipped bool) (size, elements int64, err error) {
	lr, sh, err := open(bytes.NewReader(body), gzipped)
	if err != nil {
		return 0, 0, err
	}
	size, err = io.Copy(io.Discard, sh)
	if err != nil {
		return 0, 0, refused(lr, sh, err)
	}
	return size, int64(sh.top + sh.nested), nil
}

type limited struct {
	r    io.Reader
	n    int64
	over bool
}

func (l *limited) Read(p []byte) (int, error) {
	if l.n <= 0 {
		l.over = true
		return 0, errors.New("report too large")
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

// Validate checks a report against the schema and against the agent that sent it.
func Validate(r *Report, agentKind string, now time.Time) error {
	if r.Schema < agentapi.MinSchemaVersion || r.Schema > SchemaVersion {
		return invalid("schema %d is not supported (want %d to %d)", r.Schema, agentapi.MinSchemaVersion, SchemaVersion)
	}
	if r.Schema < 2 && len(r.Certificates) > 0 {
		return invalid("certificates need schema 2")
	}
	if !reportID.MatchString(r.ReportID) {
		return invalid("report_id must be a lowercase UUID")
	}
	if r.Kind != agentKind {
		return invalid("kind %q does not match the agent (%s)", r.Kind, agentKind)
	}
	if !agentapi.ValidTime(r.CollectedAt) || r.CollectedAt.After(now.Add(maxClockSkew)) {
		return invalid("collected_at is missing or in the future")
	}
	if err := text("agent_version", r.AgentVersion, maxText, true); err != nil {
		return err
	}
	switch r.Kind {
	case KindHost:
		if len(r.Workloads) > 0 || r.Cluster != nil {
			return invalid("a host report has no workloads")
		}
		if r.Host == nil {
			return invalid("host is required")
		}
		if err := validateHost(r.Host); err != nil {
			return err
		}
	case KindCluster:
		if r.Host != nil || len(r.Packages) > 0 || len(r.Containers) > 0 {
			return invalid("a cluster report only has workloads")
		}
		if r.Cluster == nil {
			return invalid("cluster is required")
		}
		if err := validateCluster(r.Cluster); err != nil {
			return err
		}
	}
	if len(r.Packages) > maxPackages || len(r.Containers) > maxContainers || len(r.Workloads) > maxWorkloads {
		return invalid("too many items")
	}
	for i, p := range r.Packages {
		if !ecosystems[p.Ecosystem] || !kinds[p.Kind] {
			return invalid("packages[%d]: unknown ecosystem or kind", i)
		}
		if err := texts(fmt.Sprintf("packages[%d]", i), p.Name, p.Version); err != nil {
			return err
		}
		if err := text(fmt.Sprintf("packages[%d].location", i), p.Location, maxPath, false); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	once := func(at string, k ...string) error {
		key := strings.Join(k, "\x00")
		if seen[key] {
			return invalid("%s: duplicated", at)
		}
		seen[key] = true
		return nil
	}
	for i, c := range r.Containers {
		if !containerID.MatchString(c.ID) {
			return invalid("containers[%d]: bad id", i)
		}
		if err := once(fmt.Sprintf("containers[%d]", i), "c", c.ID); err != nil {
			return err
		}
		if err := texts(fmt.Sprintf("containers[%d]", i), c.Name, c.State); err != nil {
			return err
		}
		// An image built on the host has no digest to pull: only its tag is sent, and in
		// privileged mode its local id and the packages found by scanning it there.
		if c.Image == "" {
			if err := text(fmt.Sprintf("containers[%d].tag", i), c.Tag, maxText, true); err != nil {
				return err
			}
		} else if err := image(fmt.Sprintf("containers[%d]", i), c.Image, c.Tag); err != nil {
			return err
		}
		if c.LocalImageID != "" || len(c.Packages) > 0 {
			switch {
			case !r.Privileged:
				return invalid("containers[%d]: only a privileged agent scans local images", i)
			case c.Image != "" || !localImageID.MatchString(c.LocalImageID):
				return invalid("containers[%d]: local_image_id must be sha256:<64 hex> of an image without digest", i)
			case len(c.Packages) > maxPackages:
				return invalid("containers[%d]: too many packages", i)
			}
			for j, p := range c.Packages {
				at := fmt.Sprintf("containers[%d].packages[%d]", i, j)
				if !ecosystems[p.Ecosystem] || !kinds[p.Kind] {
					return invalid("%s: unknown ecosystem or kind", at)
				}
				if err := texts(at, p.Name, p.Version); err != nil {
					return err
				}
				if err := text(at+".location", p.Location, maxPath, false); err != nil {
					return err
				}
			}
		}
	}
	for i, w := range r.Workloads {
		if !workloadKinds[w.Kind] {
			return invalid("workloads[%d]: unknown kind %q", i, w.Kind)
		}
		if err := texts(fmt.Sprintf("workloads[%d]", i), w.Namespace, w.Name); err != nil {
			return err
		}
		if len(w.Containers) == 0 || len(w.Containers) > maxPodImages {
			return invalid("workloads[%d]: 1 to %d containers", i, maxPodImages)
		}
		if err := once(fmt.Sprintf("workloads[%d]", i), "w", w.Namespace, w.Kind, w.Name); err != nil {
			return err
		}
		for j, c := range w.Containers {
			at := fmt.Sprintf("workloads[%d].containers[%d]", i, j)
			if err := texts(at, c.Name); err != nil {
				return err
			}
			if err := once(at, "wc", w.Namespace, w.Kind, w.Name, c.Name); err != nil {
				return err
			}
			if err := image(at, c.Image, c.Tag); err != nil {
				return err
			}
		}
	}
	if err := validateCertificates(r); err != nil {
		return err
	}
	return validateImageScans(r)
}

// validateImageScans accepts scans made in the cluster with a pull secret, only in that mode and
// only of images its workloads run.
func validateImageScans(r *Report) error {
	if len(r.ImageScans) == 0 {
		return nil
	}
	if r.Kind != KindCluster || !r.PullSecrets {
		return invalid("image_scans: only a cluster agent in pull secrets mode scans images")
	}
	used := map[string]bool{}
	for _, w := range r.Workloads {
		for _, c := range w.Containers {
			used[c.Image] = true
		}
	}
	seen := map[string]bool{}
	total := 0
	for i, sc := range r.ImageScans {
		at := fmt.Sprintf("image_scans[%d]", i)
		if !used[sc.Image] {
			return invalid("%s: %q is not the image of a workload", at, sc.Image)
		}
		if seen[sc.Image] {
			return invalid("%s: duplicated", at)
		}
		seen[sc.Image] = true
		if !agentapi.ValidPlatform(sc.Platform) {
			return invalid("%s: bad platform %q", at, sc.Platform)
		}
		if err := text(at+".os_name", sc.OSName, maxText, false); err != nil {
			return err
		}
		if err := text(at+".os_version", sc.OSVersion, maxText, false); err != nil {
			return err
		}
		if total += len(sc.Packages); len(sc.Packages) > maxPackages || total > maxScanPackages {
			return invalid("%s: too many packages", at)
		}
		for j, p := range sc.Packages {
			pat := fmt.Sprintf("%s.packages[%d]", at, j)
			if !ecosystems[p.Ecosystem] || !kinds[p.Kind] {
				return invalid("%s: unknown ecosystem or kind", pat)
			}
			if err := texts(pat, p.Name, p.Version); err != nil {
				return err
			}
			if err := text(pat+".location", p.Location, maxPath, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateHost(h *agentapi.Host) error {
	if err := texts("host", h.Hostname); err != nil {
		return err
	}
	for _, f := range []string{h.OSName, h.OSVersion, h.CloudProvider, h.InstanceID, h.CloudAccount} {
		if err := text("host", f, maxText, false); err != nil {
			return err
		}
	}
	if len(h.IPs) > maxIPs {
		return invalid("host: too many ips")
	}
	for _, ip := range h.IPs {
		if a, err := netip.ParseAddr(ip); err != nil || a.Zone() != "" {
			return invalid("host: bad ip %q", ip)
		}
	}
	return nil
}

func validateCluster(c *agentapi.Cluster) error {
	if err := texts("cluster", c.UID); err != nil {
		return err
	}
	if err := text("cluster.id", c.ID, maxPath, false); err != nil {
		return err
	}
	for _, f := range []string{c.CloudProvider, c.Name, c.Location, c.CloudAccount, c.KubernetesVersion} {
		if err := text("cluster", f, maxText, false); err != nil {
			return err
		}
	}
	if len(c.NodeInstanceIDs) > maxNodes {
		return invalid("cluster: too many nodes")
	}
	for _, id := range c.NodeInstanceIDs {
		if !ec2InstanceID.MatchString(id) {
			return invalid("cluster: bad node instance id %q", id)
		}
	}
	return nil
}

func image(at, ref, tag string) error {
	if len(ref) > maxPath {
		return invalid("%s: image longer than %d bytes", at, maxPath)
	}
	if _, err := scanner.ParseRef(ref); err != nil || !strings.Contains(ref, "@sha256:") {
		return invalid("%s: image must be repository@sha256:digest", at)
	}
	return text(at+".tag", tag, maxText, false)
}

func texts(at string, vs ...string) error {
	for _, v := range vs {
		if err := text(at, v, maxText, true); err != nil {
			return err
		}
	}
	return nil
}

// text accepts printable UTF-8 up to limit bytes.
func text(at, v string, limit int, required bool) error {
	switch {
	case v == "" && required:
		return invalid("%s: empty value", at)
	case len(v) > limit:
		return invalid("%s: longer than %d bytes", at, limit)
	case !utf8.ValidString(v):
		return invalid("%s: not UTF-8", at)
	}
	for _, c := range v {
		if unicode.IsControl(c) {
			return invalid("%s: control character", at)
		}
	}
	return nil
}
