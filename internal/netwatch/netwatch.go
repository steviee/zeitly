// Package netwatch ist die Zustandsmaschine für Netzwerkverlust:
// Gnadenfrist, dann Countdown, dann Sperre (Spec 6.4). Rein, ohne Ein-/Ausgabe.
package netwatch

import "time"

// Phase des Netzwerkzustands.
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

// Snapshot ist der persistierte Zustand. Er übersteht einen Neustart,
// damit ein Neustart den Countdown nicht zurücksetzt.
type Snapshot struct {
	DownSince      int64 `json:"down_since"` // Unix-Sekunden, 0 = online
	ExpiredLatched bool  `json:"expired_latched"`
}

// Tracker verfolgt einen Verbindungsverlust.
type Tracker struct {
	grace, countdown time.Duration
	s                Snapshot
}

// New erzeugt einen Tracker aus einem gespeicherten Zustand.
func New(grace, countdown time.Duration, s Snapshot) *Tracker {
	return &Tracker{grace: grace, countdown: countdown, s: s}
}

// Update übernimmt den aktuellen Link-Zustand und liefert die Phase.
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

// Phase liefert die Phase zum Zeitpunkt now, ohne den Link-Zustand zu ändern.
// Ein abgelaufener Countdown bleibt abgelaufen, bis die Verbindung zurück ist.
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

// CountdownLeft liefert die verbleibende Zeit bis zur Sperre, höchstens die
// Countdown-Dauer. Online oder abgelaufen: 0.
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

// Snapshot liefert den zu persistierenden Zustand.
func (t *Tracker) Snapshot() Snapshot { return t.s }

func (t *Tracker) elapsed(now time.Time) time.Duration {
	d := now.Sub(time.Unix(t.s.DownSince, 0))
	if d < 0 {
		return 0
	}
	return d
}
