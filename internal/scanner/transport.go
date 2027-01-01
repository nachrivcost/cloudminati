package scanner

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// cgnat is RFC 6598 shared address space, not covered by netip's IsPrivate.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// special are the other ranges that are not the public Internet (IANA special-purpose registries).
var special = []netip.Prefix{
	cgnat, netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

// nat64 embeds an IPv4 address in its last four bytes (RFC 6052).
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// public reports whether a registry may be reached at a: not loopback, private, link-local,
// shared, multicast, reserved or unspecified, unless an allowed network contains it.
func public(a netip.Addr, allowed []netip.Prefix) bool {
	a = a.Unmap()
	for _, p := range allowed {
		if p.Contains(a) {
			return true
		}
	}
	if nat64.Contains(a) {
		b := a.As16()
		return public(netip.AddrFrom4([4]byte(b[12:])), allowed)
	}
	for _, p := range special {
		if p.Contains(a) {
			return false
		}
	}
	return a.IsGlobalUnicast() && !a.IsPrivate()
}

// ErrInternalAddress means a registry resolved to an internal address that is not allowed.
type ErrInternalAddress struct{ Addr string }

func (e ErrInternalAddress) Error() string {
	return fmt.Sprintf("the registry is on an internal address (%s); add it to CLOUDMINATI_SCANNER_ALLOWED_NETWORKS if it is trusted", e.Addr)
}

// guardedTransport checks every connection after name resolution, so redirects and DNS answers
// that change between lookups are covered too.
func guardedTransport(allowed []netip.Prefix) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			if !public(ap.Addr(), allowed) {
				return ErrInternalAddress{ap.Addr().String()}
			}
			return nil
		}}
	t.DialContext = d.DialContext
	return t
}
