// Package imagescan catalogs a container image with Syft from an OCI layout on disk. The instance's
// scanner and the cluster agent share it.
package imagescan

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	"golang.org/x/sync/errgroup"

	"github.com/nachrivcost/cloudminati/internal/syftproc"
)

// Result is what a scan finds.
type Result = syftproc.Result

// Limits of one scan. MaxUncompressed bounds the extracted layers and everything on disk (0: no
// limit), Memory the process that reads them (0: automatic); Parallelism 0 keeps Syft's default.
type Limits struct {
	MaxUncompressed int64
	Memory          int64
	Parallelism     int
}

// Catalog downloads img to a temporary OCI layout and catalogs it for platform in a child process.
func Catalog(ctx context.Context, img v1.Image, platform string, lim Limits) (Result, error) {
	m, err := img.Manifest()
	if err != nil {
		return Result{}, err
	}
	size, err := CompressedSize(m)
	if err != nil {
		return Result{}, err
	}
	// Here too, so that no caller downloads an image it did not measure.
	if lim.MaxUncompressed > 0 && size > lim.MaxUncompressed {
		return Result{}, syftproc.ErrTooLarge{Limit: lim.MaxUncompressed}
	}
	dir, err := os.MkdirTemp("", "cloudminati-image-")
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	target := filepath.Join(dir, "image")
	lp, err := layout.Write(target, empty.Index)
	if err != nil {
		return Result{}, err
	}
	if err := write(lp, img); err != nil {
		return Result{}, err
	}
	return syftproc.Run(ctx, syftproc.Request{
		Source: syftproc.SourceOCIDir, Target: target, Platform: platform, MaxUncompressed: lim.MaxUncompressed, Parallelism: lim.Parallelism,
	}, syftproc.Limits{Memory: lim.Memory, Disk: lim.MaxUncompressed}, dir)
}

// CleanTemp removes what a scan left behind when the process was killed: with the disk of the
// container shared by every scan, each kill would leave less.
func CleanTemp() {
	for _, p := range []string{"cloudminati-image-*", "cloudminati-scan-*"} {
		left, _ := filepath.Glob(filepath.Join(os.TempDir(), p))
		for _, dir := range left {
			_ = os.RemoveAll(dir)
		}
	}
}

const (
	// maxConfig bounds the image configuration, which is read into memory.
	maxConfig = 8 << 20
	// maxLayers is well over what builders make (Docker stops at 127): the client parses the
	// manifest again for every layer.
	maxLayers = 500
	// downloads is how many layers are fetched at a time.
	downloads = 4
)

// write is layout.AppendImage with a bounded number of downloads at a time.
func write(lp layout.Path, img v1.Image) error {
	layers, err := img.Layers()
	if err != nil {
		return err
	}
	var g errgroup.Group
	g.SetLimit(downloads)
	seen := map[v1.Hash]bool{}
	for _, l := range layers {
		h, err := l.Digest()
		if err != nil {
			return errors.Join(err, g.Wait())
		}
		if seen[h] {
			continue
		}
		seen[h] = true
		g.Go(func() error {
			rc, err := l.Compressed()
			if err != nil {
				return err
			}
			return lp.WriteBlob(h, rc)
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	// The layers are in place, so this only writes the configuration, the manifest and the index.
	return lp.AppendImage(written{img})
}

// written is an image whose layers are already in the layout.
type written struct{ v1.Image }

func (written) Layers() ([]v1.Layer, error) { return nil, nil }

// CompressedSize adds up the sizes an image declares. A negative one means "unknown" to the
// registry client, which would then download without limit, so it is refused.
func CompressedSize(m *v1.Manifest) (int64, error) {
	if m.Config.Size < 0 || m.Config.Size > maxConfig {
		return 0, fmt.Errorf("the image declares a configuration of %d bytes", m.Config.Size)
	}
	if len(m.Layers) > maxLayers {
		return 0, fmt.Errorf("the image has %d layers, over the limit of %d", len(m.Layers), maxLayers)
	}
	size := m.Config.Size
	for _, l := range m.Layers {
		if l.Size < 0 || size > math.MaxInt64-l.Size {
			return 0, fmt.Errorf("the image declares a layer of %d bytes", l.Size)
		}
		size += l.Size
	}
	return size, nil
}
