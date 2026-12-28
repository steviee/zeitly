// Package loop is the agent's main loop. Once a minute it measures,
// evaluates network and budget, enforces, syncs with the server and saves
// the state. All system access goes through interfaces so the loop can be
// tested with fakes and injected time.
package loop

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/steviee/zeitly/internal/agent/locale"
	"github.com/steviee/zeitly/internal/agent/reconcile"
	"github.com/steviee/zeitly/internal/agent/state"
	"github.com/steviee/zeitly/internal/agent/statusdialog"
	"github.com/steviee/zeitly/internal/agent/sys"
	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/netwatch"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/usage"
)

// Loop timings (spec, global constraints).
const (
	ReconcileEvery = 5 * time.Minute
	ClockSkewLimit = 5 * time.Minute
	SyncTimeout    = 20 * time.Second
	RequestTimeout = 10 * time.Second
	UpdateRetry    = 10 * time.Minute
	// IdleAfter is how long without keyboard or mouse a session stops
	// counting, unless an app (a video, a game) keeps the desktop awake.
	// It is the agent's own and does not follow the account's settings.
	IdleAfter = 3 * time.Minute
)

// Client is the connection to the server.
type Client interface {
	Sync(ctx context.Context, r protocol.SyncRequest) (protocol.SyncResponse, error)
	Request(ctx context.Context, r protocol.TimeRequest) error
	FetchBinary(ctx context.Context, version, sha256, dst string) error
}

// Error codes for requests. They travel over the local socket and are
// turned into sentences for children by statusdialog.RequestErrorText.
var (
	ErrOffline     = errors.New("offline")
	ErrLocked      = errors.New("locked")
	ErrAlreadyOpen = errors.New("already open")
	ErrNotManaged  = errors.New("not managed")
	ErrBadMinutes  = errors.New("invalid minutes")
)

// Loop wires all parts of the agent together.
type Loop struct {
	Sessions   sys.Sessions
	Link       sys.Link
	Runner     sys.UserRunner
	Idle       sys.Idle // nil: only logind's IdleHint
	Client     Client   // nil: no server configured
	Env        reconcile.Env
	State      *state.State
	Dir        string // state directory; empty: do not save
	CgroupRoot string // /sys/fs/cgroup
	NameRoot   string // root for .desktop, Steam and /proc files, "/"
	// LocaleRoot is the root for AccountsService and locale.conf, which pick
	// each account's language ("/" in production). Empty: always English.
	LocaleRoot string
	Passwd     func() ([]PasswdEntry, error)
	Version    string
	Hostname   string
	BinaryPath string       // target of the self-update
	Exit       func()       // after the self-update: end the process
	Uninstall  func()       // after removing all parts: delete files, stop the service
	Async      func(func()) // nil: go f()
	// LockNotifyDelay holds back the notification that goes with a new
	// lock until the lock screen is up: a critical notification on the
	// lock screen wakes the monitors, which GNOME switches off at once when
	// the session was idle before the lock. 0: no delay (tests).
	LockNotifyDelay time.Duration
	// LockNotifyRetry is the wait between attempts to show the notification
	// of a new lock while the desktop can't show it yet: right after an
	// automatic login GNOME is still starting. 0: one attempt (tests).
	LockNotifyRetry time.Duration
	// BootTime is when the PC started. Locks of sessions from before it are
	// forgotten. Zero: unknown, keep them.
	BootTime time.Time

	mu            sync.Mutex
	syncMu        sync.Mutex
	indicatorSeen map[string]bool // sessions the indicator was started for
	indicatorErr  map[int]string  // last error per account ("" = ok)
	enf           *enforce.Enforcer
	namer         *usage.Namer
	started       bool
	seen          map[string]bool // sessions that already got the login info
	online        bool            // last sync succeeded
	linkUp        bool
	lastReconcile time.Time
	parts         []protocol.PartStatus
	lastPartErr   map[string]string
	skewed        bool
	listErr       string
	idleErr       string         // last error of Idle, logged once
	appsLogged    map[int]string // per account the app scopes last logged
	uninstalled   bool
	decisions     map[int]decision     // last decision per account, for the status window
	msgShowing    map[msgKey]bool      // messages on screen right now
	msgAgain      map[msgKey]time.Time // closed without "Read": show again then
}

type decision struct {
	status  string
	minutes int
	at      time.Time
}

