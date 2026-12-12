// Package state holds the agent's persistent state under /var/lib/zeitly:
// last server state, network and enforcement memory, buffered minutes and
// events.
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

// DefaultDir is the state directory on the client.
const DefaultDir = "/var/lib/zeitly"

const stateFile = "state.json"

// Upper limits for the buffer in case the server is gone for a long time.
const (
	maxPending = 60 * 24 * 31 // one month of minutes of one account
	maxEvents  = 5000
)

// State is the persisted state.
type State struct {
	Rules        map[int]protocol.AccountRules `json:"rules"`
	LastSync     int64                         `json:"last_sync"` // Unix seconds of the last successful sync
	Net          netwatch.Snapshot             `json:"net"`
	Enforce      map[int]*enforce.Memory       `json:"enforce"`
	Pending      []protocol.MinuteReport       `json:"pending"`
	Events       []protocol.Event              `json:"events"`
	AppliedParts []string                      `json:"applied_parts"`
	// Last desired state and app rules from the server, so the agent can
	// repair and name things without a server too (for example after a reboot).
	Desired  *protocol.DesiredState `json:"desired,omitempty"`
	AppRules []protocol.AppRule     `json:"app_rules,omitempty"`
	// UpdateTried remembers the last update attempt per version (Unix
	// seconds), so that a wrongly built binary does not cause a restart
	// loop.
	UpdateTried map[string]int64 `json:"update_tried,omitempty"`
	// Messages are the open messages from the last sync (messages spec).
	Messages []protocol.Message `json:"messages,omitempty"`
	// MsgShown is when each open message was first on screen and MsgRead
	// when the kid clicked "Read" (Unix seconds), so neither the sound nor
	// the message comes again after a restart.
	MsgShown map[int64]int64 `json:"msg_shown,omitempty"`
	MsgRead  map[int64]int64 `json:"msg_read,omitempty"`
}

// New returns an empty state.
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
	if s.MsgShown == nil {
		s.MsgShown = map[int64]int64{}
	}
	if s.MsgRead == nil {
		s.MsgRead = map[int64]int64{}
	}
}

// SetMessages takes over the open messages from a sync and forgets what it
// knew about messages that are done.
func (s *State) SetMessages(msgs []protocol.Message) {
	s.Messages = msgs
	open := map[int64]bool{}
	for _, m := range msgs {
		open[m.ID] = true
	}
	for id := range s.MsgShown {
		if !open[id] {
			delete(s.MsgShown, id)
		}
	}
	for id := range s.MsgRead {
		if !open[id] {
			delete(s.MsgRead, id)
		}
	}
}

// Load reads the state. If the file is missing, the state is empty.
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

// Save writes the state atomically (temp file + rename), mode 0600.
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

// Record notes a used minute. Several calls for the same (UID, minute)
// result in one entry with the union of the apps.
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

// AddEvent buffers an event with a random ID (for idempotent delivery).
func (s *State) AddEvent(kind string, at time.Time, data map[string]string) {
	var id [8]byte
	_, _ = rand.Read(id[:])
	s.Events = append(s.Events, protocol.Event{ID: hex.EncodeToString(id[:]), Kind: kind, At: at.Unix(), Data: data})
	if len(s.Events) > maxEvents {
		s.Events = s.Events[len(s.Events)-maxEvents:]
	}
}

// Ack removes minutes up to and including upTo and the events with the
// given IDs after the server has acknowledged them. Events added since the
// request was built stay, even if another sync ran in between.
func (s *State) Ack(upTo int64, events map[string]bool) {
	keep := s.Pending[:0]
	for _, p := range s.Pending {
		if p.Minute > upTo {
			keep = append(keep, p)
		}
	}
	s.Pending = keep
	var rest []protocol.Event
	for _, e := range s.Events {
		if !events[e.ID] {
			rest = append(rest, e)
		}
	}
	s.Events = rest
}

// EventIDs returns the IDs of events, for Ack.
func EventIDs(events []protocol.Event) map[string]bool {
	out := make(map[string]bool, len(events))
	for _, e := range events {
		out[e.ID] = true
	}
	return out
}

// LocalSince counts an account's minutes in the current day that are not
// acknowledged yet.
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

// EffectiveRules returns an account's rules for time now. If the last sync
// is from an earlier day, the day starts with usage 0 and no grant; budget
// and locks stay.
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
		r.RequestMinutes, r.RequestSentAt = 0, 0
		r.RequestBlocked, r.RequestBlockReason = false, ""
		r.TopApps = nil
	}
	return r, true
}

// Network defaults in case the server sends none.
const (
	DefaultNetGrace     = 2 * time.Minute
	DefaultNetCountdown = 15 * time.Minute
)

// NetDurations returns grace period and countdown from the rules.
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

// Verdict evaluates an account from the saved state.
func (s *State) Verdict(now time.Time, uid int) (budget.Verdict, protocol.AccountRules) {
	r, ok := s.EffectiveRules(uid, now)
	if !ok {
		return budget.Allowed, r
	}
	grace, countdown := NetDurations(r)
	netExpired := netwatch.New(grace, countdown, s.Net).Phase(now) == netwatch.Expired
	return budget.Evaluate(now, r, s.LocalSince(uid, now), netExpired), r
}
