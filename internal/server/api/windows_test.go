package api

import (
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

func TestRulesCarryWindows(t *testing.T) {
	e := newEnv(t)
	// now is Tuesday 2026-12-01 15:00; the window ends at 15:10.
	if err := e.s.SetWindows(e.person, 2, []protocol.Window{{From: 14 * 60, To: 15*60 + 10}}); err != nil {
		t.Fatal(err)
	}
	r := rulesFor(e.sync(t, protocol.SyncRequest{}), 1000)
	if len(r.Windows) != 1 || r.Windows[0] != (protocol.Window{Weekday: 2, From: 840, To: 910}) || r.WindowExtUntil != 0 {
		t.Fatalf("rules=%+v", r)
	}

	// +30 at 15:00 with the window ending at 15:10 opens it until 15:30.
	until, err := GrantWindow(e.s, e.person, now, 30)
	if err != nil || until == nil || !until.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("GrantWindow: %v %v", until, err)
	}
	day := time.Date(2026, 12, 1, 4, 0, 0, 0, time.Local)
	e.s.AddGrant(e.person, day, 30, "", "mama", until)
	if r := rulesFor(e.sync(t, protocol.SyncRequest{}), 1000); r.WindowExtUntil != until.Unix() {
		t.Fatalf("extension not sent: %+v", r)
	}
	// +5 now changes nothing: the extension already runs longer.
	if u, err := GrantWindow(e.s, e.person, now, 5); err != nil || u != nil {
		t.Fatalf("shorter grant: %v %v", u, err)
	}
	// No windows, no extension.
	e.s.SetWindows(e.person, 2, nil)
	if u, err := GrantWindow(e.s, e.person, now, 60); err != nil || u != nil {
		t.Fatalf("without windows: %v %v", u, err)
	}
}

func TestRequestAllowedOutsideWindow(t *testing.T) {
	e := newEnv(t)
	// Tuesday window 08:00–09:00: at 15:00 the account is outside.
	e.s.SetWindows(e.person, 2, []protocol.Window{{From: 480, To: 540}})
	if rec := e.post(t, "/api/agent/request", "tok-a", protocol.TimeRequest{UID: 1000, Minutes: 30}); rec.Code != 204 {
		t.Fatalf("request outside window: %d %s", rec.Code, rec.Body)
	}
}
