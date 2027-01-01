package gcp

import (
	"context"
	"errors"
	"sort"
	"strings"

	compute "cloud.google.com/go/compute/apiv1"
	"cloud.google.com/go/compute/apiv1/computepb"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// GCP has no load balancer object: a gcp.lb.* resource is composed from its pieces as the console
// shows it, one per URL map, backend service or target pool reached by a forwarding rule.

// link drops the host and API version so references compare with self links:
// "https://www.googleapis.com/compute/v1/projects/p/global/urlMaps/x" → "projects/p/global/urlMaps/x".
func link(url string) string {
	if i := strings.Index(url, "projects/"); i >= 0 {
		return url[i:]
	}
	return url
}

// regionOf returns the region of a regional link, or "" for a global one.
func regionOf(l string) string {
	parts := strings.Split(link(l), "/")
	if len(parts) > 3 && parts[2] == "regions" {
		return parts[3]
	}
	return ""
}

type proxy struct {
	name, kind, urlMap, service string
	certs                       []string
	sslPolicy                   string
}

// lbPieces is every piece of the project's load balancers, by link.
type lbPieces struct {
	rules    []*computepb.ForwardingRule
	proxies  map[string]proxy
	urlMaps  map[string]*computepb.UrlMap
	services map[string]*computepb.BackendService
	buckets  map[string]*computepb.BackendBucket
	pools    map[string]*computepb.TargetPool
	certs    map[string]*computepb.SslCertificate
	// policies are the SSL policies by link; tlsDenied is set when they could not be read.
	policies  map[string]*computepb.SslPolicy
	tlsDenied string
}

func loadPieces(ctx context.Context, c *clients, project string) (*lbPieces, error) {
	p := &lbPieces{proxies: map[string]proxy{}, urlMaps: map[string]*computepb.UrlMap{}, services: map[string]*computepb.BackendService{},
		buckets: map[string]*computepb.BackendBucket{}, pools: map[string]*computepb.TargetPool{}, certs: map[string]*computepb.SslCertificate{}}
	var closers []interface{ Close() error }
	defer func() {
		for _, cl := range closers {
			_ = cl.Close()
		}
	}()
	var errs []error
	newClient := func(cl interface{ Close() error }, err error) bool {
		if err != nil {
			errs = append(errs, err)
			return false
		}
		closers = append(closers, cl)
		return true
	}
	fr, err := compute.NewForwardingRulesRESTClient(ctx, c.opts...)
	gfr, err2 := compute.NewGlobalForwardingRulesRESTClient(ctx, c.opts...)
	hp, err3 := compute.NewTargetHttpProxiesRESTClient(ctx, c.opts...)
	hsp, err4 := compute.NewTargetHttpsProxiesRESTClient(ctx, c.opts...)
	tp, err5 := compute.NewTargetTcpProxiesRESTClient(ctx, c.opts...)
	sp, err6 := compute.NewTargetSslProxiesRESTClient(ctx, c.opts...)
	um, err7 := compute.NewUrlMapsRESTClient(ctx, c.opts...)
	bs, err8 := compute.NewBackendServicesRESTClient(ctx, c.opts...)
	bb, err9 := compute.NewBackendBucketsRESTClient(ctx, c.opts...)
	pl, err10 := compute.NewTargetPoolsRESTClient(ctx, c.opts...)
	sc, err11 := compute.NewSslCertificatesRESTClient(ctx, c.opts...)
	ok := newClient(fr, err) && newClient(gfr, err2) && newClient(hp, err3) && newClient(hsp, err4) && newClient(tp, err5) &&
		newClient(sp, err6) && newClient(um, err7) && newClient(bs, err8) && newClient(bb, err9) && newClient(pl, err10) && newClient(sc, err11)
	if !ok {
		return nil, errors.Join(errs...)
	}

	steps := []func() error{
		func() error {
			it := fr.AggregatedList(ctx, &computepb.AggregatedListForwardingRulesRequest{Project: project})
			return pages(ctx, "forwardingRules.aggregatedList", it.Next, func(v compute.ForwardingRulesScopedListPair) error {
				p.rules = append(p.rules, v.Value.GetForwardingRules()...)
				return nil
			})
		},
		func() error {
			it := gfr.List(ctx, &computepb.ListGlobalForwardingRulesRequest{Project: project})
			return pages(ctx, "globalForwardingRules.list", it.Next, func(v *computepb.ForwardingRule) error {
				p.rules = append(p.rules, v)
				return nil
			})
		},
		func() error {
			it := hp.AggregatedList(ctx, &computepb.AggregatedListTargetHttpProxiesRequest{Project: project})
			return pages(ctx, "targetHttpProxies.aggregatedList", it.Next, func(v compute.TargetHttpProxiesScopedListPair) error {
				for _, x := range v.Value.GetTargetHttpProxies() {
					p.proxies[link(x.GetSelfLink())] = proxy{name: x.GetName(), kind: "http", urlMap: link(x.GetUrlMap())}
				}
				return nil
			})
		},
		func() error {
			it := hsp.AggregatedList(ctx, &computepb.AggregatedListTargetHttpsProxiesRequest{Project: project})
			return pages(ctx, "targetHttpsProxies.aggregatedList", it.Next, func(v compute.TargetHttpsProxiesScopedListPair) error {
				for _, x := range v.Value.GetTargetHttpsProxies() {
					p.proxies[link(x.GetSelfLink())] = proxy{name: x.GetName(), kind: "https", urlMap: link(x.GetUrlMap()), certs: links(x.GetSslCertificates()), sslPolicy: link(x.GetSslPolicy())}
				}
				return nil
			})
		},
		func() error {
			it := tp.AggregatedList(ctx, &computepb.AggregatedListTargetTcpProxiesRequest{Project: project})
			return pages(ctx, "targetTcpProxies.aggregatedList", it.Next, func(v compute.TargetTcpProxiesScopedListPair) error {
				for _, x := range v.Value.GetTargetTcpProxies() {
					p.proxies[link(x.GetSelfLink())] = proxy{name: x.GetName(), kind: "tcp", service: link(x.GetService())}
				}
				return nil
			})
		},
		func() error {
			it := sp.List(ctx, &computepb.ListTargetSslProxiesRequest{Project: project})
			return pages(ctx, "targetSslProxies.list", it.Next, func(x *computepb.TargetSslProxy) error {
				p.proxies[link(x.GetSelfLink())] = proxy{name: x.GetName(), kind: "ssl", service: link(x.GetService()), certs: links(x.GetSslCertificates()), sslPolicy: link(x.GetSslPolicy())}
				return nil
			})
		},
		func() error {
			it := um.AggregatedList(ctx, &computepb.AggregatedListUrlMapsRequest{Project: project})
			return pages(ctx, "urlMaps.aggregatedList", it.Next, func(v compute.UrlMapsScopedListPair) error {
				for _, x := range v.Value.GetUrlMaps() {
					p.urlMaps[link(x.GetSelfLink())] = x
				}
				return nil
			})
		},
		func() error {
			it := bs.AggregatedList(ctx, &computepb.AggregatedListBackendServicesRequest{Project: project})
			return pages(ctx, "backendServices.aggregatedList", it.Next, func(v compute.BackendServicesScopedListPair) error {
				for _, x := range v.Value.GetBackendServices() {
					p.services[link(x.GetSelfLink())] = x
				}
				return nil
			})
		},
		func() error {
			it := bb.List(ctx, &computepb.ListBackendBucketsRequest{Project: project})
			return pages(ctx, "backendBuckets.list", it.Next, func(x *computepb.BackendBucket) error {
				p.buckets[link(x.GetSelfLink())] = x
				return nil
			})
		},
		func() error {
			it := pl.AggregatedList(ctx, &computepb.AggregatedListTargetPoolsRequest{Project: project})
			return pages(ctx, "targetPools.aggregatedList", it.Next, func(v compute.TargetPoolsScopedListPair) error {
				for _, x := range v.Value.GetTargetPools() {
					p.pools[link(x.GetSelfLink())] = x
				}
				return nil
			})
		},
		func() error {
			it := sc.AggregatedList(ctx, &computepb.AggregatedListSslCertificatesRequest{Project: project})
			return pages(ctx, "sslCertificates.aggregatedList", it.Next, func(v compute.SslCertificatesScopedListPair) error {
				for _, x := range v.Value.GetSslCertificates() {
					p.certs[link(x.GetSelfLink())] = x
				}
				return nil
			})
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, err
		}
	}
	for _, px := range p.proxies {
		if px.kind != "https" && px.kind != "ssl" {
			continue
		}
		pols, err := loadSSLPolicies(ctx, c, project)
		if r := deniedReason(err); r != "" {
			// A role without the TLS permissions still collects the balancers.
			p.tlsDenied = r
		} else if err != nil {
			return nil, err
		}
		p.policies = pols
		break
	}
	return p, nil
}

func links(urls []string) []string {
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		out = append(out, link(u))
	}
	return out
}

