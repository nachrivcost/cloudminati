// Package cryptoinv normalizes the cryptographic inventory: key algorithm families, TLS protocol
// versions, cipher suite names, the quantum classification and the TLS policy.
// It only uses the standard library.
package cryptoinv

import (
	"crypto/tls"
	"fmt"
	"slices"
	"strings"
)

// Key algorithm families, as stored in resource_crypto.algorithm.
const (
	RSA     = "rsa"
	EC      = "ec"
	Ed25519 = "ed25519"
	SM2     = "sm2"
	AES     = "aes"
	HMAC    = "hmac"
	MLDSA   = "ml-dsa"
	MLKEM   = "ml-kem"
	SLHDSA  = "slh-dsa"
	XWing   = "x-wing"
	Other   = "other"
)

// Families lists every family, longest names first so a prefix match picks the right one.
var Families = []string{SLHDSA, Ed25519, MLDSA, MLKEM, XWing, HMAC, Other, RSA, SM2, AES, EC}

// Key usages.
const (
	UsageEncrypt      = "encrypt"
	UsageSign         = "sign"
	UsageMAC          = "mac"
	UsageKeyAgreement = "key_agreement"
	UsageKEM          = "kem"
	UsageWrap         = "wrap"
)

// Usages lists every usage.
var Usages = []string{UsageEncrypt, UsageSign, UsageMAC, UsageKeyAgreement, UsageKEM, UsageWrap}

// Who manages a key.
const (
	ManagedProvider = "provider"
	ManagedCustomer = "customer"
)

// QuantumVulnerable reports whether a cryptographically relevant quantum computer breaks the
// family: classical public-key algorithms. ok is false for an unknown family.
func QuantumVulnerable(family string) (vulnerable, ok bool) {
	switch family {
	case RSA, EC, Ed25519, SM2:
		return true, true
	case AES, HMAC, MLDSA, MLKEM, SLHDSA, XWing:
		return false, true
	}
	return false, false
}

// Protocols are the versions, oldest first, as stored in resource_crypto.protocols.
var Protocols = []string{"ssl3", "1.0", "1.1", "1.2", "1.3"}

// Protocol normalizes a protocol version as providers write it ("TLSv1.2", "TLSv1", "TLS_1_2",
// "SSLv3", "1.3"); it returns "" for anything else.
func Protocol(s string) string {
	v := strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(v, "ssl") {
		if strings.Trim(strings.TrimPrefix(v, "ssl"), "v _") == "3" {
			return "ssl3"
		}
		return ""
	}
	v = strings.TrimPrefix(v, "tls")
	v = strings.Trim(strings.ReplaceAll(v, "_", "."), "v. ")
	switch v {
	case "1", "1.0":
		return "1.0"
	case "1.1", "1.2", "1.3":
		return v
	}
	return ""
}

// ProtocolIndex is the position of a normalized version in Protocols, or -1.
func ProtocolIndex(v string) int { return slices.Index(Protocols, v) }

// From returns the versions from oldest up to TLS 1.3.
func From(oldest string) []string {
	i := ProtocolIndex(oldest)
	if i < 0 {
		return nil
	}
	return append([]string(nil), Protocols[i:]...)
}

// SortProtocols returns the known versions of vs, normalized, without repeats and oldest first.
func SortProtocols(vs []string) []string {
	var out []string
	for _, p := range Protocols {
		for _, v := range vs {
			if Protocol(v) == p || v == p {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// TLS13Ciphers are the TLS 1.3 suites every provider names the same way.
var TLS13Ciphers = []string{"TLS_AES_128_GCM_SHA256", "TLS_AES_256_GCM_SHA384", "TLS_CHACHA20_POLY1305_SHA256"}

// opensslNames maps the OpenSSL names that ELB and CloudFront use to the IANA ones, from the
// CloudFront table (https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/secure-connections-supported-viewer-protocols-ciphers.html) plus AES256-SHA256, which only ELB offers.
var opensslNames = map[string]string{
	"ECDHE-ECDSA-AES128-GCM-SHA256": "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256",
	"ECDHE-ECDSA-AES128-SHA256":     "TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256",
	"ECDHE-ECDSA-AES128-SHA":        "TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA",
	"ECDHE-ECDSA-AES256-GCM-SHA384": "TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384",
	"ECDHE-ECDSA-CHACHA20-POLY1305": "TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256",
	"ECDHE-ECDSA-AES256-SHA384":     "TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA384",
	"ECDHE-ECDSA-AES256-SHA":        "TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA",
	"ECDHE-RSA-AES128-GCM-SHA256":   "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
	"ECDHE-RSA-AES128-SHA256":       "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256",
	"ECDHE-RSA-AES128-SHA":          "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA",
	"ECDHE-RSA-AES256-GCM-SHA384":   "TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384",
	"ECDHE-RSA-CHACHA20-POLY1305":   "TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256",
	"ECDHE-RSA-AES256-SHA384":       "TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA384",
	"ECDHE-RSA-AES256-SHA":          "TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA",
	"AES128-GCM-SHA256":             "TLS_RSA_WITH_AES_128_GCM_SHA256",
	"AES256-GCM-SHA384":             "TLS_RSA_WITH_AES_256_GCM_SHA384",
	"AES128-SHA256":                 "TLS_RSA_WITH_AES_128_CBC_SHA256",
	"AES256-SHA256":                 "TLS_RSA_WITH_AES_256_CBC_SHA256",
	"AES256-SHA":                    "TLS_RSA_WITH_AES_256_CBC_SHA",
	"AES128-SHA":                    "TLS_RSA_WITH_AES_128_CBC_SHA",
	"DES-CBC3-SHA":                  "TLS_RSA_WITH_3DES_EDE_CBC_SHA",
	"RC4-MD5":                       "TLS_RSA_WITH_RC4_128_MD5",
}

// Cipher returns the IANA name of a suite; IANA names and unknown names are returned as they are.
func Cipher(name string) string {
	n := strings.TrimSpace(name)
	if iana, ok := opensslNames[strings.ToUpper(n)]; ok {
		return iana
	}
	return n
}

// Ciphers normalizes a list of suites keeping its order and dropping repeats.
func Ciphers(names []string) []string {
	out := []string{}
	for _, n := range names {
		if c := Cipher(n); c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// extraIDs are suites the providers offer that crypto/tls does not know.
var extraIDs = map[string]uint16{
	"TLS_RSA_WITH_AES_256_CBC_SHA256":         0x003d,
	"TLS_RSA_WITH_RC4_128_MD5":                0x0004,
	"TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA384": 0xc024,
	"TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA384":   0xc028,
}

// CipherID returns the IANA code point of a suite as CycloneDX writes it ("0x13,0x01"), or "".
func CipherID(name string) string {
	id, ok := extraIDs[name]
	if !ok {
		for _, s := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
			if s.Name == name {
				id, ok = s.ID, true
				break
			}
		}
	}
	if !ok {
		return ""
	}
	return fmt.Sprintf("0x%02X,0x%02X", id>>8, id&0xff)
}

// TLS13Only reports whether a suite is a TLS 1.3 one.
func TLS13Only(name string) bool { return slices.Contains(TLS13Ciphers, name) }
