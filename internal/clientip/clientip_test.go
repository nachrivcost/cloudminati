package clientip_test

import (
	"crypto/tls"
	"net/http/httptest"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/clientip"
)

func TestIP(t *testing.T) {
	r, err := clientip.Parse([]string{"10.0.0.0/8", " 192.0.2.10 "})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, remote, xff, want string
	}{
		{"direct client ignores header", "203.0.113.5:1234", "198.51.100.1", "203.0.113.5"},
		{"trusted proxy", "10.1.2.3:80", "198.51.100.1", "198.51.100.1"},
		{"spoofed left entries", "10.1.2.3:80", "1.1.1.1, 198.51.100.1, 10.9.9.9", "198.51.100.1"},
		{"single trusted address", "192.0.2.10:80", "198.51.100.7", "198.51.100.7"},
		{"no header", "10.1.2.3:80", "", "10.1.2.3"},
		{"garbage header", "10.1.2.3:80", "nope", "10.1.2.3"},
		{"ipv4-mapped peer", "[::ffff:10.1.2.3]:80", "198.51.100.1", "198.51.100.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = c.remote
			if c.xff != "" {
				req.Header.Set("X-Forwarded-For", c.xff)
			}
			if got := r.IP(req).String(); got != c.want {
				t.Errorf("IP = %s, want %s", got, c.want)
			}
		})
	}
}

func TestHTTPS(t *testing.T) {
	r, _ := clientip.Parse([]string{"10.0.0.0/8"})
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "203.0.113.5:1"
	req.Header.Set("X-Forwarded-Proto", "https")
	if r.HTTPS(req) {
		t.Error("an untrusted peer must not set HTTPS")
	}
	req.RemoteAddr = "10.0.0.1:1"
	if !r.HTTPS(req) {
		t.Error("a trusted proxy should set HTTPS")
	}
	req = httptest.NewRequest("GET", "/", nil)
	req.TLS = &tls.ConnectionState{}
	if !r.HTTPS(req) {
		t.Error("a TLS connection is HTTPS")
	}
}

func TestParseRejects(t *testing.T) {
	if _, err := clientip.Parse([]string{"10.0.0.0/33"}); err == nil {
		t.Error("expected an error")
	}
}
