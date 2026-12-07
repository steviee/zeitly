package statusdialog

import (
	"errors"
	"testing"

	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/i18n"
)

type rec struct {
	infos, errs, questions, buttons []string
	requests                        []sock.Request
	dialogLang                      i18n.Lang
}

func deps(r *rec, status sock.Response, statusErr, reqErr error, answer bool, dialogOK bool) Deps {
	return Deps{
		Call: func(req sock.Request, resp *sock.Response) error {
			if req.Op == "status" {
				*resp = status
				return statusErr
			}
			r.requests = append(r.requests, req)
			return reqErr
		},
		Question: func(text, ok, cancel string) bool {
			r.questions = append(r.questions, text)
			r.buttons = append(r.buttons, ok, cancel)
			return answer
		},
		Dialog: func(l i18n.Lang) (int, string, bool) { r.dialogLang = l; return 30, "homework", dialogOK },
		Info:   func(t string) { r.infos = append(r.infos, t) },
		Error:  func(t string) { r.errs = append(r.errs, t) },
		Lang:   i18n.EN,
	}
}

func TestRequestFlowGerman(t *testing.T) {
	r := &rec{}
	Run(deps(r, sock.Response{Managed: true, RemainingMin: 12, Verdict: "allowed", Lang: "de"}, nil, nil, true, true))
	if len(r.questions) != 1 || r.questions[0] != "Heute noch 12 Minuten Bildschirmzeit." {
		t.Errorf("questions: %q", r.questions)
	}
	if len(r.buttons) != 2 || r.buttons[0] != "Mehr Zeit anfragen" || r.buttons[1] != "Schließen" {
		t.Errorf("buttons: %q", r.buttons)
	}
	if r.dialogLang != i18n.DE {
		t.Errorf("dialog language: %q", r.dialogLang)
	}
	if len(r.requests) != 1 || r.requests[0].Minutes != 30 || r.requests[0].Reason != "homework" {
		t.Errorf("requests: %+v", r.requests)
	}
	if len(r.infos) != 1 || r.infos[0] != "Anfrage über 30 Minuten ist unterwegs. Du bekommst Bescheid." {
		t.Errorf("infos: %q", r.infos)
	}
}

func TestRequestFlowEnglish(t *testing.T) {
	r := &rec{}
	Run(deps(r, sock.Response{Managed: true, RemainingMin: 1, Verdict: "allowed", Lang: "en"}, nil, nil, true, true))
	if len(r.questions) != 1 || r.questions[0] != "1 minute of screen time left today." {
		t.Errorf("questions: %q", r.questions)
	}
	if len(r.buttons) != 2 || r.buttons[0] != "Ask for more time" || r.buttons[1] != "Close" {
		t.Errorf("buttons: %q", r.buttons)
	}
	if len(r.infos) != 1 || r.infos[0] != "Your request for 30 minutes is on its way. You'll hear back soon." {
		t.Errorf("infos: %q", r.infos)
	}
}

// TestLanguageFallback: an answer without a language (older agent) uses the
// language from the environment.
func TestLanguageFallback(t *testing.T) {
	r := &rec{}
	d := deps(r, sock.Response{Managed: true, Unlimited: true}, nil, nil, true, true)
	d.Lang = i18n.DE
	Run(d)
	if len(r.infos) != 1 || r.infos[0] != "Heute ohne Zeitlimit." {
		t.Errorf("infos: %q", r.infos)
	}
	if got := LangOf(sock.Response{Lang: "fr"}, i18n.DE); got != i18n.DE {
		t.Errorf("unknown language: %q", got)
	}
}

func TestCancel(t *testing.T) {
	r := &rec{}
	Run(deps(r, sock.Response{Managed: true, RemainingMin: 12}, nil, nil, false, true))
	if len(r.requests) != 0 {
		t.Error("no request on close")
	}
	r = &rec{}
	Run(deps(r, sock.Response{Managed: true, RemainingMin: 12}, nil, nil, true, false))
	if len(r.requests) != 0 {
		t.Error("no request on dialog cancel")
	}
}

func TestRequestError(t *testing.T) {
	r := &rec{}
	Run(deps(r, sock.Response{Managed: true, RemainingMin: 0, Verdict: "locked_budget", Lang: "de"}, nil, errors.New("offline"), true, true))
	if len(r.errs) != 1 || r.errs[0] != "Ohne Netzwerkverbindung kann keine Zeit angefragt werden." {
		t.Errorf("errs: %q", r.errs)
	}
}

