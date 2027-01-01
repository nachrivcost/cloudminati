package gcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

func TestLoadBalancerTLS(t *testing.T) {
	p, a := setup(t, newCompute())
	rs := collect(t, p, a)
	web := rs["gcp.lb.global/web"]
	if len(web.Crypto) != 1 {
		t.Fatalf("web tls = %+v", web.Crypto)
	}
	e := web.Crypto[0]
	if e.Name != "web-https-proxy" || e.Policy != "modern" || e.PQ || !slices.Equal(e.Protocols, []string{"1.2", "1.3"}) ||
		!slices.Equal(e.Ciphers, []string{"TLS_AES_128_GCM_SHA256", "TLS_AES_256_GCM_SHA384", "TLS_CHACHA20_POLY1305_SHA256",
			"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256", "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"}) {
		t.Errorf("policy with enabledFeatures = %+v", e)
	}
	if tls, _ := web.Attributes["tls"].([]map[string]any); len(tls) != 1 || tls[0]["profile"] != "MODERN" || tls[0]["min_tls"] != "TLS_1_2" {
		t.Errorf("tls attribute = %v", web.Attributes["tls"])
	}
	// The SSL proxy has no policy: COMPATIBLE from TLS 1.0 with post-quantum key exchange.
	ssl := rs["gcp.lb.global/ssl-svc"]
	if len(ssl.Crypto) != 1 || ssl.Crypto[0].Policy != gcpDefaultPolicy || !ssl.Crypto[0].PQ || ssl.Crypto[0].Protocols[0] != "1.0" ||
		!slices.Contains(ssl.Crypto[0].Ciphers, "TLS_RSA_WITH_3DES_EDE_CBC_SHA") {
		t.Errorf("default policy = %+v", ssl.Crypto)
	}
	if tcp := rs["gcp.lb.global/tcp-svc"]; tcp.Crypto != nil || tcp.Attributes["tls"] != nil {
		t.Errorf("a TCP proxy has TLS: %+v", tcp)
	}

	api := newCompute()
	api.status["/aggregated/sslPolicies"], api.body["/aggregated/sslPolicies"] = http.StatusForbidden, `{"error":{"code":403,"message":"Required 'compute.sslPolicies.list' permission"}}`
	p, a = setup(t, api)
	rs = collect(t, p, a)
	if web := rs["gcp.lb.global/web"]; web.Attributes[provider.AttrTLSUnavailable] == nil || web.Crypto != nil || web.Name != "web" {
		t.Errorf("without the permission = %+v", web)
	}
}

func TestProfileCiphers(t *testing.T) {
	e, _ := proxyTLS("p", nil)
	if len(e.Ciphers) != 3+15 {
		t.Errorf("COMPATIBLE = %d ciphers", len(e.Ciphers))
	}
	for _, c := range gcpCiphers {
		if cryptoinv.CipherID(c.name) == "" {
			t.Errorf("no code point for %s", c.name)
		}
	}
}

func TestCollectKeys(t *testing.T) {
	p, a := setup(t, newCompute())
	rs := collect(t, p, a)
	data := rs["gcp.kms.crypto_key/data"]
	if data.Region != "europe-west1" || data.State != "enabled" || data.Tags["env"] != "prod" || len(data.Crypto) != 1 ||
		data.Crypto[0].Algorithm != cryptoinv.AES || data.Crypto[0].Bits != 256 || data.Crypto[0].Usage != cryptoinv.UsageEncrypt ||
		data.Attributes["primary_version"] != "3" {
		t.Errorf("symmetric key = %+v", data)
	}
	signer := rs["gcp.kms.crypto_key/signer"]
	if signer.Crypto[0].Curve != "P-256" || signer.Crypto[0].Usage != cryptoinv.UsageSign || signer.Attributes["protection_level"] != "HSM" {
		t.Errorf("signing key = %+v", signer)
	}
}

// With the API disabled Cloud KMS lists the locations and rejects keyRings.list without ErrorInfo;
// a denied permission is still an error.
func TestKMSDisabledIsEmpty(t *testing.T) {
	for msg, disabled := range map[string]bool{
		"Google Cloud KMS API has not been used in project 123 before or it is disabled.": true,
		"Permission 'cloudkms.keyRings.list' denied on resource.":                         false,
	} {
		api := newCompute()
		for _, l := range []string{"europe-west1", "global"} {
			path := "/v1/projects/lab-project/locations/" + l + "/keyRings"
			api.status[path], api.body[path] = http.StatusForbidden, fmt.Sprintf(`{"error":{"code":403,"message":%q,"status":"PERMISSION_DENIED"}}`, msg)
		}
		p, a := setup(t, api)
		n := 0
		err := p.Collect(context.Background(), a, provider.Scope{Region: provider.Global, Collector: "kms.keys"}, func(provider.Resource) error { n++; return nil })
		if n != 0 || disabled != (err == nil) || !disabled && !errors.Is(err, provider.ErrNoAccess) {
			t.Errorf("%s: %d keys, err = %v", msg, n, err)
		}
	}
}

