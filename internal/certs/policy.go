package certs

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// PolicyKey is the settings key of the policy.
const PolicyKey = "certificates.policy"

// Policy decides when a certificate is weak or about to expire. It is applied when
// reading, so changing it needs no recalculation.
type Policy struct {
	// MinRSABits is the smallest RSA key that is not weak.
	MinRSABits int `json:"min_rsa_bits"`
	// WeakHashes are signature hashes considered weak, as they appear in the algorithm name.
	WeakHashes []string `json:"weak_hashes"`
	// ExpiringDays is how far ahead a certificate counts as about to expire.
	ExpiringDays int `json:"expiring_days"`
}

// DefaultPolicy applies until an administrator sets one.
var DefaultPolicy = Policy{MinRSABits: 2048, WeakHashes: []string{"MD2", "MD5", "SHA1"}, ExpiringDays: 30}

// KnownHashes are the hashes an administrator can mark as weak.
var KnownHashes = []string{"MD2", "MD5", "SHA1", "SHA256", "SHA384", "SHA512"}

// ErrInvalidPolicy rejects a policy out of range.
var ErrInvalidPolicy = errors.New("invalid certificate policy")

// Validate checks the ranges and the hash names.
func (p Policy) Validate() error {
	if p.MinRSABits < 0 || p.MinRSABits > 16384 {
		return fmt.Errorf("%w: min_rsa_bits must be between 0 and 16384", ErrInvalidPolicy)
	}
	if p.ExpiringDays < 1 || p.ExpiringDays > 365 {
		return fmt.Errorf("%w: expiring_days must be between 1 and 365", ErrInvalidPolicy)
	}
	for _, h := range p.WeakHashes {
		if !slices.Contains(KnownHashes, h) {
			return fmt.Errorf("%w: unknown hash %q", ErrInvalidPolicy, h)
		}
	}
	return nil
}

// Weakness reasons, also used as search filters.
const (
	ReasonShortRSA = "short_rsa_key"
	ReasonWeakHash = "weak_signature"
)

// Weak returns why a certificate is weak; empty means it is not.
func (p Policy) Weak(keyAlgorithm string, keyBits int, signature string) []string {
	var out []string
	if keyAlgorithm == KeyRSA && keyBits > 0 && keyBits < p.MinRSABits {
		out = append(out, ReasonShortRSA)
	}
	if signature != "" && p.weakHash(signature) {
		out = append(out, ReasonWeakHash)
	}
	return out
}

func (p Policy) weakHash(signature string) bool {
	parts := strings.FieldsFunc(strings.ToUpper(signature), func(r rune) bool { return r == '-' || r == ' ' || r == '_' })
	for _, part := range parts {
		if slices.Contains(p.WeakHashes, part) {
			return true
		}
	}
	return false
}

// Status of a certificate's validity on a date.
const (
	StatusValid    = "valid"
	StatusExpiring = "expiring"
	StatusExpired  = "expired"
)

// Status tells whether a certificate valid until notAfter is valid, expiring or expired at now.
func (p Policy) Status(notAfter, now time.Time) string {
	switch {
	case !notAfter.After(now):
		return StatusExpired
	case notAfter.Before(now.AddDate(0, 0, p.ExpiringDays)):
		return StatusExpiring
	}
	return StatusValid
}
