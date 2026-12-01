package statusdialog

import (
	"errors"
	"testing"

	"github.com/steviee/zeitly/internal/agent/sock"
)

type rec struct {
	infos, errs, questions []string
	requests               []sock.Request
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
		Question: func(text, ok, cancel string) bool { r.questions = append(r.questions, text); return answer },
		Dialog:   func() (int, string, bool) { return 30, "Referat", dialogOK },
		Info:     func(t string) { r.infos = append(r.infos, t) },
		Error:    func(t string) { r.errs = append(r.errs, t) },
	}
}

func TestRequestFlow(t *testing.T) {
	r := &rec{}
	Run(deps(r, sock.Response{Managed: true, RemainingMin: 12, Verdict: "allowed"}, nil, nil, true, true))
	if len(r.questions) != 1 || r.questions[0] != "Heute noch 12 Minuten Bildschirmzeit." {
		t.Errorf("questions: %q", r.questions)
	}
	if len(r.requests) != 1 || r.requests[0].Minutes != 30 || r.requests[0].Reason != "Referat" {
		t.Errorf("requests: %+v", r.requests)
	}
	if len(r.infos) != 1 {
		t.Errorf("infos: %q", r.infos)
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
	Run(deps(r, sock.Response{Managed: true, RemainingMin: 0, Verdict: "locked_budget"}, nil, errors.New("offline"), true, true))
	if len(r.errs) != 1 || r.errs[0] != "Ohne Netzwerkverbindung kann keine Zeit angefragt werden." {
		t.Errorf("errs: %q", r.errs)
	}
}

func TestNoRequestWhenNotPossible(t *testing.T) {
	for _, st := range []sock.Response{
		{Managed: false},
		{Managed: true, Verdict: "locked_manual"},
		{Managed: true, Unlimited: true},
	} {
		r := &rec{}
		Run(deps(r, st, nil, nil, true, true))
		if len(r.questions) != 0 || len(r.infos) != 1 {
			t.Errorf("%+v: q=%q i=%q", st, r.questions, r.infos)
		}
	}
	r := &rec{}
	Run(deps(r, sock.Response{}, errors.New("x"), nil, true, true))
	if len(r.errs) != 1 {
		t.Error("agent unreachable must show error")
	}
}

func TestRequestLimitTexts(t *testing.T) {
	for code, want := range map[string]string{
		"limit:3":      "Du hast heute schon 3 Anfragen gestellt.",
		"pause:8":      "Bitte warte noch 8 Minuten, bevor du wieder fragst.",
		"pause:1":      "Bitte warte noch eine Minute, bevor du wieder fragst.",
		"abgeschaltet": "Heute sind keine Anfragen mehr möglich.",
	} {
		if got := RequestErrorText(code); got != want {
			t.Errorf("%s: %q", code, got)
		}
	}
}
