package agent

import (
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/go-containerregistry/pkg/name"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// sanitize drops the items the instance would reject the whole report for: whoever can write a
// file or create a pod must not be able to stop the inventory. It returns how many it dropped.
func sanitize(r *agentapi.Report) int {
	s := sanitizer{}
	if h := r.Host; h != nil {
		for _, f := range []*string{&h.Hostname, &h.OSName, &h.OSVersion, &h.CloudProvider, &h.InstanceID, &h.CloudAccount} {
			*f = clip(*f, agentapi.MaxText)
		}
		if h.Hostname == "" {
			h.Hostname = "unknown"
		}
		h.IPs = keep(&s, h.IPs, agentapi.MaxIPs, func(ip *string) bool {
			a, err := netip.ParseAddr(*ip)
			return err == nil && a.Zone() == ""
		})
	}
	if c := r.Cluster; c != nil {
		for _, f := range []*string{&c.CloudProvider, &c.Name, &c.Location, &c.CloudAccount, &c.KubernetesVersion} {
			*f = clip(*f, agentapi.MaxText)
		}
	}
	r.Packages = keepPackages(&s, r.Packages)
	r.Containers = keep(&s, r.Containers, agentapi.MaxContainers, func(c *agentapi.Container) bool {
		c.Packages = keepPackages(&s, c.Packages)
		return okText(c.Name) && okText(c.State) && okImage(c.Image, c.Tag)
	})
	images := map[string]bool{}
	r.Workloads = keep(&s, r.Workloads, agentapi.MaxWorkloads, func(w *agentapi.Workload) bool {
		w.Containers = keep(&s, w.Containers, agentapi.MaxPodImages, func(c *agentapi.PodContainer) bool {
			if !okText(c.Name) || c.Image == "" || !okImage(c.Image, c.Tag) || (!images[c.Image] && len(images) >= agentapi.MaxDistinctImages) {
				return false
			}
			images[c.Image] = true
			return true
		})
		return okText(w.Namespace) && okText(w.Name) && len(w.Containers) > 0
	})
	used := map[string]bool{}
	for _, w := range r.Workloads {
		for _, c := range w.Containers {
			used[c.Image] = true
		}
	}
	total := 0
	r.ImageScans = keep(&s, r.ImageScans, len(r.ImageScans), func(sc *agentapi.ImageScan) bool {
		sc.OSName, sc.OSVersion = clip(sc.OSName, agentapi.MaxText), clip(sc.OSVersion, agentapi.MaxText)
		// The scan is kept for later reports: its packages are not changed in place.
		sc.Packages = keepPackages(&s, slices.Clone(sc.Packages))
		if !used[sc.Image] || !agentapi.ValidPlatform(sc.Platform) || total+len(sc.Packages) > agentapi.MaxScanPackages {
			return false
		}
		total += len(sc.Packages)
		return true
	})
	r.Certificates = keep(&s, r.Certificates, agentapi.MaxCertificates, func(c *agentapi.Certificate) bool {
		c.SANs = keep(&s, c.SANs, agentapi.MaxSANs, func(n *string) bool { return okText(*n) })
		c.Subject, c.Issuer = clip(c.Subject, agentapi.MaxPath), clip(c.Issuer, agentapi.MaxPath)
		where := okText(c.Namespace) && okText(c.Name)
		if c.Source == agentapi.CertHostFile {
			where = c.Path != "" && fits(c.Path, agentapi.MaxPath)
		}
		return where && okDates(c) && fits(c.Serial, agentapi.MaxText) && fits(c.KeyCurve, agentapi.MaxText) &&
			fits(c.SignatureAlgorithm, agentapi.MaxText) && c.KeyBits >= 0 && c.KeyBits <= agentapi.MaxKeyBits
	})
	return s.dropped
}

type sanitizer struct{ dropped int }

// keep filters xs in place up to limit items; ok may also fix the item.
func keep[T any](s *sanitizer, xs []T, limit int, ok func(*T) bool) []T {
	out := xs[:0]
	for i := range xs {
		if len(out) < limit && ok(&xs[i]) {
			out = append(out, xs[i])
		} else {
			s.dropped++
		}
	}
	return out
}

// keepPackages leaves out the libraries first when there are too many.
func keepPackages(s *sanitizer, ps []agentapi.Package) []agentapi.Package {
	if len(ps) > agentapi.MaxPackages {
		slices.SortStableFunc(ps, func(a, b agentapi.Package) int { return agentapi.Rank(a.Kind) - agentapi.Rank(b.Kind) })
	}
	return keep(s, ps, agentapi.MaxPackages, okPackage)
}

// okDates needs both dates when the certificate itself was read; only cert-manager goes without it.
func okDates(c *agentapi.Certificate) bool {
	for _, d := range []time.Time{c.NotBefore, c.NotAfter} {
		if !agentapi.ValidTime(d) && (c.SHA256 != "" || !d.IsZero()) {
			return false
		}
	}
	return true
}

func okPackage(p *agentapi.Package) bool {
	if !fits(p.Location, agentapi.MaxPath) {
		p.Location = ""
	}
	return okText(p.Name) && okText(p.Version)
}

// okImage accepts repository@sha256:digest, or only a tag for an image built on the host.
func okImage(ref, tag string) bool {
	if ref == "" {
		return okText(tag)
	}
	_, err := name.NewDigest(ref)
	return err == nil && len(ref) <= agentapi.MaxPath && strings.Contains(ref, "@sha256:") && fits(tag, agentapi.MaxText)
}

func okText(v string) bool { return v != "" && fits(v, agentapi.MaxText) }

// fits is the text rule of the instance: UTF-8 without control characters, up to limit bytes.
func fits(v string, limit int) bool {
	return len(v) <= limit && utf8.ValidString(v) && !strings.ContainsFunc(v, unicode.IsControl)
}

// clip makes v fit, for fields that describe the whole report or certificate.
func clip(v string, limit int) string {
	v = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return -1
		}
		return c
	}, strings.ToValidUTF8(v, ""))
	if len(v) > limit {
		v = strings.ToValidUTF8(v[:limit], "")
	}
	return v
}
