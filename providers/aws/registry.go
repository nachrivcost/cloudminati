package aws

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// ecrHost is a private ECR registry: <account>.dkr.ecr[-fips].<region>.amazonaws.com[.cn].
var ecrHost = regexp.MustCompile(`^(\d{12})\.dkr\.ecr(?:-fips)?\.([a-z0-9-]+)\.amazonaws\.com(?:\.cn)?$`)

// RegistryOwner implements provider.Registries.
func (p *Provider) RegistryOwner(host, _ string) (string, bool) {
	m := ecrHost.FindStringSubmatch(host)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// RegistryAccess implements provider.Registries with ecr:GetAuthorizationToken in the
// registry's region, through the account role.
func (p *Provider) RegistryAccess(ctx context.Context, a provider.Account, host string) (provider.RegistryAccess, error) {
	m := ecrHost.FindStringSubmatch(host)
	if m == nil {
		return provider.RegistryAccess{}, errors.New("not an ECR registry: " + host)
	}
	cfg, err := p.accountConfig(ctx, a, m[2])
	if err != nil {
		return provider.RegistryAccess{}, err
	}
	out, err := ecr.NewFromConfig(cfg).GetAuthorizationToken(ctx, &ecr.GetAuthorizationTokenInput{})
	if err != nil {
		return provider.RegistryAccess{}, wrap("GetAuthorizationToken", err)
	}
	if len(out.AuthorizationData) == 0 {
		return provider.RegistryAccess{}, errors.New("GetAuthorizationToken returned no token")
	}
	// The token is base64 of "AWS:<password>".
	raw, err := base64.StdEncoding.DecodeString(aws.ToString(out.AuthorizationData[0].AuthorizationToken))
	if err != nil {
		return provider.RegistryAccess{}, err
	}
	user, pass, ok := strings.Cut(string(raw), ":")
	if !ok {
		return provider.RegistryAccess{}, errors.New("malformed ECR token")
	}
	return provider.RegistryAccess{AccountExternalID: m[1], Username: user, Password: []byte(pass)}, nil
}
