package api

import (
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func TestIPLimiter(t *testing.T) {
	now := time.Unix(0, 0)
	l := newIPLimiter(6*time.Second, 2)
	l.now = func() time.Time { return now }
	a := netip.MustParseAddr("198.51.100.1")
	for i := range 2 {
		if ok, _ := l.allow(a); !ok {
			t.Fatalf("attempt %d should pass", i+1)
		}
	}
	ok, wait := l.allow(a)
	if ok || wait != 6*time.Second {
		t.Fatalf("third attempt: ok=%v wait=%v, want blocked for 6s", ok, wait)
	}
	if ok, _ := l.allow(netip.MustParseAddr("198.51.100.2")); !ok {
		t.Error("another address has its own budget")
	}
	now = now.Add(6 * time.Second)
	if ok, _ := l.allow(a); !ok {
		t.Error("a rejected attempt must not use tokens, so one refills in 6s")
	}

	v6a, v6b := netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::ffff:2")
	l.allow(v6a)
	l.allow(v6a)
	if ok, _ := l.allow(v6b); ok {
		t.Error("addresses of the same IPv6 /64 share the budget")
	}

	now = now.Add(limiterIdle + 2*time.Minute)
	l.allow(a)
	if len(l.entries) != 1 {
		t.Errorf("idle entries should be swept, %d left", len(l.entries))
	}
}

func TestLoginRateLimit(t *testing.T) {
	ta := newTestAPI(t)
	now := time.Now()
	ta.api.passwords.now = func() time.Time { return now }
	c := ta.anonymous(t)
	for i := range passwordBurst {
		email := "user@example.com"
		if i%2 == 1 {
			email = "nobody@example.com"
		}
		if code := c.do("POST", "/api/auth/login", map[string]string{"email": email, "password": "wrong password!"}, nil); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d, want 401", i+1, code)
		}
	}
	req, _ := http.NewRequest("POST", ta.srv.URL+"/api/auth/login", nil)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("over the limit: %d, Retry-After %q; want 429 with Retry-After", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if code := c.do("POST", "/api/auth/setup", map[string]string{}, nil); code != http.StatusTooManyRequests {
		t.Errorf("setup shares the password budget: %d, want 429", code)
	}
	if code := c.do("GET", "/api/auth/status", nil, nil); code != http.StatusOK {
		t.Errorf("other public routes are not limited: %d", code)
	}
}

// TestLockedAccountLooksUnknown: the lock must not tell which emails have an account.
func TestLockedAccountLooksUnknown(t *testing.T) {
	ta := newTestAPI(t)
	for range 5 {
		_, _, _ = ta.auth.Login(t.Context(), "user@example.com", "wrong password!")
	}
	c := ta.anonymous(t)
	locked, a := c.raw("POST", "/api/auth/login", map[string]string{"email": "user@example.com", "password": testPassword})
	unknown, b := c.raw("POST", "/api/auth/login", map[string]string{"email": "nobody@example.com", "password": testPassword})
	if locked != http.StatusUnauthorized || locked != unknown || a != b {
		t.Errorf("locked: %d %s; unknown: %d %s", locked, a, unknown, b)
	}
}
