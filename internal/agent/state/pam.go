package state

import (
	"fmt"
	"time"

	"github.com/steviee/zeitly/internal/budget"
)

// Texte, die der Anmeldebildschirm bei einer Ablehnung zeigt.
const (
	MsgManual  = "Von deinen Eltern gesperrt."
	MsgNetwork = "Keine Netzwerkverbindung. Anmeldung erst wieder mit Netzwerk."
	msgBudget  = "Keine Bildschirmzeit mehr für heute. Wieder ab %s."
)

// PamDecision entscheidet, ob sich ein Konto anmelden darf. root, nicht
// verwaltete Konten und ein fehlender Zustand werden immer zugelassen
// (fail open).
func PamDecision(now time.Time, user string, uid int, s *State) (allow bool, msg string) {
	if uid == 0 || user == "root" || s == nil {
		return true, ""
	}
	v, r := s.Verdict(now, uid)
	switch v {
	case budget.LockedManual:
		return false, MsgManual
	case budget.LockedNetwork:
		return false, MsgNetwork
	case budget.LockedBudget:
		next := budget.NextDayStart(now, r.ResetHHMM)
		return false, fmt.Sprintf(msgBudget, next.Format("15:04"))
	}
	return true, ""
}

// PamCheckDeps sind die Abhängigkeiten des Subcommands pam-check.
type PamCheckDeps struct {
	User      string                                  // PAM_USER
	LookupUID func(user string) (int, error)          // Benutzername → UID
	Ask       func(user string) (bool, string, error) // laufenden Agenten fragen; nil = überspringen
	Dir       string                                  // Zustandsverzeichnis
	Now       time.Time
}

// PamCheck liefert Exit-Code (0 = erlaubt, 1 = abgelehnt) und die Meldung
// für den Anmeldebildschirm. Jeder Fehler führt zu Erlaubnis.
func PamCheck(d PamCheckDeps) (exit int, msg string) {
	if d.User == "" || d.User == "root" {
		return 0, ""
	}
	if d.Ask != nil {
		if allow, m, err := d.Ask(d.User); err == nil {
			if allow {
				return 0, ""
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
	if allow, m := PamDecision(d.Now, d.User, uid, s); !allow {
		return 1, m
	}
	return 0, ""
}
