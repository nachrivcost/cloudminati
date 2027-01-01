package gcp

import (
	"context"
	"errors"
	"net/http"

	compute "cloud.google.com/go/compute/apiv1"
	"cloud.google.com/go/compute/apiv1/computepb"
	"github.com/googleapis/gax-go/v2/apierror"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

// deniedReason is the reason when the credential lacks a permission (HTTP 403 that is not a
// disabled API), or "".
func deniedReason(err error) string {
	var ae *apierror.APIError
	if errors.As(err, &ae) && ae.HTTPCode() == http.StatusForbidden && !serviceDisabled(err) {
		return "PERMISSION_DENIED"
	}
	return ""
}

// loadSSLPolicies reads the global and regional SSL policies of the project (https://docs.cloud.google.com/compute/docs/reference/rest/v1/sslPolicies/aggregatedList).
func loadSSLPolicies(ctx context.Context, c *clients, project string) (map[string]*computepb.SslPolicy, error) {
	cl, err := compute.NewSslPoliciesRESTClient(ctx, c.opts...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = cl.Close() }()
	out := map[string]*computepb.SslPolicy{}
	it := cl.AggregatedList(ctx, &computepb.AggregatedListSslPoliciesRequest{Project: project})
	err = pages(ctx, "sslPolicies.aggregatedList", it.Next, func(v compute.SslPoliciesScopedListPair) error {
		for _, x := range v.Value.GetSslPolicies() {
			out[link(x.GetSelfLink())] = x
		}
		return nil
	})
	return out, err
}

// gcpProfiles lists, per TLS 1.2 suite, the pre-configured profiles that enable it:
// COMPATIBLE, MODERN, RESTRICTED and FIPS_202205 (https://docs.cloud.google.com/load-balancing/docs/ssl-policies-concepts).
var gcpProfiles = []string{"COMPATIBLE", "MODERN", "RESTRICTED", "FIPS_202205"}

var gcpCiphers = []struct{ name, mask string }{
	{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256", "1111"},
	{"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384", "1111"},
	{"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256", "1110"},
	{"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256", "1111"},
	{"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384", "1111"},
	{"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256", "1110"},
	{"TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA", "1100"},
	{"TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA", "1100"},
	{"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA", "1100"},
	{"TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA", "1100"},
	{"TLS_RSA_WITH_AES_128_GCM_SHA256", "1000"},
	{"TLS_RSA_WITH_AES_256_GCM_SHA384", "1000"},
	{"TLS_RSA_WITH_AES_128_CBC_SHA", "1000"},
	{"TLS_RSA_WITH_AES_256_CBC_SHA", "1000"},
	{"TLS_RSA_WITH_3DES_EDE_CBC_SHA", "1000"},
}

// gcpDefaultPolicy is what a proxy without SSL policy applies: COMPATIBLE from TLS 1.0.
const gcpDefaultPolicy = "default"

// proxyTLS is the TLS of an HTTPS or SSL proxy with its policy, or the default one.
func proxyTLS(name string, pol *computepb.SslPolicy) (provider.Crypto, map[string]any) {
	profile, minTLS, policy := "COMPATIBLE", "TLS_1_0", gcpDefaultPolicy
	var features []string
	pq := true
	if pol != nil {
		policy = pol.GetName()
		if p := pol.GetProfile(); p != "" {
			profile = p
		}
		if m := pol.GetMinTlsVersion(); m != "" {
			minTLS = m
		}
		features = pol.GetEnabledFeatures()
		if len(features) == 0 && profile == "CUSTOM" {
			features = pol.GetCustomFeatures()
		}
		// X25519MLKEM768 is on unless the policy defers it (https://docs.cloud.google.com/load-balancing/docs/ssl-policies-concepts).
		pq = pol.GetPostQuantumKeyExchange() != "DEFERRED"
	}
	if len(features) == 0 {
		for i, p := range gcpProfiles {
			if p != profile {
				continue
			}
			for _, c := range gcpCiphers {
				if c.mask[i] == '1' {
					features = append(features, c.name)
				}
			}
		}
	}
	tls13 := cryptoinv.TLS13Ciphers
	if profile == "FIPS_202205" {
		tls13 = tls13[:2]
	}
	e := provider.Crypto{
		Kind: provider.CryptoTLS, Name: name, Policy: policy, Protocols: cryptoinv.From(cryptoinv.Protocol(minTLS)),
		Ciphers: cryptoinv.Ciphers(append(append([]string{}, tls13...), features...)), PQ: pq,
	}
	return e, map[string]any{"listener": name, "policy": policy, "profile": profile, "min_tls": minTLS}
}
