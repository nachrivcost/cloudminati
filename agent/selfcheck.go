package agent

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// capDACReadSearch is the bit of CAP_DAC_READ_SEARCH in /proc/self/status (capabilities(7)).
const capDACReadSearch = 2

// sockets are the container runtimes' control sockets: reaching one is root on the host.
var sockets = []string{
	"run/docker.sock", "var/run/docker.sock", "run/containerd/containerd.sock", "run/crio/crio.sock",
	"run/podman/podman.sock", "var/lib/kubelet/pod-resources/kubelet.sock", "run/k3s/containerd/containerd.sock",
}

// writable are places where the host root must refuse new files: tmpfs mounts stay writable when
// the read-only bind is not recursive (Docker before 25 or a kernel before 5.12).
var writable = []string{"tmp", "run", "dev/shm", "var/tmp"}

// ErrUnsafe means the agent could change the host; it refuses to run.
var ErrUnsafe = errors.New("unsafe container: the agent could modify the host")

// Check verifies the isolation of the container before any report: the host root is read-only all the way
// down and no runtime socket is reachable, except in privileged mode, where the Docker
// socket is mounted on purpose. restricted is true when the agent lacks CAP_DAC_READ_SEARCH and so
// cannot read private paths.
func Check(root string, privileged bool) (restricted bool, err error) {
	var problems []string
	for _, d := range writable {
		p := filepath.Join(root, d, fmt.Sprintf(".cloudminati-check-%d", time.Now().UnixNano()))
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // fixed paths under the host root
		if err == nil {
			_ = f.Close()
			_ = os.Remove(p)
			problems = append(problems, "/"+d+" is writable")
		}
	}
	if f, err := os.OpenFile(filepath.Join(root, "proc/sysrq-trigger"), os.O_WRONLY, 0); err == nil { //nolint:gosec // fixed path under the host root
		_ = f.Close()
		problems = append(problems, "/proc/sysrq-trigger is writable")
	}
	for _, s := range sockets {
		if privileged {
			break
		}
		c, err := net.DialTimeout("unix", filepath.Join(root, s), time.Second)
		if err == nil {
			_ = c.Close()
			problems = append(problems, "/"+s+" accepts connections")
		}
	}
	restricted = !hasCap(capDACReadSearch)
	if len(problems) > 0 {
		return restricted, fmt.Errorf("%w: %s (run it as documented, on Docker 25+ and kernel 5.12+)", ErrUnsafe, strings.Join(problems, "; "))
	}
	return restricted, nil
}

func hasCap(bit uint) bool {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "CapEff:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			return err == nil && n&(1<<bit) != 0
		}
	}
	return false
}
