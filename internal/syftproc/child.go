package syftproc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anchore/stereoscope/pkg/image"
	"github.com/anchore/syft/syft"
	"github.com/anchore/syft/syft/source"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	_ "modernc.org/sqlite" // RPM databases of RHEL 9 and later

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/caps"
	"github.com/nachrivcost/cloudminati/internal/syftmap"
)

// The child is this same binary, so no program or test that scans can forget to serve it.
func init() {
	if len(os.Args) == 1 && os.Args[0] == childName {
		os.Exit(child())
	}
}

func child() int {
	out := os.Stdout
	os.Stdout = os.Stderr // only the result goes to the parent
	var req Request
	err := json.NewDecoder(os.Stdin).Decode(&req)
	if err == nil {
		err = restrict(req.Memory)
	}
	if err == nil {
		err = caps.Raise()
	}
	var r Result
	if err == nil {
		debug.SetMemoryLimit(req.Memory / 10 * 7)
		r, err = scan(context.Background(), req)
	}
	if err != nil {
		r = Result{Error: clip(err.Error(), 1000)}
	}
	if err := json.NewEncoder(out).Encode(r); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func scan(ctx context.Context, req Request) (Result, error) {
	cfg := syft.DefaultGetSourceConfig()
	switch req.Source {
	case SourceDir:
		cfg = cfg.WithSources("dir").WithBasePath(req.Target).WithExcludeConfig(source.ExcludeConfig{Paths: req.Exclude})
	case SourceOCIDir:
		if err := CheckUncompressed(ctx, req.Target, req.MaxUncompressed); err != nil {
			return Result{}, err
		}
		p, err := image.NewPlatform(req.Platform)
		if err != nil {
			return Result{}, err
		}
		cfg = cfg.WithSources(string(image.OciDirectorySource)).WithPlatform(p)
	case SourceDocker:
		cfg = cfg.WithSources("docker")
	default:
		return Result{}, fmt.Errorf("unknown source %q", req.Source)
	}
	src, err := syft.GetSource(ctx, req.Target, cfg)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = src.Close() }()
	sc := syftmap.SBOMConfig()
	if req.Parallelism > 0 {
		sc = sc.WithParallelism(req.Parallelism)
	}
	s, err := syft.CreateSBOM(ctx, src, sc)
	if err != nil {
		return Result{}, err
	}
	var r Result
	if d := s.Artifacts.LinuxDistribution; d != nil {
		r.OSName, r.OSVersion = clip(d.ID, agentapi.MaxText), clip(d.VersionID, agentapi.MaxText)
	}
	for p := range s.Artifacts.Packages.Enumerate() {
		m, ok := syftmap.Map(p)
		if !ok {
			continue
		}
		if !fits(m.Name, agentapi.MaxText) || !fits(m.Version, agentapi.MaxText) || !fits(p.Name, agentapi.MaxText) {
			r.Dropped++
			continue
		}
		if !fits(m.Location, agentapi.MaxPath) {
			m.Location = ""
		}
		rank := agentapi.Rank(m.Kind)
		if m.Kind == agentapi.KindOSPackage && !syftmap.InSystemDB(p) {
			rank = agentapi.Rank(agentapi.KindLibrary)
		}
		r.Packages = append(r.Packages, Found{Package: m, Display: p.Name, Rank: rank})
	}
	r.trim()
	return r, nil
}

// trim keeps what one inventory may hold, the libraries last: anyone can add those to an image or a home.
func (r *Result) trim() {
	slices.SortStableFunc(r.Packages, func(a, b Found) int { return a.Rank - b.Rank })
	size := 0
	for i, p := range r.Packages {
		// Escaped, a byte takes up to six.
		b, _ := json.Marshal(p)
		if size += len(b) + 1; i >= agentapi.MaxPackages || size > maxResult {
			r.Dropped += len(r.Packages) - i
			r.Packages = r.Packages[:i]
			return
		}
	}
}

// fits is the text rule of a report: UTF-8 without control characters, up to limit bytes.
func fits(v string, limit int) bool {
	return len(v) <= limit && utf8.ValidString(v) && !strings.ContainsFunc(v, unicode.IsControl)
}

func clip(v string, limit int) string {
	return strings.ToValidUTF8(v[:min(len(v), limit)], "")
}

// ErrTooLarge means the layers expand past the scan's disk budget.
type ErrTooLarge struct{ Limit int64 }

func (e ErrTooLarge) Error() string {
	return fmt.Sprintf("the uncompressed layers exceed the %d MiB limit", e.Limit>>20)
}

// CheckUncompressed reads every layer of the layout once and stops past limit bytes in total.
func CheckUncompressed(ctx context.Context, dir string, limit int64) error {
	if limit <= 0 {
		return nil
	}
	idx, err := layout.ImageIndexFromPath(dir)
	if err != nil {
		return err
	}
	m, err := idx.IndexManifest()
	if err != nil {
		return err
	}
	var total int64
	for _, d := range m.Manifests {
		img, err := idx.Image(d.Digest)
		if err != nil {
			return err
		}
		layers, err := img.Layers()
		if err != nil {
			return err
		}
		for _, l := range layers {
			if err := ctx.Err(); err != nil {
				return err
			}
			rc, err := l.Uncompressed()
			if err != nil {
				return err
			}
			n, err := io.Copy(io.Discard, io.LimitReader(rc, limit-total+1))
			_ = rc.Close()
			if err != nil {
				return err
			}
			if total += n; total > limit {
				return ErrTooLarge{limit}
			}
		}
	}
	return nil
}
