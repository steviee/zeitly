// Package enforce is the state machine for warnings, locking and
// terminating sessions (spec 6.3, 6.4). It is pure: it returns actions but
// does not carry them out. Its memory is persisted so that an agent restart
// neither repeats a warning nor lifts a lock.
package enforce

import (
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/netwatch"
)

// TerminateAfter is the time between locking and terminating a session.
const TerminateAfter = 2 * time.Minute

// TerminateAfterRequest replaces TerminateAfter while a request for more
// time is open, so parents have time to react before the session (and the
// running game) ends.
const TerminateAfterRequest = 5 * time.Minute

// RelockAfter is how long after a lock an unlocked session is taken as
// unlocked by the user (and not as a lock screen that is still coming up).
const RelockAfter = 3 * time.Second

var (
	budgetThresholds = []int{1, 5, 10} // ascending
	netThresholds    = []int{1, 5, 15} // ascending
)

// Session is a logind session.
type Session struct {
	ID        string
	UID       int
	Active    bool
	Idle      bool
	Graphical bool // Wayland or X11, i.e. it has a lock screen
	Locked    bool // logind LockedHint: the lock screen is up
}

// ActionKind is the kind of an action.
type ActionKind int

const (
	Notify ActionKind = iota
	Lock
	Terminate
	Relock // lock again: the session was unlocked during the grace period
)

func (k ActionKind) String() string {
	switch k {
	case Notify:
		return "notify"
	case Lock:
		return "lock"
	case Terminate:
		return "terminate"
	case Relock:
		return "relock"
	}
	return "unknown"
}

// Action is an action to carry out. Notify targets the account (empty
// SessionID), Lock and Terminate target a session. Title and Body are
// already in Lang, the account's language; the runner uses Lang for its own
// labels (sender name, request button).
type Action struct {
	Kind          ActionKind
	UID           int
	SessionID     string
	Title, Body   string
	RequestButton bool
	Lang          i18n.Lang
}

// Input is the state of an account at one point in time.
type Input struct {
	Now            time.Time
	UID            int
	Verdict        budget.Verdict
	RemainingMin   int
	Unlimited      bool
	Net            netwatch.Phase
	NetLeft        time.Duration
	Sessions       []Session // all sessions of the machine; filtered by UID here
	RequestAllowed bool
	RequestOpen    bool      // a request is waiting for the parents
	DayStart       time.Time // start of the current zeitly day
	NextReset      time.Time // start of the next day, for "Back at …"
	Lang           i18n.Lang // language of the account's texts
	// WindowEnd is set when a time window ends before the budget: the
	// warnings then name this time.
	WindowEnd time.Time
	// NextAllowed is the next window start while locked by a window, for
	// "Back at …"; zero if none in sight.
	NextAllowed time.Time
}

// Memory is the persisted memory per account.
type Memory struct {
	WarnedAt       map[int]bool     `json:"warned_at"`       // 10, 5, 1
	NetWarned      map[int]bool     `json:"net_warned"`      // 15, 5, 1
	LockedAt       int64            `json:"locked_at"`       // 0 = not locked
	LockedSessions map[string]int64 `json:"locked_sessions"` // session → time of lock
	DayStart       int64            `json:"day_start"`
}

func (m *Memory) init() {
	if m.WarnedAt == nil {
		m.WarnedAt = map[int]bool{}
	}
	if m.NetWarned == nil {
		m.NetWarned = map[int]bool{}
	}
	if m.LockedSessions == nil {
		m.LockedSessions = map[string]int64{}
	}
}

// Enforcer holds the memory of all accounts.
type Enforcer struct {
	m map[int]*Memory
}

// New creates an Enforcer from saved memory (may be nil).
func New(m map[int]*Memory) *Enforcer {
	if m == nil {
		m = map[int]*Memory{}
	}
	for _, v := range m {
		v.init()
	}
	return &Enforcer{m: m}
}

