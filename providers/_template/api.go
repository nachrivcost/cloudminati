package template

import (
	"context"
	"errors"
	"fmt"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// API is the part of the cloud SDK the provider uses; tests replace it with a fake.
// TODO: replace these calls with the ones of the real SDK, or call the SDK clients directly.
type API interface {
	WhoAmI(ctx context.Context) (string, error)
	Regions(ctx context.Context, account provider.Account) ([]string, error)
	Machines(ctx context.Context, account provider.Account, region string) ([]Machine, error)
}

// Machine is what the API returns for one machine. TODO: use the SDK type instead.
type Machine struct {
	ID, Name, State, Size, PrivateIP string
	Labels                           map[string]string
}

// errThrottled and errDenied stand for the SDK's rate limit and permission errors.
var (
	errThrottled = errors.New("rate limit exceeded")
	errDenied    = errors.New("permission denied")
)

// client builds the SDK client from the account's connection (account.Params and account.Credential).
func (p *Provider) client(provider.Account) (API, error) {
	if p.cfg.api != nil {
		return p.cfg.api, nil
	}
	return nil, errors.New("TODO: build the SDK client from account.Params and account.Credential")
}

// wrap marks rate limiting with provider.ErrThrottled, so the core retries with backoff, and
// rejected credentials or permissions with provider.ErrNoAccess. TODO: match the SDK's errors.
func wrap(op string, err error) error {
	switch {
	case errors.Is(err, errThrottled):
		return fmt.Errorf("%s: %w: %w", op, provider.ErrThrottled, err)
	case errors.Is(err, errDenied):
		return fmt.Errorf("%s: %w: %w", op, provider.ErrNoAccess, err)
	}
	return fmt.Errorf("%s: %w", op, err)
}
