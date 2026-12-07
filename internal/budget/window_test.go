package budget

import (
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// 2026-12-07 is a Monday (weekday 1), 2026-12-08 a Tuesday.
func win(day, from, to int) protocol.Window {
	return protocol.Window{Weekday: day, From: from, To: to}
}

func hm(h, m int) int { return h*60 + m }

func TestWindows(t *testing.T) {
	// Monday: 07:00–08:00, 14:00–16:00, 16:00–20:00 (touching).
	// Tuesday: none (all day). Wednesday: 15:00–18:00.
	week := []protocol.Window{
		win(1, hm(7, 0), hm(8, 0)), win(1, hm(14, 0), hm(16, 0)), win(1, hm(16, 0), hm(20, 0)),
		win(3, hm(15, 0), hm(18, 0)),
	}
	zero := ""
	cases := []struct {
		name       string
		now        string
		ws         []protocol.Window
		ext        string
		open, rest bool
		end, next  string
	}{
		{"no windows at all", "2026-12-07 03:00", nil, zero, true, false, zero, zero},
		{"before first window", "2026-12-07 06:30", week, zero, false, true, zero, "2026-12-07 07:00"},
		{"inside", "2026-12-07 07:30", week, zero, true, true, "2026-12-07 08:00", zero},
		{"between", "2026-12-07 12:00", week, zero, false, true, zero, "2026-12-07 14:00"},
		{"touching windows merge", "2026-12-07 15:00", week, zero, true, true, "2026-12-07 20:00", zero},
		{"after last, next day free", "2026-12-07 21:00", week, zero, false, true, zero, "2026-12-08 00:00"},
		{"free day, end far away", "2026-12-08 12:00", week, zero, true, false, zero, zero},
		{"free day, next day starts locked", "2026-12-08 23:30", week, zero, true, true, "2026-12-09 00:00", zero},
		{"extension past window end", "2026-12-07 20:10", week, "2026-12-07 20:25", true, true, "2026-12-07 20:25", zero},
		{"extension touching window", "2026-12-07 13:50", week, "2026-12-07 14:00", true, true, "2026-12-07 20:00", zero},
		{"expired extension", "2026-12-07 20:30", week, "2026-12-07 20:25", false, true, zero, "2026-12-08 00:00"},
		{"next start in two days", "2026-12-09 19:00", []protocol.Window{win(3, hm(15, 0), hm(18, 0)), win(4, hm(15, 0), hm(18, 0)),
			win(5, hm(15, 0), hm(18, 0)), win(6, hm(15, 0), hm(18, 0)), win(0, hm(15, 0), hm(18, 0)),
			win(1, hm(15, 0), hm(18, 0)), win(2, hm(15, 0), hm(18, 0))}, zero, false, true, zero, "2026-12-10 15:00"},
		{"window until midnight, next day free", "2026-12-07 23:30", []protocol.Window{win(1, hm(20, 0), 1440)}, zero, true, false, zero, zero},
		{"window until midnight, next day early window", "2026-12-07 23:30",
			[]protocol.Window{win(1, hm(20, 0), 1440), win(2, 0, hm(1, 0)), win(2, hm(15, 0), hm(16, 0))},
			zero, true, true, "2026-12-08 01:00", zero},
	}
	for _, c := range cases {
		var ext int64
		if c.ext != "" {
			ext = at(c.ext).Unix()
		}
		st := Windows(at(c.now), c.ws, ext)
		if st.Open != c.open || st.Restricted != c.rest {
			t.Errorf("%s: open=%v restricted=%v, want %v %v", c.name, st.Open, st.Restricted, c.open, c.rest)
		}
		check := func(what string, got time.Time, want string) {
			if want == "" {
				if !got.IsZero() {
					t.Errorf("%s: %s = %s, want zero", c.name, what, got)
				}
				return
			}
			if !got.Equal(at(want)) {
				t.Errorf("%s: %s = %s, want %s", c.name, what, got, want)
			}
		}
		check("end", st.End, c.end)
		check("next", st.Next, c.next)
	}
}

func TestWindowsDST(t *testing.T) {
	// Sunday 2026-03-29: 02:00 → 03:00. A window 01:00–04:00 is 2 real hours.
	ws := []protocol.Window{win(0, hm(1, 0), hm(4, 0)), win(0, hm(18, 0), hm(19, 0))}
	st := Windows(at("2026-03-29 01:30"), ws, 0)
	if !st.Open || !st.End.Equal(at("2026-03-29 04:00")) {
		t.Errorf("spring: %+v", st)
	}
	if m := minutesUntil(at("2026-03-29 01:30"), st.End); m != 90 {
		t.Errorf("spring: %d minutes, want 90", m)
	}
	// Sunday 2026-10-25: 03:00 → 02:00. A window 01:00–04:00 is 4 real hours.
	st = Windows(at("2026-10-25 01:00"), ws, 0)
	if m := minutesUntil(at("2026-10-25 01:00"), st.End); !st.Open || m != 240 {
		t.Errorf("autumn: %+v, %d minutes, want 240", st, m)
	}
	st = Windows(at("2026-10-25 12:00"), ws, 0)
	if st.Open || !st.Next.Equal(at("2026-10-25 18:00")) {
		t.Errorf("autumn afternoon: %+v", st)
	}
}

func TestGrantOpensWindow(t *testing.T) {
	ws := []protocol.Window{win(1, hm(14, 0), hm(20, 0))}
	cases := []struct {
		name, now, ext string
		minutes        int
		want           string // "" = no extension
	}{
		{"near the end", "2026-12-07 19:55", "", 30, "2026-12-07 20:25"},
		{"far from the end", "2026-12-07 15:00", "", 30, ""},
		{"exactly to the end", "2026-12-07 19:30", "", 30, ""},
		{"outside", "2026-12-07 21:00", "", 15, "2026-12-07 21:15"},
		{"before the window", "2026-12-07 10:00", "", 60, "2026-12-07 11:00"},
		{"longer extension exists", "2026-12-07 20:05", "2026-12-07 21:00", 30, ""},
		{"shorter extension exists", "2026-12-07 20:05", "2026-12-07 20:20", 30, "2026-12-07 20:35"},
		{"free day", "2026-12-08 12:00", "", 30, ""},
	}
	for _, c := range cases {
		var ext int64
		if c.ext != "" {
			ext = at(c.ext).Unix()
		}
		until, ok := GrantOpensWindow(at(c.now), ws, ext, c.minutes)
		if c.want == "" {
			if ok {
				t.Errorf("%s: extension until %s, want none", c.name, until)
			}
			continue
		}
		if !ok || !until.Equal(at(c.want)) {
			t.Errorf("%s: got %s %v, want %s", c.name, until, ok, c.want)
		}
	}
}

func TestValidateDay(t *testing.T) {
	ok := []protocol.Window{win(1, hm(16, 0), hm(20, 0)), win(1, hm(14, 0), hm(16, 0))}
	if err := ValidateDay(ok); err != nil || ok[0].From != hm(14, 0) {
		t.Errorf("touching: %v %v", err, ok)
	}
	if err := ValidateDay([]protocol.Window{win(1, hm(14, 0), hm(16, 1)), win(1, hm(16, 0), hm(20, 0))}); err != ErrWindowOverlap {
		t.Errorf("overlap: %v", err)
	}
	for _, w := range []protocol.Window{win(1, 600, 600), win(1, 700, 600), win(1, -1, 10), win(1, 0, 1441)} {
		if ValidateDay([]protocol.Window{w}) == nil {
			t.Errorf("%+v must be invalid", w)
		}
	}
	if ValidateDay([]protocol.Window{win(1, 0, 1440)}) != nil {
		t.Error("whole day must be valid")
	}
}

func TestEvaluateWindows(t *testing.T) {
	ws := []protocol.Window{win(1, hm(14, 0), hm(20, 0))}
	r := protocol.AccountRules{Managed: true, DailyBudgetMin: intp(60), Windows: ws}
	if v := Evaluate(at("2026-12-07 21:00"), r, 0, false); v != LockedWindow {
		t.Errorf("outside: %v", v)
	}
	if v := Evaluate(at("2026-12-07 21:00"), r, 0, true); v != LockedWindow {
		t.Errorf("window beats network: %v", v)
	}
	r.ManualLock = true
	if v := Evaluate(at("2026-12-07 21:00"), r, 0, false); v != LockedManual {
		t.Errorf("manual beats window: %v", v)
	}
	r.ManualLock, r.DailyBudgetMin = false, nil
	if v := Evaluate(at("2026-12-07 21:00"), r, 0, false); v != LockedWindow {
		t.Errorf("unlimited budget outside window: %v", v)
	}
	if v := Evaluate(at("2026-12-07 15:00"), r, 0, false); v != Allowed {
		t.Errorf("inside: %v", v)
	}
	r.WindowExtUntil = at("2026-12-07 21:30").Unix()
	if v := Evaluate(at("2026-12-07 21:00"), r, 0, false); v != Allowed {
		t.Errorf("extended: %v", v)
	}
	if LockedWindow.String() != "locked_window" || !LockedWindow.Locked() {
		t.Error("LockedWindow string/locked")
	}
}

func TestStatusAt(t *testing.T) {
	ws := []protocol.Window{win(1, hm(14, 0), hm(20, 0))}
	r := protocol.AccountRules{Managed: true, DailyBudgetMin: intp(60), Windows: ws}
	// Budget ends first: 60 minutes, no window end named.
	st := StatusAt(at("2026-12-07 15:00"), r, 0)
	if st.Remaining != 60 || st.Unlimited || !st.WindowEnd.IsZero() {
		t.Errorf("budget first: %+v", st)
	}
	// Window ends first: 10 minutes until 20:00.
	st = StatusAt(at("2026-12-07 19:50"), r, 0)
	if st.Remaining != 10 || !st.WindowEnd.Equal(at("2026-12-07 20:00")) {
		t.Errorf("window first: %+v", st)
	}
	// Rounded up: 30 seconds left is one minute.
	st = StatusAt(at("2026-12-07 19:59").Add(30*time.Second), r, 0)
	if st.Remaining != 1 {
		t.Errorf("rounding: %+v", st)
	}
	// Unlimited budget: the window end limits.
	r.DailyBudgetMin = nil
	st = StatusAt(at("2026-12-07 15:00"), r, 0)
	if st.Remaining != 300 || st.Unlimited {
		t.Errorf("unlimited budget: %+v", st)
	}
	// Outside: nothing left, next start named.
	st = StatusAt(at("2026-12-07 10:00"), r, 0)
	if st.Remaining != 0 || st.Unlimited || !st.Next.Equal(at("2026-12-07 14:00")) {
		t.Errorf("outside: %+v", st)
	}
	// Free day with unlimited budget stays unlimited.
	if st = StatusAt(at("2026-12-08 12:00"), r, 0); !st.Unlimited {
		t.Errorf("free day: %+v", st)
	}
}
