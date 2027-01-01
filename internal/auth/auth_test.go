package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/dbtest"
)

const pw = "correct horse battery"

func newService(t *testing.T) *Service {
	t.Helper()
	s, err := New(dbtest.Pool(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPasswordHash(t *testing.T) {
	h, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Errorf("hash format: %s", h)
	}
	if ok, _ := VerifyPassword(h, pw); !ok {
		t.Error("the right password does not verify")
	}
	if ok, _ := VerifyPassword(h, pw+"x"); ok {
		t.Error("a wrong password verifies")
	}
	if h2, _ := HashPassword(pw); h2 == h {
		t.Error("two hashes of the same password are equal: salt missing")
	}
	if CheckPassword("short") == nil {
		t.Error("short password accepted")
	}
}

func TestLoginAndSession(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if _, err := s.CreateUser(ctx, NewUser{Email: "Ana@Example.com", Role: RoleUser, Password: pw}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Login(ctx, "ana@example.com", "wrong password!"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong password: %v", err)
	}
	if _, _, err := s.Login(ctx, "nobody@example.com", pw); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("unknown email: %v", err)
	}
	token, u, err := s.Login(ctx, " ANA@example.com ", pw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "ana@example.com" || u.FailedLogins != 1 {
		t.Errorf("user = %s, failed logins before success = %d", u.Email, u.FailedLogins)
	}
	got, err := s.Authenticate(ctx, token)
	if err != nil || got.ID != u.ID {
		t.Fatalf("authenticate: %v", err)
	}
	if _, err := s.Authenticate(ctx, token+"x"); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("forged token: %v", err)
	}

	// Idle timeout.
	s.now = func() time.Time { return time.Now().Add(IdleTimeout + time.Minute) }
	if _, err := s.Authenticate(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("idle session still valid: %v", err)
	}
}

func TestProgressiveLockout(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if _, err := s.CreateUser(ctx, NewUser{Email: "ana@example.com", Role: RoleUser, Password: pw}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.now = func() time.Time { return now }
	for range lockAfter {
		if _, _, err := s.Login(ctx, "ana@example.com", "wrong password!"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Login(ctx, "ana@example.com", pw); !errors.Is(err, ErrLocked) {
		t.Fatalf("right password while locked: %v", err)
	}
	now = now.Add(61 * time.Second)
	if _, _, err := s.Login(ctx, "ana@example.com", "wrong password!"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal(err)
	}
	// The sixth failure locks for two minutes.
	now = now.Add(61 * time.Second)
	if _, _, err := s.Login(ctx, "ana@example.com", pw); !errors.Is(err, ErrLocked) {
		t.Fatalf("lock did not grow: %v", err)
	}
	now = now.Add(60 * time.Second)
	if _, _, err := s.Login(ctx, "ana@example.com", pw); err != nil {
		t.Fatalf("after the lock: %v", err)
	}
}

func TestDisableRevokesSessions(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if _, err := s.CreateUser(ctx, NewUser{Email: "admin@example.com", Role: RoleAdmin, Password: pw}); err != nil {
		t.Fatal(err)
	}
	u, _ := s.CreateUser(ctx, NewUser{Email: "ana@example.com", Role: RoleUser, Password: pw})
	token, _, _ := s.Login(ctx, "ana@example.com", pw)

	yes := true
	if _, err := s.UpdateUser(ctx, u.ID, UserUpdate{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("session of a disabled user: %v", err)
	}
	if _, _, err := s.Login(ctx, "ana@example.com", pw); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("login of a disabled user: %v", err)
	}
}

func TestLastAdminIsKept(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	admin, _ := s.CreateUser(ctx, NewUser{Email: "admin@example.com", Role: RoleAdmin, Password: pw})
	role := RoleUser
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Role: &role}); !errors.Is(err, ErrConflict) {
		t.Errorf("demote last admin: %v", err)
	}
	yes := true
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Disabled: &yes}); !errors.Is(err, ErrConflict) {
		t.Errorf("disable last admin: %v", err)
	}
	if _, err := s.CreateUser(ctx, NewUser{Email: "admin2@example.com", Role: RoleAdmin, Password: pw}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateUser(ctx, admin.ID, UserUpdate{Role: &role}); err != nil {
		t.Errorf("demote with another admin: %v", err)
	}
}

func TestBootstrapWithToken(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	var logs bytes.Buffer
	if err := s.Bootstrap(ctx, "", "", slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`setup_token=(\S+)`).FindStringSubmatch(logs.String())
	if m == nil {
		t.Fatalf("no setup token in the logs: %s", logs.String())
	}
	// A second web replica logs its own token; the first one still works.
	logs.Reset()
	if err := s.Bootstrap(ctx, "", "", slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "setup_token=") || strings.Contains(logs.String(), m[1]) {
		t.Fatalf("second replica token: %s", logs.String())
	}
	if _, err := s.Setup(ctx, "wrong", NewUser{Email: "admin@example.com", Password: pw}); !errors.Is(err, ErrBadSetupToken) {
		t.Errorf("wrong token: %v", err)
	}
	u, err := s.Setup(ctx, m[1], NewUser{Email: "admin@example.com", Password: pw})
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != RoleAdmin {
		t.Errorf("setup user role = %s", u.Role)
	}
	if _, err := s.Setup(ctx, m[1], NewUser{Email: "other@example.com", Password: pw}); !errors.Is(err, ErrSetupDone) {
		t.Errorf("second setup: %v", err)
	}
}

func TestBootstrapFromConfig(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	log := slog.New(slog.DiscardHandler)
	if err := s.Bootstrap(ctx, "admin@example.com", pw, log); err != nil {
		t.Fatal(err)
	}
	// Restarting with the same settings is a no-op.
	if err := s.Bootstrap(ctx, "admin@example.com", "another password", log); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Login(ctx, "admin@example.com", pw); err != nil {
		t.Fatal(err)
	}
	if err := newService(t).Bootstrap(ctx, "admin@example.com", "", log); err == nil {
		t.Error("email without password accepted")
	}
}

func TestChangePasswordKeepsCurrentSession(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if _, err := s.CreateUser(ctx, NewUser{Email: "ana@example.com", Role: RoleUser, Password: pw}); err != nil {
		t.Fatal(err)
	}
	current, u, _ := s.Login(ctx, "ana@example.com", pw)
	other, _, _ := s.Login(ctx, "ana@example.com", pw)
	if err := s.ChangePassword(ctx, u, "wrong password!", "a new long password", current); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong current password: %v", err)
	}
	if err := s.ChangePassword(ctx, u, pw, "a new long password", current); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, current); err != nil {
		t.Errorf("current session closed: %v", err)
	}
	if _, err := s.Authenticate(ctx, other); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("other session still open: %v", err)
	}
}

