// Package statusdialog is the "zeitly" status launcher in an account's
// session: show the remaining time and, if wanted, ask for more time
// (spec 6.5).
package statusdialog

import (
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/i18n"
)

// Deps wraps the socket and the dialogs for tests.
type Deps struct {
	Call     func(req sock.Request, resp *sock.Response) error
	Question func(text, ok, cancel string) bool                         // zenity --question
	Dialog   func(lang i18n.Lang) (minutes int, reason string, ok bool) // request dialog
	Info     func(text string)                                          // zenity --info
	Error    func(text string)                                          // zenity --error
	// Lang is the fallback language when the agent does not say which one
	// the account uses (agent unreachable or older than this binary).
	Lang i18n.Lang
}

// LangOf returns the account's language from a status answer, or fallback
// if the answer has none.
func LangOf(r sock.Response, fallback i18n.Lang) i18n.Lang {
	if l := i18n.Lang(r.Lang); i18n.Valid(l) {
		return l
	}
	return fallback
}

// StatusText phrases the status line.
func StatusText(l i18n.Lang, r sock.Response) (text string, canRequest bool) {
	switch {
	case !r.Managed:
		return l.T("agent.status.not_managed"), false
	case r.Verdict == "locked_manual":
		return l.T("agent.status.locked_manual"), false
	case r.Verdict == "locked_network":
		return l.T("agent.status.offline"), false
	case r.Verdict == "locked_window":
		text := l.T("agent.lock.window.none")
		if r.WindowNext > 0 {
			text = l.T("agent.status.locked_window", l.When(time.Now(), time.Unix(r.WindowNext, 0)))
		}
		return text, !r.RequestOpen && !r.RequestBlocked && !r.Offline
	case r.Unlimited:
		return l.T("agent.status.unlimited"), false
	case r.RequestOpen:
		return l.N("agent.status.remaining_open", r.RemainingMin), false
	}
	return l.N("agent.status.remaining", r.RemainingMin), true
}

// Run shows the status and, if wanted, walks through the request.
func Run(d Deps) {
	var st sock.Response
	if err := d.Call(sock.Request{Op: "status"}, &st); err != nil {
		d.Error(d.Lang.T("agent.status.unreachable"))
		return
	}
	l := LangOf(st, d.Lang)
	text, canRequest := StatusText(l, st)
	if !canRequest {
		d.Info(text)
		return
	}
	if !d.Question(text, l.T("agent.status.ask"), l.T("agent.status.close")) {
		return
	}
	Ask(d, l)
}

// Ask shows the request dialog and sends the request (also from the status
// indicator in the top bar).
func Ask(d Deps, l i18n.Lang) {
	min, reason, ok := d.Dialog(l)
	if !ok {
		return
	}
	var resp sock.Response
	if err := d.Call(sock.Request{Op: "request", Minutes: min, Reason: reason}, &resp); err != nil {
		d.Error(RequestErrorText(l, err.Error()))
		return
	}
	d.Info(l.T("agent.request.sent.body", min))
}

// RequestErrorText turns an error code from the agent or the server into a
// sentence for children. Older servers send German codes ("abgeschaltet",
// "gesperrt", …), so both spellings are understood.
func RequestErrorText(l i18n.Lang, code string) string {
	if n, ok := strings.CutPrefix(code, "limit:"); ok {
		if n == "1" {
			return l.T("agent.reqerr.limit_one")
		}
		return l.T("agent.reqerr.limit", n)
	}
	if n, ok := strings.CutPrefix(code, "pause:"); ok {
		if n == "1" {
			return l.T("agent.reqerr.pause_one")
		}
		return l.T("agent.reqerr.pause", n)
	}
	switch code {
	case "disabled", "abgeschaltet":
		return l.T("agent.reqerr.disabled")
	case "offline":
		return l.T("agent.reqerr.offline")
	case "locked", "gesperrt":
		return l.T("agent.reqerr.locked")
	case "already open", "bereits offen":
		return l.T("agent.reqerr.already_open")
	case "not managed", "nicht verwaltet":
		return l.T("agent.reqerr.not_managed")
	}
	return l.T("agent.reqerr.other", code)
}