func (l *Loop) init() {
	if l.enf != nil {
		return
	}
	if l.State == nil {
		l.State = state.New()
	}
	l.enf = enforce.New(l.State.Enforce)
	if !l.BootTime.IsZero() {
		l.enf.ForgetSessionsBefore(l.BootTime)
	}
	l.State.Enforce = l.enf.Memory()
	l.seen = map[string]bool{}
	l.lastPartErr = map[string]string{}
	l.indicatorSeen = map[string]bool{}
	l.indicatorErr = map[int]string{}
	l.linkUp = true
	l.setNamer()
}

func (l *Loop) setNamer() {
	rules := l.State.AppRules
	if len(rules) == 0 {
		rules = usage.DefaultRules()
	}
	root := l.NameRoot
	if root == "" {
		root = "/"
	}
	l.namer = &usage.Namer{Root: root, Rules: rules}
}

func (l *Loop) async(f func()) {
	if l.Async != nil {
		l.Async(f)
		return
	}
	go f()
}

// Tick runs one pass. It is called once a minute.
func (l *Loop) Tick(now time.Time) {
	l.mu.Lock()
	l.init()
	if l.uninstalled {
		l.mu.Unlock()
		return
	}
	var later []func()
	sessions := l.listSessions(now)
	later = append(later, l.loginInfo(now, sessions)...)
	l.measure(now, sessions)
	l.updateNet(now)
	later = append(later, l.enforce(now, sessions)...)
	later = append(later, l.messages(now, sessions)...)
	indicatorsDue := !l.started || now.Sub(l.lastReconcile) >= ReconcileEvery
	if indicatorsDue {
		l.reconcile(now)
	}
	later = append(later, l.indicators(now, sessions, indicatorsDue)...)
	l.started = true
	req, upTo, doSync := l.syncRequest(now)
	l.save()
	l.mu.Unlock()
	for _, f := range later {
		l.async(f)
	}

	if doSync {
		l.sync(now, req, upTo)
	}
}

// sync sends req, applies the answer and carries out its consequences
// (notifications, uninstall, self-update). Syncs run one after another so
// that no older answer overwrites a newer one.
func (l *Loop) sync(now time.Time, req protocol.SyncRequest, upTo int64) {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), SyncTimeout)
	resp, err := l.Client.Sync(ctx, req)
	cancel()

	l.mu.Lock()
	if err != nil {
		l.online = false
		l.mu.Unlock()
		return
	}
	l.online = true
	later := l.applySync(now, resp, state.EventIDs(req.Events), upTo)
	update := l.pendingUpdate(now)
	uninstall := l.uninstalled
	l.save()
	l.mu.Unlock()
	for _, f := range later {
		l.async(f)
	}
	if uninstall {
		if l.Uninstall != nil {
			l.Uninstall()
		}
		return
	}
	if update != nil {
		l.selfUpdate(*update)
	}
}

// PushSync syncs right away because the server announced news (a grant, a
// lock, a decided request) and applies the result at once instead of at
// the next minute tick.
func (l *Loop) PushSync(now time.Time) {
	l.mu.Lock()
	l.init()
	if l.uninstalled || l.Client == nil || !l.started {
		l.mu.Unlock()
		return
	}
	req := protocol.SyncRequest{AgentVersion: l.Version, Hostname: l.Hostname, Packaged: l.Env.Packaged(), ClockUnix: now.Unix()}
	l.mu.Unlock()
	l.sync(now, req, math.MinInt64)
	l.Enforce(time.Now())
}

// FirstSyncEvery is the interval of FirstSync after the start.
const FirstSyncEvery = 2 * time.Second

// FirstSync gets the rules from the server as soon as the network is up
// after the start and applies them at once. At boot the first Tick usually
// runs before the network is there; without FirstSync, rules changed while
// the PC was off would arrive with the next minute tick and lock a child
// one more tick later, in the middle of a game. The caller calls it every
// FirstSyncEvery until it reports done.
func (l *Loop) FirstSync(now time.Time) (done bool) {
	l.mu.Lock()
	l.init()
	if l.uninstalled || l.Client == nil {
		l.mu.Unlock()
		return true
	}
	if !l.started {
		l.mu.Unlock()
		return false
	}
	if !l.online {
		l.updateNet(now)
		if !l.linkUp {
			l.mu.Unlock()
			return false
		}
		req := protocol.SyncRequest{AgentVersion: l.Version, Hostname: l.Hostname, Packaged: l.Env.Packaged(), ClockUnix: now.Unix()}
		l.mu.Unlock()
		l.sync(now, req, math.MinInt64)
		l.mu.Lock()
		if !l.online {
			l.mu.Unlock()
			return false
		}
	}
	l.mu.Unlock()
	l.Enforce(now)
	return true
}