func TestNoRequestWhenNotPossible(t *testing.T) {
	for _, st := range []sock.Response{
		{Managed: false},
		{Managed: true, Verdict: "locked_manual"},
		{Managed: true, Unlimited: true},
		{Managed: true, RemainingMin: 20, RequestOpen: true},
	} {
		r := &rec{}
		Run(deps(r, st, nil, nil, true, true))
		if len(r.questions) != 0 || len(r.infos) != 1 {
			t.Errorf("%+v: q=%q i=%q", st, r.questions, r.infos)
		}
	}
	r := &rec{}
	Run(deps(r, sock.Response{}, errors.New("x"), nil, true, true))
	if len(r.errs) != 1 || r.errs[0] != "zeitly can't be reached right now." {
		t.Errorf("agent unreachable must show error: %q", r.errs)
	}
}

func TestStatusTexts(t *testing.T) {
	cases := []struct {
		r      sock.Response
		en, de string
	}{
		{sock.Response{Managed: false}, "This account is not managed by zeitly.", "Dieses Konto wird von zeitly nicht verwaltet."},
		{sock.Response{Managed: true, Verdict: "locked_manual"}, "Locked by your parents.", "Von deinen Eltern gesperrt."},
		{sock.Response{Managed: true, Verdict: "locked_network"}, "No network connection.", "Keine Netzwerkverbindung."},
		{sock.Response{Managed: true, Verdict: "locked_window"}, "No screen time right now.", "Gerade keine Nutzungszeit."},
		{sock.Response{Managed: true, RemainingMin: 1}, "1 minute of screen time left today.", "Heute noch 1 Minute Bildschirmzeit."},
		{sock.Response{Managed: true, RemainingMin: 5, RequestOpen: true},
			"5 minutes of screen time left today. Your request is on its way.",
			"Heute noch 5 Minuten Bildschirmzeit. Deine Anfrage ist unterwegs."},
	}
	for _, c := range cases {
		if got, _ := StatusText(i18n.EN, c.r); got != c.en {
			t.Errorf("en %+v: %q", c.r, got)
		}
		if got, _ := StatusText(i18n.DE, c.r); got != c.de {
			t.Errorf("de %+v: %q", c.r, got)
		}
	}
}

func TestRequestErrorTexts(t *testing.T) {
	de := map[string]string{
		"limit:1":         "Du hast heute schon eine Anfrage gestellt.",
		"limit:3":         "Du hast heute schon 3 Anfragen gestellt.",
		"pause:8":         "Bitte warte noch 8 Minuten, bevor du wieder fragst.",
		"pause:1":         "Bitte warte noch eine Minute, bevor du wieder fragst.",
		"abgeschaltet":    "Heute sind keine Anfragen mehr möglich.",
		"disabled":        "Heute sind keine Anfragen mehr möglich.",
		"gesperrt":        "Während einer Sperre kann keine Zeit angefragt werden.",
		"locked":          "Während einer Sperre kann keine Zeit angefragt werden.",
		"bereits offen":   "Es gibt schon eine offene Anfrage.",
		"already open":    "Es gibt schon eine offene Anfrage.",
		"nicht verwaltet": "Dieses Konto wird von zeitly nicht verwaltet.",
		"not managed":     "Dieses Konto wird von zeitly nicht verwaltet.",
		"boom":            "Die Anfrage hat nicht geklappt: boom",
	}
	for code, want := range de {
		if got := RequestErrorText(i18n.DE, code); got != want {
			t.Errorf("de %s: %q", code, got)
		}
	}
	en := map[string]string{
		"limit:1":  "You've already sent a request today.",
		"limit:3":  "You've already sent 3 requests today.",
		"pause:1":  "Please wait one more minute before asking again.",
		"pause:8":  "Please wait 8 more minutes before asking again.",
		"disabled": "No more requests are possible today.",
		"offline":  "You can't ask for time without a network connection.",
		"boom":     "The request didn't work: boom",
	}
	for code, want := range en {
		if got := RequestErrorText(i18n.EN, code); got != want {
			t.Errorf("en %s: %q", code, got)
		}
	}
}
