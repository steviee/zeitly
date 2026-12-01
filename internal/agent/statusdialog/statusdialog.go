// Package statusdialog ist der Status-Starter „zeitly“ in der Sitzung eines
// Kontos: Restzeit anzeigen und auf Wunsch mehr Zeit anfragen (Spec 6.5).
package statusdialog

import (
	"fmt"
	"strings"

	"github.com/steviee/zeitly/internal/agent/sock"
)

// Deps kapselt Socket und Dialoge für Tests.
type Deps struct {
	Call     func(req sock.Request, resp *sock.Response) error
	Question func(text, ok, cancel string) bool           // zenity --question
	Dialog   func() (minutes int, reason string, ok bool) // Anfrage-Dialog
	Info     func(text string)                            // zenity --info
	Error    func(text string)                            // zenity --error
}

// StatusText formuliert die Statuszeile.
func StatusText(r sock.Response) (text string, canRequest bool) {
	switch {
	case !r.Managed:
		return "Dieses Konto wird von zeitly nicht verwaltet.", false
	case r.Verdict == "locked_manual":
		return "Von deinen Eltern gesperrt.", false
	case r.Verdict == "locked_network":
		return "Keine Netzwerkverbindung.", false
	case r.Unlimited:
		return "Heute ohne Zeitlimit.", false
	case r.RequestOpen:
		return fmt.Sprintf("Heute noch %d Minuten Bildschirmzeit. Deine Anfrage ist unterwegs.", r.RemainingMin), false
	case r.RemainingMin == 1:
		return "Heute noch 1 Minute Bildschirmzeit.", true
	}
	return fmt.Sprintf("Heute noch %d Minuten Bildschirmzeit.", r.RemainingMin), true
}

// Run zeigt den Status und führt ggf. durch die Anfrage.
func Run(d Deps) {
	var st sock.Response
	if err := d.Call(sock.Request{Op: "status"}, &st); err != nil {
		d.Error("zeitly ist gerade nicht erreichbar.")
		return
	}
	text, canRequest := StatusText(st)
	if !canRequest {
		d.Info(text)
		return
	}
	if !d.Question(text, "Mehr Zeit anfragen", "Schließen") {
		return
	}
	Ask(d)
}

// Ask zeigt den Anfrage-Dialog und schickt die Anfrage (auch aus der
// Statusanzeige in der oberen Leiste).
func Ask(d Deps) {
	min, reason, ok := d.Dialog()
	if !ok {
		return
	}
	var resp sock.Response
	if err := d.Call(sock.Request{Op: "request", Minutes: min, Reason: reason}, &resp); err != nil {
		d.Error(RequestErrorText(err.Error()))
		return
	}
	d.Info(fmt.Sprintf("Anfrage über %d Minuten ist unterwegs. Du bekommst Bescheid.", min))
}

// RequestErrorText übersetzt Fehler des Agenten in Sätze für Kinder.
func RequestErrorText(code string) string {
	if n, ok := strings.CutPrefix(code, "limit:"); ok {
		if n == "1" {
			return "Du hast heute schon eine Anfrage gestellt."
		}
		return "Du hast heute schon " + n + " Anfragen gestellt."
	}
	if n, ok := strings.CutPrefix(code, "pause:"); ok {
		if n == "1" {
			return "Bitte warte noch eine Minute, bevor du wieder fragst."
		}
		return "Bitte warte noch " + n + " Minuten, bevor du wieder fragst."
	}
	switch code {
	case "abgeschaltet":
		return "Heute sind keine Anfragen mehr möglich."
	case "offline":
		return "Ohne Netzwerkverbindung kann keine Zeit angefragt werden."
	case "gesperrt":
		return "Während einer Sperre kann keine Zeit angefragt werden."
	case "bereits offen":
		return "Es gibt schon eine offene Anfrage."
	case "nicht verwaltet":
		return "Dieses Konto wird von zeitly nicht verwaltet."
	}
	return "Die Anfrage hat nicht geklappt: " + code
}