// Enforce runs warnings, locks and terminations outside the minute tick,
// without counting minutes or syncing.
func (l *Loop) Enforce(now time.Time) {
	l.mu.Lock()
	l.init()
	if l.uninstalled || !l.started {
		l.mu.Unlock()
		return
	}
	sessions := l.listSessions(now)
	later := l.enforce(now, sessions)
	later = append(later, l.messages(now, sessions)...)
	l.save()
	l.mu.Unlock()
	for _, f := range later {
		l.async(f)
	}
}

// QuickEvery is the interval of the quick syncs while a request is open
// (more-time spec 6.6) and of Guard.
const QuickEvery = 5 * time.Second

// Guard locks sessions again that were unlocked while their account is
// locked (GNOME's lock screen unlocks even when the PAM account check
// refuses), and locks sessions that started since the last tick, such as
// an automatic login at boot. The caller calls it every QuickEvery; it only
// looks at the sessions while some account is locked.
func (l *Loop) Guard(now time.Time) {
	l.mu.Lock()
	l.init()
	if l.uninstalled || !l.started || !l.anyLocked() {
		l.mu.Unlock()
		return
	}
	sessions, err := l.Sessions.List()
	if err != nil {
		l.mu.Unlock()
		return
	}
	var later []func()
	acted := false
	for _, uid := range l.uids() {
		ev, ok := l.evaluate(now, uid)
		if !ok {
			continue
		}
		if ev.verdict.Locked() && l.newSession(uid, sessions) {
			l.mu.Unlock()
			l.Enforce(now) // also locks unlocked sessions again
			return
		}
		in := enforce.Input{Now: now, UID: uid, Verdict: ev.verdict, Sessions: sessions, RequestOpen: ev.rules.RequestOpen}
		for _, a := range l.enf.Relock(in) {
			later = append(later, l.act(now, a, ev.verdict)...)
			acted = true
		}
	}
	if acted {
		l.save() // the events
	}
	l.mu.Unlock()
	for _, f := range later {
		l.async(f)
	}
}

// newSession reports whether the account has a session that was not locked yet.
func (l *Loop) newSession(uid int, sessions []enforce.Session) bool {
	m := l.enf.Memory()[uid]
	for _, s := range sessions {
		if s.UID != uid {
			continue
		}
		if m == nil {
			return true
		}
		if _, ok := m.LockedSessions[s.ID]; !ok {
			return true
		}
	}
	return false
}

func (l *Loop) anyLocked() bool {
	for _, m := range l.enf.Memory() {
		if m.LockedAt != 0 {
			return true
		}
	}
	return false
}

// QuickSync syncs when a request is open for some account. It sends no
// minutes and events but fetches rules and decisions. The caller calls it
// every QuickEvery.
func (l *Loop) QuickSync(now time.Time) {
	l.mu.Lock()
	l.init()
	open := false
	for uid := range l.State.Rules {
		if r, ok := l.managed(uid, now); ok && r.RequestOpen {
			open = true
		}
	}
	if !open || l.uninstalled || l.Client == nil || !l.linkUp || !l.started {
		l.mu.Unlock()
		return
	}
	req := protocol.SyncRequest{AgentVersion: l.Version, Hostname: l.Hostname, Packaged: l.Env.Packaged(), ClockUnix: now.Unix()}
	l.mu.Unlock()
	l.sync(now, req, math.MinInt64)
}

// --- Measuring ----------------------------------------------------------------

func (l *Loop) managed(uid int, now time.Time) (protocol.AccountRules, bool) {
	r, ok := l.State.EffectiveRules(uid, now)
	return r, ok && r.Managed
}

func (l *Loop) homes() map[int]string {
	out := map[int]string{}
	if l.Passwd == nil {
		return out
	}
	entries, err := l.Passwd()
	if err != nil {
		return out
	}
	for _, e := range entries {
		out[e.UID] = e.Home
	}
	return out
}

