// Package sys enthält die dünnen Adapter des Agenten zum System: logind,
// NetworkManager und Hilfsprozesse in der Nutzersitzung.
package sys

import "github.com/steviee/zeitly/internal/enforce"

// Sessions listet und steuert logind-Sitzungen.
type Sessions interface {
	List() ([]enforce.Session, error) // nur Sitzungen mit Class=user
	Lock(id string) error
	Terminate(id string) error
}

// Link meldet, ob der Rechner eine Netzwerkverbindung hat.
type Link interface {
	Up() (bool, error)
}

// UserRunner startet Benachrichtigungen und Dialoge in der Sitzung eines Kontos.
type UserRunner interface {
	// Notify zeigt eine Benachrichtigung. Mit Knopf blockiert der Aufruf, bis
	// sie geschlossen wird; der Aufrufer startet ihn deshalb in einer Goroutine.
	Notify(uid int, a enforce.Action) (clickedRequest bool, err error)
	RequestDialog(uid int) (minutes int, reason string, ok bool, err error)
	Info(uid int, title, body string) error
	// EnsureIndicator hält die Statusanzeige in der Sitzung am Laufen.
	EnsureIndicator(uid int, binary string) error
}
