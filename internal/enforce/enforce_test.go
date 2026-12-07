package enforce

import (
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/netwatch"
)

var (
	t0       = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	day      = time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)
	nextDay  = day.Add(24 * time.Hour)
	twoSess  = []Session{{ID: "2", UID: 1000, Active: true}, {ID: "c3", UID: 1000}}
	oneSess  = []Session{{ID: "2", UID: 1000, Active: true}}
	otherUID = []Session{{ID: "9", UID: 1001, Active: true}}
)

func in(now time.Time, v budget.Verdict, rem int) Input {
	return Input{
		Now: now, UID: 1000, Verdict: v, RemainingMin: rem,
		Net: netwatch.Online, Sessions: oneSess, RequestAllowed: true,
		DayStart: day, NextReset: nextDay, Lang: i18n.DE,
	}
}

func count(as []Action, k ActionKind) int {
	n := 0
	for _, a := range as {
		if a.Kind == k {
			n++
		}
	}
	return n
}

func TestWarningsOncePerThreshold(t *testing.T) {
	e := New(nil)
	var notes []Action
	for i, rem := range []int{11, 10, 9, 5, 4, 1, 1} {
		acts := e.Step(in(t0.Add(time.Duration(i)*time.Minute), budget.Allowed, rem))
		notes = append(notes, acts...)
	}
	if len(notes) != 3 {
		t.Fatalf("got %d actions, want 3: %+v", len(notes), notes)
	}
	for i, n := range []string{"10 Minuten", "5 Minuten", "1 Minute"} {
		a := notes[i]
		if a.Kind != Notify || a.Title != "Noch "+n+" Bildschirmzeit" || a.Body != "Danach wird die Sitzung gesperrt." || !a.RequestButton {
			t.Errorf("warning %d: %+v", i, a)
		}
	}
	// Restart: the saved state prevents a duplicate warning.
	e2 := New(e.Memory())
	if acts := e2.Step(in(t0.Add(10*time.Minute), budget.Allowed, 1)); len(acts) != 0 {
		t.Errorf("after restart: %+v", acts)
	}
	e3 := New(nil)
	e3.Step(in(t0, budget.Allowed, 10))
	if acts := New(e3.Memory()).Step(in(t0.Add(time.Minute), budget.Allowed, 10)); len(acts) != 0 {
		t.Errorf("restart at 10: %+v", acts)
	}
}

func TestWarningSingular(t *testing.T) {
	acts := New(nil).Step(in(t0, budget.Allowed, 1))
	if len(acts) != 1 || acts[0].Title != "Noch 1 Minute Bildschirmzeit" {
		t.Errorf("got %+v", acts)
	}
}

func TestLoginWithLittleTimeWarnsOnce(t *testing.T) {
	e := New(nil)
	acts := e.Step(in(t0, budget.Allowed, 3))
	if len(acts) != 1 || acts[0].Title != "Noch 3 Minuten Bildschirmzeit" {
		t.Fatalf("got %+v", acts)
	}
	if acts := e.Step(in(t0.Add(time.Minute), budget.Allowed, 2)); len(acts) != 0 {
		t.Errorf("no repeat for 5-threshold: %+v", acts)
	}
}

func TestNoWarningWithoutSession(t *testing.T) {
	e := New(nil)
	i := in(t0, budget.Allowed, 5)
	i.Sessions = otherUID
	if acts := e.Step(i); len(acts) != 0 {
		t.Errorf("got %+v", acts)
	}
	// Once the account logs in, the warning comes.
	if acts := e.Step(in(t0.Add(time.Minute), budget.Allowed, 5)); len(acts) != 1 {
		t.Errorf("after login: %+v", acts)
	}
}

func TestRequestButtonFollowsInput(t *testing.T) {
	i := in(t0, budget.Allowed, 10)
	i.RequestAllowed = false
	acts := New(nil).Step(i)
	if len(acts) != 1 || acts[0].RequestButton {
		t.Errorf("got %+v", acts)
	}
}

func TestGrantRearmsWarnings(t *testing.T) {
	e := New(nil)
	e.Step(in(t0, budget.Allowed, 10))
	e.Step(in(t0.Add(time.Minute), budget.Allowed, 9))
	e.Step(in(t0.Add(2*time.Minute), budget.Allowed, 24)) // +15 granted
	acts := e.Step(in(t0.Add(16*time.Minute), budget.Allowed, 10))
	if len(acts) != 1 || acts[0].Title != "Noch 10 Minuten Bildschirmzeit" {
		t.Errorf("got %+v", acts)
	}
}