// Memory returns the memory to persist.
func (e *Enforcer) Memory() map[int]*Memory { return e.m }

// ForgetSessionsBefore drops the sessions locked before the PC started.
// logind counts session IDs from 1 again at every boot, so the first session
// after it would otherwise pass for one whose grace period is long over and
// be ended at once, without a lock or a reason.
func (e *Enforcer) ForgetSessionsBefore(boot time.Time) {
	for _, m := range e.m {
		for id, at := range m.LockedSessions {
			if at < boot.Unix() {
				delete(m.LockedSessions, id)
			}
		}
	}
}

// Step evaluates one account and returns the actions needed.
func (e *Enforcer) Step(in Input) []Action {
	mem := e.m[in.UID]
	if mem == nil {
		mem = &Memory{}
		mem.init()
		e.m[in.UID] = mem
	}
	if ds := in.DayStart.Unix(); ds != mem.DayStart {
		mem.DayStart = ds
		clear(mem.WarnedAt)
	}

	var sessions []Session
	for _, s := range in.Sessions {
		if s.UID == in.UID {
			sessions = append(sessions, s)
		}
	}

	if in.Verdict.Locked() {
		return e.locked(in, mem, sessions)
	}

	var acts []Action
	if mem.LockedAt != 0 {
		mem.LockedAt = 0
		clear(mem.LockedSessions)
		clear(mem.WarnedAt)
		clear(mem.NetWarned)
	}
	if in.Net == netwatch.Online {
		clear(mem.NetWarned)
	}
	if in.Unlimited || len(sessions) == 0 {
		return acts
	}

	if in.Net == netwatch.Countdown {
		left := int((in.NetLeft + time.Minute - 1) / time.Minute) // round up
		if crossed(netThresholds, left, mem.NetWarned) {
			acts = append(acts, Action{
				Kind: Notify, UID: in.UID,
				Title: in.Lang.T("agent.net.title"),
				Body:  in.Lang.T("agent.net.countdown", minutes(in.Lang, left)),
				Lang:  in.Lang,
			})
		}
	}

	rearm(budgetThresholds, in.RemainingMin, mem.WarnedAt)
	if crossed(budgetThresholds, in.RemainingMin, mem.WarnedAt) {
		title := in.Lang.T("agent.warn.title", minutes(in.Lang, in.RemainingMin))
		if !in.WindowEnd.IsZero() {
			title = in.Lang.T("agent.warn.window.title", in.WindowEnd.In(in.Now.Location()).Format("15:04"), minutes(in.Lang, in.RemainingMin))
		}
		acts = append(acts, Action{
			Kind: Notify, UID: in.UID,
			Title:         title,
			Body:          in.Lang.T("agent.warn.body"),
			RequestButton: in.RequestAllowed,
			Lang:          in.Lang,
		})
	}
	return acts
}

func (e *Enforcer) locked(in Input, mem *Memory, sessions []Session) []Action {
	now := in.Now.Unix()
	if mem.LockedAt == 0 {
		mem.LockedAt = now
	}
	present := map[string]bool{}
	var acts []Action
	newLock := false
	for _, s := range sessions {
		present[s.ID] = true
		at, ok := mem.LockedSessions[s.ID]
		switch {
		case !ok:
			mem.LockedSessions[s.ID] = now
			acts = append(acts, Action{Kind: Lock, UID: in.UID, SessionID: s.ID})
			newLock = true
		case in.Now.Sub(time.Unix(at, 0)) >= terminateAfter(in):
			acts = append(acts, Action{Kind: Terminate, UID: in.UID, SessionID: s.ID})
		case unlocked(s, at, in.Now):
			acts = append(acts, Action{Kind: Relock, UID: in.UID, SessionID: s.ID})
		}
	}
	for id := range mem.LockedSessions {
		if !present[id] {
			delete(mem.LockedSessions, id)
		}
	}
	if newLock {
		title, body := lockText(in)
		// After the budget runs out or outside a time window the child can
		// still ask for more time (not during a manual or network lock).
		req := Askable(in.Verdict) && in.RequestAllowed
		switch {
		case req && in.Verdict == budget.LockedWindow:
			body += " " + in.Lang.T("agent.lock.can_request")
		case req:
			body = in.Lang.T("agent.lock.can_request")
		}
		acts = append(acts, Action{Kind: Notify, UID: in.UID, Title: title, Body: body, RequestButton: req, Lang: in.Lang})
	}
	return acts
}

