// Package auth implements local users, password login and database sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/store"
)

// Roles, from most to least access.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// Session lifetime.
const (
	IdleTimeout = 12 * time.Hour
	MaxAge      = 7 * 24 * time.Hour
	// touchEvery limits last_seen_at writes to one per session and interval.
	touchEvery = time.Minute
)

// Lockout: after lockAfter consecutive failures, each further one doubles the lock, up to maxLock.
const (
	lockAfter = 5
	maxLock   = 30 * time.Minute
)

// Errors returned by the Service; the API maps them to HTTP statuses.
var (
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrWrongPassword      = errors.New("the current password is not correct")
	ErrLocked             = errors.New("too many failed attempts, try again later")
	ErrUnauthenticated    = errors.New("not authenticated")
	ErrNotFound           = errors.New("user not found")
	ErrConflict           = errors.New("conflict")
	ErrInvalid            = errors.New("invalid")
	ErrSetupDone          = errors.New("the instance already has users")
	ErrBadSetupToken      = errors.New("invalid setup token")
)

// Service manages users and sessions.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	now  func() time.Time
	// dummyHash keeps the cost of a login for an unknown email equal to a real one.
	dummyHash string
}

// New returns a Service.
func New(pool *pgxpool.Pool) (*Service, error) {
	h, err := HashPassword(rand.Text())
	if err != nil {
		return nil, err
	}
	return &Service{pool: pool, q: store.New(pool), now: time.Now, dummyHash: h}, nil
}

func newToken() string { return rand.Text() + rand.Text() }

func hashToken(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

// CSRFToken derives the anti-CSRF token of a session; it is not stored.
func CSRFToken(sessionToken string) string {
	h := sha256.Sum256([]byte("csrf:" + sessionToken))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func normalizeEmail(e string) (string, error) {
	e = strings.ToLower(strings.TrimSpace(e))
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e {
		return "", fmt.Errorf("%w: invalid email %q", ErrInvalid, e)
	}
	return e, nil
}

// Bootstrap prepares the first administrator when there are no users: from the configured email
// and password if given, otherwise with a one-time setup token written to the log.
func (s *Service) Bootstrap(ctx context.Context, email, password string, log *slog.Logger) error {
	n, err := s.q.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	if email != "" || password != "" {
		if email == "" || password == "" {
			return errors.New("bootstrap admin needs both email and password")
		}
		u, err := s.CreateUser(ctx, NewUser{Email: email, Role: RoleAdmin, Password: password})
		if errors.Is(err, ErrConflict) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("create bootstrap admin: %w", err)
		}
		log.Info("created the first administrator", "email", u.Email)
		return nil
	}
	token := rand.Text()
	if err := s.q.AddSetupToken(ctx, hashToken(token)); err != nil {
		return err
	}
	log.Warn("no users yet: open the web UI and create the first administrator with this one-time setup token",
		"setup_token", token)
	return nil
}

// Setup creates the first administrator with the token from Bootstrap.
func (s *Service) Setup(ctx context.Context, token string, in NewUser) (store.User, error) {
	var u store.User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Serializes concurrent setups.
		if _, err := tx.Exec(ctx, "LOCK TABLE users IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		if n, err := q.CountUsers(ctx); err != nil || n > 0 {
			return errors.Join(err, ErrSetupDone)
		}
		n, err := q.ConsumeSetupToken(ctx, hashToken(token))
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrBadSetupToken
		}
		in.Role = RoleAdmin
		u, err = createUser(ctx, q, in)
		return err
	})
	return u, err
}

// NeedsSetup reports whether the instance has no users yet.
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	n, err := s.q.CountUsers(ctx)
	return n == 0, err
}

// NewUser is the input of CreateUser.
type NewUser struct {
	Email       string
	DisplayName string
	Role        string
	Password    string
}

// CreateUser adds a local user.
func (s *Service) CreateUser(ctx context.Context, in NewUser) (store.User, error) {
	return createUser(ctx, s.q, in)
}

