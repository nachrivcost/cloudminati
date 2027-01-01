package syftproc

import (
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func executable() string { return "/proc/self/exe" }

// restrict applies the limits to this process. The heap counts as data since Linux 4.7 (setrlimit(2)).
func restrict(memory int64) error {
	// Refused to a process with file capabilities; the limits below hold without it.
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0) //nolint:gosec // an existing pseudo file
	if err := setrlimit(unix.RLIMIT_DATA, memory); err != nil {
		return err
	}
	return setrlimit(unix.RLIMIT_CORE, 0)
}

func setrlimit(resource int, n int64) error {
	return unix.Setrlimit(resource, &unix.Rlimit{Cur: uint64(n), Max: uint64(n)}) //nolint:gosec // not negative
}

// allocated counts blocks: a sparse file takes no space.
func allocated(i os.FileInfo) int64 {
	if st, ok := i.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * 512
	}
	return i.Size()
}

// Free is the free space of the file system of dir, 0 when unknown.
func Free(dir string) int64 {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil || st.Bavail > math.MaxInt64/uint64(max(st.Bsize, 1)) { //nolint:gosec // a block size is positive
		return 0
	}
	return int64(st.Bavail) * st.Bsize //nolint:gosec // checked above
}

// memory is the limit of the container, or else the memory of the machine.
func memory() (total int64, container bool) {
	total = 1 << 30
	var si unix.Sysinfo_t
	if unix.Sysinfo(&si) == nil {
		total = int64(si.Totalram) * int64(si.Unit) //nolint:gosec // bytes of memory
	}
	for _, f := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		b, err := os.ReadFile(f) //nolint:gosec // the two paths above
		if err != nil {
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && n > 0 && n < total {
			return n, true
		}
	}
	return total, false
}