// Every algorithm of the Cloud KMS reference (https://docs.cloud.google.com/kms/docs/reference/rest/v1/CryptoKeyVersionAlgorithm) has a known family, except the external ones.
func TestEveryKMSAlgorithmIsKnown(t *testing.T) {
	for _, a := range []string{"GOOGLE_SYMMETRIC_ENCRYPTION", "AES_128_GCM", "AES_256_GCM", "AES_128_CBC", "AES_256_CBC", "AES_128_CTR", "AES_256_CTR",
		"AES_256_KWP", "RSA_SIGN_PSS_2048_SHA256", "RSA_SIGN_PSS_3072_SHA256", "RSA_SIGN_PSS_4096_SHA256", "RSA_SIGN_PSS_4096_SHA512",
		"RSA_SIGN_PKCS1_2048_SHA256", "RSA_SIGN_PKCS1_3072_SHA256", "RSA_SIGN_PKCS1_4096_SHA256", "RSA_SIGN_PKCS1_4096_SHA512",
		"RSA_SIGN_RAW_PKCS1_2048", "RSA_SIGN_RAW_PKCS1_3072", "RSA_SIGN_RAW_PKCS1_4096", "RSA_DECRYPT_OAEP_2048_SHA256",
		"RSA_DECRYPT_OAEP_3072_SHA256", "RSA_DECRYPT_OAEP_4096_SHA256", "RSA_DECRYPT_OAEP_4096_SHA512", "RSA_DECRYPT_OAEP_2048_SHA1",
		"RSA_DECRYPT_OAEP_3072_SHA1", "RSA_DECRYPT_OAEP_4096_SHA1", "EC_SIGN_P256_SHA256", "EC_SIGN_P384_SHA384", "EC_SIGN_SECP256K1_SHA256",
		"EC_SIGN_ED25519", "HMAC_SHA256", "HMAC_SHA1", "HMAC_SHA384", "HMAC_SHA512", "HMAC_SHA224", "KEM_ECDH_P256", "KEM_ECDH_P384",
		"ML_KEM_768", "ML_KEM_1024", "KEM_XWING", "PQ_SIGN_ML_DSA_44", "PQ_SIGN_ML_DSA_65", "PQ_SIGN_ML_DSA_87",
		"PQ_SIGN_ML_DSA_44_EXTERNAL_MU", "PQ_SIGN_ML_DSA_65_EXTERNAL_MU", "PQ_SIGN_ML_DSA_87_EXTERNAL_MU",
		"PQ_SIGN_SLH_DSA_SHA2_128S", "PQ_SIGN_HASH_SLH_DSA_SHA2_128S_SHA256"} {
		if c := kmsAlgorithm(a); c.Algorithm == cryptoinv.Other {
			t.Errorf("%s is unknown", a)
		} else if c.Algorithm == cryptoinv.RSA && c.Bits == 0 {
			t.Errorf("%s without size", a)
		}
	}
}

func TestKMSAlgorithms(t *testing.T) {
	for a, want := range map[string]provider.Crypto{
		"RSA_SIGN_PSS_3072_SHA256":              {Algorithm: cryptoinv.RSA, Bits: 3072, Parameter: "PSS-SHA256"},
		"RSA_SIGN_RAW_PKCS1_4096":               {Algorithm: cryptoinv.RSA, Bits: 4096, Parameter: "RAW-PKCS1"},
		"RSA_DECRYPT_OAEP_2048_SHA1":            {Algorithm: cryptoinv.RSA, Bits: 2048, Parameter: "OAEP-SHA1"},
		"AES_128_CBC":                           {Algorithm: cryptoinv.AES, Bits: 128, Parameter: "CBC"},
		"HMAC_SHA1":                             {Algorithm: cryptoinv.HMAC, Bits: 160, Parameter: "SHA-1"},
		"KEM_ECDH_P384":                         {Algorithm: cryptoinv.EC, Bits: 384, Curve: "P-384"},
		"ML_KEM_1024":                           {Algorithm: cryptoinv.MLKEM, Parameter: "1024"},
		"KEM_XWING":                             {Algorithm: cryptoinv.XWing},
		"PQ_SIGN_ML_DSA_65_EXTERNAL_MU":         {Algorithm: cryptoinv.MLDSA, Parameter: "65"},
		"PQ_SIGN_HASH_SLH_DSA_SHA2_128S_SHA256": {Algorithm: cryptoinv.SLHDSA, Parameter: "SHA2-128s"},
		"EXTERNAL_SYMMETRIC_ENCRYPTION":         {Algorithm: cryptoinv.Other, Parameter: "EXTERNAL_SYMMETRIC_ENCRYPTION"},
	} {
		got := kmsAlgorithm(a)
		if got.Algorithm != want.Algorithm || got.Bits != want.Bits || got.Curve != want.Curve || got.Parameter != want.Parameter {
			t.Errorf("%s = %+v, want %+v", a, got, want)
		}
	}
}