func (l *Loop) listSessions(now time.Time) []enforce.Session {
	sessions, err := l.Sessions.List()
	if err != nil {
		if msg := err.Error(); msg != l.listErr {
			l.listErr = msg
			l.State.AddEvent(protocol.EventAgentError, now, map[string]string{"detail": "logind: " + msg})
		}
		return nil
	}
	l.listErr = ""
	return sessions
}

// away reports whether nobody has used the account's desktop for
// IdleAfter. If the desktop can't be asked, the minute counts, as before.
func (l *Loop) away(uid int) bool {
	if l.Idle == nil {
		return false
	}
	since, inhibited, err := l.Idle.Idle(uid)
	if err != nil {
		if msg := err.Error(); msg != l.idleErr {
			l.idleErr = msg
			log.Printf("idle time of %d: %v", uid, err)
		}
		return false
	}
	l.idleErr = ""
	return since >= IdleAfter && !inhibited
}

// measure counts the minute for every managed account with an active,
// unlocked session that is in use.
func (l *Loop) measure(now time.Time, sessions []enforce.Session) {
	counted := map[int]bool{}
	var homes map[int]string
	for _, s := range sessions {
		if !s.Active || s.Idle || s.Locked || counted[s.UID] {
			continue
		}
		if _, ok := l.managed(s.UID, now); !ok {
			continue
		}
		if s.Graphical && l.away(s.UID) {
			continue
		}
		counted[s.UID] = true
		if homes == nil {
			homes = l.homes()
		}
		apps := map[string]string{}
		var shown, background []string
		if l.CgroupRoot != "" {
			scopes, _ := usage.ScanApps(l.CgroupRoot, s.UID)
			for _, sc := range scopes {
				if l.namer.Background(homes[s.UID], sc) {
					background = append(background, sc.Unit)
					continue
				}
				k, n := l.namer.Resolve(homes[s.UID], sc)
				apps[k] = n
				shown = append(shown, sc.Unit+"="+k)
			}
		}
		l.logApps(s.UID, shown, background)
		l.State.Record(s.UID, now, apps)
	}
}

// logApps writes the app scopes of a counted minute to the journal when
// they differ from the last ones logged for the account: which units became
// apps (unit=key) and which were dropped as background. Unit names only,
// no window titles. This makes minutes without an app traceable.
func (l *Loop) logApps(uid int, shown, background []string) {
	sort.Strings(shown)
	sort.Strings(background)
	line := fmt.Sprintf("apps of %d: %s; background: %s", uid, listOrNone(shown), listOrNone(background))
	if l.appsLogged == nil {
		l.appsLogged = map[int]string{}
	}
	if l.appsLogged[uid] == line {
		return
	}
	l.appsLogged[uid] = line
	log.Print(line)
}

func listOrNone(xs []string) string {
	if len(xs) == 0 {
		return "none"
	}
	return strings.Join(xs, ", ")
}

// --- Network -------------------------------------------------------------------

// updateNet tracks the shared start of the connection loss. Grace period
// and countdown are per person and derived in tracker.
func (l *Loop) updateNet(now time.Time) {
	up, err := l.Link.Up()
	if err != nil {
		up = true // when in doubt, do not lock
	}
	l.linkUp = up
	n := &l.State.Net
	switch {
	case up && n.DownSince != 0:
		l.State.AddEvent(protocol.EventNetUp, now, map[string]string{
			"down_since": strconv.FormatInt(n.DownSince, 10),
			"duration_s": strconv.FormatInt(now.Unix()-n.DownSince, 10),
		})
		*n = netwatch.Snapshot{}
	case up:
		*n = netwatch.Snapshot{}
	case n.DownSince == 0:
		n.DownSince = now.Unix()
		n.ExpiredLatched = false
		l.State.AddEvent(protocol.EventNetDown, now, nil)
	}
	if !up {
		// Expired for all limited accounts: then the lock reliably applies
		// to the PAM check even without a running agent.
		all, any := true, false
		for uid := range l.State.Rules {
			r, ok := l.managed(uid, now)
			if !ok || r.DailyBudgetMin == nil { // the network rule only applies with a budget
				continue
			}
			any = true
			if l.tracker(r).Phase(now) != netwatch.Expired {
				all = false
			}
		}
		if any && all {
			n.ExpiredLatched = true
		}
	}
}

