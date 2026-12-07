package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

func TestHubWait(t *testing.T) {
	h := NewHub()
	gen, changed := h.Wait(context.Background(), -1, time.Second)
	if !changed {
		t.Fatal("unknown generation must answer at once")
	}
	// Nothing happens: the wait runs out.
	start := time.Now()
	if g, c := h.Wait(context.Background(), gen, 50*time.Millisecond); c || g != gen || time.Since(start) < 40*time.Millisecond {
		t.Fatalf("idle: gen=%d changed=%v after %v", g, c, time.Since(start))
	}
	// A kick wakes the waiter right away.
	go func() { time.Sleep(20 * time.Millisecond); h.Kick() }()
	start = time.Now()
	g, c := h.Wait(context.Background(), gen, 5*time.Second)
	if !c || g == gen || time.Since(start) > 2*time.Second {
		t.Fatalf("kick: gen=%d changed=%v after %v", g, c, time.Since(start))
	}
	// Close releases waiters without a change.
	go func() { time.Sleep(20 * time.Millisecond); h.Close() }()
	if _, c := h.Wait(context.Background(), g, 5*time.Second); c {
		t.Error("close is no change")
	}
	h.Kick() // after Close: no panic
}

func TestAfterChangeKicks(t *testing.T) {
	h := NewHub()
	gen, _ := h.Wait(context.Background(), -1, 0)
	ui := h.AfterChange(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for _, c := range []struct {
		method, path string
		kick         bool
	}{
		{http.MethodGet, "/", false},
		{http.MethodGet, "/person/1", false},
		{http.MethodPost, "/person/1/grant", true},
		{http.MethodGet, "/a/sometoken", true},
	} {
		ui.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(c.method, c.path, nil))
		g, changed := h.Wait(context.Background(), gen, 0)
		if changed != c.kick {
			t.Errorf("%s %s: changed=%v", c.method, c.path, changed)
		}
		gen = g
	}
}

func TestWaitEndpoint(t *testing.T) {
	e := newEnv(t)
	e.h.Hub = NewHub()
	get := func(token string, gen int64) (int, protocol.WaitResponse) {
		req := httptest.NewRequest(http.MethodGet, "/api/agent/wait?gen="+itoa(gen), nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		var out protocol.WaitResponse
		json.NewDecoder(rec.Body).Decode(&out)
		return rec.Code, out
	}
	if code, _ := get("", 0); code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", code)
	}
	code, first := get("tok-a", -1)
	if code != http.StatusOK || !first.Changed {
		t.Fatalf("first: %d %+v", code, first)
	}
	go func() { time.Sleep(20 * time.Millisecond); e.h.Hub.Kick() }()
	if _, r := get("tok-a", first.Gen); !r.Changed || r.Gen == first.Gen {
		t.Fatalf("after kick: %+v", r)
	}
	e.h.Hub = nil
	if code, _ := get("tok-a", 0); code != http.StatusNotFound {
		t.Errorf("without hub: %d", code)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }
