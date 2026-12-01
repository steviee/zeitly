// Package loop ist die Hauptschleife des Agenten. Einmal pro Minute misst
// sie, wertet Netz und Budget aus, setzt durch, gleicht mit dem Server ab
// und speichert den Zustand. Alle Systemzugriffe laufen über Interfaces,
// damit sich die Schleife mit Fakes und injizierter Zeit testen lässt.
package loop

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/steviee/zeitly/internal/agent/reconcile"
	"github.com/steviee/zeitly/internal/agent/state"
	"github.com/steviee/zeitly/internal/agent/statusdialog"
	"github.com/steviee/zeitly/internal/agent/sys"
	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/netwatch"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/usage"
)

// Zeiten der Schleife (Spec, Global Constraints).
const (
	ReconcileEvery = 5 * time.Minute
	ClockSkewLimit = 5 * time.Minute
	SyncTimeout    = 20 * time.Second
	RequestTimeout = 10 * time.Second
	UpdateRetry    = 10 * time.Minute
)

// Client ist die Verbindung zum Server.
type Client interface {
	Sync(ctx context.Context, r protocol.SyncRequest) (protocol.SyncResponse, error)
	Request(ctx context.Context, r protocol.TimeRequest) error
	FetchBinary(ctx context.Context, version, sha256, dst string) error
}

// Fehlertexte für Anfragen (siehe statusdialog.RequestErrorText).
var (
	ErrOffline     = errors.New("offline")
	ErrLocked      = errors.New("gesperrt")
	ErrAlreadyOpen = errors.New("bereits offen")
	ErrNotManaged  = errors.New("nicht verwaltet")
	ErrBadMinutes  = errors.New("ungültige minuten")
)

// Loop verdrahtet alle Teile des Agenten.
type Loop struct {
	Sessions   sys.Sessions
	Link       sys.Link
	Runner     sys.UserRunner
	Client     Client // nil: kein Server konfiguriert
	Env        reconcile.Env
	State      *state.State
	Dir        string // Zustandsverzeichnis; leer: nicht speichern
	CgroupRoot string // /sys/fs/cgroup
	NameRoot   string // Wurzel für .desktop-, Steam- und /proc-Dateien, "/"
	Passwd     func() ([]PasswdEntry, error)
	Version    string
	Hostname   string
	BinaryPath string       // Ziel des Selbst-Updates
	Exit       func()       // nach dem Selbst-Update: Prozess beenden
	Uninstall  func()       // nach dem Entfernen aller Teile: Dateien löschen, Dienst stoppen
	Async      func(func()) // nil: go f()

	mu            sync.Mutex
	syncMu        sync.Mutex
	indicatorSeen map[string]bool // Sitzungen, für die die Anzeige gestartet wurde
	indicatorErr  map[int]string  // letzter Fehler je Konto ("" = ok)
	enf           *enforce.Enforcer
	namer         *usage.Namer
	started       bool
	seen          map[string]bool // Sitzungen, die schon die Login-Info bekommen haben
	online        bool            // letzter Abgleich erfolgreich
	linkUp        bool
	lastReconcile time.Time
	parts         []protocol.PartStatus
	lastPartErr   map[string]string
	skewed        bool
	listErr       string
	uninstalled   bool
}

func (l *Loop) init() {
	if l.enf != nil {
		return
	}
	if l.State == nil {
		l.State = state.New()
	}
	l.enf = enforce.New(l.State.Enforce)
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

// Tick führt einen Durchlauf aus. Er wird einmal pro Minute aufgerufen.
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
	indicatorsDue := !l.started || now.Sub(l.lastReconcile) >= ReconcileEvery
	if indicatorsDue {
		l.reconcile(now)
	}
	later = append(later, l.indicators(now, sessions, indicatorsDue)...)
	l.started = true
	req, nEvents, upTo, doSync := l.syncRequest(now)
	l.save()
	l.mu.Unlock()
	for _, f := range later {
		l.async(f)
	}

	if doSync {
		l.sync(now, req, nEvents, upTo)
	}
}