// tracker returns the network state machine for one person: shared start
// of the outage, own grace period and own countdown.
func (l *Loop) tracker(r protocol.AccountRules) *netwatch.Tracker {
	grace, countdown := state.NetDurations(r)
	return netwatch.New(grace, countdown, l.State.Net)
}

// --- Enforcement -------------------------------------------------------------

type evaluation struct {
	rules     protocol.AccountRules
	verdict   budget.Verdict
	remaining int
	unlimited bool
	windowEnd time.Time // the window ends before the budget
	nextOpen  time.Time // next window start while locked by a window
	phase     netwatch.Phase
	netLeft   time.Duration
}

func (l *Loop) evaluate(now time.Time, uid int) (evaluation, bool) {
	r, ok := l.managed(uid, now)
	if !ok {
		return evaluation{rules: r}, false
	}
	local := l.State.LocalSince(uid, now)
	tr := l.tracker(r)
	ev := evaluation{rules: r, phase: tr.Phase(now), netLeft: tr.CountdownLeft(now)}
	st := budget.StatusAt(now, r, local)
	ev.remaining, ev.unlimited, ev.windowEnd, ev.nextOpen = st.Remaining, st.Unlimited, st.WindowEnd, st.Next
	ev.verdict = budget.Evaluate(now, r, local, ev.phase == netwatch.Expired)
	return ev, true
}

func (l *Loop) uids() []int {
	var out []int
	for uid := range l.State.Rules {
		out = append(out, uid)
	}
	sort.Ints(out)
	return out
}

func (l *Loop) enforce(now time.Time, sessions []enforce.Session) []func() {
	var later []func()
	for _, uid := range l.uids() {
		ev, ok := l.evaluate(now, uid)
		if !ok {
			continue
		}
		in := enforce.Input{
			Now: now, UID: uid, Verdict: ev.verdict,
			RemainingMin: ev.remaining, Unlimited: ev.unlimited,
			Net: ev.phase, NetLeft: ev.netLeft, Sessions: sessions,
			RequestAllowed: l.requestAllowed(ev),
			RequestOpen:    ev.rules.RequestOpen,
			DayStart:       budget.DayStart(now, ev.rules.ResetHHMM),
			NextReset:      budget.NextDayStart(now, ev.rules.ResetHHMM),
			Lang:           l.langOf(uid),
			WindowEnd:      ev.windowEnd,
			NextAllowed:    ev.nextOpen,
		}
		acts := l.enf.Step(in)
		locks := false
		for _, a := range acts {
			locks = locks || a.Kind == enforce.Lock
		}
		for _, a := range acts {
			if locks && a.Kind == enforce.Notify {
				later = append(later, func() { l.notifyLock(a) })
				continue
			}
			later = append(later, l.act(now, a, ev.verdict)...)
		}
	}
	return later
}

func (l *Loop) requestAllowed(ev evaluation) bool {
	return l.Client != nil && l.online && l.linkUp && !ev.rules.RequestOpen && !ev.rules.RequestBlocked &&
		ev.verdict != budget.LockedManual && ev.verdict != budget.LockedNetwork
}

func (l *Loop) act(now time.Time, a enforce.Action, v budget.Verdict) []func() {
	switch a.Kind {
	case enforce.Lock:
		if err := l.Sessions.Lock(a.SessionID); err != nil {
			l.State.AddEvent(protocol.EventAgentError, now, map[string]string{"detail": "lock: " + err.Error()})
		}
		l.State.AddEvent(protocol.EventLocked, now, map[string]string{
			"uid": strconv.Itoa(a.UID), "session": a.SessionID, "reason": v.String(),
		})
	case enforce.Relock:
		if err := l.Sessions.Lock(a.SessionID); err != nil {
			l.State.AddEvent(protocol.EventAgentError, now, map[string]string{"detail": "relock: " + err.Error()})
		}
		l.State.AddEvent(protocol.EventLocked, now, map[string]string{
			"uid": strconv.Itoa(a.UID), "session": a.SessionID, "reason": v.String(), "again": "1",
		})
	case enforce.Terminate:
		if err := l.Sessions.Terminate(a.SessionID); err != nil {
			l.State.AddEvent(protocol.EventAgentError, now, map[string]string{"detail": "terminate: " + err.Error()})
		}
		l.State.AddEvent(protocol.EventTerminated, now, map[string]string{
			"uid": strconv.Itoa(a.UID), "session": a.SessionID,
		})
	case enforce.Notify:
		return []func(){func() { _ = l.notify(a) }}
	}
	return nil
}

