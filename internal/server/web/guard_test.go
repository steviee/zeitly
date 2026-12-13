package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func req(remote string, hdr map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://zeitly.example.org/", nil)
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return r
}

func proxyGuard(t *testing.T) *Guard {
	t.Helper()
	p, err := ParseProxies("192.168.1.5, 10.9.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://zeitly.example.org")
	return &Guard{TrustedProxies: p, PublicURL: u}
}

func TestClientIP(t *testing.T) {
	g := proxyGuard(t)
	for _, c := range []struct {
		remote, xff string
		want        string
		ok          bool
	}{
		{"203.0.113.7:4000", "", "203.0.113.7", true},
		{"203.0.113.7:4000", "1.2.3.4", "203.0.113.7", true}, // untrusted peer: header ignored
		{"192.168.1.5:4000", "198.51.100.9", "198.51.100.9", true},
		{"192.168.1.5:4000", "6.6.6.6, 198.51.100.9", "198.51.100.9", true}, // spoofed left part ignored
		{"192.168.1.5:4000", "198.51.100.9, 10.9.1.1", "198.51.100.9", true},
		{"192.168.1.5:4000", "", "192.168.1.5", false},
		{"192.168.1.5:4000", "garbage", "192.168.1.5", false},
		{"[::ffff:192.168.1.5]:4000", "198.51.100.9", "198.51.100.9", true},
	} {
		h := map[string]string{}
		if c.xff != "" {
			h["X-Forwarded-For"] = c.xff
		}
		ip, ok := g.ClientIP(req(c.remote, h))
		if ip.String() != c.want || ok != c.ok {
			t.Errorf("%s %q: got %s %v", c.remote, c.xff, ip, ok)
		}
	}
	if _, err := ParseProxies("not-an-ip"); err == nil {
		t.Error("bad proxy accepted")
	}
}

func TestIsHTTPSAndHomeNetwork(t *testing.T) {
	g := proxyGuard(t)
	if g.IsHTTPS(req("203.0.113.7:1", map[string]string{"X-Forwarded-Proto": "https"})) {
		t.Error("untrusted X-Forwarded-Proto believed")
	}
	if !g.IsHTTPS(req("192.168.1.5:1", map[string]string{"X-Forwarded-Proto": "https"})) {
		t.Error("proxy https not seen")
	}
	if g.IsHTTPS(req("192.168.1.5:1", map[string]string{"X-Forwarded-Proto": "http"})) {
		t.Error("proxy http taken as https")
	}
	if !g.IsHTTPS(req("192.168.1.5:1", nil)) {
		t.Error("proxy without header for the https public host")
	}
	tlsReq := req("203.0.113.7:1", nil)
	tlsReq.TLS = &tls.ConnectionState{}
	if !g.IsHTTPS(tlsReq) {
		t.Error("direct TLS")
	}

	for _, c := range []struct {
		remote, xff string
		home        bool
	}{
		{"127.0.0.1:1", "", true},
		{"192.168.2.40:1", "", true},
		{"100.101.102.103:1", "", true}, // tailnet
		{"[fd7a:115c:a1e0::1]:1", "", true},
		{"203.0.113.7:1", "", false},
		{"192.168.1.5:1", "203.0.113.7", false}, // internet through the proxy
		{"192.168.1.5:1", "192.168.2.40", true},
		{"192.168.1.5:1", "", false},            // proxy without header: not trusted as home
		{"192.168.2.9:1", "203.0.113.7", false}, // a proxy ZEITLY_TRUSTED_PROXY does not name
	} {
		h := map[string]string{}
		if c.xff != "" {
			h["X-Forwarded-For"] = c.xff
		}
		if got := g.FromHomeNetwork(req(c.remote, h)); got != c.home {
			t.Errorf("%s %q: home=%v", c.remote, c.xff, got)
		}
	}
}

func TestThrottle(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	g := &Guard{Now: func() time.Time { return now }}
	for i := 0; i < throttleFree; i++ {
		if w := g.Blocked("ip:a", "name:x"); w != 0 {
			t.Fatalf("blocked after %d failures: %v", i, w)
		}
		g.Failed("ip:a", "name:x")
	}
	if w := g.Blocked("ip:a"); w != time.Second {
		t.Fatalf("after %d failures: %v", throttleFree, w)
	}
	if w := g.Blocked("ip:b", "name:x"); w != time.Second {
		t.Fatalf("other IP, same name: %v", w)
	}
	if w := g.Blocked("ip:b", "name:y"); w != 0 {
		t.Fatalf("unrelated keys: %v", w)
	}
	now = now.Add(time.Second)
	if w := g.Blocked("ip:a"); w != 0 {
		t.Fatalf("delay over: %v", w)
	}
	for i := throttleFree; i < throttleLock; i++ {
		g.Failed("ip:a")
	}
	if w := g.Blocked("ip:a"); w != throttleWindow {
		t.Fatalf("locked: %v", w)
	}
	now = now.Add(throttleWindow)
	if w := g.Blocked("ip:a"); w != 0 {
		t.Fatalf("after the window: %v", w)
	}
	// A name alone never locks, it only delays (a kid could otherwise lock
	// a parent out).
	for i := 0; i < throttleLock+5; i++ {
		g.Failed("name:p")
	}
	if w := g.Blocked("ip:c", "name:p"); w != throttleMaxGap {
		t.Fatalf("name after %d failures: %v", throttleLock+5, w)
	}
	g.Failed("name:z")
	g.Succeeded("name:z")
	if g.fails["name:z"] != nil {
		t.Error("success did not forget")
	}
	if delayFor(throttleLock-1) != throttleMaxGap {
		t.Errorf("max gap: %v", delayFor(throttleLock-1))
	}
}

