package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/store"
)

// Personal API tokens of MCP clients.
const (
	APITokenPrefix        = "cmt_"
	DefaultAPITokenTTL    = 90 * 24 * time.Hour
	MaxAPITokenTTL        = 365 * 24 * time.Hour
	maxAPITokensPerUser   = 20
	maxAPITokenNameLength = 100
	apiTokenTouchEvery    = time.Minute
)

// ErrTokenNotFound means the user has no token with that id.
var ErrTokenNotFound = errors.New("token not found")

// APIToken is a token as its owner sees it; the secret is only returned on creation.
type APIToken struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// CreateAPIToken issues a token for the user signed in with sessionToken and returns it with its secret.
func (s *Service) CreateAPIToken(ctx context.Context, userID int64, sessionToken, name string, ttl time.Duration) (APIToken, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxAPITokenNameLength {
		return APIToken{}, "", fmt.Errorf("%w: the name must have 1 to %d characters", ErrInvalid, maxAPITokenNameLength)
	}
	if ttl == 0 {
		ttl = DefaultAPITokenTTL
	}
	if ttl < 24*time.Hour || ttl > MaxAPITokenTTL {
		return APIToken{}, "", fmt.Errorf("%w: a token lasts from 1 to %d days", ErrInvalid, int(MaxAPITokenTTL.Hours()/24))
	}
	secret := APITokenPrefix + newToken()
	var row store.CreateAPITokenRow
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockUser(ctx, userID); err != nil {
			return err
		}
		if err := requireSession(ctx, q, userID, sessionToken); err != nil {
			return err
		}
		n, err := q.CountAPITokens(ctx, userID)
		if err != nil {
			return err
		}
		if n >= maxAPITokensPerUser {
			return fmt.Errorf("%w: at most %d tokens per user; revoke one first", ErrInvalid, maxAPITokensPerUser)
		}
		row, err = q.CreateAPIToken(ctx, store.CreateAPITokenParams{
			UserID: userID, Name: name, TokenHash: hashToken(secret), ExpiresAt: s.now().Add(ttl),
		})
		return err
	})
	if err != nil {
		return APIToken{}, "", err
	}
	return APIToken{ID: row.ID, Name: row.Name, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, LastUsedAt: row.LastUsedAt}, secret, nil
}

// AuthenticateAPIToken returns the active user that owns a token and when the token expires.
func (s *Service) AuthenticateAPIToken(ctx context.Context, secret string) (store.User, time.Time, error) {
	if !strings.HasPrefix(secret, APITokenPrefix) {
		return store.User{}, time.Time{}, ErrUnauthenticated
	}
	row, err := s.q.GetAPIToken(ctx, hashToken(secret))
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, time.Time{}, ErrUnauthenticated
	}
	if err != nil {
		return store.User{}, time.Time{}, err
	}
	now := s.now()
	if !now.Before(row.ExpiresAt) || row.User.Disabled {
		return store.User{}, time.Time{}, ErrUnauthenticated
	}
	if row.LastUsedAt == nil || now.Sub(*row.LastUsedAt) > apiTokenTouchEvery {
		if err := s.q.TouchAPIToken(ctx, row.ID); err != nil {
			return store.User{}, time.Time{}, err
		}
	}
	return row.User, row.ExpiresAt, nil
}

// ListAPITokens returns the tokens of a user, newest first.
func (s *Service) ListAPITokens(ctx context.Context, userID int64) ([]APIToken, error) {
	rows, err := s.q.ListAPITokens(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]APIToken, 0, len(rows))
	for _, r := range rows {
		out = append(out, APIToken{ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, LastUsedAt: r.LastUsedAt})
	}
	return out, nil
}

// RevokeAPIToken deletes a token of the user.
func (s *Service) RevokeAPIToken(ctx context.Context, userID, id int64) error {
	n, err := s.q.DeleteAPIToken(ctx, store.DeleteAPITokenParams{ID: id, UserID: userID})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrTokenNotFound
	}
	return nil
}

// CleanAPITokens deletes expired tokens.
func (s *Service) CleanAPITokens(ctx context.Context) (int64, error) {
	return s.q.DeleteExpiredAPITokens(ctx)
}