// notify shows a notification and follows a click on its request button.
func (l *Loop) notify(a enforce.Action) error {
	clicked, err := l.Runner.Notify(a.UID, a)
	if err == nil && clicked {
		l.requestFlow(a.UID, a.Lang)
	}
	return err
}

// lockNotifyTries limits the attempts of notifyLock.
const lockNotifyTries = 15

// notifyLock shows the notification that goes with a new lock. If the
// desktop can't show it yet, it tries again while the account is locked:
// otherwise a child whose PC logs in automatically never learns why the
// screen is locked, and nothing wakes the monitors.
func (l *Loop) notifyLock(a enforce.Action) {
	if l.LockNotifyDelay > 0 {
		time.Sleep(l.LockNotifyDelay)
	}
	for try := 1; ; try++ {
		err := l.notify(a)
		if err == nil {
			return
		}
		if l.LockNotifyRetry <= 0 || try == lockNotifyTries || !l.locked(a.UID) {
			log.Printf("lock notification for %d not shown after %d attempts: %v", a.UID, try, err)
			return
		}
		time.Sleep(l.LockNotifyRetry)
	}
}

func (l *Loop) locked(uid int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	ev, ok := l.evaluate(time.Now(), uid)
	return ok && ev.verdict.Locked()
}

// requestFlow opens the status window at the request, or, where it is not
// installed, shows the request dialog and sends the request.
func (l *Loop) requestFlow(uid int, lang i18n.Lang) {
	if ok, _ := l.Runner.OpenWindow(uid, l.BinaryPath, true); ok {
		return
	}
	min, reason, ok, err := l.Runner.RequestDialog(uid, lang)
	if err != nil || !ok {
		return
	}
	if err := l.Request(uid, min, reason); err != nil {
		_ = l.Runner.Info(uid, lang, lang.T("agent.request.failed.title"), statusdialog.RequestErrorText(lang, err.Error()))
		return
	}
	_ = l.Runner.Info(uid, lang, lang.T("agent.request.sent.title"), lang.T("agent.request.sent.body", min))
}

// langOf returns the language of an account, read fresh from
// AccountsService and locale.conf (see package locale). It needs the user
// name, which comes from passwd.
func (l *Loop) langOf(uid int) i18n.Lang {
	if l.LocaleRoot == "" || l.Passwd == nil {
		return i18n.Default
	}
	entries, err := l.Passwd()
	if err != nil {
		return i18n.Default
	}
	for _, e := range entries {
		if e.UID == uid {
			return locale.ForUser(l.LocaleRoot, e.Username)
		}
	}
	return i18n.Default
}

// AccountLang returns the language of an account for the status dialog and
// the indicator (sock.LangProvider).
func (l *Loop) AccountLang(uid int) i18n.Lang { return l.langOf(uid) }

// loginInfo shows every new session of a limited account the remaining
// time once. Sessions already running when the agent starts get none
// (otherwise again after every update). The language is read fresh here, so
// a change takes effect with the next login.
func (l *Loop) loginInfo(now time.Time, sessions []enforce.Session) []func() {
	var later []func()
	present := map[string]bool{}
	for _, s := range sessions {
		present[s.ID] = true
		if l.seen[s.ID] {
			continue
		}
		l.seen[s.ID] = true
		if !l.started {
			continue
		}
		ev, ok := l.evaluate(now, s.UID)
		if !ok || ev.unlimited || ev.verdict.Locked() {
			continue
		}
		uid, lang := s.UID, l.langOf(s.UID)
		text := lang.T("agent.login.remaining", lang.N("agent.minutes", ev.remaining))
		later = append(later, func() { _ = l.Runner.Info(uid, lang, text, "") })
	}
	for id := range l.seen {
		if !present[id] {
			delete(l.seen, id)
		}
	}
	return later
}

