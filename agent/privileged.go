package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/syftmap"
	"github.com/nachrivcost/cloudminati/internal/syftproc"
)

// PrivilegedContainers lists containers through the Docker API and scans on the host the images
// built there, which no registry has. It needs the Docker socket, which is
// equivalent to root on the host: only with CLOUDMINATI_PRIVILEGED=true.
type PrivilegedContainers struct {
	Socket string
	// Memory bounds the scan of one image; 0 sizes it from the container or the machine.
	Memory int64
	Log    *slog.Logger
}

func (p PrivilegedContainers) client() *http.Client {
	return &http.Client{Timeout: time.Minute, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", p.Socket)
		},
	}}
}

func (p PrivilegedContainers) get(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	resp, err := p.client().Do(req)
	if err != nil {
		return fmt.Errorf("docker API: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("docker API %s: %w", path, errGone)
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("docker API %s: status %d: %s", path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// errGone is a container image that is no longer in the daemon.
var errGone = errors.New("not found")

func (p PrivilegedContainers) log() *slog.Logger {
	if p.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return p.Log
}

// Collect implements Collector.
func (p PrivilegedContainers) Collect(ctx context.Context, r *agentapi.Report) error {
	var list []struct {
		ID      string   `json:"Id"`
		Names   []string `json:"Names"`
		Image   string   `json:"Image"`
		ImageID string   `json:"ImageID"`
		State   string   `json:"State"`
	}
	if err := p.get(ctx, "/containers/json", &list); err != nil {
		return err
	}
	r.Privileged = true
	scanned := map[string][]agentapi.Package{}
	deadline := time.Now().Add(hostTimeout)
	for _, c := range list {
		var img struct {
			RepoDigests []string `json:"RepoDigests"`
		}
		if err := p.get(ctx, "/images/"+url.PathEscape(c.ImageID)+"/json", &img); err != nil && !errors.Is(err, errGone) {
			return err
		}
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		repo, tag := splitReference(c.Image)
		out := agentapi.Container{ID: c.ID, Name: name, State: c.State, Tag: tag, Image: pick(img.RepoDigests, repo)}
		if out.Image == "" {
			// Built on the host: no registry has it, so it is scanned here.
			out.Tag, out.LocalImageID = c.Image, c.ImageID
			pkgs, ok := scanned[c.ImageID]
			if !ok {
				// One image that cannot be read does not hold back the rest of the machine.
				var err error
				if pkgs, err = p.scan(ctx, c.ImageID, time.Until(deadline)); err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					p.log().Warn("local image not scanned", "image", c.Image, "err", err)
				}
				scanned[c.ImageID] = pkgs
			}
			out.Packages = pkgs
		}
		r.Containers = append(r.Containers, out)
	}
	sort.Slice(r.Containers, func(i, j int) bool { return r.Containers[i].Name < r.Containers[j].Name })
	return nil
}

// scan runs Syft on an image of the Docker daemon behind the socket.
func (p PrivilegedContainers) scan(ctx context.Context, imageID string, limit time.Duration) ([]agentapi.Package, error) {
	if limit <= 0 {
		return nil, errors.New("the scans of this report took too long")
	}
	res, err := runSyft(ctx, syftproc.Request{Source: syftproc.SourceDocker, Target: imageID, DockerHost: "unix://" + p.Socket, Parallelism: 1},
		syftproc.Limits{Memory: p.Memory, Timeout: limit}, func(free int64) int64 { return free / 10 * 9 }, p.Log)
	if err != nil {
		return nil, err
	}
	var out []agentapi.Package
	for _, pk := range res.Packages {
		out = append(out, pk.Package)
	}
	out = syftmap.WithRuntimes(out)
	sort.Slice(out, func(i, j int) bool { return out[i].Ecosystem+out[i].Name < out[j].Ecosystem+out[j].Name })
	return out, nil
}
