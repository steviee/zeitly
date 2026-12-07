package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
)

// WaitMax is how long GET /api/agent/wait holds a request open when nothing
// changes. It stays below the idle timeouts of typical routers and proxies.
const WaitMax = 50 * time.Second

// Hub wakes waiting agents when something changes on the server that they
// should fetch right away (a grant, a lock, a decided request, new limits).
// It does not know what changed: a woken agent simply syncs. One counter
// for all devices is enough for a household.
type Hub struct {
	mu     sync.Mutex
	gen    int64
	ch     chan struct{} // closed and replaced on every Kick
	closed bool
}

// NewHub returns a hub. The generation starts at the current time, so an
// agent that remembers a generation across a server restart gets a sync.
func NewHub() *Hub {
	return &Hub{gen: time.Now().UnixNano(), ch: make(chan struct{})}
}

// Kick wakes all waiting agents.
func (h *Hub) Kick() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.gen++
	close(h.ch)
	h.ch = make(chan struct{})
}

// Close releases all waiting agents (server shutdown).
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.closed = true
		close(h.ch)
	}
}

func (h *Hub) state() (int64, <-chan struct{}, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gen, h.ch, h.closed
}

// Wait returns the current generation as soon as it differs from since, or
// after max. changed reports whether it differs.
func (h *Hub) Wait(ctx context.Context, since int64, max time.Duration) (gen int64, changed bool) {
	gen, ch, closed := h.state()
	if gen != since || closed {
		return gen, gen != since
	}
	t := time.NewTimer(max)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
	case <-ctx.Done():
	}
	gen, _, _ = h.state()
	return gen, gen != since
}

// AfterChange wraps the web UI: every request that may change something
// (any method but GET and HEAD, and the ntfy action links under /a/) kicks
// the hub once it has been handled.
func (h *Hub) AfterChange(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) || len(r.URL.Path) > 3 && r.URL.Path[:3] == "/a/" {
			h.Kick()
		}
	})
}

// wait is GET /api/agent/wait?gen=N: a long poll that answers when the
// server has news for the agents (protocol.WaitResponse).
func (h *Handler) wait(w http.ResponseWriter, r *http.Request, _ store.Device) {
	if h.Hub == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("gen"), 10, 64)
	gen, changed := h.Hub.Wait(r.Context(), since, WaitMax)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(protocol.WaitResponse{Gen: gen, Changed: changed})
}
