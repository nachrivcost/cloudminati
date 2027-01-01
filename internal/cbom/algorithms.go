package cbom

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	cdx "github.com/CycloneDX/cyclonedx-go"

	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

// algorithm is an algorithm component before it is written.
type algorithm struct {
	name  string
	props cdx.CryptoAlgorithmProperties
}

func ref(name string) string { return "crypto/algorithm/" + name }

func intp(n int) *int { return &n }

// curves maps the curves cryptoinv names to the CycloneDX registry (https://cyclonedx.org/registry/cryptography/).
var curves = map[string]string{
	"P-256": "nist/P-256", "P-384": "nist/P-384", "P-521": "nist/P-521",
	"secp256k1": "secg/secp256k1", "Ed25519": "other/Ed25519", "SM2": "oscaa/SM2",
}

// classicalRSA is the security strength of an RSA modulus (NIST SP 800-57 part 1).
func classicalRSA(bits int) int {
	for _, s := range []struct{ bits, level int }{{15360, 256}, {7680, 192}, {3072, 128}, {2048, 112}, {1024, 80}} {
		if bits >= s.bits {
			return s.level
		}
	}
	return 0
}

func classicalCurve(curve string) int {
	switch curve {
	case "P-384":
		return 192
	case "P-521":
		return 256
	}
	return 128
}

var paramNumber = regexp.MustCompile(`\d{2,4}`)

// pqLevel is the NIST category of a post-quantum parameter set or of AES.
func pqLevel(family, param string, bits int) *int {
	n, _ := strconv.Atoi(paramNumber.FindString(param))
	levels := map[string]map[int]int{
		cryptoinv.MLDSA:  {44: 2, 65: 3, 87: 5},
		cryptoinv.MLKEM:  {512: 1, 768: 3, 1024: 5},
		cryptoinv.SLHDSA: {128: 1, 192: 3, 256: 5},
		cryptoinv.AES:    {128: 1, 192: 3, 256: 5},
	}
	if family == cryptoinv.AES {
		n = bits
	}
	if l, ok := levels[family][n]; ok {
		return intp(l)
	}
	return nil
}

func functions(usage string) *[]cdx.CryptoFunction {
	var fs []cdx.CryptoFunction
	switch usage {
	case cryptoinv.UsageSign:
		fs = []cdx.CryptoFunction{cdx.CryptoFunctionSign, cdx.CryptoFunctionVerify}
	case cryptoinv.UsageEncrypt, cryptoinv.UsageWrap:
		fs = []cdx.CryptoFunction{cdx.CryptoFunctionEncrypt, cdx.CryptoFunctionDecrypt}
	case cryptoinv.UsageMAC:
		fs = []cdx.CryptoFunction{cdx.CryptoFunctionTag}
	case cryptoinv.UsageKeyAgreement:
		fs = []cdx.CryptoFunction{cdx.CryptoFunctionKeyderive}
	case cryptoinv.UsageKEM:
		fs = []cdx.CryptoFunction{cdx.CryptoFunctionEncapsulate, cdx.CryptoFunctionDecapsulate}
	default:
		return nil
	}
	return &fs
}

