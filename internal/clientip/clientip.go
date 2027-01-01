// Package clientip finds the client address of a request behind trusted reverse proxies.
package clientip

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

// Resolver trusts X-Forwarded-For and X-Forwarded-Proto only from the listed proxies.
type Resolver struct {
	trusted []netip.Prefix
}

// Parse reads addresses or CIDR prefixes, such as "10.0.0.0/8" or "192.0.2.10".
func Parse(list []string) (Resolver, error) {
	var r Resolver
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			a, aerr := netip.ParseAddr(s)
			if aerr != nil {
				return Resolver{}, fmt.Errorf("invalid trusted proxy %q: use an address or a CIDR prefix", s)
			}
			p = netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen())
		}
		r.trusted = append(r.trusted, p.Masked())
	}
	return r, nil
}

func (r Resolver) isTrusted(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range r.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func peer(req *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(req.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap(), true
}

// IP returns the client address: the peer, or the rightmost untrusted X-Forwarded-For entry
// when the peer is a trusted proxy. It is invalid when RemoteAddr cannot be parsed.
func (r Resolver) IP(req *http.Request) netip.Addr {
	a, ok := peer(req)
	if !ok || !r.isTrusted(a) {
		return a
	}
	hops := strings.Split(strings.Join(req.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		h, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return a
		}
		a = h.Unmap()
		if !r.isTrusted(a) {
			return a
		}
	}
	return a
}

// HTTPS reports whether the client used TLS, directly or through a trusted proxy.
func (r Resolver) HTTPS(req *http.Request) bool {
	if req.TLS != nil {
		return true
	}
	a, ok := peer(req)
	return ok && r.isTrusted(a) && req.Header.Get("X-Forwarded-Proto") == "https"
}
