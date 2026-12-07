package enforce

import (
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/budget"
)

func TestWindowWarningNamesTheEnd(t *testing.T) {
	e := New(nil)
	i := in(t0, budget.Allowed, 10)
	i.WindowEnd = t0.Add(10 * time.Minute)
	acts := e.Step(i)
	if len(acts) != 1 || acts[0].Title != "Nutzungszeit endet um 15:10 (noch 10 Minuten)" || !acts[0].RequestButton {
		t.Fatalf("got %+v", acts)
	}
	// The budget ends first: the usual warning.
	acts = New(nil).Step(in(t0, budget.Allowed, 10))
	if len(acts) != 1 || acts[0].Title != "Noch 10 Minuten Bildschirmzeit" {
		t.Fatalf("budget: %+v", acts)
	}
}

func TestWindowLock(t *testing.T) {
	e := New(nil)
	i := in(t0, budget.LockedWindow, 0)
	i.NextAllowed = t0.Add(-time.Hour).Add(24 * time.Hour) // tomorrow 14:00
	acts := e.Step(i)
	if count(acts, Lock) != 1 || count(acts, Notify) != 1 {
		t.Fatalf("got %+v", acts)
	}
	var n Action
	for _, a := range acts {
		if a.Kind == Notify {
			n = a
		}
	}
	if n.Title != "Nutzungszeit vorbei" || n.Body != "Wieder ab morgen 14:00. Du kannst noch mehr Zeit anfragen." || !n.RequestButton {
		t.Fatalf("notice %+v", n)
	}

	// With an open request the session lives 5 minutes, not 2.
	i.RequestOpen = true
	i.Now = t0.Add(3 * time.Minute)
	if acts := e.Step(i); count(acts, Terminate) != 0 {
		t.Fatalf("terminated during a request: %+v", acts)
	}
	i.Now = t0.Add(TerminateAfterRequest)
	if acts := e.Step(i); count(acts, Terminate) != 1 {
		t.Fatalf("not terminated after the request grace: %+v", acts)
	}
}

func TestSecondWindowWarnsAgain(t *testing.T) {
	e := New(nil)
	for k, rem := range []int{10, 5, 1} {
		i := in(t0.Add(time.Duration(k)*time.Minute), budget.Allowed, rem)
		i.WindowEnd = t0.Add(11 * time.Minute)
		e.Step(i)
	}
	// Forced break: locked, then the second window opens.
	e.Step(in(t0.Add(12*time.Minute), budget.LockedWindow, 0))
	i := in(t0.Add(40*time.Minute), budget.Allowed, 10)
	i.WindowEnd = t0.Add(50 * time.Minute)
	acts := e.Step(i)
	if len(acts) != 1 || !strings.HasPrefix(acts[0].Title, "Nutzungszeit endet um 15:50") {
		t.Fatalf("second window: %+v", acts)
	}
}
