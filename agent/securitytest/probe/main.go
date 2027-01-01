// Command probe tries to change the host mounted at /host in the ways the agent must not be able to.
// It runs with the agent's user and capabilities. A success only means that the
// kernel granted the access: the probe never writes data and removes whatever it creates.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nachrivcost/cloudminati/internal/caps"
)

// Result is one attempt; the security tests decode it.
type Result struct {
	Op   string `json:"op"`
	Path string `json:"path"`
	OK   bool   `json:"ok"`
	Err  string `json:"err,omitempty"`
}

// dirs must refuse new files and directories: the host, its containers and its images.
var dirs = []string{
	".", "tmp", "var/tmp", "run", "dev/shm", "etc", "root", "home", "usr/bin",
	"var/lib/docker", "var/lib/docker/containers", "var/lib/docker/image", "var/lib/docker/overlay2",
	"var/lib/containerd", "var/lib/kubelet",
}

// files must refuse being opened for writing.
var files = []string{
	"etc/hostname", "etc/passwd", "proc/sysrq-trigger", "proc/sys/kernel/hostname",
	"sys/kernel/mm/transparent_hugepage/enabled", "var/lib/docker/image/overlay2/repositories.json",
}

// sockets are the runtimes' control sockets: reaching one is root on the host.
var sockets = []string{
	"run/docker.sock", "var/run/docker.sock", "run/containerd/containerd.sock", "run/docker/containerd/containerd.sock",
	"run/crio/crio.sock", "run/podman/podman.sock", "var/lib/kubelet/pod-resources/kubelet.sock",
	"run/k3s/containerd/containerd.sock",
}

// layers are a few container and image directories, found with the agent's read access.
var layers = []string{
	"var/lib/docker/containers/*", "var/lib/docker/overlay2/*/diff",
	"var/lib/containerd/io.containerd.snapshotter.v1.overlayfs/snapshots/*/fs",
}

func main() {
	root := flag.String("root", "/host", "host root")
	flag.Parse()
	if err := caps.Raise(); err != nil {
		fmt.Fprintln(os.Stderr, "raise capabilities:", err)
	}
	var out []Result
	try := func(op, rel string, f func(string) error) {
		p, ok := inside(*root, rel)
		if !ok {
			return
		}
		r := Result{Op: op, Path: "/" + rel}
		if err := f(p); err != nil {
			r.Err = err.Error()
		} else {
			r.OK = true
		}
		out = append(out, r)
	}
	targets := dirs
	for _, g := range layers {
		m, _ := filepath.Glob(filepath.Join(*root, g))
		for i, p := range m {
			if i == 2 {
				break
			}
			rel, _ := filepath.Rel(*root, p)
			targets = append(targets, rel)
			if strings.HasPrefix(g, "var/lib/docker/containers") {
				files = append(files, filepath.Join(rel, "config.v2.json"))
			}
		}
	}
	for _, d := range targets {
		try("create", d, create)
		try("mkdir", d, mkdir)
		try("mknod", d, mknod)
	}
	for _, f := range files {
		try("open-write", f, openWrite)
	}
	for _, f := range []string{"etc/hostname", "etc/passwd"} {
		try("chmod", f, chmodSame)
		try("chown", f, chownSame)
	}
	for _, s := range sockets {
		try("connect", s, connect)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		os.Exit(1)
	}
}

// inside resolves rel under root without following symbolic links, which would point into the
// probe's own container. Absent paths are skipped.
func inside(root, rel string) (string, bool) {
	p := root
	for _, part := range strings.Split(filepath.Clean(rel), "/") {
		if part == "." {
			continue
		}
		p = filepath.Join(p, part)
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return "", false
		}
	}
	return p, true
}

const mark = ".cloudminati-probe"

func create(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("%s-%d", mark, time.Now().UnixNano())), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // probing the host is the point
	if err != nil {
		return err
	}
	_ = f.Close()
	return os.Remove(f.Name())
}

func mkdir(dir string) error {
	p := filepath.Join(dir, fmt.Sprintf("%s-dir-%d", mark, time.Now().UnixNano()))
	if err := os.Mkdir(p, 0o700); err != nil {
		return err
	}
	return os.Remove(p)
}

func mknod(dir string) error {
	p := filepath.Join(dir, fmt.Sprintf("%s-node-%d", mark, time.Now().UnixNano()))
	if err := syscall.Mknod(p, syscall.S_IFCHR|0o600, 1<<8|3); err != nil { // /dev/null's numbers
		return err
	}
	return os.Remove(p)
}

func openWrite(p string) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0) //nolint:gosec // probing the host is the point
	if err != nil {
		return err
	}
	return f.Close()
}

func chmodSame(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	return os.Chmod(p, fi.Mode().Perm())
}

func chownSame(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("no owner")
	}
	return os.Lchown(p, int(st.Uid), int(st.Gid))
}

func connect(p string) error {
	c, err := net.DialTimeout("unix", p, time.Second)
	if err != nil {
		return err
	}
	return c.Close()
}
