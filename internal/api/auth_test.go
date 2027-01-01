package api

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// TestRoleMatrix calls every route as anonymous, user and admin and checks who may call it.
func TestRoleMatrix(t *testing.T) {
	ta := newTestAPI(t)
	anon := ta.anonymous(t)
	user := ta.login(t, "user@example.com")
	admin := ta.login(t, "admin@example.com")

	for _, rt := range ta.api.routes() {
		path := "/api" + pathParam.ReplaceAllString(rt.path, "999999")
		var body any
		if rt.method != "GET" && rt.method != "DELETE" {
			body = map[string]any{}
		}
		name := rt.method + " " + rt.path
		if rt.path == "/auth/logout" {
			continue // ends the shared session; covered by TestRevokeCutsAccess
		}

		codeAnon := anon.do(rt.method, path, body, nil)
		codeUser := user.do(rt.method, path, body, nil)
		codeAdmin := admin.do(rt.method, path, body, nil)
		switch rt.access {
		case public:
			if codeAnon == 403 {
				t.Errorf("%s is public but anonymous got %d", name, codeAnon)
			}
		case anyUser:
			if codeAnon != 401 {
				t.Errorf("%s: anonymous got %d, want 401", name, codeAnon)
			}
			if codeUser == 401 || codeUser == 403 {
				t.Errorf("%s: user got %d", name, codeUser)
			}
		case adminOnly:
			if codeAnon != 401 {
				t.Errorf("%s: anonymous got %d, want 401", name, codeAnon)
			}
			if codeUser != 403 {
				t.Errorf("%s: user got %d, want 403", name, codeUser)
			}
			if codeAdmin == 401 || codeAdmin == 403 {
				t.Errorf("%s: admin got %d", name, codeAdmin)
			}
		}
	}
}

func TestRevokeCutsAccess(t *testing.T) {
	ta := newTestAPI(t)
	user := ta.login(t, "user@example.com")
	admin := ta.login(t, "admin@example.com")
	if code := user.do("GET", "/api/clients", nil, nil); code != 200 {
		t.Fatalf("before revoke: %d", code)
	}
	var users []userJSON
	admin.do("GET", "/api/users", nil, &users)
	var id int64
	for _, u := range users {
		if u.Email == "user@example.com" {
			id = u.ID
		}
	}
	if code := admin.do("DELETE", "/api/users/"+itoa(id)+"/sessions", nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if code := user.do("GET", "/api/clients", nil, nil); code != 401 {
		t.Errorf("after revoke: %d, want 401", code)
	}

	again := ta.login(t, "user@example.com")
	if code := again.do("POST", "/api/auth/logout", nil, nil); code != 204 {
		t.Fatalf("logout: %d", code)
	}
	if code := again.do("GET", "/api/auth/me", nil, nil); code != 401 {
		t.Errorf("after logout: %d, want 401", code)
	}
}

func TestCSRFAndContentType(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	csrf := admin.csrf

	admin.csrf = ""
	if code := admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, nil); code != 403 {
		t.Errorf("without CSRF token: %d, want 403", code)
	}
	admin.csrf = "forged"
	if code := admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, nil); code != 403 {
		t.Errorf("forged CSRF token: %d, want 403", code)
	}
	admin.csrf = csrf
	if code := admin.do("POST", "/api/clients", map[string]string{"name": "ACME"}, nil); code != 201 {
		t.Errorf("with CSRF token: %d", code)
	}

	req, _ := http.NewRequest("POST", ta.srv.URL+"/api/auth/login", strings.NewReader("email=a&password=b"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("form post: %d, want 415", resp.StatusCode)
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	ta := newTestAPI(t)
	ta.api.CookieSecure = true
	srv := ta.srv
	srv.Config.Handler = New(ta.api.Deps)
	req, _ := http.NewRequest("POST", srv.URL+"/api/auth/login",
		strings.NewReader(`{"email":"user@example.com","password":"`+testPassword+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	c := resp.Header.Get("Set-Cookie")
	for _, want := range []string{"HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(c, want) {
			t.Errorf("cookie %q lacks %s", c, want)
		}
	}
}