func createUser(ctx context.Context, q *store.Queries, in NewUser) (store.User, error) {
	email, err := normalizeEmail(in.Email)
	if err != nil {
		return store.User{}, err
	}
	if in.Role != RoleAdmin && in.Role != RoleUser {
		return store.User{}, fmt.Errorf("%w: role must be admin or user", ErrInvalid)
	}
	if err := CheckPassword(in.Password); err != nil {
		return store.User{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	hash, err := HashPassword(in.Password)
	if err != nil {
		return store.User{}, err
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{
		Email: email, DisplayName: strings.TrimSpace(in.DisplayName), Role: in.Role, AuthSource: "local", PasswordHash: &hash,
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return u, fmt.Errorf("%w: a user with email %s already exists", ErrConflict, email)
	}
	return u, err
}

// Login checks the credentials and opens a session. It returns the session token for the cookie.
func (s *Service) Login(ctx context.Context, email, password string) (string, store.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	u, err := s.q.GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		_, _ = VerifyPassword(s.dummyHash, password[:min(len(password), MaxPasswordLen)])
		return "", store.User{}, ErrInvalidCredentials
	}
	if err != nil {
		return "", store.User{}, err
	}
	// Locked or not, the answer takes the work of one hash: timing does not tell which accounts exist.
	hash := s.dummyHash
	if u.PasswordHash != nil && len(password) <= MaxPasswordLen {
		hash = *u.PasswordHash
	}
	locked := s.reserveAttempt(ctx, u.ID)
	if locked != nil && !errors.Is(locked, ErrLocked) {
		return "", store.User{}, locked
	}
	ok, err := VerifyPassword(hash, password[:min(len(password), MaxPasswordLen)])
	switch {
	case err != nil:
		return "", store.User{}, err
	case locked != nil:
		return "", store.User{}, locked
	case !ok || hash == s.dummyHash || u.Disabled:
		return "", store.User{}, ErrInvalidCredentials
	}
	var token string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// The password may have been reset while it was being checked.
		n, err := q.RecordLoginSuccess(ctx, store.RecordLoginSuccessParams{ID: u.ID, CheckedHash: hash})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrInvalidCredentials
		}
		token, err = s.openSession(ctx, q, u.ID)
		return err
	})
	if err != nil {
		return "", store.User{}, err
	}
	return token, u, nil
}

func (s *Service) openSession(ctx context.Context, q *store.Queries, userID int64) (string, error) {
	token := newToken()
	err := q.CreateSession(ctx, store.CreateSessionParams{TokenHash: hashToken(token), UserID: userID, ExpiresAt: s.now().Add(MaxAge)})
	return token, err
}

// reserveAttempt counts a password attempt before checking it; ErrLocked means it must not succeed.
func (s *Service) reserveAttempt(ctx context.Context, userID int64) error {
	_, err := s.q.ReserveLoginAttempt(ctx, store.ReserveLoginAttemptParams{
		ID: userID, Now: s.now(), LockAfter: lockAfter, MaxLockSeconds: int32(maxLock / time.Second),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLocked
	}
	return err
}

// Authenticate returns the user of a valid session.
func (s *Service) Authenticate(ctx context.Context, token string) (store.User, error) {
	if token == "" {
		return store.User{}, ErrUnauthenticated
	}
	row, err := s.q.GetSession(ctx, hashToken(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, ErrUnauthenticated
	}
	if err != nil {
		return store.User{}, err
	}
	now := s.now()
	if now.After(row.ExpiresAt) || now.Sub(row.LastSeenAt) > IdleTimeout || row.User.Disabled {
		_ = s.q.DeleteSession(ctx, row.TokenHash)
		return store.User{}, ErrUnauthenticated
	}
	if now.Sub(row.LastSeenAt) > touchEvery {
		if err := s.q.TouchSession(ctx, row.TokenHash); err != nil {
			return store.User{}, err
		}
	}
	return row.User, nil
}

// Logout ends a session.
func (s *Service) Logout(ctx context.Context, token string) error {
	return s.q.DeleteSession(ctx, hashToken(token))
}

// RevokeSessions ends every session of a user at once and revokes their API tokens.
func (s *Service) RevokeSessions(ctx context.Context, userID int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return revokeAccess(ctx, s.q.WithTx(tx), userID) })
}

