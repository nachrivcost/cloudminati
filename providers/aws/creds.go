package aws

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// sessionName identifies the instance in the CloudTrail logs of each account (RoleSessionName, 2–64 chars).
const sessionName = "cloudminati"

// defaultRegion signs STS calls when the environment sets no region.
const defaultRegion = "us-east-1"

// credsCache keeps one cached AssumeRole provider per account, only in memory.
type credsCache struct {
	mu sync.Mutex
	m  map[string]aws.CredentialsProvider
}

func cacheKey(a provider.Account) string {
	h := sha256.New()
	for _, v := range []string{a.Params[connections.ParamCredentialMode], a.Params[connections.ParamRoleARN], a.Params[connections.ParamExternalID]} {
		h.Write([]byte(v))
		h.Write([]byte{0})
	}
	h.Write(a.Credential)
	return hex.EncodeToString(h.Sum(nil))
}

// baseConfig is the hub identity: the SDK default chain (ambient) or the connection's access key.
func (p *Provider) baseConfig(ctx context.Context, a provider.Account) (aws.Config, error) {
	opts := []func(*awsconfig.LoadOptions) error{}
	switch mode := a.Params[connections.ParamCredentialMode]; mode {
	case connections.ModeAmbient:
	case connections.ModeAccessKey:
		var k connections.AccessKey
		if err := json.Unmarshal(a.Credential, &k); err != nil {
			return aws.Config{}, errors.New("invalid access key credential")
		}
		opts = append(opts, awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(k.AccessKeyID, k.SecretAccessKey, "")))
	default:
		return aws.Config{}, fmt.Errorf("unsupported credential mode %q", mode)
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return aws.Config{}, err
	}
	if cfg.Region == "" {
		cfg.Region = defaultRegion
	}
	if p.cfg.Endpoint != "" {
		cfg.BaseEndpoint = &p.cfg.Endpoint
	}
	return cfg, nil
}

// accountConfig returns an SDK config that acts in the account through its read-only role.
func (p *Provider) accountConfig(ctx context.Context, a provider.Account, region string) (aws.Config, error) {
	role := a.Params[connections.ParamRoleARN]
	if role == "" {
		return aws.Config{}, errors.New("account has no role ARN")
	}
	base, err := p.baseConfig(ctx, a)
	if err != nil {
		return aws.Config{}, err
	}
	key := cacheKey(a)
	p.creds.mu.Lock()
	cp, ok := p.creds.m[key]
	if !ok {
		ext := a.Params[connections.ParamExternalID]
		cp = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(sts.NewFromConfig(base), role, func(o *stscreds.AssumeRoleOptions) {
			o.RoleSessionName = sessionName
			if ext != "" {
				o.ExternalID = &ext
			}
		}))
		p.creds.m[key] = cp
	}
	p.creds.mu.Unlock()
	cfg := base.Copy()
	cfg.Credentials = cp
	if region != "" && region != provider.Global {
		cfg.Region = region
	}
	return cfg, nil
}

// HubIdentity returns the ARN of the hub principal of a connection, for the role trust policy.
func (p *Provider) HubIdentity(ctx context.Context, a provider.Account) (string, error) {
	base, err := p.baseConfig(ctx, a)
	if err != nil {
		return "", err
	}
	out, err := sts.NewFromConfig(base).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.Arn), nil
}
