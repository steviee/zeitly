// Package sys holds the agent's thin adapters to the system: logind,
// NetworkManager and helper processes in the user session.
package sys

import (
	"time"

	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

// Sessions lists and controls logind sessions.
type Sessions interface {
	List() ([]enforce.Session, error) // only sessions with Class=user
	Lock(id string) error
	Terminate(id string) error
}

// Idle asks the account's desktop how long nobody has touched it.
type Idle interface {
	// Idle returns the time since the last keyboard or mouse input and
	// whether an app (a video, a game) currently asks the desktop not to
	// go idle.
	Idle(uid int) (since time.Duration, inhibited bool, err error)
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
	// OpenWindow starts the status window in the session and returns at
	// once; ok is false if the window is not installed here (the caller
	// then uses RequestDialog). With request it opens at the request.
	OpenWindow(uid int, binary string, request bool) (ok bool, err error)
	// ShowMessage shows a message from the parents in a notification of
	// its own. With m.AckRequired it has a "Read" button and the call
	// blocks until the notification closes; read reports the click. sound
	// plays the notification sound.
	ShowMessage(uid int, lang i18n.Lang, m protocol.Message, sound bool) (read bool, err error)
	// CloseMessage takes a message's notification off the screen.
	CloseMessage(uid int, id int64) error
	// EnsureIndicator keeps the status indicator running in the session.
	EnsureIndicator(uid int, binary string) error
}
