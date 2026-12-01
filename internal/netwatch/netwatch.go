// Package netwatch is the state machine for network loss: grace period,
// then countdown, then lock (spec 6.4). Pure, without I/O.
package netwatch

import "time"

// Phase of the network state.
type Phase int

const (
	Online Phase = iota
	Grace
	Countdown
	Expired
)

func (p Phase) String() string {
	switch p {
	case Online:
		return "online"
	case Grace:
		return "grace"
	case Countdown:
		return "countdown"
	case Expired:
		return "expired"
	}
	return "unknown"
}

// Snapshot is the persisted state. It survives a restart so that a
// restart does not reset the countdown.
type Snapshot struct {
	DownSince      int64 `json:"down_since"` // Unix seconds, 0 = online
	ExpiredLatched bool  `json:"expired_latched"`
}

// Tracker follows a connection loss.
type Tracker struct {
	grace, countdown time.Duration
	s                Snapshot
}

// New creates a Tracker from a saved state.
func New(grace, countdown time.Duration, s Snapshot) *Tracker {
	return &Tracker{grace: grace, countdown: countdown, s: s}
}

// Update takes the current link state and returns the phase.
func (t *Tracker) Update(now time.Time, linkUp bool) Phase {
	if linkUp {
		t.s = Snapshot{}
		return Online
	}
	if t.s.DownSince == 0 {
		t.s.DownSince = now.Unix()
	}
	return t.Phase(now)
}

// Phase returns the phase at time now without changing the link state.
// An expired countdown stays expired until the connection is back.
func (t *Tracker) Phase(now time.Time) Phase {
	if t.s.ExpiredLatched {
		return Expired
	}
	if t.s.DownSince == 0 {
		return Online
	}
	elapsed := t.elapsed(now)
	switch {
	case elapsed < t.grace:
		return Grace
	case elapsed < t.grace+t.countdown:
		return Countdown
	}
	t.s.ExpiredLatched = true
	return Expired
}

// CountdownLeft returns the time left until the lock, at most the
// countdown duration. Online or expired: 0.
func (t *Tracker) CountdownLeft(now time.Time) time.Duration {
	if t.s.DownSince == 0 || t.s.ExpiredLatched {
		return 0
	}
	left := t.grace + t.countdown - t.elapsed(now)
	if left > t.countdown {
		left = t.countdown
	}
	if left < 0 {
		left = 0
	}
	return left
}

// Snapshot returns the state to persist.
func (t *Tracker) Snapshot() Snapshot { return t.s }

func (t *Tracker) elapsed(now time.Time) time.Duration {
	d := now.Sub(time.Unix(t.s.DownSince, 0))
	if d < 0 {
		return 0
	}
	return d
}
