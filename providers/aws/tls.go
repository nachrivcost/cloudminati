package aws

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbtypes "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptoinv"
)

// deniedCode is the error code when the role lacks a permission, or "".
func deniedCode(err error) string {
	switch c := errorCode(err); c {
	case "AccessDenied", "AccessDeniedException", "UnauthorizedOperation":
		return c
	}
	return ""
}

type tlsPolicy struct {
	protocols, ciphers []string
}

// sslPolicies lists the ELB security policies of a region; the API returns them all without
// arguments (https://docs.aws.amazon.com/elasticloadbalancing/latest/APIReference/API_DescribeSSLPolicies.html).
func sslPolicies(ctx context.Context, c *clients) (map[string]tlsPolicy, error) {
	out := map[string]tlsPolicy{}
	var marker *string
	for {
		page, err := c.elb.DescribeSSLPolicies(ctx, &elb.DescribeSSLPoliciesInput{Marker: marker})
		if err != nil {
			return nil, err
		}
		for _, p := range page.SslPolicies {
			cs := slices.Clone(p.Ciphers)
			sort.SliceStable(cs, func(i, j int) bool { return aws.ToInt32(cs[i].Priority) < aws.ToInt32(cs[j].Priority) })
			var names []string
			for _, ci := range cs {
				names = append(names, aws.ToString(ci.Name))
			}
			out[aws.ToString(p.Name)] = tlsPolicy{protocols: cryptoinv.SortProtocols(p.SslProtocols), ciphers: cryptoinv.Ciphers(names)}
		}
		if aws.ToString(page.NextMarker) == "" {
			return out, nil
		}
		marker = page.NextMarker
	}
}

// addLoadBalancerTLS adds the HTTPS and TLS listeners of each load balancer with their policy.
// Without permission the balancers are still collected, marked tls_unavailable.
func addLoadBalancerTLS(ctx context.Context, c *clients, all []provider.Resource) error {
	var policies map[string]tlsPolicy
	for i := range all {
		r := &all[i]
		var entries []provider.Crypto
		pg := elb.NewDescribeListenersPaginator(c.elb, &elb.DescribeListenersInput{LoadBalancerArn: aws.String(r.ARNOrSelfLink), PageSize: aws.Int32(400)})
		denied := ""
		for pg.HasMorePages() {
			out, err := pg.NextPage(ctx)
			if code := deniedCode(err); code != "" {
				denied = code
				break
			}
			if err != nil {
				return wrap("DescribeListeners", err)
			}
			for _, l := range out.Listeners {
				if l.Protocol != elbtypes.ProtocolEnumHttps && l.Protocol != elbtypes.ProtocolEnumTls {
					continue
				}
				policy := aws.ToString(l.SslPolicy)
				entries = append(entries, provider.Crypto{
					Kind: provider.CryptoTLS, Name: string(l.Protocol) + ":" + strconv.Itoa(int(aws.ToInt32(l.Port))), Policy: policy,
					// The API gives no key exchange groups; the -PQ- policies add ML-KEM hybrids on TLS 1.3 (https://docs.aws.amazon.com/elasticloadbalancing/latest/application/describe-ssl-policies.html).
					PQ: strings.Contains(policy, "-PQ-"),
				})
			}
		}
		if denied == "" && len(entries) > 0 && policies == nil {
			p, err := sslPolicies(ctx, c)
			if code := deniedCode(err); code != "" {
				denied = code
			} else if err != nil {
				return wrap("DescribeSSLPolicies", err)
			}
			policies = p
		}
		if denied != "" {
			r.Attributes[provider.AttrTLSUnavailable] = denied
			continue
		}
		sort.Slice(entries, func(a, b int) bool { return entries[a].Name < entries[b].Name })
		for j := range entries {
			p := policies[entries[j].Policy]
			entries[j].Protocols, entries[j].Ciphers = p.protocols, p.ciphers
		}
		setTLS(r, entries)
	}
	return nil
}