// lb is one composed load balancer.
type lb struct {
	root, kind, lbType, scheme string
	rules                      []*computepb.ForwardingRule
	proxies                    []proxy
}

// rootOf follows a forwarding rule to the root of its load balancer.
func (p *lbPieces) rootOf(r *computepb.ForwardingRule) (root, kind, lbType string, px *proxy) {
	if t := link(r.GetTarget()); t != "" {
		if pr, ok := p.proxies[t]; ok {
			if pr.urlMap != "" {
				return pr.urlMap, "url_map", "application", &pr
			}
			return pr.service, "backend_service", "proxy", &pr
		}
		if _, ok := p.pools[t]; ok {
			return t, "target_pool", "passthrough", nil
		}
		// Target instances, VPN gateways, PSC and gRPC proxies are not load balancers.
		return "", "", "", nil
	}
	if bs := link(r.GetBackendService()); bs != "" {
		return bs, "backend_service", "passthrough", nil
	}
	return "", "", "", nil
}

func collectLoadBalancers(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	p, err := loadPieces(ctx, c, project)
	if err != nil {
		return err
	}
	lbs := map[string]*lb{}
	seen := map[string]bool{}
	for _, r := range p.rules {
		// aggregatedList also returns the global rules.
		if self := link(r.GetSelfLink()); seen[self] || r.GetLoadBalancingScheme() == "INTERNAL_SELF_MANAGED" {
			continue
		} else if self != "" {
			seen[self] = true
		}
		root, kind, lbType, px := p.rootOf(r)
		if root == "" {
			continue
		}
		l := lbs[root]
		if l == nil {
			l = &lb{root: root, kind: kind, lbType: lbType, scheme: r.GetLoadBalancingScheme()}
			lbs[root] = l
		}
		l.rules = append(l.rules, r)
		if px != nil && !slicesContainsProxy(l.proxies, px.name) {
			l.proxies = append(l.proxies, *px)
		}
	}
	roots := make([]string, 0, len(lbs))
	for k := range lbs {
		roots = append(roots, k)
	}
	sort.Strings(roots)
	usedBy := map[string][]string{}
	for _, k := range roots {
		r, backends, ok := p.loadBalancer(lbs[k])
		if !ok {
			continue
		}
		for _, b := range backends {
			usedBy[b] = append(usedBy[b], r.Name)
		}
		if err := emit(r); err != nil {
			return err
		}
	}
	return p.emitCDN(usedBy, emit)
}

