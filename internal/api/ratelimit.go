package api

import (
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Sign-in attempts per client address and replica; the per-account lockout still applies.
// Single sign-on only creates short-lived login rows, so it gets a looser limit for users behind one NAT.
const (
	passwordBurst = 10
	passwordEvery = 6 * time.Second
	ssoBurst      = 60
	ssoEvery      = time.Second
	limiterIdle   = 15 * time.Minute
)

type ipLimiter struct {
	mu        sync.Mutex
	every     time.Duration
	burst     int
	now       func() time.Time
	entries   map[netip.Prefix]*ipEntry
	lastSweep time.Time
}

type ipEntry struct {
	lim  *rate.Limiter
	seen time.Time
}

func newIPLimiter(every time.Duration, burst int) *ipLimiter {
	return &ipLimiter{every: every, burst: burst, now: time.Now, entries: map[netip.Prefix]*ipEntry{}}
}

// key groups IPv6 clients by /64, the smallest block a client usually gets.
func key(a netip.Addr) netip.Prefix {
	bits := a.BitLen()
	if a.Is6() {
		bits = 64
	}
	p, _ := a.Prefix(bits)
	return p
}

// allow reports whether the client may try now and, if not, how long to wait.
func (l *ipLimiter) allow(a netip.Addr) (bool, time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.lastSweep) > time.Minute {
		for k, e := range l.entries {
			if now.Sub(e.seen) > limiterIdle {
				delete(l.entries, k)
			}
		}
		l.lastSweep = now
	}
	k := key(a)
	e := l.entries[k]
	if e == nil {
		e = &ipEntry{lim: rate.NewLimiter(rate.Every(l.every), l.burst)}
		l.entries[k] = e
	}
	e.seen = now
	r := e.lim.ReserveN(now, 1)
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now)
		return false, d
	}
	return true, 0
}

// limited rejects requests over the per-address rate of l with 429.
func (a *api) limited(l *ipLimiter, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := a.ClientIP.IP(r)
		if ok, wait := l.allow(ip); !ok {
			a.Log.Warn("sign-in rate limit", "remote", ip.String(), "path", r.URL.Path)
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			writeError(w, http.StatusTooManyRequests, "too many sign-in attempts, try again later")
			return
		}
		h(w, r)
	}
}
