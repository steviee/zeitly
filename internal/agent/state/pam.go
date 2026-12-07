package state

import (
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
)

// PamMessage is the text the login screen shows when verdict v denies a
// login, in the language of the account trying to log in. nextReset is the
// start of the next zeitly day ("Back at 04:00."), nextOpen the next time
// window start (zero if none in sight).
func PamMessage(l i18n.Lang, v budget.Verdict, now, nextReset, nextOpen time.Time) string {
	switch v {
	case budget.LockedWindow:
		if nextOpen.IsZero() {
			return l.T("agent.pam.window_none")
		}
		return l.T("agent.pam.window", l.When(now, nextOpen))
	case budget.LockedManual:
		return l.T("agent.pam.manual")
	case budget.LockedNetwork:
		return l.T("agent.pam.network")
	case budget.LockedBudget:
		return l.T("agent.pam.budget", nextReset.Format("15:04"))
	}
	return l.T("agent.pam.generic")
}

// PamDecision decides whether an account may log in. root, unmanaged
// accounts and a missing state are always allowed (fail open). The denial
// text is in language l.
func PamDecision(now time.Time, user string, uid int, s *State, l i18n.Lang) (allow bool, msg string) {
	if uid == 0 || user == "root" || s == nil {
		return true, ""
	}
	v, r := s.Verdict(now, uid)
	if !v.Locked() {
		return true, ""
	}
	next := budget.Windows(now, r.Windows, r.WindowExtUntil).Next
	return false, PamMessage(l, v, now, budget.NextDayStart(now, r.ResetHHMM), next)
}

// PamCheckDeps are the dependencies of the pam-check subcommand.
type PamCheckDeps struct {
	User      string                                  // PAM_USER
	LookupUID func(user string) (int, error)          // user name → UID
	Ask       func(user string) (bool, string, error) // ask the running agent; nil = skip
	Lang      func(user string) i18n.Lang             // account language; nil = English
	Dir       string                                  // state directory
	Now       time.Time
}

// PamCheck returns the exit code (0 = allowed, 1 = denied) and the message
// for the login screen, in the language of d.User. Every error allows the
// login.
func PamCheck(d PamCheckDeps) (exit int, msg string) {
	if d.User == "" || d.User == "root" {
		return 0, ""
	}
	lang := i18n.Default
	if d.Lang != nil {
		lang = d.Lang(d.User)
	}
	if d.Ask != nil {
		if allow, m, err := d.Ask(d.User); err == nil {
			if allow {
				return 0, ""
			}
			if m == "" {
				m = lang.T("agent.pam.generic")
			}
			return 1, m
		}
	}
	uid, err := d.LookupUID(d.User)
	if err != nil {
		return 0, ""
	}
	s, err := Load(d.Dir)
	if err != nil {
		return 0, ""
	}
	if allow, m := PamDecision(d.Now, d.User, uid, s, lang); !allow {
		return 1, m
	}
	return 0, ""
}
