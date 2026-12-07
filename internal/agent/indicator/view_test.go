package indicator

import (
	"errors"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/i18n"
)

func TestViewFor(t *testing.T) {
	cases := []struct {
		r      sock.Response
		err    error
		label  string
		en, de string
		canReq bool
	}{
		{sock.Response{Managed: true, RemainingMin: 25, Verdict: "allowed"}, nil, "25 min",
			"25 minutes of screen time left today", "Heute noch 25 Minuten Bildschirmzeit", true},
		{sock.Response{Managed: true, RemainingMin: 1, Verdict: "allowed"}, nil, "1 min",
			"1 minute of screen time left today", "Heute noch 1 Minute Bildschirmzeit", true},
		{sock.Response{Managed: true, RemainingMin: 120, Verdict: "allowed"}, nil, "2:00 h",
			"2 hours of screen time left today", "Heute noch 2 Stunden Bildschirmzeit", true},
		{sock.Response{Managed: true, RemainingMin: 65, Verdict: "allowed", RequestOpen: true}, nil, "1:05 h",
			"1 h 5 min of screen time left today · Request on its way", "Heute noch 1 h 5 min Bildschirmzeit · Anfrage ist unterwegs", false},
		{sock.Response{Managed: true, RemainingMin: 30, Verdict: "allowed", Offline: true}, nil, "30 min",
			"30 minutes of screen time left today · Requests not possible right now", "Heute noch 30 Minuten Bildschirmzeit · Anfragen gerade nicht möglich", false},
		{sock.Response{Managed: true, RemainingMin: 0, Verdict: "locked_budget", RequestBlocked: true}, nil, "0 min",
			"0 minutes of screen time left today", "Heute noch 0 Minuten Bildschirmzeit", false},
		{sock.Response{Managed: true, Verdict: "locked_manual"}, nil, "", "Locked by your parents", "Von deinen Eltern gesperrt", false},
		{sock.Response{Managed: true, Verdict: "locked_network"}, nil, "", "No network connection", "Keine Netzwerkverbindung", false},
		{sock.Response{Managed: true, Unlimited: true, Verdict: "allowed"}, nil, "", "No time limit today", "Heute ohne Zeitlimit", false},
		{sock.Response{}, errors.New("x"), "", "zeitly can't be reached right now", "zeitly ist gerade nicht erreichbar", false},
	}
	for _, c := range cases {
		for _, l := range []i18n.Lang{i18n.EN, i18n.DE} {
			want := View{Label: c.label, Info: c.en, CanRequest: c.canReq, Title: "Screen time", RequestLabel: "Ask for more time …", OpenLabel: "Open screen time"}
			if l == i18n.DE {
				want.Info, want.Title, want.RequestLabel, want.OpenLabel = c.de, "Bildschirmzeit", "Mehr Zeit anfragen …", "Bildschirmzeit öffnen"
			}
			switch c.r.Verdict {
			case "locked_manual":
				want.Label = map[i18n.Lang]string{i18n.EN: "locked", i18n.DE: "gesperrt"}[l]
			case "locked_network":
				want.Label = map[i18n.Lang]string{i18n.EN: "offline", i18n.DE: "kein Netz"}[l]
			}
			if got := ViewFor(l, c.r, c.err); got != want {
				t.Errorf("%s %+v:\n got  %+v\n want %+v", l, c.r, got, want)
			}
		}
	}
}

func TestViewForReset(t *testing.T) {
	reset := time.Date(2026, 12, 7, 4, 0, 0, 0, time.Local)
	r := sock.Response{Managed: true, RemainingMin: 25, Verdict: "allowed"}
	r.NextBudgetMin, r.ResetAt = 120, reset.Unix()
	if got := ViewFor(i18n.DE, r, nil).Reset; got != "wieder 2 Stunden ab 04:00" {
		t.Errorf("de: %q", got)
	}
	if got := ViewFor(i18n.EN, r, nil).Reset; got != "back to 2 hours at 04:00" {
		t.Errorf("en: %q", got)
	}
}

func TestViewForWindows(t *testing.T) {
	at := time.Date(2026, 12, 7, 19, 50, 0, 0, time.Local)
	now = func() time.Time { return at }
	defer func() { now = time.Now }()

	r := sock.Response{Managed: true, RemainingMin: 10, Verdict: "allowed"}
	r.WindowEnd, r.NextBudgetMin, r.ResetAt = at.Add(10*time.Minute).Unix(), 120, at.Unix()
	if got := ViewFor(i18n.DE, r, nil).Reset; got != "Nutzungszeit bis 20:00" {
		t.Errorf("until: %q", got)
	}

	locked := sock.Response{Managed: true, Verdict: "locked_window"}
	locked.WindowNext = time.Date(2026, 12, 8, 7, 0, 0, 0, time.Local).Unix()
	v := ViewFor(i18n.DE, locked, nil)
	if v.Label != "gesperrt" || v.Info != "Nutzungszeit vorbei, wieder ab morgen 07:00" || !v.CanRequest {
		t.Errorf("locked de: %+v", v)
	}
	if v := ViewFor(i18n.EN, locked, nil); v.Info != "Screen time is over, back tomorrow at 07:00" {
		t.Errorf("locked en: %+v", v)
	}
}
