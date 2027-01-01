package auth

import "testing"

func TestIssuerNeedsHTTPS(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://idp.example.com":  true,
		"http://127.0.0.1:5556":    true,
		"http://localhost:5556":    true,
		"http://[::1]:5556":        true,
		"http://idp.example.com":   false,
		"http://192.168.1.10:5556": false,
	} {
		if _, err := checkIssuer(raw); (err == nil) != ok {
			t.Errorf("%s: err = %v, want ok %v", raw, err, ok)
		}
	}
}