// Relock returns a Relock action for every graphical session of the
// account that was locked and has been unlocked since, while the account is
// still locked. GNOME's lock screen unlocks even when the PAM account check
// refuses, so without this the grace period before terminating would be
// free screen time. The agent calls it more often than Step (every few
// seconds); it changes no memory.
func (e *Enforcer) Relock(in Input) []Action {
	mem := e.m[in.UID]
	if mem == nil || mem.LockedAt == 0 || !in.Verdict.Locked() {
		return nil
	}
	var acts []Action
	for _, s := range in.Sessions {
		if s.UID != in.UID {
			continue
		}
		at, ok := mem.LockedSessions[s.ID]
		if ok && in.Now.Sub(time.Unix(at, 0)) < terminateAfter(in) && unlocked(s, at, in.Now) {
			acts = append(acts, Action{Kind: Relock, UID: in.UID, SessionID: s.ID})
		}
	}
	return acts
}

// unlocked reports whether a graphical session that was locked at "at"
// shows no lock screen any more.
func unlocked(s Session, at int64, now time.Time) bool {
	return s.Graphical && !s.Locked && now.Sub(time.Unix(at, 0)) >= RelockAfter
}

func terminateAfter(in Input) time.Duration { return GraceFor(in.Verdict, in.RequestOpen) }

// Askable reports whether a child may ask for more time under verdict v:
// after the budget runs out and outside a time window.
func Askable(v budget.Verdict) bool { return v == budget.LockedBudget || v == budget.LockedWindow }

// GraceFor is how long a locked session lives before it is ended: longer
// while a request the child may ask is waiting for the parents.
func GraceFor(v budget.Verdict, requestOpen bool) time.Duration {
	if requestOpen && Askable(v) {
		return TerminateAfterRequest
	}
	return TerminateAfter
}

func lockText(in Input) (title, body string) {
	l := in.Lang
	switch in.Verdict {
	case budget.LockedManual:
		return l.T("agent.lock.manual.title"), l.T("agent.lock.manual.body")
	case budget.LockedNetwork:
		return l.T("agent.net.title"), l.T("agent.lock.network.body")
	case budget.LockedWindow:
		if in.NextAllowed.IsZero() {
			return l.T("agent.lock.window.title"), l.T("agent.lock.window.none")
		}
		return l.T("agent.lock.window.title"), l.T("agent.lock.window.body", l.When(in.Now, in.NextAllowed))
	}
	return l.T("agent.lock.budget.title"), l.T("agent.lock.budget.body", in.NextReset.Format("15:04"))
}

// crossed reports whether value has reached the smallest matching threshold
// that was not reported yet. That one and all larger ones are then marked.
func crossed(thresholds []int, value int, warned map[int]bool) bool {
	for i, th := range thresholds {
		if value > th {
			continue
		}
		if warned[th] {
			return false
		}
		for _, t := range thresholds[i:] {
			warned[t] = true
		}
		return true
	}
	return false
}

// rearm releases thresholds that the remaining time is above again (for
// example after a grant).
func rearm(thresholds []int, value int, warned map[int]bool) {
	for _, th := range thresholds {
		if value > th {
			delete(warned, th)
		}
	}
}

func minutes(l i18n.Lang, n int) string { return l.N("agent.minutes", n) }
