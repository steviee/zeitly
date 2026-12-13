package web

import (
	"context"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Login throttling (pwa-and-web-push spec 2.1). The web UI is reachable
// from the internet through a reverse proxy, so password guessing has to be
// slowed down per client IP and per account name, and argon2id (64 MiB per
// check) must not be run without limit.
const (
	throttleFree   = 5                // failures without delay
	throttleLock   = 20               // failures that lock for throttleWindow
	throttleWindow = 15 * time.Minute // failures older than this are forgotten
	throttleMaxGap = time.Minute      // longest delay before the lock
	passwordSlots  = 2                // concurrent password checks
	passwordWait   = 10 * time.Second // longest wait for a slot
	throttleMaxKey = 10000            // entries before old ones are pruned
)

// Guard knows how requests reach the server (directly or through a trusted
// reverse proxy) and throttles failed logins. The zero value works: no
// trusted proxy, plain HTTP.
type Guard struct {
	// TrustedProxies are the reverse proxies whose X-Forwarded-For and
	// X-Forwarded-Proto headers are believed.
	TrustedProxies []netip.Prefix
	// PublicURL is the address of the web UI on the internet. A request
	// for its host through a trusted proxy counts as HTTPS if it is https.
	PublicURL *url.URL
	Now       func() time.Time

	once  sync.Once
	slots chan struct{}
	mu    sync.Mutex
	fails map[string]*failures
}

type failures struct {
	n    int
	last time.Time
}

// ParseProxies parses a comma-separated list of IPs and CIDRs.
func ParseProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if p, err := netip.ParsePrefix(f); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, err
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

func (g *Guard) init() {
	g.once.Do(func() {
		g.slots = make(chan struct{}, passwordSlots)
		g.fails = map[string]*failures{}
	})
}

func (g *Guard) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func remoteAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, _ := netip.ParseAddr(host)
	return a.Unmap()
}

func (g *Guard) trusted(a netip.Addr) bool {
	for _, p := range g.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// viaProxy reports whether the request came through a trusted proxy.
func (g *Guard) viaProxy(r *http.Request) bool { return g.trusted(remoteAddr(r)) }

// ClientIP returns the client's address: the peer, or behind trusted
// proxies the rightmost address in X-Forwarded-For that is not a trusted
// proxy itself. ok is false when a trusted proxy sent no usable header.
func (g *Guard) ClientIP(r *http.Request) (ip netip.Addr, ok bool) {
	peer := remoteAddr(r)
	if !g.trusted(peer) {
		return peer, peer.IsValid()
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return peer, false
		}
		if a = a.Unmap(); !g.trusted(a) {
			return a, true
		}
	}
	return peer, false
}

// IsHTTPS reports whether the browser talks HTTPS to us: directly, or
// through a trusted proxy that says so (X-Forwarded-Proto) or that serves
// the https public address.
func (g *Guard) IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !g.viaProxy(r) {
		return false
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		return strings.EqualFold(strings.TrimSpace(strings.Split(p, ",")[0]), "https")
	}
	return g.PublicURL != nil && g.PublicURL.Scheme == "https" && strings.EqualFold(hostOnly(r.Host), g.PublicURL.Hostname())
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

// FromHomeNetwork reports whether the client is in the home network or the
// tailnet: loopback, private (RFC 1918, ULA), link-local or Tailscale's
// CGNAT range. A request through a trusted proxy without a usable
// X-Forwarded-For does not count.
//
// A peer that is not a trusted proxy but sends X-Forwarded-For is most
// likely a reverse proxy that ZEITLY_TRUSTED_PROXY does not name: its
// private address says nothing about the client, so it does not count
// either (security review: otherwise every request from the internet
// would look like one from the home network).
func (g *Guard) FromHomeNetwork(r *http.Request) bool {
	ip, ok := g.ClientIP(r)
	if !ok || g.UntrustedProxy(r) {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || tailnet.Contains(ip)
}

var tailnet = netip.MustParsePrefix("100.64.0.0/10")

// UntrustedProxy reports whether the request carries X-Forwarded-For from
// a peer that is not a trusted proxy. The first such request is logged,
// since it usually means ZEITLY_TRUSTED_PROXY is missing: then logins
// share one throttle and cookies lose Secure and the __Host- prefix.
func (g *Guard) UntrustedProxy(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") == "" || g.viaProxy(r) {
		return false
	}
	untrustedProxyWarning.Do(func() {
		log.Printf("web: X-Forwarded-For from %s ignored, it is not a trusted proxy; if a reverse proxy runs there, set ZEITLY_TRUSTED_PROXY=%s", remoteAddr(r), remoteAddr(r))
	})
	return true
}

var untrustedProxyWarning sync.Once

// nameKeyPrefix marks throttle keys for an account name; Blocked never
// locks them for longer than throttleMaxGap.
const nameKeyPrefix = "name:"

// Blocked returns how long the keys still have to wait; 0 means go ahead.
func (g *Guard) Blocked(keys ...string) time.Duration {
	g.init()
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	var wait time.Duration
	for _, k := range keys {
		f := g.fails[k]
		if f == nil {
			continue
		}
		if now.Sub(f.last) >= throttleWindow {
			delete(g.fails, k)
			continue
		}
		d := delayFor(f.n)
		if strings.HasPrefix(k, nameKeyPrefix) {
			// An account name alone only slows down, it never locks:
			// otherwise anyone (a kid in the home network) could lock a
			// parent out by typing a wrong password for their name.
			d = min(d, throttleMaxGap)
		}
		if w := f.last.Add(d).Sub(now); w > wait {
			wait = w
		}
	}
	return wait
}

// delayFor is the wait after n failures: none up to throttleFree, then
// doubling from 1 s up to throttleMaxGap, and the whole window from
// throttleLock on.
func delayFor(n int) time.Duration {
	switch {
	case n < throttleFree:
		return 0
	case n >= throttleLock:
		return throttleWindow
	}
	d := time.Second << (n - throttleFree)
	return min(d, throttleMaxGap)
}

// Failed records a failed login for the keys.
func (g *Guard) Failed(keys ...string) {
	g.init()
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.fails) > throttleMaxKey {
		for k, f := range g.fails {
			if now.Sub(f.last) >= throttleWindow {
				delete(g.fails, k)
			}
		}
	}
	for _, k := range keys {
		f := g.fails[k]
		if f == nil {
			f = &failures{}
			g.fails[k] = f
		}
		f.n++
		f.last = now
	}
}

// Succeeded forgets the failures of the keys.
func (g *Guard) Succeeded(keys ...string) {
	g.init()
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, k := range keys {
		delete(g.fails, k)
	}
}

// CheckPassword runs check with at most passwordSlots at a time. ok is
// false when no slot became free in time (the caller answers 503).
func (g *Guard) CheckPassword(ctx context.Context, check func() bool) (valid, ok bool) {
	g.init()
	t := time.NewTimer(passwordWait)
	defer t.Stop()
	select {
	case g.slots <- struct{}{}:
	case <-t.C:
		return false, false
	case <-ctx.Done():
		return false, false
	}
	defer func() { <-g.slots }()
	return check(), true
}
