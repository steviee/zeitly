package budget

import (
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

var berlin = mustLoc("Europe/Berlin")

func mustLoc(name string) *time.Location {
	l, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return l
}

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, berlin)
	if err != nil {
		panic(err)
	}
	return t
}

func intp(i int) *int { return &i }

func TestDayStart(t *testing.T) {
	cases := []struct{ now, reset, want string }{
		{"2026-12-01 03:59", "04:00", "2026-11-30 04:00"},
		{"2026-12-01 04:00", "04:00", "2026-12-01 04:00"},
		{"2026-12-01 23:30", "04:00", "2026-12-01 04:00"},
		{"2026-12-01 00:10", "00:00", "2026-12-01 00:00"},
		{"2026-12-01 05:00", "", "2026-12-01 04:00"}, // default 04:00
		// Clock change: the day after switching to summer time.
		{"2026-03-29 12:00", "04:00", "2026-03-29 04:00"},
	}
	for _, c := range cases {
		got := DayStart(at(c.now), c.reset)
		if !got.Equal(at(c.want)) {
			t.Errorf("DayStart(%s, %q) = %s, want %s", c.now, c.reset, got, c.want)
		}
		if got.Location() != berlin {
			t.Errorf("location: got %s", got.Location())
		}
	}
}

func TestRemaining(t *testing.T) {
	r := protocol.AccountRules{Managed: true, DailyBudgetMin: intp(180), GrantedMin: 30, UsedMin: 200}
	if m, u := Remaining(at("2026-12-01 12:00"), r, 5); m != 5 || u {
		t.Errorf("got %d,%v want 5,false", m, u)
	}
	r.UsedMin = 300
	if m, u := Remaining(at("2026-12-01 12:00"), r, 0); m != 0 || u {
		t.Errorf("never negative: got %d,%v", m, u)
	}
	r.DailyBudgetMin = nil
	if _, u := Remaining(at("2026-12-01 12:00"), r, 0); !u {
		t.Errorf("nil budget must be unlimited")
	}
}

func TestEvaluatePriority(t *testing.T) {
	now := at("2026-12-01 15:00")
	base := func() protocol.AccountRules {
		return protocol.AccountRules{Managed: true, DailyBudgetMin: intp(60), ResetHHMM: "04:00"}
	}
	cases := []struct {
		name  string
		mod   func(*protocol.AccountRules)
		local int
		net   bool
		want  Verdict
	}{
		{"frei", func(r *protocol.AccountRules) {}, 0, false, Allowed},
		{"manual without end", func(r *protocol.AccountRules) { r.ManualLock = true }, 0, false, LockedManual},
		{"manual until later", func(r *protocol.AccountRules) {
			r.ManualLock, r.ManualLockUntil = true, now.Add(time.Hour).Unix()
		}, 0, false, LockedManual},
		{"manual expired", func(r *protocol.AccountRules) {
			r.ManualLock, r.ManualLockUntil = true, now.Add(-time.Minute).Unix()
		}, 0, false, Allowed},
		{"manual beats network and budget", func(r *protocol.AccountRules) {
			r.ManualLock, r.UsedMin = true, 60
		}, 0, true, LockedManual},
		{"manual despite grant", func(r *protocol.AccountRules) {
			r.ManualLock, r.GrantedMin = true, 15
		}, 0, false, LockedManual},
		{"network expired", func(r *protocol.AccountRules) {}, 0, true, LockedNetwork},
		{"network beats budget", func(r *protocol.AccountRules) { r.UsedMin = 60 }, 0, true, LockedNetwork},
		{"budget used up", func(r *protocol.AccountRules) { r.UsedMin = 55 }, 5, false, LockedBudget},
		{"grant lifts budget lock", func(r *protocol.AccountRules) {
			r.UsedMin, r.GrantedMin = 60, 15
		}, 0, false, Allowed},
		{"not managed", func(r *protocol.AccountRules) {
			r.Managed, r.ManualLock, r.UsedMin = false, true, 999
		}, 0, true, Allowed},
		{"no limit despite network", func(r *protocol.AccountRules) { r.DailyBudgetMin = nil }, 0, true, Allowed},
		{"no limit, manually locked", func(r *protocol.AccountRules) {
			r.DailyBudgetMin, r.ManualLock = nil, true
		}, 0, false, LockedManual},
	}
	for _, c := range cases {
		r := base()
		c.mod(&r)
		if got := Evaluate(now, r, c.local, c.net); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestManualLockActive(t *testing.T) {
	now := at("2026-12-01 15:00")
	r := protocol.AccountRules{ManualLock: true, ManualLockUntil: now.Unix()}
	if ManualLockActive(now, r) {
		t.Error("lock ending exactly now must be inactive")
	}
}

func TestVerdictString(t *testing.T) {
	if LockedBudget.String() != "locked_budget" {
		t.Errorf("got %q", LockedBudget.String())
	}
}

func TestNextDayStart(t *testing.T) {
	if got := NextDayStart(at("2026-12-01 03:59"), "04:00"); !got.Equal(at("2026-12-01 04:00")) {
		t.Errorf("got %s", got)
	}
	if got := NextDayStart(at("2026-12-01 22:00"), "04:00"); !got.Equal(at("2026-12-02 04:00")) {
		t.Errorf("got %s", got)
	}
}
