// Package certs analyses X.509 certificates for the TLS certificate inventory.
// It only uses the standard library and packages like it: the agent imports it too.
package certs

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/storable"
)

// Key algorithms, as stored in certificates.key_algorithm.
const (
	KeyRSA     = "rsa"
	KeyECDSA   = "ecdsa"
	KeyEd25519 = "ed25519"
	KeyOther   = "other"
)

// MaxSANs bounds the names kept per certificate (ACM allows 100).
const MaxSANs = 100

// ErrNoCertificate means the input holds no parsable certificate.
var ErrNoCertificate = errors.New("no certificate found")

// Info is what the inventory keeps of a certificate; never the key.
type Info struct {
	SHA256             string    `json:"sha256"`
	Subject            string    `json:"subject"`
	Issuer             string    `json:"issuer"`
	Serial             string    `json:"serial"`
	SANs               []string  `json:"sans"`
	NotBefore          time.Time `json:"not_before"`
	NotAfter           time.Time `json:"not_after"`
	KeyAlgorithm       string    `json:"key_algorithm"`
	KeyBits            int       `json:"key_bits,omitempty"`
	KeyCurve           string    `json:"key_curve,omitempty"`
	SignatureAlgorithm string    `json:"signature_algorithm"`
	SelfSigned         bool      `json:"self_signed"`
	IsCA               bool      `json:"is_ca"`
}

// Parse analyses one DER certificate.
func Parse(der []byte) (Info, error) {
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return Info{}, fmt.Errorf("parse certificate: %w", err)
	}
	if !validDates(c) {
		return Info{}, errors.New("parse certificate: dates out of range")
	}
	in := fromX509(c)
	in.SelfSigned = selfSigned(c)
	return in, nil
}

func validDates(c *x509.Certificate) bool {
	return agentapi.ValidTime(c.NotBefore) && agentapi.ValidTime(c.NotAfter)
}

func fromX509(c *x509.Certificate) Info {
	sum := sha256.Sum256(c.Raw)
	in := Info{
		SHA256:             hex.EncodeToString(sum[:]),
		Subject:            storable.Clip(c.Subject.String(), agentapi.MaxPath),
		Issuer:             storable.Clip(c.Issuer.String(), agentapi.MaxPath),
		Serial:             serial(c.SerialNumber),
		SANs:               sans(c),
		NotBefore:          c.NotBefore.UTC(),
		NotAfter:           c.NotAfter.UTC(),
		SignatureAlgorithm: c.SignatureAlgorithm.String(),
		IsCA:               c.IsCA,
	}
	switch k := c.PublicKey.(type) {
	case *rsa.PublicKey:
		in.KeyAlgorithm, in.KeyBits = KeyRSA, k.N.BitLen()
	case *ecdsa.PublicKey:
		in.KeyAlgorithm, in.KeyBits, in.KeyCurve = KeyECDSA, k.Curve.Params().BitSize, k.Curve.Params().Name
	case ed25519.PublicKey:
		in.KeyAlgorithm, in.KeyBits = KeyEd25519, 256
	default:
		in.KeyAlgorithm = KeyOther
	}
	return in
}

func serial(n *big.Int) string {
	if n == nil {
		return ""
	}
	b := n.Bytes()
	if len(b) == 0 {
		return "00"
	}
	return hex.EncodeToString(b)
}

func sans(c *x509.Certificate) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSuffix(strings.ToLower(storable.Text(s)), ".")
		if s != "" && len(s) <= agentapi.MaxText && !seen[s] && len(out) < MaxSANs {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, d := range c.DNSNames {
		add(d)
	}
	for _, ip := range c.IPAddresses {
		add(ip.String())
	}
	if len(out) == 0 && c.Subject.CommonName != "" {
		add(c.Subject.CommonName)
	}
	return out
}

// maxVerifyBits is the largest RSA key whose signature is checked: the cost grows with its square.
const maxVerifyBits = 8192

func selfSigned(c *x509.Certificate) bool {
	if string(c.RawIssuer) != string(c.RawSubject) {
		return false
	}
	if k, ok := c.PublicKey.(*rsa.PublicKey); ok && k.N.BitLen() > maxVerifyBits {
		return true
	}
	// CheckSignatureFrom needs a CA parent; a self-signed leaf is checked directly. SHA-1 and MD5
	// cannot be verified, so a matching name is enough for them.
	err := c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature)
	var insecure x509.InsecureAlgorithmError
	return err == nil || errors.As(err, &insecure)
}

// Block is one certificate found in a file or PEM bundle.
type Block struct {
	Info Info
	DER  []byte
	cert *x509.Certificate
}

// ParsePEM returns every certificate of a PEM bundle in order. Any other block, private keys
// included, is skipped without being kept. Info.SelfSigned is only set by Leaf: checking the
// signature of every certificate of a large file takes minutes.
func ParsePEM(data []byte) []Block {
	var out []Block
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return out
		}
		if b.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil || !validDates(c) {
			continue
		}
		out = append(out, Block{Info: fromX509(c), DER: c.Raw, cert: c})
	}
}

// Leaf picks the end-entity certificate of a chain: the first that is not a CA, or the first
// one if all are.
func Leaf(blocks []Block) (Block, error) {
	if len(blocks) == 0 {
		return Block{}, ErrNoCertificate
	}
	leaf := blocks[0]
	for _, b := range blocks {
		if !b.Info.IsCA {
			leaf = b
			break
		}
	}
	if leaf.cert != nil {
		leaf.Info.SelfSigned = selfSigned(leaf.cert)
	}
	return leaf, nil
}

// LeafPEM parses a PEM chain and returns its end-entity certificate.
func LeafPEM(data []byte) (Block, error) { return Leaf(ParsePEM(data)) }

// Attributes are the fields a provider certificate resource carries, so they show in its detail
// and changes to them reach the history.
func (in Info) Attributes() map[string]any {
	a := map[string]any{
		"fingerprint":         in.SHA256,
		"subject":             in.Subject,
		"issuer":              in.Issuer,
		"serial":              in.Serial,
		"sans":                in.SANs,
		"not_before":          in.NotBefore.Format(time.RFC3339),
		"not_after":           in.NotAfter.Format(time.RFC3339),
		"key_algorithm":       in.KeyAlgorithm,
		"signature_algorithm": in.SignatureAlgorithm,
	}
	if in.KeyBits > 0 {
		a["key_bits"] = in.KeyBits
	}
	if in.KeyCurve != "" {
		a["key_curve"] = in.KeyCurve
	}
	return a
}

// TrackedFields are the attributes whose change is recorded for provider certificates.
var TrackedFields = []string{"fingerprint", "not_after", "key_algorithm", "key_bits", "signature_algorithm", "sans", "issuer"}