// TestParallelGuessesAreLocked: attempts sent at once cannot outrun the lock.
func TestParallelGuessesAreLocked(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if _, err := s.CreateUser(ctx, NewUser{Email: "ana@example.com", Role: RoleUser, Password: pw}); err != nil {
		t.Fatal(err)
	}
	var checked atomic.Int32
	var wg sync.WaitGroup
	for range 4 * lockAfter {
		wg.Go(func() {
			if _, _, err := s.Login(ctx, "ana@example.com", "wrong password!"); errors.Is(err, ErrInvalidCredentials) {
				checked.Add(1)
			}
		})
	}
	wg.Wait()
	if n := checked.Load(); n > lockAfter {
		t.Errorf("%d guesses were checked, want at most %d", n, lockAfter)
	}
}

func TestChangePasswordCountsFailures(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if _, err := s.CreateUser(ctx, NewUser{Email: "ana@example.com", Role: RoleUser, Password: pw}); err != nil {
		t.Fatal(err)
	}
	token, u, _ := s.Login(ctx, "ana@example.com", pw)
	for range lockAfter {
		if err := s.ChangePassword(ctx, u, "wrong password!", "a new long password", token); !errors.Is(err, ErrWrongPassword) {
			t.Fatal(err)
		}
	}
	if err := s.ChangePassword(ctx, u, pw, "a new long password", token); !errors.Is(err, ErrLocked) {
		t.Errorf("after %d failures: %v, want locked", lockAfter, err)
	}
}