// sync schickt req, übernimmt die Antwort und führt Folgen aus
// (Benachrichtigungen, Deinstallation, Selbst-Update). Abgleiche laufen
// nacheinander, damit keine ältere Antwort eine neuere überschreibt.
func (l *Loop) sync(now time.Time, req protocol.SyncRequest, nEvents int, upTo int64) {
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
	later := l.applySync(now, resp, nEvents, upTo)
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

// QuickEvery ist der Abstand der schnellen Abgleiche, solange eine Anfrage
// offen ist (Spec mehr-zeit 6.6).
const QuickEvery = 5 * time.Second

// QuickSync gleicht ab, wenn für ein Konto eine Anfrage offen ist. Er
// schickt keine Minuten und Ereignisse, holt aber Regeln und Entscheidungen.
// Der Aufrufer ruft ihn alle QuickEvery auf.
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
	req := protocol.SyncRequest{AgentVersion: l.Version, Hostname: l.Hostname, ClockUnix: now.Unix()}
	l.mu.Unlock()
	l.sync(now, req, 0, math.MinInt64)
}

// --- Messung ----------------------------------------------------------------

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

// measure zählt die Minute für jedes verwaltete Konto mit aktiver, nicht
// untätiger Sitzung.
func (l *Loop) measure(now time.Time, sessions []enforce.Session) {
	counted := map[int]bool{}
	var homes map[int]string
	for _, s := range sessions {
		if !s.Active || s.Idle || counted[s.UID] {
			continue
		}
		if _, ok := l.managed(s.UID, now); !ok {
			continue
		}
		counted[s.UID] = true
		if homes == nil {
			homes = l.homes()
		}
		apps := map[string]string{}
		if l.CgroupRoot != "" {
			scopes, _ := usage.ScanApps(l.CgroupRoot, s.UID)
			for _, sc := range scopes {
				k, n := l.namer.Resolve(homes[s.UID], sc)
				apps[k] = n
			}
		}
		l.State.Record(s.UID, now, apps)
	}
}

// --- Netz -------------------------------------------------------------------

// updateNet führt den gemeinsamen Beginn des Verbindungsverlusts. Gnadenfrist
// und Countdown gelten pro Person und werden in tracker abgeleitet.
func (l *Loop) updateNet(now time.Time) {
	up, err := l.Link.Up()
	if err != nil {
		up = true // im Zweifel nicht sperren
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
		// Abgelaufen für alle begrenzten Konten: dann gilt die Sperre
		// auch für den PAM-Check ohne laufenden Agenten sicher.
		all, any := true, false
		for uid := range l.State.Rules {
			r, ok := l.managed(uid, now)
			if _, unlimited := budget.Remaining(r, 0); !ok || unlimited {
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

// tracker liefert die Netz-Zustandsmaschine für eine Person: gemeinsamer
// Ausfallbeginn, eigene Gnadenfrist und eigener Countdown.
func (l *Loop) tracker(r protocol.AccountRules) *netwatch.Tracker {
	grace, countdown := state.NetDurations(r)
	return netwatch.New(grace, countdown, l.State.Net)
}

// --- Durchsetzung -------------------------------------------------------------

type evaluation struct {
	rules     protocol.AccountRules
	verdict   budget.Verdict
	remaining int
	unlimited bool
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
	ev.remaining, ev.unlimited = budget.Remaining(r, local)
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
		}
		for _, a := range l.enf.Step(in) {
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
	case enforce.Terminate:
		if err := l.Sessions.Terminate(a.SessionID); err != nil {
			l.State.AddEvent(protocol.EventAgentError, now, map[string]string{"detail": "terminate: " + err.Error()})
		}
		l.State.AddEvent(protocol.EventTerminated, now, map[string]string{
			"uid": strconv.Itoa(a.UID), "session": a.SessionID,
		})
	case enforce.Notify:
		return []func(){func() {
			clicked, err := l.Runner.Notify(a.UID, a)
			if err == nil && clicked {
				l.requestFlow(a.UID)
			}
		}}
	}
	return nil
}

// requestFlow zeigt den Anfrage-Dialog und schickt die Anfrage.
func (l *Loop) requestFlow(uid int) {
	min, reason, ok, err := l.Runner.RequestDialog(uid)
	if err != nil || !ok {
		return
	}
	if err := l.Request(uid, min, reason); err != nil {
		_ = l.Runner.Info(uid, "Anfrage nicht gesendet", statusdialog.RequestErrorText(err.Error()))
		return
	}
	_ = l.Runner.Info(uid, "Anfrage gesendet", fmt.Sprintf("Anfrage über %d Minuten ist unterwegs. Du bekommst Bescheid.", min))
}

// loginInfo zeigt jeder neuen Sitzung eines begrenzten Kontos einmal die
// Restzeit. Sitzungen, die beim Start des Agenten schon laufen, bekommen
// keine (sonst nach jedem Update erneut).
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
		uid, text := s.UID, fmt.Sprintf("Heute noch %s Bildschirmzeit", minutes(ev.remaining))
		later = append(later, func() { _ = l.Runner.Info(uid, text, "") })
	}
	for id := range l.seen {
		if !present[id] {
			delete(l.seen, id)
		}
	}
	return later
}

func minutes(n int) string {
	if n == 1 {
		return "1 Minute"
	}
	return fmt.Sprintf("%d Minuten", n)
}

// indicators hält die Statusanzeige in den Sitzungen verwalteter Konten am
// Laufen: sofort bei einer neuen Sitzung und sonst alle ReconcileEvery.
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
				l.State.AddEvent(protocol.EventAgentError, time.Now(), map[string]string{"detail": fmt.Sprintf("statusanzeige uid %d: %s", uid, msg)})
			}
			l.indicatorErr[uid] = msg
		})
	}
	return later
}

