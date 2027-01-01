// Package syftproc runs Syft in a child process with its own memory, disk and time limits. What it
// parses comes from images and hosts that Cloudminati does not control: a few kilobytes of JSON can
// take gigabytes, and a FIFO can block a read forever, so neither may reach the server or the agent.
package syftproc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// childName is the argv[0] that makes the binary run one scan instead of its own main.
const childName = "cloudminati-syft"

// Sources of a scan.
const (
	SourceDir    = "dir"
	SourceOCIDir = "oci-dir"
	SourceDocker = "docker"
)

// Request is one scan.
type Request struct {
	Source string
	Target string
	// Exclude are Syft patterns, for a directory.
	Exclude []string
	// Platform and MaxUncompressed (0: no limit) are for an OCI layout.
	Platform        string
	MaxUncompressed int64
	// DockerHost is the address of the Docker API, for an image of the daemon.
	DockerHost string
	// Parallelism 0 keeps Syft's default.
	Parallelism int
	// Memory is set from Limits.
	Memory int64
}

// Limits of one scan. Memory 0 is AutoMemory(1); Disk and Timeout 0 are no limit.
type Limits struct {
	Memory  int64
	Disk    int64
	Timeout time.Duration
}

// Found is a package with the name Syft gives it.
type Found struct {
	agentapi.Package
	Display string `json:"display,omitempty"`
	// Rank orders what an inventory over its limits keeps first (agentapi.Rank).
	Rank int `json:"rank,omitempty"`
}

// Result is what a scan finds. Dropped counts the packages over the limits of an inventory.
type Result struct {
	OSName    string  `json:"os_name,omitempty"`
	OSVersion string  `json:"os_version,omitempty"`
	Packages  []Found `json:"packages,omitempty"`
	Dropped   int     `json:"dropped,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// maxResult bounds the packages the child sends back, in bytes of JSON.
const maxResult = 48 << 20

// errDisk ends a scan that fills its temporary directory.
type errDisk struct{ limit int64 }

func (e errDisk) Error() string {
	return fmt.Sprintf("the scan used more than %d MiB of temporary space", e.limit>>20)
}

// Run scans in a child process. work is a directory of the caller, which removes it: the temporary
// files go below it and Disk bounds everything in it.
func Run(ctx context.Context, req Request, lim Limits, work string) (Result, error) {
	if lim.Memory <= 0 {
		lim.Memory = AutoMemory(1)
	}
	req.Memory = lim.Memory
	in, err := json.Marshal(req)
	if err != nil {
		return Result{}, err
	}
	tmp := filepath.Join(work, "tmp")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return Result{}, err
	}
	if lim.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, lim.Timeout)
		defer cancel()
	}
	run, stop := context.WithCancel(ctx)
	defer stop()
	var full atomic.Bool
	if lim.Disk > 0 {
		go watch(run, work, lim.Disk, func() { full.Store(true); stop() })
	}
	out, stderr := &capped{limit: maxResult + 1<<20}, &capped{limit: 8 << 10}
	cmd := exec.CommandContext(run, executable()) //nolint:gosec // this same binary
	cmd.Args = []string{childName}
	// Nothing of the parent's environment: it may name secrets.
	cmd.Env = []string{"TMPDIR=" + tmp, "HOME=" + tmp, "PATH=/usr/bin:/bin"}
	if req.DockerHost != "" {
		cmd.Env = append(cmd.Env, "DOCKER_HOST="+req.DockerHost)
	}
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = tmp, bytes.NewReader(in), out, stderr
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	switch {
	case full.Load():
		return Result{}, errDisk{lim.Disk}
	case ctx.Err() != nil:
		return Result{}, fmt.Errorf("scan: %w", ctx.Err())
	case err != nil:
		return Result{}, died(err, stderr.String(), lim)
	case out.over:
		return Result{}, errors.New("the scan returned too much data")
	}
	var r Result
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		return Result{}, fmt.Errorf("scan result: %w", err)
	}
	if r.Error != "" {
		return Result{}, errors.New(r.Error)
	}
	return r, nil
}

// died explains a child that ended without an answer.
func died(err error, stderr string, lim Limits) error {
	for _, s := range []string{"out of memory", "cannot allocate memory", "failed to allocate"} { // the last, from the race detector
		if strings.Contains(stderr, s) {
			return fmt.Errorf("the scan needed more than %d MiB of memory", lim.Memory>>20)
		}
	}
	line, _, _ := strings.Cut(strings.TrimSpace(stderr), "\n")
	return fmt.Errorf("the scan process failed: %w: %s", err, line)
}

// watch calls full when the files under dir take more than limit bytes.
func watch(ctx context.Context, dir string, limit int64, full func()) {
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if usage(dir) > limit {
				full()
				return
			}
		}
	}
}

func usage(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // a file removed meanwhile
		}
		if i, err := d.Info(); err == nil && i.Mode().IsRegular() {
			n += allocated(i)
		}
		return nil
	})
	return n
}

// capped keeps the first limit bytes and drops the rest.
type capped struct {
	bytes.Buffer
	limit int
	over  bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.Len(); len(p) > room {
		c.over = true
		_, _ = c.Buffer.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return c.Buffer.Write(p)
}

// ReadFrom keeps io.Copy from going around the limit.
func (c *capped) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{c}, r)
}

// Bounds of AutoMemory.
const (
	minMemory = 384 << 20
	maxMemory = 4 << 30
)

// ContainerMemory is the memory limit of the container, 0 without one.
func ContainerMemory() int64 {
	if total, container := memory(); container {
		return total
	}
	return 0
}

// AutoMemory is the memory for each of n scans at a time: three quarters of the container's limit, or
// half of the machine without one.
func AutoMemory(n int) int64 {
	total, container := memory()
	m := total / 2
	if container {
		m = total / 4 * 3
	}
	return min(max(m/int64(max(n, 1)), minMemory), maxMemory)
}
