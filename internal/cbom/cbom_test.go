package cbom

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// schema compiles the official CycloneDX 1.7 schema with the algorithm registry, offline.
func schema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	for _, f := range []string{"bom-1.7.schema.json", "spdx.schema.json", "jsf-0.82.schema.json", "cryptography-defs.schema.json"} {
		b, err := os.ReadFile(filepath.Join("testdata", "schema", f))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.AddResource("http://cyclonedx.org/schema/"+f, doc); err != nil {
			t.Fatal(err)
		}
	}
	s, err := c.Compile("http://cyclonedx.org/schema/bom-1.7.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func sample(now time.Time) Inventory {
	loc := func(ref, detail string) Location {
		return Location{Ref: ref, Client: "ACME", Project: "web", Account: "prod (111111111111)", Detail: detail}
	}
	past, future := now.Add(-48*time.Hour), now.Add(90*24*time.Hour)
	families := []Key{
		{Family: "rsa", Bits: 2048, Parameter: "RSASSA_PSS_SHA_256", Usage: "sign"},
		{Family: "rsa", Bits: 4096, Parameter: "RSAES_OAEP_SHA_256", Usage: "encrypt"},
		{Family: "rsa", Bits: 3072, Parameter: "RSA_SIGN_PKCS1_3072_SHA256", Usage: "sign"},
		{Family: "ec", Bits: 256, Curve: "P-256", Usage: "sign"},
		{Family: "ec", Bits: 384, Curve: "P-384", Usage: "key_agreement"},
		{Family: "ec", Bits: 256, Curve: "secp256k1", Usage: "sign"},
		{Family: "ed25519", Bits: 256, Usage: "sign"},
		{Family: "sm2", Bits: 256, Curve: "SM2", Usage: "sign"},
		{Family: "aes", Bits: 256, Parameter: "GCM", Usage: "encrypt"},
		{Family: "aes", Bits: 256, Parameter: "KWP", Usage: "wrap"},
		{Family: "hmac", Bits: 256, Parameter: "SHA-256", Usage: "mac"},
		{Family: "ml-dsa", Parameter: "65", Usage: "sign"},
		{Family: "ml-kem", Parameter: "768", Usage: "kem"},
		{Family: "slh-dsa", Parameter: "SHA2-128S", Usage: "sign"},
		{Family: "x-wing", Usage: "kem"},
		{Family: "other", Parameter: "NEW_ALG", Usage: "sign"},
	}
	states := []string{"Enabled", "Disabled", "PendingDeletion", "destroyed", "pending_generation", "enabled"}
	for i := range families {
		families[i].Name = "key-" + families[i].Family
		families[i].ManagedBy = "customer"
		families[i].State = states[i%len(states)]
		families[i].Location = loc("arn:aws:kms:eu-west-1:111111111111:key/"+string(rune('a'+i)), "")
	}
	alb := func(n string) string {
		return "arn:aws:elasticloadbalancing:eu-west-1:111111111111:loadbalancer/app/" + n + "/1"
	}
	return Inventory{
		Scope: "client:ACME", Now: now, Keys: families,
		TLS: []TLS{
			{Provider: "aws", ProviderType: "aws.elbv2.load_balancer", Policy: "ELBSecurityPolicy-TLS13-1-2-Res-PQ-2025-09", PQ: true,
				Protocols: []string{"1.2", "1.3"}, Ciphers: []string{"TLS_AES_128_GCM_SHA256", "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256"}, Location: loc(alb("api"), "HTTPS:443")},
			{Provider: "aws", ProviderType: "aws.elbv2.load_balancer", Policy: "ELBSecurityPolicy-TLS13-1-2-Res-PQ-2025-09", PQ: true,
				Protocols: []string{"1.2", "1.3"}, Ciphers: []string{"TLS_AES_128_GCM_SHA256", "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256"}, Location: loc(alb("pay"), "HTTPS:443")},
			{Provider: "aws", ProviderType: "aws.elbv2.load_balancer", Policy: "ELBSecurityPolicy-2016-08",
				Protocols: []string{"1.0", "1.1", "1.2"}, Ciphers: []string{"TLS_RSA_WITH_3DES_EDE_CBC_SHA", "UNKNOWN-CIPHER"}, Location: loc(alb("shop"), "HTTPS:443")},
			{Provider: "aws", ProviderType: "aws.cloudfront.distribution", Policy: "TLSv1", PQ: true,
				Protocols: []string{"ssl3", "1.0", "1.3"}, Ciphers: []string{"TLS_AES_256_GCM_SHA384", "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"}, Location: loc("arn:aws:cloudfront::111111111111:distribution/E1", "viewer")},
			{Provider: "gcp", ProviderType: "gcp.lb.global", Policy: "modern", PQ: true,
				Protocols: []string{"1.2"}, Ciphers: []string{"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256"}, Location: loc("projects/a/global/forwardingRules/x", "web-https-proxy")},
			{Provider: "gcp", ProviderType: "gcp.lb.global", Policy: "modern", PQ: true,
				Protocols: []string{"1.2"}, Ciphers: []string{"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384"}, Location: loc("projects/b/global/forwardingRules/y", "api-https-proxy")},
		},
		Certificates: []Certificate{
			{Key: strings.Repeat("a", 64), SHA256: strings.Repeat("a", 64), Subject: "CN=shop.example.com", Issuer: "CN=CA", Serial: "01",
				NotBefore: &past, NotAfter: &future, KeyAlgorithm: "rsa", KeyBits: 2048, Signature: "SHA256-RSA",
				Locations: []Location{loc("arn:aws:acm:eu-west-1:111111111111:certificate/1", ""), loc("arn:aws:ec2:eu-west-1:111111111111:instance/i-1", "agent web-1: /etc/nginx/shop.crt")}},
			{Key: strings.Repeat("b", 64), SHA256: strings.Repeat("b", 64), Subject: "CN=old", Issuer: "CN=old", Serial: "02",
				NotBefore: &past, NotAfter: &past, KeyAlgorithm: "ecdsa", KeyBits: 256, KeyCurve: "P-256", Signature: "ECDSA-SHA256",
				Locations: []Location{loc("agent:web-2", "/etc/old.pem")}},
			{Key: strings.Repeat("c", 64), SHA256: strings.Repeat("c", 64), Subject: "CN=pss", Issuer: "CN=CA", Serial: "03",
				NotBefore: &past, NotAfter: &future, KeyAlgorithm: "ed25519", KeyBits: 256, Signature: "SHA384-RSAPSS",
				Locations: []Location{loc("agent:web-2", "/etc/pss.pem")}},
			{Key: "loc-9", NotAfter: &future, KeyAlgorithm: "rsa", KeyBits: 2048,
				Locations: []Location{loc("agent:cluster", "shop/Certificate/web")}},
		},
	}
}

