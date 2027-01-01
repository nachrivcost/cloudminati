package agent

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// HostIdentity fills the identity hints of a host report from the host root. The
// inventory itself comes from the host collectors.
type HostIdentity struct {
	Root string
	// NoMetadata skips Compute Engine's metadata server (tests).
	NoMetadata bool
}

// Collect implements Collector.
func (h HostIdentity) Collect(ctx context.Context, r *agentapi.Report) error {
	host := &agentapi.Host{Hostname: h.hostname(), IPs: hostIPs(h.Root)}
	host.OSName, host.OSVersion = h.osRelease()
	host.CloudProvider, host.InstanceID = h.cloud()
	if host.CloudProvider == "gcp" && !h.NoMetadata {
		host.InstanceID, host.CloudAccount = gceIdentity(ctx)
	}
	r.Host = host
	return nil
}

func (h HostIdentity) read(path string) string {
	b, err := os.ReadFile(h.resolve(path))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// resolve follows symbolic links inside the host root: an absolute target such as
// /usr/lib/os-release names the host's file, not the container's.
func (h HostIdentity) resolve(path string) string {
	return resolveIn(h.Root, filepath.Join(h.Root, path))
}

// resolveIn follows the symbolic links of p, a path under root, without leaving root; "" when a
// link points outside or the chain is too long.
func resolveIn(root, p string) string {
	for range 16 {
		target, err := os.Readlink(p)
		if err != nil {
			return p
		}
		if filepath.IsAbs(target) {
			p = filepath.Join(root, target)
		} else {
			p = filepath.Join(filepath.Dir(p), target)
		}
		if rel, err := filepath.Rel(root, p); err != nil || strings.HasPrefix(rel, "..") {
			return ""
		}
	}
	return ""
}

// openResolved is openHost without openat2: it only follows the links of the last component.
func openResolved(root, host string) (*os.File, string, error) {
	p := resolveIn(root, filepath.Join(root, host))
	if p == "" {
		return nil, "", os.ErrNotExist
	}
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // a path under the host root
	return f, "/" + strings.TrimPrefix(strings.TrimPrefix(p, root), "/"), err
}

// hostname prefers the host's /etc/hostname: /proc/sys/kernel/hostname shows the UTS namespace of
// the reader, which is the host's only with --uts host.
func (h HostIdentity) hostname() string {
	for _, p := range []string{"etc/hostname", "proc/sys/kernel/hostname"} {
		if v := h.read(p); v != "" {
			return v
		}
	}
	return "unknown"
}

// osRelease reads ID and VERSION_ID of os-release(5) from /etc, or from /usr/lib if /etc has no ID.
func (h HostIdentity) osRelease() (name, version string) {
	for _, p := range []string{"etc/os-release", "usr/lib/os-release"} {
		f, err := os.Open(h.resolve(p))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			k, v, ok := strings.Cut(sc.Text(), "=")
			if !ok {
				continue
			}
			v = strings.Trim(v, `"'`)
			switch k {
			case "ID":
				name = v
			case "VERSION_ID":
				version = v
			}
		}
		_ = f.Close()
		if name != "" {
			return name, version
		}
	}
	return name, version
}

// cloud recognizes the provider from the DMI tables. On EC2 instances built on Nitro the board
// asset tag is the instance id (https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/identify_ec2_instances.html); on Compute Engine it comes from the metadata server.
func (h HostIdentity) cloud() (provider, instanceID string) {
	vendor := h.read("sys/class/dmi/id/sys_vendor")
	product := h.read("sys/class/dmi/id/product_name")
	switch {
	case strings.Contains(vendor, "Amazon") || strings.HasPrefix(h.read("sys/class/dmi/id/bios_vendor"), "Amazon"):
		if tag := h.read("sys/class/dmi/id/board_asset_tag"); strings.HasPrefix(tag, "i-") {
			instanceID = tag
		}
		return "aws", instanceID
	case strings.Contains(product, "Google Compute Engine"):
		return "gcp", ""
	}
	return "", ""
}