// keyAlgorithm describes the algorithm of a key with the registry names of CycloneDX (https://cyclonedx.org/registry/cryptography/).
func keyAlgorithm(family string, bits int, curve, param, usage string) algorithm {
	p := cdx.CryptoAlgorithmProperties{CryptoFunctions: functions(usage)}
	quantumBroken := func() { p.NistQuantumSecurityLevel = intp(0) }
	var name string
	switch family {
	case cryptoinv.RSA:
		name = "RSA-" + strconv.Itoa(bits)
		p.Primitive, p.ParameterSetIdentifier, p.ClassicalSecurityLevel = cdx.CryptoPrimitivePKE, strconv.Itoa(bits), intp(classicalRSA(bits))
		up := strings.ToUpper(param)
		switch {
		case strings.Contains(up, "PSS"):
			name, p.AlgorithmFamily, p.Primitive = "RSASSA-PSS-"+strconv.Itoa(bits), "RSASSA-PSS", cdx.CryptoPrimitiveSignature
		case strings.Contains(up, "OAEP"):
			name, p.AlgorithmFamily, p.Padding = "RSAES-OAEP-"+strconv.Itoa(bits), "RSAES-OAEP", cdx.CryptoPaddingOAEP
		case strings.Contains(up, "PKCS1") && usage == cryptoinv.UsageSign:
			name, p.AlgorithmFamily, p.Primitive, p.Padding = "RSASSA-PKCS1-"+strconv.Itoa(bits), "RSASSA-PKCS1", cdx.CryptoPrimitiveSignature, cdx.CryptoPaddingPKCS1v15
		case usage == cryptoinv.UsageSign:
			p.Primitive = cdx.CryptoPrimitiveSignature
		}
		quantumBroken()
	case cryptoinv.EC:
		short := strings.ReplaceAll(curve, "-", "")
		name, p.AlgorithmFamily, p.Primitive = "ECDSA-"+short, "ECDSA", cdx.CryptoPrimitiveSignature
		if usage == cryptoinv.UsageKeyAgreement || usage == cryptoinv.UsageKEM {
			name, p.AlgorithmFamily, p.Primitive = "ECDH-"+short, "ECDH", cdx.CryptoPrimitiveKeyAgree
		}
		p.EllipticCurve, p.ClassicalSecurityLevel = curves[curve], intp(classicalCurve(curve))
		quantumBroken()
	case cryptoinv.Ed25519:
		name, p.AlgorithmFamily, p.Primitive, p.EllipticCurve, p.ClassicalSecurityLevel = "Ed25519", "EdDSA", cdx.CryptoPrimitiveSignature, curves["Ed25519"], intp(128)
		quantumBroken()
	case cryptoinv.SM2:
		name, p.AlgorithmFamily, p.Primitive, p.EllipticCurve, p.ClassicalSecurityLevel = "SM2", "SM2", cdx.CryptoPrimitiveSignature, curves["SM2"], intp(128)
		quantumBroken()
	case cryptoinv.AES:
		name, p.AlgorithmFamily, p.ParameterSetIdentifier = "AES-"+strconv.Itoa(bits), "AES", strconv.Itoa(bits)
		p.Primitive, p.ClassicalSecurityLevel, p.NistQuantumSecurityLevel = cdx.CryptoPrimitiveBlockCipher, intp(bits), pqLevel(family, "", bits)
		switch mode := strings.ToLower(param); mode {
		case "gcm", "cbc", "ctr":
			name += "-" + strings.ToUpper(mode)
			p.Mode = cdx.CryptoAlgorithmMode(mode)
			if mode == "gcm" {
				p.Primitive = cdx.CryptoPrimitiveAE
			}
		case "kwp":
			name, p.Primitive = name+"-KWP", cdx.CryptoPrimitiveKeyWrap
		}
	case cryptoinv.HMAC:
		name, p.AlgorithmFamily, p.Primitive = "HMAC-"+strings.ReplaceAll(param, "-", ""), "HMAC", cdx.CryptoPrimitiveMAC
	case cryptoinv.MLDSA, cryptoinv.MLKEM, cryptoinv.SLHDSA:
		fam := strings.ToUpper(family)
		name, p.AlgorithmFamily, p.ParameterSetIdentifier, p.NistQuantumSecurityLevel = fam+"-"+param, fam, param, pqLevel(family, param, 0)
		p.Primitive = cdx.CryptoPrimitiveSignature
		if family == cryptoinv.MLKEM {
			p.Primitive = cdx.CryptoPrimitiveKEM
		}
	case cryptoinv.XWing:
		// ML-KEM-768 combined with X25519: no family in the registry yet.
		name, p.Primitive, p.NistQuantumSecurityLevel = "X-Wing", cdx.CryptoPrimitiveKEM, intp(3)
	default:
		name, p.Primitive = "unknown-"+param, cdx.CryptoPrimitiveUnknown
	}
	return algorithm{name: name, props: p}
}

// signatureAlgorithm describes a certificate signature algorithm as Go names it ("SHA256-RSA").
func signatureAlgorithm(sig string) algorithm {
	p := cdx.CryptoAlgorithmProperties{Primitive: cdx.CryptoPrimitiveSignature, CryptoFunctions: functions(cryptoinv.UsageSign)}
	hash, scheme, _ := strings.Cut(sig, "-")
	switch {
	case sig == "Ed25519":
		p.AlgorithmFamily = "EdDSA"
		return algorithm{name: "Ed25519", props: p}
	case scheme == "RSA":
		p.AlgorithmFamily, p.Padding = "RSASSA-PKCS1", cdx.CryptoPaddingPKCS1v15
		return algorithm{name: hash + "withRSA", props: p}
	case scheme == "RSAPSS":
		p.AlgorithmFamily = "RSASSA-PSS"
		return algorithm{name: hash + "withRSA-PSS", props: p}
	case hash == "ECDSA" || hash == "DSA":
		p.AlgorithmFamily = hash
		return algorithm{name: scheme + "with" + hash, props: p}
	}
	p.Primitive = cdx.CryptoPrimitiveUnknown
	return algorithm{name: "unknown-" + sig, props: p}
}

// certKeyFamily maps the certificate key algorithms of internal/certs to cryptoinv families.
func certKeyFamily(alg string) string {
	switch alg {
	case "rsa":
		return cryptoinv.RSA
	case "ecdsa":
		return cryptoinv.EC
	case "ed25519":
		return cryptoinv.Ed25519
	}
	return cryptoinv.Other
}

// tlsGroups are the documented post-quantum hybrid groups of each service in TLS 1.3; the sources are in the tls.go of each provider.
func tlsGroups(provider, providerType string) []string {
	switch {
	case providerType == "aws.cloudfront.distribution":
		return []string{"X25519MLKEM768", "SecP256r1MLKEM768"}
	case provider == "aws":
		return []string{"X25519MLKEM768", "SecP256r1MLKEM768", "SecP384r1MLKEM1024"}
	case provider == "gcp":
		return []string{"X25519MLKEM768"}
	}
	return nil
}

// suitesFor keeps the suites a protocol version can use: TLS 1.3 has its own.
func suitesFor(version string, ciphers []string, groups []string) []cdx.CipherSuite {
	out := []cdx.CipherSuite{}
	for _, c := range ciphers {
		if cryptoinv.TLS13Only(c) != (version == "1.3") {
			continue
		}
		s := cdx.CipherSuite{Name: c}
		if id := cryptoinv.CipherID(c); id != "" {
			ids := strings.Split(id, ",")
			s.Identifiers = &ids
		}
		if version == "1.3" && len(groups) > 0 {
			g := slices.Clone(groups)
			s.TLSGroups = &g
		}
		out = append(out, s)
	}
	return out
}
