package web

import (
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
)

// Only changes by a logged-in parent (or through the ntfy links) wake the
// agents; page views and requests without a login do not.
func TestOnChange(t *testing.T) {
	var n atomic.Int32
	extra := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a/bad" {
			http.Error(w, "gone", http.StatusGone)
		}
	})
	c := newClientWith(t, func(s *Server) {
		s.OnChange = func() { n.Add(1) }
		s.Extra = map[string]http.Handler{"/a/": extra}
	})
	if resp, _ := c.post("/persons", url.Values{"name": {"Ben"}}); resp.StatusCode < 300 {
		t.Fatalf("without login: %d", resp.StatusCode)
	}
	if n.Load() != 0 {
		t.Fatalf("kicked without login: %d", n.Load())
	}
	c = newClientWith(t, func(s *Server) {
		s.OnChange = func() { n.Add(1) }
		s.Extra = map[string]http.Handler{"/a/": extra}
	})
	resp, _ := c.post("/setup", url.Values{"csrf": {c.csrf("/setup")}, "name": {"mama"}, "password": {"geheim123"}, "password2": {"geheim123"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("setup: %d", resp.StatusCode)
	}
	n.Store(0)
	c.get("/")
	if n.Load() != 0 {
		t.Errorf("page view kicked: %d", n.Load())
	}
	if resp, _ := c.post("/persons", url.Values{"csrf": {c.csrf("/")}, "name": {"Ben"}}); resp.StatusCode >= 400 {
		t.Fatalf("create person: %d", resp.StatusCode)
	}
	if n.Load() != 1 {
		t.Errorf("change not kicked: %d", n.Load())
	}
	c.get("/a/ok")
	c.get("/a/bad")
	if n.Load() != 2 {
		t.Errorf("ntfy links: %d", n.Load())
	}
}
