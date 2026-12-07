// Package budget computes daily limits, remaining time and the lock
// verdict for an account. The package is pure: no I/O, no global clock.
package budget

import (
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// DefaultReset is the reset time of day when none is set.
const DefaultReset = "04:00"

// Verdict is the decision for an account, in order of precedence.
type Verdict int

const (
	Allowed Verdict = iota
	LockedManual
	LockedNetwork
	LockedBudget
	// LockedWindow: outside the person's time windows. Appended at the
	// end so the numbers of the others stay the same.
	LockedWindow
)

func (v Verdict) String() string {
	switch v {
	case Allowed:
		return "allowed"
	case LockedManual:
		return "locked_manual"
	case LockedNetwork:
		return "locked_network"
	case LockedBudget:
		return "locked_budget"
	case LockedWindow:
		return "locked_window"
	}
	return "unknown"
}

// Locked reports whether the verdict is a lock.
func (v Verdict) Locked() bool { return v != Allowed }

// ParseReset parses "HH:MM". Invalid or empty values yield 04:00.
func ParseReset(s string) (hour, min int) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		t, _ = time.Parse("15:04", DefaultReset)
	}
	return t.Hour(), t.Minute()
}

// DayStart returns the start of the zeitly day that contains now, in now.Location().
func DayStart(now time.Time, resetHHMM string) time.Time {
	h, m := ParseReset(resetHHMM)
	y, mo, d := now.Date()
	start := time.Date(y, mo, d, h, m, 0, 0, now.Location())
	if now.Before(start) {
		start = time.Date(y, mo, d-1, h, m, 0, 0, now.Location())
	}
	return start
}

// NextDayStart returns the start of the following zeitly day.
func NextDayStart(now time.Time, resetHHMM string) time.Time {
	s := DayStart(now, resetHHMM)
	h, m := ParseReset(resetHHMM)
	y, mo, d := s.Date()
	return time.Date(y, mo, d+1, h, m, 0, 0, now.Location())
}

// Remaining returns the remaining minutes at now: the remaining budget of
// the day, capped by the end of the current time window. localUnsyncedMin
// are minutes counted locally that the server does not know yet. Never
// negative; 0 outside a window.
func Remaining(now time.Time, r protocol.AccountRules, localUnsyncedMin int) (min int, unlimited bool) {
	st := StatusAt(now, r, localUnsyncedMin)
	return st.Remaining, st.Unlimited
}

// budgetRemaining is the remaining budget alone, without windows.
func budgetRemaining(r protocol.AccountRules, localUnsyncedMin int) (min int, unlimited bool) {
	if r.DailyBudgetMin == nil {
		return 0, true
	}
	rem := *r.DailyBudgetMin + r.GrantedMin - r.UsedMin - localUnsyncedMin
	if rem < 0 {
		rem = 0
	}
	return rem, false
}

// ManualLockActive reports whether a manual lock applies at time now.
func ManualLockActive(now time.Time, r protocol.AccountRules) bool {
	return r.ManualLock && (r.ManualLockUntil == 0 || now.Unix() < r.ManualLockUntil)
}

// Evaluate decides for an account. Precedence: manual lock > time window
// > network > budget. Unmanaged accounts are always allowed; accounts
// without a budget are only locked manually or by a window.
func Evaluate(now time.Time, r protocol.AccountRules, localUnsyncedMin int, netExpired bool) Verdict {
	if !r.Managed {
		return Allowed
	}
	if ManualLockActive(now, r) {
		return LockedManual
	}
	if st := Windows(now, r.Windows, r.WindowExtUntil); !st.Open {
		return LockedWindow
	}
	rem, unlimited := budgetRemaining(r, localUnsyncedMin)
	if unlimited {
		return Allowed
	}
	if netExpired {
		return LockedNetwork
	}
	if rem <= 0 {
		return LockedBudget
	}
	return Allowed
}
