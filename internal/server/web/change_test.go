package web

import (
	"net/http"
	"sync/atomic"
	"testing"
)

// Only changes by a signed-in parent (or through the ntfy links) wake the
// agents; reads and requests without a session do not.
func TestOnChange(t *testing.T) {
	var n atomic.Int32
	extra := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a/bad" {
			http.Error(w, "gone", http.StatusGone)
		}
	})
	adjust := func(s *Server) {
		s.OnChange = func() { n.Add(1) }
		s.Extra = map[string]http.Handler{"/a/": extra}
	}
	anon := newClientWith(t, adjust)
	if resp := anon.call("POST", "/api/v1/persons", map[string]string{"name": "Ben"}, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without login: %d", resp.StatusCode)
	}
	if n.Load() != 0 {
		t.Fatalf("kicked without login: %d", n.Load())
	}
	c := apiClient(t, adjust)
	n.Store(0)
	c.call("GET", "/api/v1/overview", nil, nil)
	if n.Load() != 0 {
		t.Errorf("a read kicked: %d", n.Load())
	}
	if resp := c.call("POST", "/api/v1/persons", map[string]string{"name": "Ben"}, nil); resp.StatusCode != http.StatusCreated {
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