func slicesContainsProxy(ps []proxy, name string) bool {
	for _, p := range ps {
		if p.name == name {
			return true
		}
	}
	return false
}

// backendsOf lists the backend services and buckets a URL map routes to.
func backendsOf(m *computepb.UrlMap) []string {
	var out []string
	add := func(s string) {
		if s = link(s); s != "" && !contains(out, s) {
			out = append(out, s)
		}
	}
	add(m.GetDefaultService())
	for _, pm := range m.GetPathMatchers() {
		add(pm.GetDefaultService())
		for _, pr := range pm.GetPathRules() {
			add(pr.GetService())
		}
		for _, rr := range pm.GetRouteRules() {
			add(rr.GetService())
			for _, w := range rr.GetRouteAction().GetWeightedBackendServices() {
				add(w.GetBackendService())
			}
		}
	}
	return out
}

func (p *lbPieces) loadBalancer(l *lb) (provider.Resource, []string, bool) {
	var name, rootID, selfLink string
	var backends []string
	attrs := map[string]any{"lb_type": l.lbType, "scheme": l.scheme, "root_kind": l.kind}
	switch l.kind {
	case "url_map":
		m, ok := p.urlMaps[l.root]
		if !ok {
			return provider.Resource{}, nil, false
		}
		name, rootID, selfLink = m.GetName(), id(m.GetId()), m.GetSelfLink()
		backends = backendsOf(m)
		attrs["redirect_only"] = m.GetDefaultUrlRedirect() != nil && len(backends) == 0
	case "backend_service":
		s, ok := p.services[l.root]
		if !ok {
			return provider.Resource{}, nil, false
		}
		name, rootID, selfLink = s.GetName(), id(s.GetId()), s.GetSelfLink()
		backends = []string{l.root}
	case "target_pool":
		tp := p.pools[l.root]
		name, rootID, selfLink = tp.GetName(), id(tp.GetId()), tp.GetSelfLink()
		attrs["instances"] = lastSegments(tp.GetInstances())
	}

	var ips ipSet
	tags := map[string]string{}
	var rules []map[string]any
	for _, r := range l.rules {
		kind := provider.IPPublic
		if strings.HasPrefix(r.GetLoadBalancingScheme(), "INTERNAL") {
			kind = provider.IPPrivate
		}
		ips.add(r.GetIPAddress(), kind)
		for k, v := range r.GetLabels() {
			tags[k] = v
		}
		rules = append(rules, map[string]any{
			"name": r.GetName(), "ip": r.GetIPAddress(), "protocol": r.GetIPProtocol(), "port_range": r.GetPortRange(),
			"ports": r.GetPorts(), "region": regionOf(r.GetSelfLink()), "network_tier": r.GetNetworkTier(),
		})
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i]["name"].(string) < rules[j]["name"].(string) })
	var fqdns []string
	var proxies []map[string]any
	sort.Slice(l.proxies, func(i, j int) bool { return l.proxies[i].name < l.proxies[j].name })
	for _, px := range l.proxies {
		var certs []string
		for _, cl := range px.certs {
			certs = append(certs, lastSegment(cl))
			for _, d := range p.domains(cl) {
				if !contains(fqdns, d) {
					fqdns = append(fqdns, d)
				}
			}
		}
		proxies = append(proxies, map[string]any{"name": px.name, "kind": px.kind, "certificates": certs})
	}
	var backendAttrs []map[string]any
	for _, b := range backends {
		entry := map[string]any{"name": lastSegment(b), "region": regionOf(b)}
		if s, ok := p.services[b]; ok {
			entry["kind"], entry["protocol"], entry["cdn"] = "backend_service", s.GetProtocol(), s.GetEnableCDN()
			entry["groups"] = lastSegments(groups(s))
		} else if bk, ok := p.buckets[b]; ok {
			entry["kind"], entry["bucket"], entry["cdn"] = "backend_bucket", bk.GetBucketName(), bk.GetEnableCdn()
		}
		backendAttrs = append(backendAttrs, entry)
	}
	attrs["forwarding_rules"], attrs["target_proxies"], attrs["backends"] = rules, proxies, backendAttrs
	var crypto []provider.Crypto
	var tls []map[string]any
	for _, px := range l.proxies {
		if px.kind != "https" && px.kind != "ssl" {
			continue
		}
		if p.tlsDenied != "" {
			attrs[provider.AttrTLSUnavailable] = p.tlsDenied
			break
		}
		e, a := proxyTLS(px.name, p.policies[px.sslPolicy])
		crypto, tls = append(crypto, e), append(tls, a)
	}
	if len(tls) > 0 && attrs[provider.AttrTLSUnavailable] == nil {
		attrs["tls"] = tls
	} else {
		crypto = nil
	}

	typ, region := typeGlobalLB, provider.Global
	if r := regionOf(l.root); r != "" {
		typ, region = typeRegionalLB, r
	}
	return provider.Resource{
		ProviderType: typ, NativeID: l.kind + ":" + rootID, ARNOrSelfLink: selfLink, Name: name, Region: region,
		IPs: ips.ips, FQDNs: fqdns, Tags: tags, Attributes: attrs, Crypto: crypto,
	}, backends, true
}

