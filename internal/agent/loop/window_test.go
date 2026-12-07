package loop

import (
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

// windowed has the window 08:00–15:05 on every day; t0 is 15:00:30.
func windowed(uid int) protocol.AccountRules {
	r := limited(uid, 120, 0)
	for d := 0; d < 7; d++ {
		r.Windows = append(r.Windows, protocol.Window{Weekday: d, From: 8 * 60, To: 15*60 + 5})
	}
	return r
}

func TestLoopWindowEnd(t *testing.T) {
	h := newHarness(t, windowed(1000))
	h.client.err = nil
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Rules: []protocol.AccountRules{windowed(1000)}}
	Now = func() time.Time { return t0.Add(6 * time.Minute) }
	defer func() { Now = time.Now }()
	h.active(1000, "3")
	h.l.Tick(t0)
	if n := h.notes(); len(n) != 1 || !strings.HasPrefix(n[0], "Nutzungszeit endet um 15:05 (noch 5 Minuten)|") {
		t.Fatalf("warning: %v", n)
	}
	if rem, unl, _, _ := h.l.Status(1000); unl || rem != 0 { // Status reads Now: 15:06:30, outside
		t.Fatalf("status outside: %d %v", rem, unl)
	}

	// The window ends between two ticks: locked at the next one.
	h.l.Tick(t0.Add(6 * time.Minute))
	if strings.Join(h.sessions.Locked, ",") != "3" {
		t.Fatalf("lock: %v (notes %v)", h.sessions.Locked, h.notes())
	}
	n := h.notes()
	if last := n[len(n)-1]; last != "Nutzungszeit vorbei|Wieder ab morgen 08:00. Du kannst noch mehr Zeit anfragen." {
		t.Fatalf("lock notice: %q", last)
	}

	h.l.mu.Lock()
	ok, msg := h.l.pamDecision(t0.Add(6*time.Minute), 1000, i18n.EN)
	h.l.mu.Unlock()
	if ok || msg != "Screen time is over for now. Back tomorrow at 08:00." {
		t.Fatalf("pam: %v %q", ok, msg)
	}

	// The child may still ask (D2).
	if err := h.l.Request(1000, 15, ""); err != nil {
		t.Fatalf("request outside the window: %v", err)
	}
	d := h.l.StatusDetail(1000)
	tomorrow := time.Date(2026, 12, 2, 8, 0, 0, 0, time.Local)
	if d.WindowNext != tomorrow.Unix() || d.GraceUntil != t0.Add(6*time.Minute).Add(5*time.Minute).Unix() {
		t.Fatalf("detail: %+v", d)
	}

	// A grant that opens the window lifts the lock.
	ext := windowed(1000)
	ext.GrantedMin, ext.WindowExtUntil = 15, t0.Add(21*time.Minute).Unix()
	h.client.resp.Rules = []protocol.AccountRules{ext}
	h.l.Tick(t0.Add(7 * time.Minute))
	if rem, unl, v, _ := h.l.Status(1000); v.Locked() || unl || rem != 15 {
		t.Fatalf("after the extension: %d %v %v", rem, unl, v)
	}
}
