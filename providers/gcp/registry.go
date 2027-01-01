package gcp

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// arHost is Artifact Registry (<location>-docker.pkg.dev) or a gcr.io host it serves (https://docs.cloud.google.com/artifact-registry/docs/transition/auto-migrate-gcr-ar).
var arHost = regexp.MustCompile(`^([a-z0-9-]+-docker\.pkg\.dev|([a-z]+\.)?gcr\.io)$`)

// RegistryOwner implements provider.Registries: the project is the first path segment.
func (p *Provider) RegistryOwner(host, repository string) (string, bool) {
	if !arHost.MatchString(host) {
		return "", false
	}
	project, _, _ := strings.Cut(repository, "/")
	return project, project != ""
}

// RegistryAccess implements provider.Registries with an access token of the connection; the
// principal needs artifactregistry.repositories.downloadArtifacts.
func (p *Provider) RegistryAccess(ctx context.Context, a provider.Account, host string) (provider.RegistryAccess, error) {
	if !arHost.MatchString(host) {
		return provider.RegistryAccess{}, errors.New("not an Artifact Registry host: " + host)
	}
	ts, err := p.tokenSource(ctx, a)
	if err != nil {
		return provider.RegistryAccess{}, err
	}
	tok, err := ts.Token()
	if err != nil {
		return provider.RegistryAccess{}, err
	}
	return provider.RegistryAccess{AccountExternalID: a.ExternalID, Username: "oauth2accesstoken", Password: []byte(tok.AccessToken)}, nil
}
