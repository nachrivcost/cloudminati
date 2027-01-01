package cryptoinv

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// PolicyKey is the settings key of the TLS policy.
const PolicyKey = "crypto.policy"

// Policy decides when a TLS configuration is weak. It is applied when reading, so changing
// it needs no recalculation.
type Policy struct {
	// MinTLS is the oldest version that is not weak.
	MinTLS string `json:"min_tls"`
	// WeakCiphers are parts of IANA suite names ("RC4", "3DES") that make a suite weak.
	WeakCiphers []string `json:"weak_ciphers"`
}

// DefaultPolicy applies until an administrator sets one.
var DefaultPolicy = Policy{MinTLS: "1.2", WeakCiphers: []string{"RC4", "DES", "3DES", "NULL", "EXPORT", "anon"}}

// ErrInvalidPolicy rejects a policy out of range.
var ErrInvalidPolicy = errors.New("invalid TLS policy")

var cipherPart = regexp.MustCompile(`^[A-Za-z0-9]{1,20}$`)

// Validate checks the version and the cipher parts.
func (p Policy) Validate() error {
	if ProtocolIndex(p.MinTLS) < 0 {
		return fmt.Errorf("%w: min_tls must be one of %s", ErrInvalidPolicy, strings.Join(Protocols, ", "))
	}
	if len(p.WeakCiphers) > 30 {
		return fmt.Errorf("%w: at most 30 weak cipher parts", ErrInvalidPolicy)
	}
	for _, c := range p.WeakCiphers {
		if !cipherPart.MatchString(c) {
			return fmt.Errorf("%w: weak cipher part %q must be letters and digits, as in RC4 or 3DES", ErrInvalidPolicy, c)
		}
	}
	return nil
}

// Weakness reasons, also used in the UI.
const (
	ReasonOldProtocol = "old_protocol"
	ReasonWeakCipher  = "weak_cipher"
)

// Weak returns why a TLS configuration is weak; empty means it is not.
func (p Policy) Weak(protocols, ciphers []string) []string {
	var out []string
	oldest := ProtocolIndex(p.MinTLS)
	for _, v := range protocols {
		if i := ProtocolIndex(v); i >= 0 && i < oldest {
			out = append(out, ReasonOldProtocol)
			break
		}
	}
	for _, c := range ciphers {
		if p.WeakCipher(c) {
			out = append(out, ReasonWeakCipher)
			break
		}
	}
	return out
}

// WeakCipher reports whether a suite name has one of the weak parts, compared part by part
// without case: "DES" matches TLS_RSA_WITH_DES_CBC_SHA but not TLS_RSA_WITH_3DES_EDE_CBC_SHA.
func (p Policy) WeakCipher(name string) bool {
	parts := CipherParts(name)
	for _, w := range p.WeakCiphers {
		if slices.Contains(parts, strings.ToUpper(w)) {
			return true
		}
	}
	return false
}

// CipherParts splits a suite name on "_" and "-", in upper case; search uses the same split in SQL.
func CipherParts(name string) []string {
	return strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool { return r == '_' || r == '-' })
}

// WeakCipherParts returns the policy's parts in upper case, as the SQL compares them.
func (p Policy) WeakCipherParts() []string {
	out := make([]string, len(p.WeakCiphers))
	for i, c := range p.WeakCiphers {
		out[i] = strings.ToUpper(c)
	}
	return out
}
