package cryptoinv

import (
	"slices"
	"testing"
)

func TestProtocol(t *testing.T) {
	for in, want := range map[string]string{
		"TLSv1": "1.0", "TLSv1.1": "1.1", "TLSv1.2": "1.2", "TLSv1.3": "1.3", "TLS_1_0": "1.0", "TLS_1_2": "1.2",
		"SSLv3": "ssl3", "1.3": "1.3", "tls1.2": "1.2", "TLSv2": "", "QUIC": "",
	} {
		if got := Protocol(in); got != want {
			t.Errorf("Protocol(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SortProtocols([]string{"TLSv1.3", "TLSv1", "1.3", "TLSv1.2"}); !slices.Equal(got, []string{"1.0", "1.2", "1.3"}) {
		t.Fatalf("SortProtocols = %v", got)
	}
	if got := From("1.1"); !slices.Equal(got, []string{"1.1", "1.2", "1.3"}) {
		t.Fatalf("From = %v", got)
	}
}

func TestCipher(t *testing.T) {
	for in, want := range map[string]string{
		"ECDHE-RSA-AES128-GCM-SHA256": "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
		"DES-CBC3-SHA":                "TLS_RSA_WITH_3DES_EDE_CBC_SHA",
		"AES256-SHA256":               "TLS_RSA_WITH_AES_256_CBC_SHA256",
		"TLS_AES_128_GCM_SHA256":      "TLS_AES_128_GCM_SHA256",
		"SOMETHING-NEW":               "SOMETHING-NEW",
	} {
		if got := Cipher(in); got != want {
			t.Errorf("Cipher(%q) = %q, want %q", in, got, want)
		}
	}
	// Every IANA name of the table has a code point.
	for _, iana := range opensslNames {
		if CipherID(iana) == "" {
			t.Errorf("no code point for %s", iana)
		}
	}
	if got := CipherID("TLS_AES_256_GCM_SHA384"); got != "0x13,0x02" {
		t.Fatalf("CipherID = %q", got)
	}
}

func TestQuantum(t *testing.T) {
	for _, f := range []string{RSA, EC, Ed25519, SM2} {
		if v, ok := QuantumVulnerable(f); !v || !ok {
			t.Errorf("%s should be quantum-vulnerable", f)
		}
	}
	for _, f := range []string{AES, HMAC, MLDSA, MLKEM, SLHDSA, XWing} {
		if v, ok := QuantumVulnerable(f); v || !ok {
			t.Errorf("%s should not be quantum-vulnerable", f)
		}
	}
	if _, ok := QuantumVulnerable(Other); ok {
		t.Error("other should be unknown")
	}
}

func TestPolicy(t *testing.T) {
	p := DefaultPolicy
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := p.Weak([]string{"1.0", "1.2"}, nil); !slices.Equal(got, []string{ReasonOldProtocol}) {
		t.Fatalf("TLS 1.0: %v", got)
	}
	if got := p.Weak([]string{"1.2"}, []string{"TLS_RSA_WITH_3DES_EDE_CBC_SHA"}); !slices.Equal(got, []string{ReasonWeakCipher}) {
		t.Fatalf("3DES: %v", got)
	}
	if got := p.Weak([]string{"1.2", "1.3"}, []string{"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256"}); len(got) != 0 {
		t.Fatalf("modern: %v", got)
	}
	if !p.WeakCipher("TLS_DH_anon_WITH_AES_128_CBC_SHA") || !p.WeakCipher("TLS_RSA_WITH_DES_CBC_SHA") {
		t.Fatal("anon and DES suites should be weak")
	}
	// The policy is read at query time: a stricter one flags more.
	strict := Policy{MinTLS: "1.3", WeakCiphers: []string{"CBC"}}
	if got := strict.Weak([]string{"1.2"}, []string{"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"}); len(got) != 2 {
		t.Fatalf("strict: %v", got)
	}
	for _, bad := range []Policy{{MinTLS: "2.0"}, {MinTLS: "1.2", WeakCiphers: []string{"RC4;"}}} {
		if bad.Validate() == nil {
			t.Errorf("%+v should be invalid", bad)
		}
	}
}