// indicatorStatus fasst den Zustand der Statusanzeige als Teil zusammen.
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

// --- Sollzustand ---------------------------------------------------------------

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
	status, applied := reconcile.Run(l.Env, reconcile.Parts(l.desired()), l.State.AppliedParts)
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

// --- Abgleich -------------------------------------------------------------------

func (l *Loop) syncRequest(now time.Time) (protocol.SyncRequest, int, int64, bool) {
	if l.Client == nil {
		return protocol.SyncRequest{}, 0, 0, false
	}
	if !l.linkUp {
		l.online = false
		return protocol.SyncRequest{}, 0, 0, false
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
	return req, len(req.Events), upTo, true
}

func (l *Loop) applySync(now time.Time, resp protocol.SyncResponse, nEvents int, upTo int64) []func() {
	l.State.Ack(upTo, nEvents)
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
	for _, u := range resp.RequestUpdates {
		uid := u.UID
		var text string
		switch u.Status {
		case protocol.RequestApproved:
			text = fmt.Sprintf("+%d Minuten genehmigt", u.Minutes)
		case protocol.RequestDenied:
			text = "Anfrage abgelehnt"
		default:
			continue
		}
		later = append(later, func() { _ = l.Runner.Info(uid, text, "") })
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

// removeAll nimmt alle Teile des Sollzustands zurück (Deinstallation).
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
	if l.State.UpdateTried == nil {
		l.State.UpdateTried = map[string]int64{}
	}
	if t, ok := l.State.UpdateTried[d.AgentVersion]; ok {
		if now.Sub(time.Unix(t, 0)) < UpdateRetry {
			return nil
		}
		// Schon einmal installiert und trotzdem noch die alte Version:
		// die Binary meldet eine andere Version als ihr Dateiname.
		l.State.AddEvent(protocol.EventAgentError, now, map[string]string{
			"detail": fmt.Sprintf("update auf %s: laufende version ist %s", d.AgentVersion, l.Version),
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
	log.Printf("zeitly: auf Version %s aktualisiert, starte neu", u.version)
	if l.Exit != nil {
		l.Exit()
	}
}

func (l *Loop) save() {
	if l.Dir == "" {
		return
	}
	if err := l.State.Save(l.Dir); err != nil {
		log.Printf("zeitly: zustand speichern: %v", err)
	}
}

// Uninstalled meldet, ob ein Uninstall-Befehl ausgeführt wurde.
func (l *Loop) Uninstalled() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.uninstalled
}