// TestRevokingAccessCoversAPITokens: closing a user's access leaves no MCP token behind.
func TestRevokingAccessCoversAPITokens(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	u, err := s.CreateUser(ctx, NewUser{Email: "ana@example.com", Role: RoleUser, Password: pw})
	if err != nil {
		t.Fatal(err)
	}
	next := "a new long password"
	current, session := pw, ""
	for name, revoke := range map[string]func() error{
		"sign out everywhere": func() error { return s.RevokeSessions(ctx, u.ID) },
		"password reset":      func() error { _, err := s.UpdateUser(ctx, u.ID, UserUpdate{Password: &next}); return err },
		"password change": func() error {
			u, err := s.GetUser(ctx, u.ID)
			if err != nil {
				return err
			}
			return s.ChangePassword(ctx, u, next, next, session)
		},
	} {
		if name == "password change" {
			if _, err := s.UpdateUser(ctx, u.ID, UserUpdate{Password: &next}); err != nil {
				t.Fatal(err)
			}
			current = next
		}
		if _, _, err := s.Login(ctx, u.Email, current); err != nil {
			current = next
		}
		if session, _, err = s.Login(ctx, u.Email, current); err != nil {
			t.Fatal(err)
		}
		_, secret, err := s.CreateAPIToken(ctx, u.ID, session, "laptop", 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := revoke(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, _, err := s.AuthenticateAPIToken(ctx, secret); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s: the token still works: %v", name, err)
		}
	}
}

// TestRevokingAccessWinsRaces: a sign-in or a token in flight while an administrator closes the
// access never outlives it.
func TestRevokingAccessWinsRaces(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	u, err := s.CreateUser(ctx, NewUser{Email: "ana@example.com", Role: RoleUser, Password: pw})
	if err != nil {
		t.Fatal(err)
	}
	old := pw
	for i := range 5 {
		next := fmt.Sprintf("a new long password %d", i)
		session, _, err := s.Login(ctx, u.Email, old)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		tokens, secrets := make([]string, 3), make([]string, 3)
		for j := range tokens {
			wg.Go(func() { tokens[j], _, _ = s.Login(ctx, u.Email, old) })
			wg.Go(func() { _, secrets[j], _ = s.CreateAPIToken(ctx, u.ID, session, fmt.Sprintf("t%d", j), 0) })
		}
		wg.Go(func() {
			if _, err := s.UpdateUser(ctx, u.ID, UserUpdate{Password: &next}); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		for _, tok := range append(tokens, session) {
			if tok == "" {
				continue
			}
			if _, err := s.Authenticate(ctx, tok); !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("round %d: a session with the old password survives the reset: %v", i, err)
			}
		}
		for _, sec := range secrets {
			if sec == "" {
				continue
			}
			if _, _, err := s.AuthenticateAPIToken(ctx, sec); !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("round %d: a token survives the reset: %v", i, err)
			}
		}
		old = next
	}
	if _, _, err := s.CreateAPIToken(ctx, u.ID, "gone", "x", 0); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("token without a live session: %v", err)
	}
}

// TestIdPClient: the issuer an administrator types cannot reach another host nor show its answer.
func TestIdPClient(t *testing.T) {
	ctx := context.Background()
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("internal-secret"))
	}))
	defer inner.Close()
	hop := httptest.NewServer(http.RedirectHandler(inner.URL+"/admin", http.StatusFound))
	defer hop.Close()
	o := NewOIDC(newService(t), nil)
	if err := o.Discover(ctx, inner.URL); !errors.Is(err, ErrOIDCUnavailable) || strings.Contains(err.Error(), "internal-secret") {
		t.Errorf("failed discovery: %v", err)
	}
	if err := o.Discover(ctx, hop.URL); err == nil || !strings.Contains(err.Error(), "another address") {
		t.Errorf("redirect to another host: %v", err)
	}
}