func TestPasswordSlots(t *testing.T) {
	g := &Guard{}
	var running, peak atomic.Int32
	release := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < passwordSlots+2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.CheckPassword(context.Background(), func() bool {
				n := running.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				<-release
				running.Add(-1)
				return true
			})
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if peak.Load() != passwordSlots {
		t.Errorf("peak %d, want %d", peak.Load(), passwordSlots)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < passwordSlots; i++ {
		g.slots <- struct{}{}
	}
	if _, ok := g.CheckPassword(ctx, func() bool { return true }); ok {
		t.Error("ran without a free slot")
	}
}

// Through the proxy, over HTTPS: __Host- cookies with Secure, and HSTS.
func TestLoginThroughProxy(t *testing.T) {
	c := newClientWith(t, func(s *Server) {
		s.Guard = &Guard{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}
		s.SetupCode = "code1"
	})
	// Without a cookie jar: each request carries exactly the cookies given.
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(method, path string, body any, cookies []*http.Cookie) *http.Response {
		var rd *strings.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = strings.NewReader(string(b))
		} else {
			rd = strings.NewReader("")
		}
		r, _ := http.NewRequest(method, c.srv.URL+path, rd)
		r.Header.Set("X-Forwarded-For", "198.51.100.9")
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		for _, ck := range cookies {
			r.AddCookie(ck)
		}
		resp, err := hc.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if resp := do(http.MethodPost, "/api/v1/auth/setup", map[string]string{"name": "mama", "password": "geheim123"}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("setup from outside without the code: %d", resp.StatusCode)
	}
	resp := do(http.MethodPost, "/api/v1/auth/setup", map[string]string{"name": "mama", "password": "geheim123", "code": "code1"}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup with code: %d", resp.StatusCode)
	}
	if resp.Header.Get("Strict-Transport-Security") == "" {
		t.Error("no HSTS over https")
	}
	var sess *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == "__Host-"+sessionCookie {
			sess = ck
		}
	}
	if sess == nil || !sess.Secure || !sess.HttpOnly || sess.Path != "/" {
		t.Fatalf("session cookie: %+v", resp.Cookies())
	}
	if resp := do(http.MethodGet, "/api/v1/me", nil, []*http.Cookie{sess}); resp.StatusCode != http.StatusOK {
		t.Fatalf("with session: %d", resp.StatusCode)
	}
	// A cookie without the prefix is not accepted over https.
	plain := &http.Cookie{Name: sessionCookie, Value: sess.Value}
	if resp := do(http.MethodGet, "/api/v1/me", nil, []*http.Cookie{plain}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("plain cookie over https: %d", resp.StatusCode)
	}
}

func TestLoginThrottled(t *testing.T) {
	c := apiClient(t, nil)
	c.call("POST", "/api/v1/auth/logout", map[string]any{}, nil)
	for i := 0; i < throttleFree; i++ {
		if resp := c.call("POST", "/api/v1/auth/login", credentials{Name: "mama", Password: "falsch123"}, nil); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, resp.StatusCode)
		}
	}
	var e apiError
	resp := c.call("POST", "/api/v1/auth/login", credentials{Name: "mama", Password: "geheim123"}, &e)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" || e.Error != "throttled" {
		t.Fatalf("throttled: %d %q %+v", resp.StatusCode, resp.Header.Get("Retry-After"), e)
	}
}

func TestSetupOnlyFromHome(t *testing.T) {
	newC := func() *client {
		return newClientWith(t, func(s *Server) {
			s.Guard = &Guard{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}
			s.SetupCode = "abc123"
		})
	}
	setup := func(c *client, code, xff string) int {
		b, _ := json.Marshal(map[string]string{"name": "mama", "password": "geheim123", "code": code})
		r, _ := http.NewRequest(http.MethodPost, c.srv.URL+"/api/v1/auth/setup", strings.NewReader(string(b)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("X-Forwarded-For", xff)
		resp, err := c.http.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := setup(newC(), "", "203.0.113.7"); code != http.StatusForbidden {
		t.Errorf("from the internet: %d", code)
	}
	if code := setup(newC(), "wrong", "203.0.113.7"); code != http.StatusForbidden {
		t.Errorf("wrong code: %d", code)
	}
	if code := setup(newC(), "abc123", "203.0.113.7"); code != http.StatusCreated {
		t.Errorf("with code: %d", code)
	}
	if code := setup(newC(), "", "192.168.2.40"); code != http.StatusCreated {
		t.Errorf("from home: %d", code)
	}
}