func revokeAccess(ctx context.Context, q *store.Queries, userID int64) error {
	if _, err := q.LockUser(ctx, userID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err := q.DeleteUserSessions(ctx, userID); err != nil {
		return err
	}
	return q.DeleteUserAPITokens(ctx, userID)
}

// CleanSessions deletes expired and idle sessions.
func (s *Service) CleanSessions(ctx context.Context) (int64, error) {
	return s.q.DeleteExpiredSessions(ctx, s.now().Add(-IdleTimeout))
}

// requireSession fails when the session of the request was closed meanwhile; the user row must be locked.
func requireSession(ctx context.Context, q *store.Queries, userID int64, sessionToken string) error {
	ok, err := q.SessionExists(ctx, store.SessionExistsParams{TokenHash: hashToken(sessionToken), UserID: userID})
	if err == nil && !ok {
		err = ErrUnauthenticated
	}
	return err
}

// ListUsers returns every user by email.
func (s *Service) ListUsers(ctx context.Context) ([]store.User, error) {
	return s.q.ListUsers(ctx)
}

// GetUser returns a user.
func (s *Service) GetUser(ctx context.Context, id int64) (store.User, error) {
	u, err := s.q.GetUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// UserUpdate changes a user; nil fields are kept.
type UserUpdate struct {
	DisplayName *string
	Role        *string
	Disabled    *bool
	Password    *string
}

// UpdateUser applies the update. Disabling a user or changing its password revokes its sessions and API tokens;
// the last enabled administrator cannot be demoted or disabled.
func (s *Service) UpdateUser(ctx context.Context, id int64, up UserUpdate) (store.User, error) {
	var out store.User
	var hash string
	if up.Password != nil {
		if err := CheckPassword(*up.Password); err != nil {
			return out, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		// Before the lock, which every sign-in waits for.
		var err error
		if hash, err = HashPassword(*up.Password); err != nil {
			return out, err
		}
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := tx.Exec(ctx, "LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		u, err := q.GetUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		next := store.UpdateUserParams{ID: id, DisplayName: u.DisplayName, Role: u.Role, Disabled: u.Disabled}
		if up.DisplayName != nil {
			next.DisplayName = strings.TrimSpace(*up.DisplayName)
		}
		if up.Role != nil {
			if *up.Role != RoleAdmin && *up.Role != RoleUser {
				return fmt.Errorf("%w: role must be admin or user", ErrInvalid)
			}
			next.Role = *up.Role
		}
		if up.Disabled != nil {
			next.Disabled = *up.Disabled
		}
		wasAdmin := u.Role == RoleAdmin && !u.Disabled
		isAdmin := next.Role == RoleAdmin && !next.Disabled
		if wasAdmin && !isAdmin {
			n, err := q.CountActiveAdmins(ctx)
			if err != nil {
				return err
			}
			if n <= 1 {
				return fmt.Errorf("%w: the instance needs at least one enabled administrator", ErrConflict)
			}
		}
		if out, err = q.UpdateUser(ctx, next); err != nil {
			return err
		}
		revoke := next.Disabled && !u.Disabled
		if up.Password != nil {
			if u.AuthSource != "local" {
				return fmt.Errorf("%w: users who sign in with SSO have no password", ErrInvalid)
			}
			if err := q.SetPassword(ctx, store.SetPasswordParams{ID: id, PasswordHash: &hash}); err != nil {
				return err
			}
			revoke = true
		}
		if revoke {
			return revokeAccess(ctx, q, id)
		}
		return nil
	})
	return out, err
}

// ChangePassword changes the password of a user who knows the current one, closing their other sessions
// and revoking their API tokens. Wrong attempts count towards the lock of the sign-in.
func (s *Service) ChangePassword(ctx context.Context, u store.User, current, next, keepToken string) error {
	if u.PasswordHash == nil {
		return ErrWrongPassword
	}
	if err := CheckPassword(next); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := s.reserveAttempt(ctx, u.ID); err != nil {
		return err
	}
	ok, err := VerifyPassword(*u.PasswordHash, current)
	if err != nil {
		return err
	}
	if !ok {
		return ErrWrongPassword
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.ReplacePassword(ctx, store.ReplacePasswordParams{ID: u.ID, PasswordHash: &hash, OldHash: *u.PasswordHash})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrWrongPassword
		}
		if err := requireSession(ctx, q, u.ID, keepToken); err != nil {
			return err
		}
		if err := q.DeleteUserAPITokens(ctx, u.ID); err != nil {
			return err
		}
		return q.DeleteOtherSessions(ctx, store.DeleteOtherSessionsParams{UserID: u.ID, KeepTokenHash: hashToken(keepToken)})
	})
}
