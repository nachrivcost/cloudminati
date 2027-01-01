package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// openHost opens a host path for reading as if root were /: no link, in any component, leaves it,
// and a FIFO or a device never blocks. It returns the path the links lead to, from root.
func openHost(root, host string) (*os.File, string, error) {
	dir, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = unix.Close(dir) }()
	fd, err := unix.Openat2(dir, strings.TrimPrefix(host, "/"), &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOCTTY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_IN_ROOT | unix.RESOLVE_NO_MAGICLINKS,
	})
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) {
		return openResolved(root, host) // a seccomp profile without openat2
	}
	if err != nil {
		return nil, "", err
	}
	f := os.NewFile(uintptr(fd), host)
	target, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil {
		_ = f.Close()
		return nil, "", err
	}
	if abs, err := filepath.EvalSymlinks(root); err == nil {
		root = abs
	}
	return f, "/" + strings.TrimPrefix(strings.TrimPrefix(target, strings.TrimSuffix(root, "/")), "/"), nil
}
