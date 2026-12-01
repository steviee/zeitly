// Package state hält den persistenten Zustand des Agenten unter
// /var/lib/zeitly: letzter Serverstand, Netz- und Durchsetzungsgedächtnis,
// gepufferte Minuten und Ereignisse.
package state

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/netwatch"
	"github.com/steviee/zeitly/internal/protocol"
)

// DefaultDir ist das Zustandsverzeichnis auf dem Client.
const DefaultDir = "/var/lib/zeitly"

const stateFile = "state.json"

// Obergrenzen für den Puffer, falls der Server sehr lange weg ist.
const (
	maxPending = 60 * 24 * 31 // ein Monat Minuten eines Kontos
	maxEvents  = 5000
)

// State ist der persistierte Zustand.
type State struct {
	Rules        map[int]protocol.AccountRules `json:"rules"`
	LastSync     int64                         `json:"last_sync"` // Unix-Sekunden des letzten erfolgreichen Abgleichs
	Net          netwatch.Snapshot             `json:"net"`
	Enforce      map[int]*enforce.Memory       `json:"enforce"`
	Pending      []protocol.MinuteReport       `json:"pending"`
	Events       []protocol.Event              `json:"events"`
	AppliedParts []string                      `json:"applied_parts"`
	// Letzter Sollzustand und App-Regeln vom Server, damit der Agent auch
	// ohne Server (z. B. nach einem Neustart) reparieren und benennen kann.
	Desired  *protocol.DesiredState `json:"desired,omitempty"`
	AppRules []protocol.AppRule     `json:"app_rules,omitempty"`
	// UpdateTried merkt sich pro Version den letzten Update-Versuch
	// (Unix-Sekunden), damit eine falsch gebaute Binary keinen
	// Neustart-Kreislauf auslöst.
	UpdateTried map[string]int64 `json:"update_tried,omitempty"`
}

// New liefert einen leeren Zustand.
func New() *State {
	s := &State{}
	s.init()
	return s
}

func (s *State) init() {
	if s.Rules == nil {
		s.Rules = map[int]protocol.AccountRules{}
	}
	if s.Enforce == nil {
		s.Enforce = map[int]*enforce.Memory{}
	}
}

// Load liest den Zustand. Fehlt die Datei, gibt es einen leeren Zustand.
func Load(dir string) (*State, error) {
	b, err := os.ReadFile(filepath.Join(dir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}
	s := &State{}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, err
	}
	s.init()
	return s, nil
}

// Save schreibt den Zustand atomar (temporäre Datei + rename), Modus 0600.
func (s *State) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, stateFile))
}

// Record vermerkt eine genutzte Minute. Mehrere Aufrufe für dieselbe
// (UID, Minute) ergeben einen Eintrag mit der Vereinigung der Apps.
func (s *State) Record(uid int, at time.Time, apps map[string]string) {
	minute := at.Truncate(time.Minute).Unix()
	for i := len(s.Pending) - 1; i >= 0; i-- {
		p := &s.Pending[i]
		if p.UID == uid && p.Minute == minute {
			if p.Apps == nil && len(apps) > 0 {
				p.Apps = map[string]string{}
			}
			for k, v := range apps {
				p.Apps[k] = v
			}
			return
		}
	}
	r := protocol.MinuteReport{UID: uid, Minute: minute}
	if len(apps) > 0 {
		r.Apps = make(map[string]string, len(apps))
		for k, v := range apps {
			r.Apps[k] = v
		}
	}
	s.Pending = append(s.Pending, r)
	if len(s.Pending) > maxPending {
		s.Pending = s.Pending[len(s.Pending)-maxPending:]
	}
}

// AddEvent puffert ein Ereignis mit zufälliger ID (für idempotente Lieferung).
func (s *State) AddEvent(kind string, at time.Time, data map[string]string) {
	var id [8]byte
	_, _ = rand.Read(id[:])
	s.Events = append(s.Events, protocol.Event{ID: hex.EncodeToString(id[:]), Kind: kind, At: at.Unix(), Data: data})
	if len(s.Events) > maxEvents {
		s.Events = s.Events[len(s.Events)-maxEvents:]
	}
}

// Ack entfernt Minuten bis einschließlich upTo und die ersten nEvents
// Ereignisse, nachdem der Server sie bestätigt hat.
func (s *State) Ack(upTo int64, nEvents int) {
	keep := s.Pending[:0]
	for _, p := range s.Pending {
		if p.Minute > upTo {
			keep = append(keep, p)
		}
	}
	s.Pending = keep
	if nEvents > len(s.Events) {
		nEvents = len(s.Events)
	}
	s.Events = append([]protocol.Event(nil), s.Events[nEvents:]...)
}

// LocalSince zählt die noch nicht bestätigten Minuten eines Kontos im
// laufenden Tag.
func (s *State) LocalSince(uid int, now time.Time) int {
	reset := budget.DefaultReset
	if r, ok := s.Rules[uid]; ok && r.ResetHHMM != "" {
		reset = r.ResetHHMM
	}
	start := budget.DayStart(now, reset).Unix()
	n := 0
	for _, p := range s.Pending {
		if p.UID == uid && p.Minute >= start {
			n++
		}
	}
	return n
}

// EffectiveRules liefert die Regeln eines Kontos für den Zeitpunkt now.
// Stammt der letzte Abgleich aus einem früheren Tag, beginnt der Tag mit
// Verbrauch 0 und ohne Gutschrift; Budget und Sperren bleiben.
func (s *State) EffectiveRules(uid int, now time.Time) (protocol.AccountRules, bool) {
	r, ok := s.Rules[uid]
	if !ok {
		return r, false
	}
	start := budget.DayStart(now, r.ResetHHMM)
	if s.LastSync < start.Unix() {
		r.UsedMin = 0
		r.GrantedMin = 0
		r.RequestOpen = false
	}
	return r, true
}

// Netz-Standardwerte, falls der Server keine liefert.
const (
	DefaultNetGrace     = 2 * time.Minute
	DefaultNetCountdown = 15 * time.Minute
)

// NetDurations liefert Gnadenfrist und Countdown aus den Regeln.
func NetDurations(r protocol.AccountRules) (grace, countdown time.Duration) {
	grace, countdown = DefaultNetGrace, DefaultNetCountdown
	if r.NetGraceSec > 0 {
		grace = time.Duration(r.NetGraceSec) * time.Second
	}
	if r.NetCountdownSec > 0 {
		countdown = time.Duration(r.NetCountdownSec) * time.Second
	}
	return grace, countdown
}

// Verdict wertet ein Konto anhand des gespeicherten Zustands aus.
func (s *State) Verdict(now time.Time, uid int) (budget.Verdict, protocol.AccountRules) {
	r, ok := s.EffectiveRules(uid, now)
	if !ok {
		return budget.Allowed, r
	}
	grace, countdown := NetDurations(r)
	netExpired := netwatch.New(grace, countdown, s.Net).Phase(now) == netwatch.Expired
	return budget.Evaluate(now, r, s.LocalSince(uid, now), netExpired), r
}
