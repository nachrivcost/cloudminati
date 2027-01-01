// Package cbom writes the cryptographic inventory of a scope as a CycloneDX 1.7 CBOM.
package cbom

import (
	"crypto/rand"
	"fmt"
	"io"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	cdx "github.com/CycloneDX/cyclonedx-go"

	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

// MediaType is the content type of the file.
const MediaType = "application/vnd.cyclonedx+json"

// Location is where an asset was found.
type Location struct {
	// Ref is the ARN or self link of the resource, or agent:<name>:<path> for what an agent read.
	Ref                      string
	Client, Project, Account string
	// Detail names the listener, proxy or Kubernetes object.
	Detail string
}

// Key is a KMS or Cloud KMS key.
type Key struct {
	Name, Family, Curve, Parameter, Usage, ManagedBy, State string
	Bits                                                    int
	Location                                                Location
}

// TLS is a listener or proxy and its policy.
type TLS struct {
	Provider, ProviderType, Policy string
	Protocols, Ciphers             []string
	PQ                             bool
	Location                       Location
}

// Certificate is a certificate by fingerprint, or a cert-manager Certificate without one.
type Certificate struct {
	// Key is the SHA-256 fingerprint, or loc-<id>.
	Key, SHA256, Subject, Issuer, Serial string
	NotBefore, NotAfter                  *time.Time
	KeyAlgorithm, KeyCurve, Signature    string
	KeyBits                              int
	Locations                            []Location
}

// Inventory is what goes into the CBOM.
type Inventory struct {
	// Scope names the client, project or account, or is empty for the instance.
	Scope        string
	Keys         []Key
	TLS          []TLS
	Certificates []Certificate
	Now          time.Time
}

type builder struct {
	algorithms map[string]cdx.Component
	components []cdx.Component
}

func (b *builder) algorithm(a algorithm) string {
	r := ref(a.name)
	if _, ok := b.algorithms[r]; !ok {
		props := a.props
		b.algorithms[r] = cdx.Component{
			BOMRef: r, Type: cdx.ComponentTypeCryptographicAsset, Name: a.name,
			CryptoProperties: &cdx.CryptoProperties{AssetType: cdx.CryptoAssetTypeAlgorithm, AlgorithmProperties: &props},
		}
	}
	return r
}

func evidence(locs []Location) *cdx.Evidence {
	occ := make([]cdx.EvidenceOccurrence, 0, len(locs))
	for _, l := range locs {
		var ctx []string
		for _, kv := range [][2]string{{"client", l.Client}, {"project", l.Project}, {"account", l.Account}, {"at", l.Detail}} {
			if kv[1] != "" {
				ctx = append(ctx, kv[0]+"="+kv[1])
			}
		}
		occ = append(occ, cdx.EvidenceOccurrence{Location: l.Ref, AdditionalContext: strings.Join(ctx, "; ")})
	}
	sort.Slice(occ, func(i, j int) bool {
		return occ[i].Location+occ[i].AdditionalContext < occ[j].Location+occ[j].AdditionalContext
	})
	return &cdx.Evidence{Occurrences: &occ}
}

// keyState maps the states of AWS KMS and Cloud KMS to NIST SP 800-57.
func keyState(s string) cdx.CryptoKeyState {
	switch strings.ToLower(strings.ReplaceAll(s, "_", "")) {
	case "enabled":
		return cdx.CryptoKeyStateActive
	case "disabled", "unavailable":
		return cdx.CryptoKeyStateSuspended
	case "pendingdeletion", "destroyscheduled", "pendingreplicadeletion":
		return cdx.CryptoKeyStateDeactivated
	case "destroyed":
		return cdx.CryptoKeyStateDestroyed
	case "pendingimport", "pendinggeneration", "creating":
		return cdx.CryptoKeyStatePreActivation
	}
	return ""
}

func materialType(family string) cdx.RelatedCryptoMaterialType {
	if family == cryptoinv.AES || family == cryptoinv.HMAC {
		return cdx.RelatedCryptoMaterialTypeSecretKey
	}
	return cdx.RelatedCryptoMaterialTypePrivateKey
}

func (b *builder) keys(keys []Key) {
	for _, k := range keys {
		alg := b.algorithm(keyAlgorithm(k.Family, k.Bits, k.Curve, k.Parameter, k.Usage))
		p := &cdx.RelatedCryptoMaterialProperties{
			Type: materialType(k.Family), ID: k.Location.Ref, State: keyState(k.State),
			RelatedCryptographicAssets: &[]cdx.RelatedCryptographicAsset{{Type: "algorithm", Ref: alg}},
		}
		if k.Bits > 0 {
			p.Size = intp(k.Bits)
		}
		b.components = append(b.components, cdx.Component{
			BOMRef: "crypto/key/" + k.Location.Ref, Type: cdx.ComponentTypeCryptographicAsset, Name: k.Name,
			Properties:       &[]cdx.Property{{Name: "cloudminati:managed_by", Value: k.ManagedBy}},
			CryptoProperties: &cdx.CryptoProperties{AssetType: cdx.CryptoAssetTypeRelatedCryptoMaterial, RelatedCryptoMaterialProperties: p},
			Evidence:         evidence([]Location{k.Location}),
		})
	}
}

// protocols writes one component per policy and version; a custom policy name can repeat across
// projects with other settings, so the ciphers are part of the identity.
func (b *builder) protocols(entries []TLS) {
	type group struct {
		tls     TLS
		version string
		locs    []Location
	}
	groups := map[string]*group{}
	var order []string
	for _, t := range entries {
		for _, v := range t.Protocols {
			id := strings.Join([]string{t.Provider, t.Policy, v, fmt.Sprint(t.PQ), strings.Join(t.Ciphers, ",")}, "|")
			g, ok := groups[id]
			if !ok {
				g = &group{tls: t, version: v}
				groups[id] = g
				order = append(order, id)
			}
			g.locs = append(g.locs, t.Location)
		}
	}
	sort.Strings(order)
	seen := map[string]int{}
	for _, id := range order {
		g := groups[id]
		name := strings.TrimSpace(fmt.Sprintf("TLS %s %s", g.version, g.tls.Policy))
		r := "crypto/protocol/" + g.tls.Provider + "/" + g.tls.Policy + "/" + g.version
		if seen[r]++; seen[r] > 1 {
			r = fmt.Sprintf("%s/%d", r, seen[r])
		}
		var groupsPQ []string
		if g.tls.PQ {
			groupsPQ = tlsGroups(g.tls.Provider, g.tls.ProviderType)
		}
		suites := suitesFor(g.version, g.tls.Ciphers, groupsPQ)
		p := &cdx.CryptoProtocolProperties{Type: cdx.CryptoProtocolTypeTLS, Version: g.version}
		if g.version == "ssl3" {
			p.Version = "3.0"
			name = strings.Replace(name, "TLS ssl3", "SSL 3.0", 1)
		}
		if len(suites) > 0 {
			p.CipherSuites = &suites
		}
		b.components = append(b.components, cdx.Component{
			BOMRef: r, Type: cdx.ComponentTypeCryptographicAsset, Name: name,
			CryptoProperties: &cdx.CryptoProperties{AssetType: cdx.CryptoAssetTypeProtocol, ProtocolProperties: p},
			Evidence:         evidence(g.locs),
		})
	}
}

func stamp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func (b *builder) certificates(certs []Certificate, now time.Time) {
	for _, c := range certs {
		r := "crypto/certificate/" + c.Key
		var related []cdx.RelatedCryptographicAsset
		if c.Signature != "" {
			related = append(related, cdx.RelatedCryptographicAsset{Type: "algorithm", Ref: b.algorithm(signatureAlgorithm(c.Signature))})
		}
		if c.KeyAlgorithm != "" {
			family := certKeyFamily(c.KeyAlgorithm)
			alg := b.algorithm(keyAlgorithm(family, c.KeyBits, c.KeyCurve, "", cryptoinv.UsageSign))
			pub := r + "/public-key"
			p := &cdx.RelatedCryptoMaterialProperties{
				Type:                       cdx.RelatedCryptoMaterialTypePublicKey,
				RelatedCryptographicAssets: &[]cdx.RelatedCryptographicAsset{{Type: "algorithm", Ref: alg}},
			}
			if c.KeyBits > 0 {
				p.Size = intp(c.KeyBits)
			}
			b.components = append(b.components, cdx.Component{
				BOMRef: pub, Type: cdx.ComponentTypeCryptographicAsset, Name: "Public key of " + certName(c),
				CryptoProperties: &cdx.CryptoProperties{AssetType: cdx.CryptoAssetTypeRelatedCryptoMaterial, RelatedCryptoMaterialProperties: p},
			})
			related = append(related, cdx.RelatedCryptographicAsset{Type: "publicKey", Ref: pub})
		}
		p := &cdx.CertificateProperties{
			SerialNumber: c.Serial, SubjectName: c.Subject, IssuerName: c.Issuer,
			NotValidBefore: stamp(c.NotBefore), NotValidAfter: stamp(c.NotAfter), CertificateFormat: "X.509",
		}
		if c.SHA256 != "" {
			p.Fingerprint = &cdx.Hash{Algorithm: cdx.HashAlgoSHA256, Value: c.SHA256}
		}
		if c.NotAfter != nil {
			st := cdx.CertificateStateActive
			if c.NotAfter.Before(now) {
				st = cdx.CertificateStateDeactivated
			}
			p.CertificateState = &[]cdx.CertificateState{{Predefined: &cdx.PredefinedCertificateState{State: st}}}
		}
		if len(related) > 0 {
			p.RelatedCryptographicAssets = &related
		}
		b.components = append(b.components, cdx.Component{
			BOMRef: r, Type: cdx.ComponentTypeCryptographicAsset, Name: certName(c),
			CryptoProperties: &cdx.CryptoProperties{AssetType: cdx.CryptoAssetTypeCertificate, CertificateProperties: p},
			Evidence:         evidence(c.Locations),
		})
	}
}

func certName(c Certificate) string {
	if c.Subject != "" {
		return c.Subject
	}
	if len(c.Locations) > 0 && c.Locations[0].Detail != "" {
		return c.Locations[0].Detail
	}
	return c.Key
}

func serial() string {
	var u [16]byte
	_, _ = rand.Read(u[:])
	u[6], u[8] = u[6]&0x0f|0x40, u[8]&0x3f|0x80
	return fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:])
}

func toolVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return ""
}

// Build returns the CBOM of an inventory.
func Build(inv Inventory) *cdx.BOM {
	if inv.Now.IsZero() {
		inv.Now = time.Now()
	}
	b := &builder{algorithms: map[string]cdx.Component{}}
	b.keys(inv.Keys)
	b.protocols(inv.TLS)
	b.certificates(inv.Certificates, inv.Now)
	algs := make([]cdx.Component, 0, len(b.algorithms))
	for _, a := range b.algorithms {
		algs = append(algs, a)
	}
	sort.Slice(algs, func(i, j int) bool { return algs[i].BOMRef < algs[j].BOMRef })
	components := append(algs, b.components...)

	bom := cdx.NewBOM()
	bom.SerialNumber = serial()
	tool := cdx.Component{Type: cdx.ComponentTypeApplication, Name: "Cloudminati", Version: toolVersion()}
	bom.Metadata = &cdx.Metadata{Timestamp: inv.Now.UTC().Format(time.RFC3339), Tools: &cdx.ToolsChoice{Components: &[]cdx.Component{tool}}}
	if inv.Scope != "" {
		bom.Metadata.Properties = &[]cdx.Property{{Name: "cloudminati:scope", Value: inv.Scope}}
	}
	bom.Components = &components
	return bom
}

// Write encodes the CBOM as CycloneDX 1.7 JSON. EncodeVersion is avoided: in v0.12.0 its gob copy
// drops pointers to zero (a quantum level of 0) and it turns cryptographic-asset into application.
func Write(w io.Writer, bom *cdx.BOM) error {
	bom.SpecVersion = cdx.SpecVersion1_7
	return cdx.NewBOMEncoder(w, cdx.BOMFileFormatJSON).SetPretty(true).Encode(bom)
}
