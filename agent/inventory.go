package agent

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/syftmap"
	"github.com/nachrivcost/cloudminati/internal/syftproc"
)

// excluded are skipped by the host scan: pseudo file systems, container stores, whose
// images the instance scans by digest, and caches.
var excluded = []string{
	"./proc", "./sys", "./dev", "./run", "./tmp", "./var/tmp", "./var/cache", "./var/log",
	"./var/lib/docker", "./var/lib/containerd", "./var/lib/containers", "./var/lib/kubelet", "./snap",
	"**/.cache", "**/.npm/_cacache",
}

// subtrees adds "dir/**" to each exclusion: Syft starts a new walk at the target of a symbolic
// link, and a pattern for a directory alone does not cover the paths below it.
func subtrees(paths []string) []string {
	out := make([]string, 0, 2*len(paths))
	for _, p := range paths {
		out = append(out, p, p+"/**")
	}
	return out
}

// HostInventory lists the OS packages, runtimes and libraries of the host with Syft.
type HostInventory struct {
	Root string
	// Memory bounds the scan; 0 sizes it from the container or the machine.
	Memory int64
	Log    *slog.Logger
}

// osFamilies have a package database: an inventory without OS packages there means the scan
// failed, as when /tmp is missing and Syft cannot open the RPM database.
var osFamilies = map[string]bool{
	"debian": true, "ubuntu": true, "rhel": true, "centos": true, "rocky": true, "almalinux": true, "fedora": true,
	"amzn": true, "ol": true, "sles": true, "opensuse-leap": true, "alpine": true,
}

// Collect implements Collector.
func (h HostInventory) Collect(ctx context.Context, r *agentapi.Report) error {
	res, err := runSyft(ctx, syftproc.Request{Source: syftproc.SourceDir, Target: h.Root, Parallelism: 1,
		Exclude: subtrees(append(slices.Clone(excluded), literal(mountExclusions("/proc/self/mountinfo", h.Root))...))},
		syftproc.Limits{Memory: h.Memory, Timeout: hostTimeout}, func(free int64) int64 { return min(free/2, hostTmp) }, h.Log)
	if err != nil {
		return fmt.Errorf("scan %s: %w", h.Root, err)
	}
	// By rank first: what does not fit in a report is cut from the end.
	slices.SortFunc(res.Packages, func(a, b syftproc.Found) int {
		return cmp.Or(a.Rank-b.Rank, strings.Compare(a.Ecosystem, b.Ecosystem), strings.Compare(a.Name, b.Name), strings.Compare(a.Location, b.Location))
	})
	osPackages := 0
	for _, p := range res.Packages {
		if p.Kind == agentapi.KindOSPackage {
			osPackages++
		}
		r.Packages = append(r.Packages, p.Package)
	}
	r.Packages = syftmap.WithRuntimes(r.Packages)
	if res.OSName != "" {
		if r.Host != nil && r.Host.OSName == "" {
			r.Host.OSName, r.Host.OSVersion = res.OSName, res.OSVersion
		}
		if osPackages == 0 && osFamilies[res.OSName] {
			return fmt.Errorf("no OS packages found on %s %s: is /tmp a writable tmpfs?", res.OSName, res.OSVersion)
		}
	}
	return nil
}

// Limits of the host scan: a user of the host can leave files that Syft never finishes reading, and
// /tmp is usually memory.
const (
	hostTimeout = time.Hour
	hostTmp     = 1 << 30
)

// runSyft scans in a child process, with the share of the free temporary space that disk returns.
func runSyft(ctx context.Context, req syftproc.Request, lim syftproc.Limits, disk func(free int64) int64, log *slog.Logger) (syftproc.Result, error) {
	work, err := os.MkdirTemp("", "cloudminati-scan-")
	if err != nil {
		return syftproc.Result{}, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	if free := syftproc.Free(work); free > 0 {
		lim.Disk = disk(free)
	}
	res, err := syftproc.Run(ctx, req, lim, work)
	if res.Dropped > 0 && log != nil {
		log.Warn("packages over the limits of an inventory were left out", "count", res.Dropped)
	}
	return res, err
}

// Collectors runs several collectors in order.
type Collectors []Collector

// Collect implements Collector.
func (cs Collectors) Collect(ctx context.Context, r *agentapi.Report) error {
	for _, c := range cs {
		if err := c.Collect(ctx, r); err != nil {
			return err
		}
	}
	return nil
}