// TestBuildValidates: the output validates against the
// official CycloneDX 1.7 schema and its algorithm registry, refs resolve and nothing repeats.
func TestBuildValidates(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	if err := Write(&buf, Build(sample(now))); err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if err := schema(t).Validate(doc); err != nil {
		t.Fatalf("CBOM does not validate: %v\n%s", err, buf.String())
	}

	var bom struct {
		SpecVersion string `json:"specVersion"`
		Components  []struct {
			Ref    string `json:"bom-ref"`
			Type   string `json:"type"`
			Name   string `json:"name"`
			Crypto struct {
				AssetType string `json:"assetType"`
				Alg       *struct {
					Family string `json:"algorithmFamily"`
					PQ     *int   `json:"nistQuantumSecurityLevel"`
				} `json:"algorithmProperties"`
				Cert *struct {
					Related []struct{ Ref string }   `json:"relatedCryptographicAssets"`
					State   []struct{ State string } `json:"certificateState"`
				} `json:"certificateProperties"`
				Material *struct {
					Related []struct{ Ref string } `json:"relatedCryptographicAssets"`
				} `json:"relatedCryptoMaterialProperties"`
				Protocol *struct {
					Version string `json:"version"`
					Suites  []struct {
						Name   string   `json:"name"`
						Groups []string `json:"tlsGroups"`
					} `json:"cipherSuites"`
				} `json:"protocolProperties"`
			} `json:"cryptoProperties"`
			Evidence struct {
				Occurrences []struct{ Location string } `json:"occurrences"`
			} `json:"evidence"`
		} `json:"components"`
	}
	if err := json.Unmarshal(buf.Bytes(), &bom); err != nil {
		t.Fatal(err)
	}
	if bom.SpecVersion != "1.7" {
		t.Errorf("specVersion = %s", bom.SpecVersion)
	}
	refs, kinds := map[string]bool{}, map[string]int{}
	byName := map[string]int{}
	for i, c := range bom.Components {
		if refs[c.Ref] {
			t.Errorf("bom-ref %s repeated", c.Ref)
		}
		refs[c.Ref] = true
		if c.Type != "cryptographic-asset" {
			t.Errorf("%s has type %s", c.Ref, c.Type)
		}
		kinds[c.Crypto.AssetType]++
		byName[c.Name] = i
	}
	for _, c := range bom.Components {
		var related []struct{ Ref string }
		if c.Crypto.Cert != nil {
			related = c.Crypto.Cert.Related
		}
		if c.Crypto.Material != nil {
			related = append(related, c.Crypto.Material.Related...)
		}
		for _, r := range related {
			if !refs[r.Ref] {
				t.Errorf("%s points to missing %s", c.Ref, r.Ref)
			}
		}
	}
	// 16 keys, 4 certificates with their public keys, and protocols: PQ policy 1.2 and 1.3 (two ALBs in one),
	// 2016-08 1.0/1.1/1.2, CloudFront ssl3/1.0/1.3, two different GCP "modern" policies.
	if kinds["related-crypto-material"] != 16+4 || kinds["certificate"] != 4 || kinds["protocol"] != 2+3+3+2 {
		t.Errorf("components per kind = %v", kinds)
	}
	get := func(name string) int {
		t.Helper()
		i, ok := byName[name]
		if !ok {
			t.Fatalf("no component %q", name)
		}
		return i
	}
	if n := len(bom.Components[get("CN=shop.example.com")].Evidence.Occurrences); n != 2 {
		t.Errorf("shared certificate has %d occurrences, want 2", n)
	}
	if st := bom.Components[get("CN=old")].Crypto.Cert.State; len(st) != 1 || st[0].State != "deactivated" {
		t.Errorf("expired certificate state = %v", st)
	}
	pq := bom.Components[get("TLS 1.3 ELBSecurityPolicy-TLS13-1-2-Res-PQ-2025-09")]
	if n := len(pq.Evidence.Occurrences); n != 2 {
		t.Errorf("PQ policy has %d occurrences, want 2", n)
	}
	if s := pq.Crypto.Protocol.Suites; len(s) != 1 || s[0].Name != "TLS_AES_128_GCM_SHA256" || len(s[0].Groups) == 0 {
		t.Errorf("TLS 1.3 suites = %+v", s)
	}
	if s := bom.Components[get("TLS 1.2 ELBSecurityPolicy-TLS13-1-2-Res-PQ-2025-09")].Crypto.Protocol.Suites; len(s) != 1 || len(s[0].Groups) != 0 {
		t.Errorf("TLS 1.2 suites = %+v", s)
	}
	if v := bom.Components[get("SSL 3.0 TLSv1")].Crypto.Protocol.Version; v != "3.0" {
		t.Errorf("SSL 3.0 version = %s", v)
	}
	for name, want := range map[string]int{"ML-DSA-65": 3, "ML-KEM-768": 3, "SLH-DSA-SHA2-128S": 1, "AES-256-GCM": 5, "RSASSA-PSS-2048": 0, "ECDSA-P256": 0} {
		alg := bom.Components[get(name)].Crypto.Alg
		if alg == nil || alg.PQ == nil || *alg.PQ != want {
			t.Errorf("%s quantum level = %+v, want %d", name, alg, want)
		}
	}
	if f := bom.Components[get("X-Wing")].Crypto.Alg.Family; f != "" {
		t.Errorf("X-Wing family = %q, want none (not in the registry)", f)
	}
}

// TestEmptyScopeValidates covers a scope without keys, listeners or certificates.
func TestEmptyScopeValidates(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, Build(Inventory{Now: time.Now()})); err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema(t).Validate(doc); err != nil {
		t.Fatal(err)
	}
}
