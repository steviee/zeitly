// Package enforce ist die Zustandsmaschine für Warnungen, Sperre und
// Beenden von Sitzungen (Spec 6.3, 6.4). Rein: sie liefert Aktionen, führt
// sie aber nicht aus. Ihr Gedächtnis wird persistiert, damit ein Neustart
// des Agenten keine Warnung doppelt zeigt und keine Sperre aufhebt.
package enforce

import (
	"fmt"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/netwatch"
)

// TerminateAfter ist die Zeit zwischen Sperren und Beenden einer Sitzung.
const TerminateAfter = 2 * time.Minute

// TerminateAfterRequest gilt statt TerminateAfter, solange eine Anfrage
// nach mehr Zeit offen ist: Eltern haben so Zeit zu reagieren, bevor die
// Sitzung (und das laufende Spiel) beendet wird.
const TerminateAfterRequest = 5 * time.Minute

var (
	budgetThresholds = []int{1, 5, 10} // aufsteigend
	netThresholds    = []int{1, 5, 15} // aufsteigend
)

// Session ist eine logind-Sitzung.
type Session struct {
	ID     string
	UID    int
	Active bool
	Idle   bool
}

// ActionKind ist die Art einer Aktion.
type ActionKind int

const (
	Notify ActionKind = iota
	Lock
	Terminate
)

func (k ActionKind) String() string {
	switch k {
	case Notify:
		return "notify"
	case Lock:
		return "lock"
	case Terminate:
		return "terminate"
	}
	return "unknown"
}

// Action ist eine auszuführende Aktion. Notify richtet sich an das Konto
// (SessionID leer), Lock und Terminate an eine Sitzung.
type Action struct {
	Kind          ActionKind
	UID           int
	SessionID     string
	Title, Body   string
	RequestButton bool
}

// Input ist der Stand eines Kontos zu einem Zeitpunkt.
type Input struct {
	Now            time.Time
	UID            int
	Verdict        budget.Verdict
	RemainingMin   int
	Unlimited      bool
	Net            netwatch.Phase
	NetLeft        time.Duration
	Sessions       []Session // alle Sitzungen des Rechners; gefiltert wird nach UID
	RequestAllowed bool
	RequestOpen    bool      // eine Anfrage wartet auf die Eltern
	DayStart       time.Time // Beginn des laufenden zeitly-Tages
	NextReset      time.Time // Beginn des nächsten Tages, für „Wieder ab …“
}

// Memory ist das persistierte Gedächtnis pro Konto.
type Memory struct {
	WarnedAt       map[int]bool     `json:"warned_at"`       // 10, 5, 1
	NetWarned      map[int]bool     `json:"net_warned"`      // 15, 5, 1
	LockedAt       int64            `json:"locked_at"`       // 0 = nicht gesperrt
	LockedSessions map[string]int64 `json:"locked_sessions"` // Sitzung → Zeitpunkt der Sperre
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

// Enforcer hält das Gedächtnis aller Konten.
type Enforcer struct {
	m map[int]*Memory
}

// New erzeugt einen Enforcer aus gespeichertem Gedächtnis (darf nil sein).
func New(m map[int]*Memory) *Enforcer {
	if m == nil {
		m = map[int]*Memory{}
	}
	for _, v := range m {
		v.init()
	}
	return &Enforcer{m: m}
}

// Memory liefert das zu persistierende Gedächtnis.
func (e *Enforcer) Memory() map[int]*Memory { return e.m }

// Step wertet ein Konto aus und liefert die nötigen Aktionen.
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
		left := int((in.NetLeft + time.Minute - 1) / time.Minute) // aufrunden
		if crossed(netThresholds, left, mem.NetWarned) {
			acts = append(acts, Action{
				Kind: Notify, UID: in.UID,
				Title: "Keine Netzwerkverbindung",
				Body:  fmt.Sprintf("Sperre in %s.", minutes(left)),
			})
		}
	}

	rearm(budgetThresholds, in.RemainingMin, mem.WarnedAt)
	if crossed(budgetThresholds, in.RemainingMin, mem.WarnedAt) {
		acts = append(acts, Action{
			Kind: Notify, UID: in.UID,
			Title:         fmt.Sprintf("Noch %s Bildschirmzeit", minutes(in.RemainingMin)),
			Body:          "Danach wird die Sitzung gesperrt.",
			RequestButton: in.RequestAllowed,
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
		}
	}
	for id := range mem.LockedSessions {
		if !present[id] {
			delete(mem.LockedSessions, id)
		}
	}
	if newLock {
		title, body := lockText(in)
		// Nach Ablauf des Budgets kann noch angefragt werden (nicht bei
		// manueller oder Netzwerk-Sperre).
		req := in.Verdict == budget.LockedBudget && in.RequestAllowed
		if req {
			body = "Du kannst noch mehr Zeit anfragen."
		}
		acts = append(acts, Action{Kind: Notify, UID: in.UID, Title: title, Body: body, RequestButton: req})
	}
	return acts
}

func terminateAfter(in Input) time.Duration {
	if in.RequestOpen && in.Verdict == budget.LockedBudget {
		return TerminateAfterRequest
	}
	return TerminateAfter
}

func lockText(in Input) (title, body string) {
	switch in.Verdict {
	case budget.LockedManual:
		return "Gesperrt", "Von deinen Eltern gesperrt."
	case budget.LockedNetwork:
		return "Keine Netzwerkverbindung", "Die Sitzung wurde gesperrt."
	}
	return "Bildschirmzeit für heute aufgebraucht", fmt.Sprintf("Wieder ab %s.", in.NextReset.Format("15:04"))
}

// crossed prüft, ob value die kleinste passende Schwelle erreicht hat, die
// noch nicht gemeldet wurde. Dann werden sie und alle größeren markiert.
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

// rearm gibt Schwellen wieder frei, über denen die Restzeit wieder liegt
// (z. B. nach einer Gutschrift).
func rearm(thresholds []int, value int, warned map[int]bool) {
	for _, th := range thresholds {
		if value > th {
			delete(warned, th)
		}
	}
}

func minutes(n int) string {
	if n == 1 {
		return "1 Minute"
	}
	return fmt.Sprintf("%d Minuten", n)
}
