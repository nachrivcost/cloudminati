package aws

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

var describeKeyCalls atomic.Int64

func TestLoadBalancerAndCDNTLS(t *testing.T) {
	p, _ := newFake(nil)
	rs := collectAll(t, p)
	web := rs["app/web/7f3a"]
	want := provider.Crypto{Kind: provider.CryptoTLS, Name: "HTTPS:443", Policy: pqPolicy, PQ: true,
		Protocols: []string{"1.2", "1.3"}, Ciphers: []string{"TLS_AES_128_GCM_SHA256", "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256"}}
	if len(web.Crypto) != 1 || !cryptoEqual(web.Crypto[0], want) {
		t.Fatalf("alb tls = %+v", web.Crypto)
	}
	if tls, _ := web.Attributes["tls"].([]map[string]any); len(tls) != 1 || tls[0]["policy"] != pqPolicy {
		t.Errorf("alb tls attribute = %v", web.Attributes["tls"])
	}
	if nlb := rs["net/edge/50dc6c495c0c9188"]; nlb.Crypto != nil || nlb.Attributes["tls"] != nil {
		t.Errorf("a TCP listener has TLS: %+v", nlb)
	}
	cf := rs["E123"]
	if len(cf.Crypto) != 1 || cf.Crypto[0].Policy != "TLSv1.2_2021" || !slices.Equal(cf.Crypto[0].Protocols, []string{"1.2", "1.3"}) ||
		!cf.Crypto[0].PQ || slices.Contains(cf.Crypto[0].Ciphers, "TLS_RSA_WITH_AES_128_CBC_SHA") ||
		!slices.Contains(cf.Crypto[0].Ciphers, "TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256") {
		t.Errorf("cloudfront tls = %+v", cf.Crypto)
	}

	// A role without the new permissions still collects the balancers.
	p, _ = newFake(map[string]bool{"elb-tls": true})
	rs = collectAll(t, p)
	for _, id := range []string{"app/web/7f3a", "net/edge/50dc6c495c0c9188"} {
		if r := rs[id]; r.Attributes[provider.AttrTLSUnavailable] != "AccessDenied" || r.Crypto != nil {
			t.Errorf("%s without permission = %+v", id, r)
		}
	}
}

func cryptoEqual(a, b provider.Crypto) bool {
	return a.Kind == b.Kind && a.Name == b.Name && a.Policy == b.Policy && a.PQ == b.PQ &&
		slices.Equal(a.Protocols, b.Protocols) && slices.Equal(a.Ciphers, b.Ciphers)
}

func TestCloudFrontDefaultCertificateIsTLSv1(t *testing.T) {
	e := cloudFrontTLS("TLSv1.2_2021", true)
	if e.Policy != "TLSv1" || !slices.Equal(e.Protocols, []string{"1.0", "1.1", "1.2", "1.3"}) || !slices.Contains(e.Ciphers, "TLS_RSA_WITH_3DES_EDE_CBC_SHA") {
		t.Errorf("default certificate = %+v", e)
	}
	if e := cloudFrontTLS("TLSv1.3_2025", false); !slices.Equal(e.Protocols, []string{"1.3"}) || len(e.Ciphers) != 3 {
		t.Errorf("TLSv1.3_2025 = %+v", e)
	}
	if e := cloudFrontTLS("SSLv3", false); e.Protocols[0] != "ssl3" || !slices.Contains(e.Ciphers, "TLS_RSA_WITH_RC4_128_MD5") {
		t.Errorf("SSLv3 = %+v", e)
	}
	for _, c := range cloudFrontCiphers {
		if iana := cryptoinv.Cipher(c.name); cryptoinv.CipherID(iana) == "" || len(c.mask) != len(cloudFrontPolicies) {
			t.Errorf("cipher %s: no code point or bad mask", c.name)
		}
	}
}

