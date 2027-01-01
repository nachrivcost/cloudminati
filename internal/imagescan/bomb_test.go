package imagescan

import (
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/static"
	"github.com/google/go-containerregistry/pkg/v1/types"
	"github.com/google/go-containerregistry/pkg/v1/validate"

	"github.com/nachrivcost/cloudminati/internal/syftproc"
)

// TestCompressedSize: a negative size would remove the download limit of the registry client.
func TestCompressedSize(t *testing.T) {
	layers := func(sizes ...int64) *v1.Manifest {
		m := &v1.Manifest{Config: v1.Descriptor{Size: 10}}
		for _, s := range sizes {
			m.Layers = append(m.Layers, v1.Descriptor{Size: s})
		}
		return m
	}
	if n, err := CompressedSize(layers(1, 2)); err != nil || n != 13 {
		t.Errorf("size = %d %v", n, err)
	}
	for name, m := range map[string]*v1.Manifest{
		"negative layer": layers(100, -1), "overflow": layers(math.MaxInt64, math.MaxInt64),
		"many layers":     layers(make([]int64, maxLayers+1)...),
		"negative config": {Config: v1.Descriptor{Size: -1}}, "huge config": {Config: v1.Descriptor{Size: 1 << 30}},
	} {
		if n, err := CompressedSize(m); err == nil {
			t.Errorf("%s accepted: %d", name, n)
		}
	}
	img, err := mutate.AppendLayers(empty.Image, unknownSize{static.NewLayer([]byte("x"), types.OCILayer)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Catalog(context.Background(), img, "linux/amd64", Limits{MaxUncompressed: 1 << 20}); err == nil || !strings.Contains(err.Error(), "-1 bytes") {
		t.Errorf("an image with a layer of unknown size was downloaded: %v", err)
	}
}

// TestCatalogMeasuresFirst: an image over the limit is refused before its layers are downloaded.
func TestCatalogMeasuresFirst(t *testing.T) {
	img, err := mutate.AppendLayers(empty.Image, neverRead{static.NewLayer([]byte("x"), types.OCILayer)})
	if err != nil {
		t.Fatal(err)
	}
	var tooLarge syftproc.ErrTooLarge
	if _, err := Catalog(context.Background(), img, "linux/amd64", Limits{MaxUncompressed: 1 << 20}); !errors.As(err, &tooLarge) {
		t.Errorf("err = %v", err)
	}
}

type neverRead struct{ v1.Layer }

func (neverRead) Size() (int64, error) { return 1 << 30, nil }

func (neverRead) Compressed() (io.ReadCloser, error) { return nil, errors.New("downloaded") }

// TestWriteLayout: the layout has every blob once, also with repeated layers.
func TestWriteLayout(t *testing.T) {
	l := static.NewLayer([]byte("x"), types.OCILayer)
	img, err := mutate.AppendLayers(empty.Image, l, l, static.NewLayer([]byte("y"), types.OCILayer))
	if err != nil {
		t.Fatal(err)
	}
	lp, err := layout.Write(t.TempDir(), empty.Index)
	if err != nil {
		t.Fatal(err)
	}
	if err := write(lp, img); err != nil {
		t.Fatal(err)
	}
	h, _ := img.Digest()
	got, err := lp.Image(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := validate.Image(got, validate.Fast); err != nil {
		t.Error(err)
	}
	ls, _ := got.Layers()
	for _, l := range ls {
		rc, err := l.Compressed()
		if err != nil {
			t.Fatal(err)
		}
		_ = rc.Close()
	}
}

type unknownSize struct{ v1.Layer }

func (unknownSize) Size() (int64, error) { return -1, nil }
