package scanner

import (
	"context"
	"fmt"
	"net/http"
	"runtime/debug"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"

	"github.com/nachrivcost/cloudminati/internal/imagescan"
	"github.com/nachrivcost/cloudminati/internal/registries"
)

// configVersion changes when the cataloger selection or the mapping changes.
const configVersion = "cm2"

// catalog is what a scan finds.
type catalog imagescan.Result

// engine reads images; tests replace it.
type engine interface {
	// Resolve finds the image for the platform without downloading layers.
	Resolve(ctx context.Context, ref Ref, platform string, auth registries.Auth) (resolved, error)
	// Catalog downloads and inventories a resolved image; ref is resolved.Ref.
	Catalog(ctx context.Context, ref Ref, platform string, auth registries.Auth) (catalog, error)
}

// resolved is one image of a reference: of an index, the one for a platform.
type resolved struct {
	// Ref names the image itself, so that what is measured is what is downloaded.
	Ref Ref
	// Size is the compressed size.
	Size int64
	// Platform is the image's own: a single-platform digest keeps it (an arm64-only image, for one).
	Platform string
}

// syftEngine downloads with go-containerregistry through a transport that refuses internal
// addresses, then catalogs the image from an OCI layout on disk.
type syftEngine struct {
	transport http.RoundTripper
	// maxUncompressed bounds the extracted size of the layers, against decompression bombs.
	maxUncompressed int64
	// memory bounds the process that reads the image.
	memory int64
	// allowHTTP lets registries without TLS be used.
	allowHTTP bool
}

func (e syftEngine) image(ctx context.Context, ref Ref, platform string, auth registries.Auth) (v1.Image, error) {
	r, err := name.ParseReference(ref.String())
	if err != nil {
		return nil, err
	}
	p, err := v1.ParsePlatform(platform)
	if err != nil {
		return nil, err
	}
	tr := e.transport
	if !e.allowHTTP {
		tr = imagescan.HTTPSOnly(tr, "set CLOUDMINATI_SCANNER_ALLOW_HTTP to use it over HTTP")
	}
	opts := []remote.Option{remote.WithContext(ctx), remote.WithPlatform(*p)}
	if !auth.Anonymous() {
		opts = append(opts, remote.WithAuth(&authn.Basic{Username: auth.Username, Password: auth.Password}))
	}
	opts = append(opts, remote.WithTransport(tr))
	return remote.Image(r, opts...)
}

func (e syftEngine) Resolve(ctx context.Context, ref Ref, platform string, auth registries.Auth) (resolved, error) {
	img, err := e.image(ctx, ref, platform, auth)
	if err != nil {
		return resolved{}, err
	}
	m, err := img.Manifest()
	if err != nil {
		return resolved{}, err
	}
	out := resolved{Ref: ref, Platform: platform}
	if out.Size, err = imagescan.CompressedSize(m); err != nil {
		return resolved{}, err
	}
	d, err := img.Digest()
	if err != nil {
		return resolved{}, err
	}
	out.Ref.Digest = d.String()
	cfg, err := imagescan.ConfigFile(img)
	if err != nil {
		return resolved{}, err
	}
	if cp := cfg.Platform(); cp != nil && cp.OS != "" && cp.Architecture != "" {
		out.Platform = cp.String()
	}
	return out, nil
}

func (e syftEngine) Catalog(ctx context.Context, ref Ref, platform string, auth registries.Auth) (catalog, error) {
	img, err := e.image(ctx, ref, platform, auth)
	if err != nil {
		return catalog{}, err
	}
	r, err := imagescan.Catalog(ctx, img, platform, imagescan.Limits{MaxUncompressed: e.maxUncompressed, Memory: e.memory})
	return catalog(r), err
}

// Version is recorded in images.scanner_version.
func Version() string {
	v := "unknown"
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, d := range bi.Deps {
			if d.Path == "github.com/anchore/syft" {
				v = d.Version
			}
		}
	}
	return fmt.Sprintf("syft %s %s", v, configVersion)
}