func TestKMSKeys(t *testing.T) {
	awsKeyCache.Lock()
	clear(awsKeyCache.m)
	awsKeyCache.Unlock()
	describeKeyCalls.Store(0)
	p, _ := newFake(nil)
	rs := collectAll(t, p)
	rsa := rs[keyARN("k-rsa")]
	if rsa.Name != "alias/signing" || rsa.State != "Enabled" || rsa.Tags["team"] != "payments" || rsa.Region != "eu-west-1" ||
		len(rsa.Crypto) != 1 || rsa.Crypto[0].Algorithm != cryptoinv.RSA || rsa.Crypto[0].Bits != 2048 ||
		rsa.Crypto[0].Usage != cryptoinv.UsageSign || rsa.Crypto[0].ManagedBy != cryptoinv.ManagedCustomer {
		t.Errorf("customer key = %+v", rsa)
	}
	managed := rs[keyARN("k-aws")]
	if managed.Name != "alias/aws/s3" || len(managed.Tags) != 0 || managed.Attributes[provider.AttrTagsUnavailable] != nil ||
		managed.Crypto[0].Algorithm != cryptoinv.AES || managed.Crypto[0].ManagedBy != cryptoinv.ManagedProvider {
		t.Errorf("AWS managed key = %+v", managed)
	}
	locked := rs[keyARN("k-locked")]
	if locked.Attributes["metadata_unavailable"] != "AccessDeniedException" || locked.Crypto != nil || locked.Name != "k-locked" {
		t.Errorf("key closed by its policy = %+v", locked)
	}
	// AWS managed keys are cached: the second sync only describes the other two.
	collectAll(t, p)
	if n := describeKeyCalls.Load(); n != 5 {
		t.Errorf("DescribeKey calls = %d, want 5", n)
	}

	p, _ = newFake(map[string]bool{"kms": true})
	err := p.Collect(context.Background(), testAWSAccount(), provider.Scope{Region: "eu-west-1", Collector: "kms.keys"}, func(provider.Resource) error { return nil })
	if !errors.Is(err, provider.ErrNoAccess) {
		t.Errorf("a role without KMS = %v, want ErrNoAccess", err)
	}
}

// Every KeySpec of the KMS API reference (https://docs.aws.amazon.com/kms/latest/APIReference/API_KeyMetadata.html) has a known family.
func TestEveryKMSKeySpecIsKnown(t *testing.T) {
	for _, spec := range []string{"RSA_2048", "RSA_3072", "RSA_4096", "ECC_NIST_P256", "ECC_NIST_P384", "ECC_NIST_P521", "ECC_SECG_P256K1",
		"SYMMETRIC_DEFAULT", "HMAC_224", "HMAC_256", "HMAC_384", "HMAC_512", "SM2", "ML_DSA_44", "ML_DSA_65", "ML_DSA_87",
		"ECC_NIST_EDWARDS25519", "ML_KEM_512", "ML_KEM_768", "ML_KEM_1024"} {
		c := kmsKeySpec(spec)
		if c.Algorithm == cryptoinv.Other || (c.Bits == 0 && c.Parameter == "") {
			t.Errorf("%s = %+v", spec, c)
		}
		if _, ok := cryptoinv.QuantumVulnerable(c.Algorithm); !ok {
			t.Errorf("%s has no quantum classification", spec)
		}
	}
}

func TestKMSKeySpecs(t *testing.T) {
	for spec, want := range map[string]provider.Crypto{
		"RSA_4096":              {Algorithm: cryptoinv.RSA, Bits: 4096},
		"ECC_NIST_P384":         {Algorithm: cryptoinv.EC, Bits: 384, Curve: "P-384"},
		"ECC_SECG_P256K1":       {Algorithm: cryptoinv.EC, Bits: 256, Curve: "secp256k1"},
		"ECC_NIST_EDWARDS25519": {Algorithm: cryptoinv.Ed25519, Bits: 256, Curve: "Ed25519"},
		"HMAC_384":              {Algorithm: cryptoinv.HMAC, Bits: 384, Parameter: "SHA-384"},
		"ML_DSA_65":             {Algorithm: cryptoinv.MLDSA, Parameter: "65"},
		"ML_KEM_768":            {Algorithm: cryptoinv.MLKEM, Parameter: "768"},
		"SYMMETRIC_DEFAULT":     {Algorithm: cryptoinv.AES, Bits: 256, Parameter: "GCM"},
		"SOMETHING_NEW":         {Algorithm: cryptoinv.Other, Parameter: "SOMETHING_NEW"},
	} {
		got := kmsKeySpec(spec)
		if got.Algorithm != want.Algorithm || got.Bits != want.Bits || got.Curve != want.Curve || got.Parameter != want.Parameter {
			t.Errorf("%s = %+v, want %+v", spec, got, want)
		}
	}
}
