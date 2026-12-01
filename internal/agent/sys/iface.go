// Package sys holds the agent's thin adapters to the system: logind,
// NetworkManager and helper processes in the user session.
package sys

import (
	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/i18n"
)

// Sessions lists and controls logind sessions.
type Sessions interface {
	List() ([]enforce.Session, error) // only sessions with Class=user
	Lock(id string) error
	Terminate(id string) error
}

// Link reports whether the machine has a network connection.
type Link interface {
	Up() (bool, error)
}

// UserRunner starts notifications and dialogs in an account's session.
// Texts arrive already translated; lang is the account's language for the
// runner's own labels (sender name, buttons, dialog fields).
type UserRunner interface {
	// Notify shows a notification in a.Lang. With a button the call blocks
	// until it is closed, so the caller runs it in a goroutine.
	Notify(uid int, a enforce.Action) (clickedRequest bool, err error)
	RequestDialog(uid int, lang i18n.Lang) (minutes int, reason string, ok bool, err error)
	Info(uid int, lang i18n.Lang, title, body string) error
	// EnsureIndicator keeps the status indicator running in the session.
	EnsureIndicator(uid int, binary string) error
}