func lastSegments(urls []string) []string {
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		out = append(out, lastSegment(u))
	}
	return out
}

func groups(s *computepb.BackendService) []string {
	var out []string
	for _, b := range s.GetBackends() {
		out = append(out, b.GetGroup())
	}
	return out
}

// domains are the names a certificate serves; wildcards are kept only in the certificate attributes.
func (p *lbPieces) domains(cert string) []string {
	c, ok := p.certs[cert]
	if !ok {
		return nil
	}
	names := c.GetManaged().GetDomains()
	if len(names) == 0 {
		names = c.GetSubjectAlternativeNames()
	}
	var out []string
	for _, n := range names {
		if n = strings.TrimSuffix(lower(n), "."); n != "" && !strings.HasPrefix(n, "*") {
			out = append(out, n)
		}
	}
	return out
}

// emitCDN emits the backends with Cloud CDN enabled.
func (p *lbPieces) emitCDN(usedBy map[string][]string, emit func(provider.Resource) error) error {
	keys := make([]string, 0, len(p.services)+len(p.buckets))
	for k, s := range p.services {
		if s.GetEnableCDN() {
			keys = append(keys, k)
		}
	}
	for k, b := range p.buckets {
		if b.GetEnableCdn() {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		lbsUsing := usedBy[k]
		sort.Strings(lbsUsing)
		r := provider.Resource{Region: provider.Global, Attributes: map[string]any{"load_balancers": lbsUsing}}
		if s, ok := p.services[k]; ok {
			r.ProviderType, r.NativeID, r.ARNOrSelfLink, r.Name = typeCDNService, id(s.GetId()), s.GetSelfLink(), s.GetName()
			r.Attributes["cache_mode"] = s.GetCdnPolicy().GetCacheMode()
			r.Attributes["groups"] = lastSegments(groups(s))
			r.CreatedAt = created(s.GetCreationTimestamp())
		} else {
			b := p.buckets[k]
			r.ProviderType, r.NativeID, r.ARNOrSelfLink, r.Name = typeCDNBucket, id(b.GetId()), b.GetSelfLink(), b.GetName()
			r.Attributes["cache_mode"] = b.GetCdnPolicy().GetCacheMode()
			r.Attributes["bucket"] = b.GetBucketName()
			r.CreatedAt = created(b.GetCreationTimestamp())
		}
		if err := emit(r); err != nil {
			return err
		}
	}
	return nil
}