// setTLS stores the entries and the tracked "tls" attribute: listener and policy, sorted.
func setTLS(r *provider.Resource, entries []provider.Crypto) {
	if len(entries) == 0 {
		return
	}
	list := make([]map[string]any, len(entries))
	for i, e := range entries {
		list[i] = map[string]any{"listener": e.Name, "policy": e.Policy}
	}
	r.Attributes["tls"] = list
	r.Crypto = entries
}

// CloudFront security policies (https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/secure-connections-supported-viewer-protocols-ciphers.html), oldest first; each mask below marks with 1 the policies
// that accept a protocol or cipher, in this order.
var cloudFrontPolicies = []string{"SSLv3", "TLSv1", "TLSv1_2016", "TLSv1.1_2016", "TLSv1.2_2018", "TLSv1.2_2019", "TLSv1.2_2021", "TLSv1.2_2025", "TLSv1.3_2025"}

var cloudFrontProtocols = []struct{ name, mask string }{
	{"ssl3", "100000000"}, {"1.0", "111000000"}, {"1.1", "111100000"}, {"1.2", "111111110"}, {"1.3", "111111111"},
}

var cloudFrontCiphers = []struct{ name, mask string }{
	{"TLS_AES_128_GCM_SHA256", "111111111"},
	{"TLS_AES_256_GCM_SHA384", "111111111"},
	{"TLS_CHACHA20_POLY1305_SHA256", "111111101"},
	{"ECDHE-ECDSA-AES128-GCM-SHA256", "111111110"},
	{"ECDHE-ECDSA-AES128-SHA256", "111111000"},
	{"ECDHE-ECDSA-AES128-SHA", "111100000"},
	{"ECDHE-ECDSA-AES256-GCM-SHA384", "111111110"},
	{"ECDHE-ECDSA-CHACHA20-POLY1305", "111111100"},
	{"ECDHE-ECDSA-AES256-SHA384", "111111000"},
	{"ECDHE-ECDSA-AES256-SHA", "111100000"},
	{"ECDHE-RSA-AES128-GCM-SHA256", "111111110"},
	{"ECDHE-RSA-AES128-SHA256", "111111000"},
	{"ECDHE-RSA-AES128-SHA", "111100000"},
	{"ECDHE-RSA-AES256-GCM-SHA384", "111111110"},
	{"ECDHE-RSA-CHACHA20-POLY1305", "111111100"},
	{"ECDHE-RSA-AES256-SHA384", "111111000"},
	{"ECDHE-RSA-AES256-SHA", "111100000"},
	{"AES128-GCM-SHA256", "111110000"},
	{"AES256-GCM-SHA384", "111110000"},
	{"AES128-SHA256", "111110000"},
	{"AES256-SHA", "111100000"},
	{"AES128-SHA", "111100000"},
	{"DES-CBC3-SHA", "110000000"},
	{"RC4-MD5", "100000000"},
}

// cloudFrontTLS is the viewer TLS of a distribution; with the default certificate CloudFront
// applies TLSv1. Every policy accepts TLS 1.3 with post-quantum key exchange (https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/secure-connections-supported-viewer-protocols-ciphers.html).
func cloudFrontTLS(minimum string, defaultCert bool) provider.Crypto {
	policy := minimum
	if defaultCert || policy == "" {
		policy = "TLSv1"
	}
	e := provider.Crypto{Kind: provider.CryptoTLS, Name: "viewer", Policy: policy, PQ: true}
	i := slices.Index(cloudFrontPolicies, policy)
	if i < 0 {
		return e
	}
	for _, p := range cloudFrontProtocols {
		if p.mask[i] == '1' {
			e.Protocols = append(e.Protocols, p.name)
		}
	}
	var cs []string
	for _, c := range cloudFrontCiphers {
		if c.mask[i] == '1' {
			cs = append(cs, c.name)
		}
	}
	e.Ciphers = cryptoinv.Ciphers(cs)
	return e
}
