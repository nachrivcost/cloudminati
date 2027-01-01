package scanner

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/registries"
)

func TestPublic(t *testing.T) {
	for s, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "0.0.0.0": false, "::1": false, "fd00::1": false, "fe80::1": false, "::ffff:10.0.0.1": false,
		"0.1.2.3": false, "192.0.0.8": false, "198.18.0.1": false, "240.0.0.1": false, "2002:a00:1::1": false,
		"64:ff9b::a9fe:a9fe": false, "64:ff9b::808:808": true,
	} {
		if got := public(netip.MustParseAddr(s), nil); got != want {
			t.Errorf("public(%s) = %v, want %v", s, got, want)
		}
	}
	if !public(netip.MustParseAddr("10.1.2.3"), []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}) {
		t.Error("an allowed network must be reachable")
	}
}

func TestGuardedTransport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	_, err := (&http.Client{Transport: guardedTransport(nil)}).Get(srv.URL)
	var ia ErrInternalAddress
	if !errors.As(err, &ia) {
		t.Fatalf("loopback reached: %v", err)
	}
	if _, err := denied(err, Ref{Registry: "127.0.0.1"}, registries.Auth{Source: "anonymous"}).(errInaccessible); !err {
		t.Error("an internal address is inaccessible, not retried")
	}
	resp, err := (&http.Client{Transport: guardedTransport([]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")})}).Get(srv.URL)
	if err != nil {
		t.Fatalf("allowed network: %v", err)
	}
	_ = resp.Body.Close()
}
