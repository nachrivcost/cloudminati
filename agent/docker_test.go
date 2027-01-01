package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

const (
	nginxIndex = "sha256:5616878291a2eed594aee8db4dade5878cf7edcb475e59193904b198d9b830de"
	alpineIdx  = "sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f"
)

type ctr struct {
	id, name, image, cfgImage, driver string
	running                           bool
	pid                               int
}

// host writes a Docker data root as Docker leaves it on disk (Docker 20.10–29).
func host(t *testing.T, ctrs []ctr, repos map[string]map[string]string) string {
	t.Helper()
	root := t.TempDir()
	write := func(p string, v any) {
		t.Helper()
		b, _ := json.Marshal(v)
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "proc", "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range ctrs {
		write("var/lib/docker/containers/"+c.id+"/config.v2.json", map[string]any{
			"ID": c.id, "Name": "/" + c.name, "Image": c.image, "Driver": c.driver,
			"State":  map[string]any{"Running": c.running, "Pid": c.pid},
			"Config": map[string]any{"Image": c.cfgImage, "Env": []string{"DB_PASSWORD=canary-secret"}},
		})
		if c.pid > 0 {
			if err := os.MkdirAll(filepath.Join(root, "proc", strconv.Itoa(c.pid)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	if repos != nil {
		write("var/lib/docker/image/overlay2/repositories.json", map[string]any{"Repositories": repos})
	}
	return root
}

func id(c byte) string { return strings.Repeat(string(c), 64) }

func collect(t *testing.T, root string) map[string]agentapi.Container {
	t.Helper()
	var r agentapi.Report
	if err := (agent.DockerContainers{Root: root}).Collect(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	out := map[string]agentapi.Container{}
	for _, c := range r.Containers {
		out[c.Name] = c
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "canary-secret") {
		t.Fatal("the container environment leaked into the report")
	}
	return out
}

func TestDockerClassicStore(t *testing.T) {
	root := host(t, []ctr{
		{id('a'), "web", "sha256:7f7dcd27f920b22e980508bd5009b452e3d30b68c1041aa82e98e471d367db03", "nginx:1.29-alpine", "overlay2", true, 10},
		{id('b'), "pinned", "sha256:062964a69725bb96611dae2ac911a5a1ab3f8d32fe6f096f267d77f09e55a99c", "alpine@" + alpineIdx, "overlay2", true, 11},
		{id('c'), "built", "sha256:cf2ab4330617f96b634293914f9d281c22f76d2bcdb4b31151b4dd03a5c9c414", "local/built:1", "overlay2", true, 12},
		{id('d'), "stopped", "sha256:ad4f11f7c85f87c0a6d6c0fe492ad53f9cdcff6e8c88b881360c70eff701c67b", "busybox:1.37", "overlay2", false, 0},
		{id('e'), "ghost", "sha256:ad4f11f7c85f87c0a6d6c0fe492ad53f9cdcff6e8c88b881360c70eff701c67b", "busybox:1.37", "overlay2", true, 99},
	}, map[string]map[string]string{
		"nginx":       {"nginx:1.29-alpine": "sha256:7f7dcd27f920b22e980508bd5009b452e3d30b68c1041aa82e98e471d367db03", "nginx@" + nginxIndex: "sha256:7f7dcd27f920b22e980508bd5009b452e3d30b68c1041aa82e98e471d367db03"},
		"alpine":      {"alpine@" + alpineIdx: "sha256:062964a69725bb96611dae2ac911a5a1ab3f8d32fe6f096f267d77f09e55a99c"},
		"local/built": {"local/built:1": "sha256:cf2ab4330617f96b634293914f9d281c22f76d2bcdb4b31151b4dd03a5c9c414"},
	})
	// "ghost" says Running but its process is gone (unclean shutdown).
	if err := os.RemoveAll(filepath.Join(root, "proc", "99")); err != nil {
		t.Fatal(err)
	}
	got := collect(t, root)
	want := map[string]agentapi.Container{
		"web":    {ID: id('a'), Name: "web", Image: "docker.io/library/nginx@" + nginxIndex, Tag: "1.29-alpine", State: "running"},
		"pinned": {ID: id('b'), Name: "pinned", Image: "docker.io/library/alpine@" + alpineIdx, State: "running"},
		"built":  {ID: id('c'), Name: "built", Tag: "local/built:1", State: "running"},
	}
	if len(got) != len(want) {
		t.Fatalf("containers = %+v", got)
	}
	for n, w := range want {
		if !reflect.DeepEqual(got[n], w) {
			t.Errorf("%s = %+v, want %+v", n, got[n], w)
		}
	}
}

func TestDockerContainerdStore(t *testing.T) {
	root := host(t, []ctr{
		{id('a'), "web", nginxIndex, "nginx:1.29-alpine", "overlayfs", true, 10},
		{id('b'), "app", "sha256:" + strings.Repeat("9", 64), "ghcr.io/acme/app:2", "overlayfs", true, 11},
	}, nil)
	got := collect(t, root)
	if got["web"].Image != "docker.io/library/nginx@"+nginxIndex || got["web"].Tag != "1.29-alpine" {
		t.Errorf("web = %+v", got["web"])
	}
	if got["app"].Image != "ghcr.io/acme/app@sha256:"+strings.Repeat("9", 64) {
		t.Errorf("app = %+v", got["app"])
	}
}

func TestDockerAbsent(t *testing.T) {
	var r agentapi.Report
	if err := (agent.DockerContainers{Root: t.TempDir()}).Collect(context.Background(), &r); err != nil || len(r.Containers) != 0 {
		t.Fatalf("no docker: %v %v", r.Containers, err)
	}
}