// indicators keeps the status indicator running in the sessions of managed
// accounts: right away for a new session and otherwise every ReconcileEvery.
func (l *Loop) indicators(now time.Time, sessions []enforce.Session, due bool) []func() {
	if l.BinaryPath == "" {
		return nil
	}
	todo := map[int]bool{}
	present := map[string]bool{}
	for _, s := range sessions {
		present[s.ID] = true
		if !s.Active {
			continue
		}
		if _, ok := l.managed(s.UID, now); !ok {
			continue
		}
		if due || !l.indicatorSeen[s.ID] {
			todo[s.UID] = true
		}
		l.indicatorSeen[s.ID] = true
	}
	for id := range l.indicatorSeen {
		if !present[id] {
			delete(l.indicatorSeen, id)
		}
	}
	var later []func()
	for uid := range todo {
		uid := uid
		later = append(later, func() {
			err := l.Runner.EnsureIndicator(uid, l.BinaryPath)
			l.mu.Lock()
			defer l.mu.Unlock()
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			if msg != "" && l.indicatorErr[uid] != msg {
				l.State.AddEvent(protocol.EventAgentError, time.Now(), map[string]string{"detail": fmt.Sprintf("status indicator uid %d: %s", uid, msg)})
			}
			l.indicatorErr[uid] = msg
		})
	}
	return later
}

// indicatorStatus sums up the state of the status indicator as a part.
func (l *Loop) indicatorStatus() []protocol.PartStatus {
	if len(l.indicatorErr) == 0 {
		return nil
	}
	st := protocol.PartStatus{Part: "status-indicator", State: protocol.PartOK}
	for uid, msg := range l.indicatorErr {
		if msg != "" {
			st.State, st.Detail = protocol.PartError, fmt.Sprintf("UID %d: %s", uid, msg)
		}
	}
	return []protocol.PartStatus{st}
}

// --- Desired state ---------------------------------------------------------------

func (l *Loop) desired() protocol.DesiredState {
	if l.State.Desired != nil {
		return *l.State.Desired
	}
	return protocol.DesiredState{}
}

func (l *Loop) reconcile(now time.Time) {
	l.lastReconcile = now
	if l.Env.Exec == nil {
		return
	}
	status, applied := reconcile.Run(l.Env, reconcile.PartsFor(l.Env, l.desired()), l.State.AppliedParts)
	l.State.AppliedParts = applied
	l.parts = status
	for _, st := range status {
		switch st.State {
		case protocol.PartRepaired:
			l.State.AddEvent(protocol.EventRepaired, now, map[string]string{"part": st.Part, "detail": st.Detail})
		case protocol.PartError:
			if l.lastPartErr[st.Part] != st.Detail {
				l.State.AddEvent(protocol.EventReconcileError, now, map[string]string{"part": st.Part, "detail": st.Detail})
			}
		}
		if st.State == protocol.PartError {
			l.lastPartErr[st.Part] = st.Detail
		} else {
			delete(l.lastPartErr, st.Part)
		}
	}
}

// --- Sync -------------------------------------------------------------------

func (l *Loop) syncRequest(now time.Time) (protocol.SyncRequest, int64, bool) {
	if l.Client == nil {
		return protocol.SyncRequest{}, 0, false
	}
	if !l.linkUp {
		l.online = false
		return protocol.SyncRequest{}, 0, false
	}
	var accounts []protocol.Account
	if l.Passwd != nil {
		if entries, err := l.Passwd(); err == nil {
			for _, e := range entries {
				accounts = append(accounts, e.Account)
			}
		}
	}
	req := protocol.SyncRequest{
		AgentVersion: l.Version,
		Hostname:     l.Hostname,
		Packaged:     l.Env.Packaged(),
		Accounts:     accounts,
		Minutes:      append([]protocol.MinuteReport(nil), l.State.Pending...),
		Events:       append([]protocol.Event(nil), l.State.Events...),
		Parts:        append(append([]protocol.PartStatus(nil), l.parts...), l.indicatorStatus()...),
		ClockUnix:    now.Unix(),
	}
	upTo := int64(math.MinInt64)
	for _, m := range req.Minutes {
		if m.Minute > upTo {
			upTo = m.Minute
		}
	}
	return req, upTo, true
}