func TestLockThenTerminate(t *testing.T) {
	e := New(nil)
	i := in(t0, budget.LockedBudget, 0)
	i.Sessions = append(append([]Session{}, twoSess...), otherUID...)
	acts := e.Step(i)
	if count(acts, Lock) != 2 || count(acts, Notify) != 1 || len(acts) != 3 {
		t.Fatalf("got %+v", acts)
	}
	for _, a := range acts {
		if a.UID != 1000 {
			t.Errorf("wrong uid: %+v", a)
		}
		if a.Kind == Notify && (a.Title != "Bildschirmzeit für heute aufgebraucht" || !a.RequestButton) {
			t.Errorf("notify: %+v", a)
		}
	}
	i.Now = t0.Add(2*time.Minute - time.Second)
	if acts := e.Step(i); len(acts) != 0 {
		t.Errorf("before 2m: %+v", acts)
	}
	i.Now = t0.Add(2 * time.Minute)
	acts = e.Step(i)
	if count(acts, Terminate) != 2 || len(acts) != 2 {
		t.Fatalf("at 2m: %+v", acts)
	}
	ids := map[string]bool{}
	for _, a := range acts {
		ids[a.SessionID] = true
	}
	if !ids["2"] || !ids["c3"] {
		t.Errorf("sessions: %v", ids)
	}
	// Restart in the middle of a lock: no second lock notification.
	e2 := New(e.Memory())
	i.Sessions = nil
	if acts := e2.Step(i); len(acts) != 0 {
		t.Errorf("after restart: %+v", acts)
	}
}

func TestSessionAppearingDuringLockIsLocked(t *testing.T) {
	e := New(nil)
	i := in(t0, budget.LockedBudget, 0)
	i.Sessions = nil
	if acts := e.Step(i); len(acts) != 0 {
		t.Fatalf("no sessions: %+v", acts)
	}
	i.Now = t0.Add(time.Minute)
	i.Sessions = oneSess
	acts := e.Step(i)
	if count(acts, Lock) != 1 || count(acts, Notify) != 1 {
		t.Fatalf("new session: %+v", acts)
	}
	i.Now = t0.Add(2 * time.Minute)
	if acts := e.Step(i); len(acts) != 0 {
		t.Errorf("grace for new session: %+v", acts)
	}
	i.Now = t0.Add(3 * time.Minute)
	if acts := e.Step(i); count(acts, Terminate) != 1 {
		t.Errorf("terminate after 2m from its lock: %+v", acts)
	}
}

func TestLockTexts(t *testing.T) {
	cases := []struct {
		v           budget.Verdict
		title, body string
	}{
		{budget.LockedManual, "Gesperrt", "Von deinen Eltern gesperrt."},
		{budget.LockedNetwork, "Keine Netzwerkverbindung", "Die Sitzung wurde gesperrt."},
		{budget.LockedBudget, "Bildschirmzeit für heute aufgebraucht", "Wieder ab 04:00."},
	}
	for _, c := range cases {
		i := in(t0, c.v, 30)
		i.RequestAllowed = false
		acts := New(nil).Step(i)
		var n *Action
		for i := range acts {
			if acts[i].Kind == Notify {
				n = &acts[i]
			}
		}
		if n == nil || n.Title != c.title || n.Body != c.body || n.RequestButton {
			t.Errorf("%v: %+v", c.v, acts)
		}
	}
}

func TestUnlockResets(t *testing.T) {
	e := New(nil)
	e.Step(in(t0, budget.Allowed, 1))
	e.Step(in(t0.Add(time.Minute), budget.LockedBudget, 0))
	acts := e.Step(in(t0.Add(2*time.Minute), budget.Allowed, 15))
	if len(acts) != 0 {
		t.Errorf("unlock: %+v", acts)
	}
	m := e.Memory()[1000]
	if m.LockedAt != 0 || len(m.WarnedAt) != 0 || len(m.LockedSessions) != 0 {
		t.Errorf("memory not reset: %+v", m)
	}
	if acts := e.Step(in(t0.Add(7*time.Minute), budget.Allowed, 10)); len(acts) != 1 {
		t.Errorf("warn again after unlock: %+v", acts)
	}
}

