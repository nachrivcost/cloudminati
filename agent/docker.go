package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// DockerContainers lists the running Docker containers of the host and their images from Docker's
// files, without the socket. It works with the classic and the containerd
// image stores.
type DockerContainers struct {
	Root string
	// DataRoot is Docker's data-root inside the host; empty reads daemon.json, then /var/lib/docker.
	DataRoot string
}

// containerConfig holds the only fields read from config.v2.json, which also has the environment
// of the container: nothing else is decoded.
type containerConfig struct {
	ID     string `json:"ID"`
	Name   string `json:"Name"`
	Image  string `json:"Image"`
	Driver string `json:"Driver"`
	State  struct {
		Running bool `json:"Running"`
		Paused  bool `json:"Paused"`
		Pid     int  `json:"Pid"`
	} `json:"State"`
	Config struct {
		Image string `json:"Image"`
	} `json:"Config"`
}

// Collect implements Collector.
func (d DockerContainers) Collect(_ context.Context, r *agentapi.Report) error {
	root := d.dataRoot()
	dirs, err := os.ReadDir(filepath.Join(root, "containers"))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return nil // no Docker on this host, or restricted mode
	}
	if err != nil {
		return err
	}
	repos := d.repoDigests(root)
	for _, e := range dirs {
		b, err := os.ReadFile(filepath.Join(root, "containers", e.Name(), "config.v2.json")) //nolint:gosec // under Docker's data root
		if err != nil {
			continue
		}
		var c containerConfig
		if err := json.Unmarshal(b, &c); err != nil || !c.State.Running || !d.alive(c.State.Pid) {
			continue // stopped, or Running left over after an unclean shutdown
		}
		state := "running"
		if c.State.Paused {
			state = "paused"
		}
		out := agentapi.Container{ID: c.ID, Name: strings.TrimPrefix(c.Name, "/"), State: state}
		repo, tag := splitReference(c.Config.Image)
		out.Tag = tag
		switch {
		case c.Driver != "overlay2" && strings.HasPrefix(c.Image, "sha256:"):
			// containerd store: Image is the digest of the index or manifest, the repo digest.
			out.Image = repo + "@" + c.Image
		default:
			out.Image = pick(repos[c.Image], repo)
		}
		if out.Image == "" {
			out.Tag = c.Config.Image // built on the host: no digest to pull
		}
		r.Containers = append(r.Containers, out)
	}
	sort.Slice(r.Containers, func(i, j int) bool { return r.Containers[i].Name < r.Containers[j].Name })
	return nil
}

func (d DockerContainers) dataRoot() string {
	if d.DataRoot != "" {
		return filepath.Join(d.Root, d.DataRoot)
	}
	var cfg struct {
		DataRoot string `json:"data-root"`
	}
	if b, err := os.ReadFile(filepath.Join(d.Root, "etc/docker/daemon.json")); err == nil && json.Unmarshal(b, &cfg) == nil && cfg.DataRoot != "" { //nolint:gosec // fixed path under the host root
		return filepath.Join(d.Root, cfg.DataRoot)
	}
	return filepath.Join(d.Root, "var/lib/docker")
}

// alive checks the process in the host's /proc; without a readable /proc the flag is trusted.
func (d DockerContainers) alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	_, err := os.Stat(filepath.Join(d.Root, "proc", strconv.Itoa(pid)))
	return err == nil || !errors.Is(err, fs.ErrNotExist) || !d.procMounted()
}

func (d DockerContainers) procMounted() bool {
	_, err := os.Stat(filepath.Join(d.Root, "proc", "self"))
	return err == nil
}

// repoDigests maps image ids to their "repository@sha256:…" references in the classic store
// (image/<driver>/repositories.json).
func (d DockerContainers) repoDigests(root string) map[string][]string {
	out := map[string][]string{}
	files, _ := filepath.Glob(filepath.Join(root, "image", "*", "repositories.json"))
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // under Docker's data root
		if err != nil {
			continue
		}
		var doc struct {
			Repositories map[string]map[string]string `json:"Repositories"`
		}
		if json.Unmarshal(b, &doc) != nil {
			continue
		}
		for _, refs := range doc.Repositories {
			for ref, id := range refs {
				if strings.Contains(ref, "@sha256:") {
					out[id] = append(out[id], ref)
				}
			}
		}
	}
	for _, v := range out {
		sort.Strings(v)
	}
	return out
}

// pick prefers the digest reference of the repository the container was started from.
func pick(refs []string, repo string) string {
	for _, r := range refs {
		if name, _, _ := strings.Cut(r, "@"); normalizeRepo(name) == repo {
			return normalizeRepo(name) + "@" + strings.SplitN(r, "@", 2)[1]
		}
	}
	if len(refs) > 0 {
		name, digest, _ := strings.Cut(refs[0], "@")
		return normalizeRepo(name) + "@" + digest
	}
	return ""
}

// splitReference splits "nginx:1.29-alpine" or "alpine@sha256:…" into the full repository
// (docker.io/library/nginx) and the tag.
func splitReference(ref string) (repo, tag string) {
	name := ref
	if i := strings.Index(name, "@"); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name, tag = name[:i], name[i+1:]
	}
	return normalizeRepo(name), tag
}

// normalizeRepo adds Docker Hub's registry and library namespace, as docker pull does.
func normalizeRepo(name string) string {
	first, _, hasSlash := strings.Cut(name, "/")
	if hasSlash && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return name
	}
	if !hasSlash {
		name = path.Join("library", name)
	}
	return "docker.io/" + name
}
