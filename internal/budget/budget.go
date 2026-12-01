// Package budget berechnet Tagesgrenzen, Restzeit und den Sperr-Entscheid
// für ein Konto. Das Paket ist rein: keine Ein-/Ausgabe, keine globale Uhr.
package budget

import (
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// DefaultReset ist die Reset-Uhrzeit, wenn keine gesetzt ist.
const DefaultReset = "04:00"

// Verdict ist der Entscheid für ein Konto, in Vorrang-Reihenfolge.
type Verdict int

const (
	Allowed Verdict = iota
	LockedManual
	LockedNetwork
	LockedBudget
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
	}
	return "unknown"
}

// Locked meldet, ob der Entscheid eine Sperre ist.
func (v Verdict) Locked() bool { return v != Allowed }

// ParseReset zerlegt "HH:MM". Ungültige oder leere Werte ergeben 04:00.
func ParseReset(s string) (hour, min int) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		t, _ = time.Parse("15:04", DefaultReset)
	}
	return t.Hour(), t.Minute()
}

// DayStart liefert den Beginn des zeitly-Tages, in dem now liegt, in now.Location().
func DayStart(now time.Time, resetHHMM string) time.Time {
	h, m := ParseReset(resetHHMM)
	y, mo, d := now.Date()
	start := time.Date(y, mo, d, h, m, 0, 0, now.Location())
	if now.Before(start) {
		start = time.Date(y, mo, d-1, h, m, 0, 0, now.Location())
	}
	return start
}

// NextDayStart liefert den Beginn des folgenden zeitly-Tages.
func NextDayStart(now time.Time, resetHHMM string) time.Time {
	s := DayStart(now, resetHHMM)
	h, m := ParseReset(resetHHMM)
	y, mo, d := s.Date()
	return time.Date(y, mo, d+1, h, m, 0, 0, now.Location())
}

// Remaining liefert die Restminuten des Tages. localUnsyncedMin sind lokal
// gezählte Minuten, die der Server noch nicht kennt. Nie negativ.
func Remaining(r protocol.AccountRules, localUnsyncedMin int) (min int, unlimited bool) {
	if r.DailyBudgetMin == nil {
		return 0, true
	}
	rem := *r.DailyBudgetMin + r.GrantedMin - r.UsedMin - localUnsyncedMin
	if rem < 0 {
		rem = 0
	}
	return rem, false
}

// ManualLockActive meldet, ob eine manuelle Sperre zum Zeitpunkt now gilt.
func ManualLockActive(now time.Time, r protocol.AccountRules) bool {
	return r.ManualLock && (r.ManualLockUntil == 0 || now.Unix() < r.ManualLockUntil)
}

// Evaluate entscheidet für ein Konto. Vorrang: manuelle Sperre > Netzwerk >
// Budget. Nicht verwaltete Konten sind immer erlaubt; Konten ohne Limit
// werden nur manuell gesperrt.
func Evaluate(now time.Time, r protocol.AccountRules, localUnsyncedMin int, netExpired bool) Verdict {
	if !r.Managed {
		return Allowed
	}
	if ManualLockActive(now, r) {
		return LockedManual
	}
	rem, unlimited := Remaining(r, localUnsyncedMin)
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