func TestNetCountdownNotices(t *testing.T) {
	e := New(nil)
	var got []string
	steps := []struct {
		phase netwatch.Phase
		left  time.Duration
	}{
		{netwatch.Grace, 0},
		{netwatch.Countdown, 15 * time.Minute},
		{netwatch.Countdown, 14 * time.Minute},
		{netwatch.Countdown, 5 * time.Minute},
		{netwatch.Countdown, 4*time.Minute + 30*time.Second},
		{netwatch.Countdown, 1 * time.Minute},
		{netwatch.Countdown, 30 * time.Second},
	}
	for k, s := range steps {
		i := in(t0.Add(time.Duration(k)*time.Minute), budget.Allowed, 60)
		i.Net, i.NetLeft = s.phase, s.left
		for _, a := range e.Step(i) {
			if a.Kind != Notify || a.Title != "Keine Netzwerkverbindung" || a.RequestButton {
				t.Errorf("unexpected: %+v", a)
			}
			got = append(got, a.Body)
		}
	}
	want := []string{"Sperre in 15 Minuten.", "Sperre in 5 Minuten.", "Sperre in 1 Minute."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
	// Network back, new outage: notices again.
	i := in(t0.Add(10*time.Minute), budget.Allowed, 60)
	e.Step(i)
	i.Now, i.Net, i.NetLeft = t0.Add(13*time.Minute), netwatch.Countdown, 15*time.Minute
	if acts := e.Step(i); len(acts) != 1 {
		t.Errorf("new outage: %+v", acts)
	}
	// Restart in the middle of the countdown: no repetition.
	i.Now, i.NetLeft = t0.Add(14*time.Minute), 14*time.Minute
	if acts := New(e.Memory()).Step(i); len(acts) != 0 {
		t.Errorf("restart: %+v", acts)
	}
}

func TestNewDayClearsMemory(t *testing.T) {
	e := New(nil)
	e.Step(in(t0, budget.Allowed, 1))
	if len(e.Memory()[1000].WarnedAt) == 0 {
		t.Fatal("precondition")
	}
	i := in(t0.Add(13*time.Hour), budget.Allowed, 120)
	i.DayStart, i.NextReset = nextDay, nextDay.Add(24*time.Hour)
	e.Step(i)
	m := e.Memory()[1000]
	if len(m.WarnedAt) != 0 || m.DayStart != nextDay.Unix() {
		t.Errorf("memory: %+v", m)
	}
}

func TestUnlimitedNeverActs(t *testing.T) {
	e := New(nil)
	i := in(t0, budget.Allowed, 0)
	i.Unlimited = true
	i.Net, i.NetLeft = netwatch.Countdown, time.Minute
	if acts := e.Step(i); len(acts) != 0 {
		t.Errorf("unlimited: %+v", acts)
	}
	i.Verdict = budget.LockedManual
	if acts := e.Step(i); count(acts, Lock) != 1 {
		t.Errorf("manual lock must apply: %+v", acts)
	}
}

func TestLockOffersRequest(t *testing.T) {
	i := in(t0, budget.LockedBudget, 0)
	i.RequestAllowed = true
	acts := New(nil).Step(i)
	for _, a := range acts {
		if a.Kind == Notify && (!a.RequestButton || a.Body != "Du kannst noch mehr Zeit anfragen.") {
			t.Errorf("notify: %+v", a)
		}
	}
	// Manual lock: never a request button.
	i = in(t0, budget.LockedManual, 0)
	i.RequestAllowed = true
	for _, a := range New(nil).Step(i) {
		if a.RequestButton {
			t.Errorf("button during manual lock: %+v", a)
		}
	}
}

func TestOpenRequestDelaysTerminate(t *testing.T) {
	e := New(nil)
	i := in(t0, budget.LockedBudget, 0)
	i.RequestOpen = true
	e.Step(i)
	i.Now = t0.Add(TerminateAfter)
	if acts := e.Step(i); count(acts, Terminate) != 0 {
		t.Fatalf("terminated after 2 min despite an open request: %+v", acts)
	}
	i.Now = t0.Add(TerminateAfterRequest)
	if acts := e.Step(i); count(acts, Terminate) == 0 {
		t.Fatalf("not terminated after 5 min: %+v", acts)
	}
	// Once the request is denied, the short deadline applies again.
	e = New(nil)
	i = in(t0, budget.LockedBudget, 0)
	i.RequestOpen = true
	e.Step(i)
	i.RequestOpen = false
	i.Now = t0.Add(TerminateAfter)
	if acts := e.Step(i); count(acts, Terminate) == 0 {
		t.Fatalf("not terminated 2 min after denial: %+v", acts)
	}
}

// TestEnglishTexts: an English account gets English notifications, and the
// action carries the language for the runner's own labels.
func TestEnglishTexts(t *testing.T) {
	i := in(t0, budget.Allowed, 1)
	i.Lang = i18n.EN
	acts := New(nil).Step(i)
	if len(acts) != 1 || acts[0].Title != "1 minute of screen time left" ||
		acts[0].Body != "After that, your session will be locked." || acts[0].Lang != i18n.EN {
		t.Errorf("warning: %+v", acts)
	}
	i = in(t0, budget.Allowed, 10)
	i.Lang = i18n.EN
	if acts := New(nil).Step(i); len(acts) != 1 || acts[0].Title != "10 minutes of screen time left" {
		t.Errorf("warning: %+v", acts)
	}
	for _, c := range []struct {
		v           budget.Verdict
		title, body string
	}{
		{budget.LockedManual, "Locked", "Locked by your parents."},
		{budget.LockedNetwork, "No network connection", "Your session has been locked."},
		{budget.LockedBudget, "Screen time is up for today", "Back at 04:00."},
	} {
		i := in(t0, c.v, 0)
		i.Lang, i.RequestAllowed = i18n.EN, false
		var n *Action
		acts := New(nil).Step(i)
		for k := range acts {
			if acts[k].Kind == Notify {
				n = &acts[k]
			}
		}
		if n == nil || n.Title != c.title || n.Body != c.body {
			t.Errorf("%v: %+v", c.v, acts)
		}
	}
	i = in(t0, budget.Allowed, 60)
	i.Lang, i.Net, i.NetLeft = i18n.EN, netwatch.Countdown, 5*time.Minute
	if acts := New(nil).Step(i); len(acts) != 1 || acts[0].Title != "No network connection" || acts[0].Body != "Locking in 5 minutes." {
		t.Errorf("network: %+v", acts)
	}
}

// TestNoLanguageIsEnglish: an Input without a language falls back to English.
func TestNoLanguageIsEnglish(t *testing.T) {
	i := in(t0, budget.Allowed, 5)
	i.Lang = ""
	if acts := New(nil).Step(i); len(acts) != 1 || acts[0].Title != "5 minutes of screen time left" {
		t.Errorf("got %+v", acts)
	}
}

// GNOME's lock screen ignores a refused PAM account check and unlocks
// anyway. During the grace period an unlocked graphical session is locked
// again; text sessions (no lock screen) are left alone.
func TestUnlockedSessionIsLockedAgain(t *testing.T) {
	e := New(nil)
	i := in(t0, budget.LockedBudget, 0)
	gui := Session{ID: "2", UID: 1000, Active: true, Graphical: true, Locked: true}
	tty := Session{ID: "7", UID: 1000, Active: true}
	i.Sessions = []Session{gui, tty}
	if acts := e.Step(i); count(acts, Lock) != 2 {
		t.Fatalf("first lock: %+v", acts)
	}
	// Unlocked right away: GNOME may not have set LockedHint yet.
	i.Now = t0.Add(RelockAfter - time.Second)
	gui.Locked = false
	i.Sessions = []Session{gui, tty}
	if acts := e.Relock(i); len(acts) != 0 {
		t.Errorf("too early: %+v", acts)
	}
	i.Now = t0.Add(10 * time.Second)
	acts := e.Relock(i)
	if len(acts) != 1 || acts[0].Kind != Relock || acts[0].SessionID != "2" || acts[0].UID != 1000 {
		t.Fatalf("relock: %+v", acts)
	}
	// The minute tick does the same, without a second notification.
	i.Now = t0.Add(time.Minute)
	acts = e.Step(i)
	if count(acts, Relock) != 1 || count(acts, Notify) != 0 || len(acts) != 1 {
		t.Errorf("step relock: %+v", acts)
	}
	// Locked again: nothing to do.
	gui.Locked = true
	i.Sessions = []Session{gui, tty}
	if acts := e.Relock(i); len(acts) != 0 {
		t.Errorf("locked: %+v", acts)
	}
	// The grace period still counts from the first lock.
	i.Now = t0.Add(TerminateAfter)
	if acts := e.Step(i); count(acts, Terminate) != 2 {
		t.Errorf("terminate: %+v", acts)
	}
}

func TestRelockOnlyWhileLocked(t *testing.T) {
	e := New(nil)
	i := in(t0, budget.Allowed, 30)
	i.Sessions = []Session{{ID: "2", UID: 1000, Active: true, Graphical: true}}
	if acts := e.Relock(i); len(acts) != 0 {
		t.Errorf("allowed: %+v", acts)
	}
	// Locked verdict but the lock was never carried out (no Step yet).
	i.Verdict = budget.LockedBudget
	if acts := e.Relock(i); len(acts) != 0 {
		t.Errorf("before first lock: %+v", acts)
	}
}