func (l *Loop) applySync(now time.Time, resp protocol.SyncResponse, sent map[string]bool, upTo int64) []func() {
	l.State.Ack(upTo, sent)
	rules := make(map[int]protocol.AccountRules, len(resp.Rules))
	for _, r := range resp.Rules {
		rules[r.UID] = r
	}
	l.State.Rules = rules
	l.State.LastSync = now.Unix()

	desired := resp.Desired
	changed := l.State.Desired == nil || !sameDesired(*l.State.Desired, desired)
	l.State.Desired = &desired
	l.State.AppRules = resp.AppRules
	l.setNamer()
	if changed {
		l.reconcile(now)
	}

	skew := time.Duration(math.Abs(float64(now.Unix()-resp.ServerTime))) * time.Second
	if resp.ServerTime != 0 && skew > ClockSkewLimit {
		if !l.skewed {
			l.State.AddEvent(protocol.EventClockSkew, now, map[string]string{"skew_s": strconv.FormatInt(int64(skew/time.Second), 10)})
		}
		l.skewed = true
	} else {
		l.skewed = false
	}

	var later []func()
	if l.msgShowing == nil {
		l.msgShowing = map[msgKey]bool{}
		l.msgAgain = map[msgKey]time.Time{}
	}
	later = append(later, l.closeDone(l.State.Messages, resp.Messages)...)
	l.State.SetMessages(resp.Messages)

	for _, u := range resp.RequestUpdates {
		uid, lang := u.UID, l.langOf(u.UID)
		var text string
		switch u.Status {
		case protocol.RequestApproved:
			text = lang.N("agent.request.approved", u.Minutes)
		case protocol.RequestDenied:
			text = lang.T("agent.request.denied")
		default:
			continue
		}
		if l.decisions == nil {
			l.decisions = map[int]decision{}
		}
		l.decisions[uid] = decision{status: u.Status, minutes: u.Minutes, at: now}
		later = append(later, func() { _ = l.Runner.Info(uid, lang, text, "") })
	}

	for _, c := range resp.Commands {
		if c.Kind == protocol.CommandUninstall {
			l.removeAll()
		}
	}
	return later
}

func sameDesired(a, b protocol.DesiredState) bool {
	return fmt.Sprintf("%+v", a) == fmt.Sprintf("%+v", b)
}

// removeAll takes back all parts of the desired state (uninstall).
func (l *Loop) removeAll() {
	if l.Env.Exec != nil {
		names := append([]string(nil), l.State.AppliedParts...)
		have := map[string]bool{}
		for _, n := range names {
			have[n] = true
		}
		for _, n := range reconcile.PartNames() {
			if !have[n] {
				names = append(names, n)
			}
		}
		l.parts = reconcile.RemoveAll(l.Env, names)
	}
	l.State.AppliedParts = nil
	l.uninstalled = true
}

type update struct{ version, sha string }

func (l *Loop) pendingUpdate(now time.Time) *update {
	d := l.State.Desired
	if d == nil || d.AgentVersion == "" || d.AgentSHA256 == "" || d.AgentVersion == l.Version || l.BinaryPath == "" {
		return nil
	}
	if l.Env.Packaged() {
		return nil // pacman owns the binary; updates come with the package
	}
	if l.State.UpdateTried == nil {
		l.State.UpdateTried = map[string]int64{}
	}
	if t, ok := l.State.UpdateTried[d.AgentVersion]; ok {
		if now.Sub(time.Unix(t, 0)) < UpdateRetry {
			return nil
		}
		// Installed once already and still the old version: the binary
		// reports a different version than its file name.
		l.State.AddEvent(protocol.EventAgentError, now, map[string]string{
			"detail": fmt.Sprintf("update to %s: running version is %s", d.AgentVersion, l.Version),
		})
	}
	for v := range l.State.UpdateTried {
		if v != d.AgentVersion {
			delete(l.State.UpdateTried, v)
		}
	}
	l.State.UpdateTried[d.AgentVersion] = now.Unix()
	return &update{d.AgentVersion, d.AgentSHA256}
}

func (l *Loop) selfUpdate(u update) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := l.Client.FetchBinary(ctx, u.version, u.sha, l.BinaryPath); err != nil {
		l.mu.Lock()
		l.State.AddEvent(protocol.EventAgentError, time.Now(), map[string]string{"detail": "update " + u.version + ": " + err.Error()})
		l.mu.Unlock()
		return
	}
	log.Printf("zeitly: updated to version %s, restarting", u.version)
	if l.Exit != nil {
		l.Exit()
	}
}

func (l *Loop) save() {
	if l.Dir == "" {
		return
	}
	if err := l.State.Save(l.Dir); err != nil {
		log.Printf("zeitly: saving state: %v", err)
	}
}

// Uninstalled reports whether an uninstall command was carried out.
func (l *Loop) Uninstalled() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.uninstalled
}
