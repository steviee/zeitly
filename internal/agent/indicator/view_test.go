package indicator

import (
	"errors"
	"testing"

	"github.com/steviee/zeitly/internal/agent/sock"
)

func TestViewFor(t *testing.T) {
	cases := []struct {
		r    sock.Response
		err  error
		want View
	}{
		{sock.Response{Managed: true, RemainingMin: 25, Verdict: "allowed"}, nil,
			View{Label: "25 min", Info: "Heute noch 25 Minuten Bildschirmzeit", CanRequest: true}},
		{sock.Response{Managed: true, RemainingMin: 65, Verdict: "allowed", RequestOpen: true}, nil,
			View{Label: "1:05 h", Info: "Heute noch 1 h 5 min Bildschirmzeit · Anfrage ist unterwegs"}},
		{sock.Response{Managed: true, RemainingMin: 0, Verdict: "locked_budget", RequestBlocked: true}, nil,
			View{Label: "0 min", Info: "Heute noch 0 Minuten Bildschirmzeit"}},
		{sock.Response{Managed: true, Verdict: "locked_manual"}, nil, View{Label: "gesperrt", Info: "Von deinen Eltern gesperrt"}},
		{sock.Response{Managed: true, Unlimited: true, Verdict: "allowed"}, nil, View{Info: "Heute ohne Zeitlimit"}},
		{sock.Response{}, errors.New("x"), View{Info: "zeitly ist gerade nicht erreichbar"}},
	}
	for _, c := range cases {
		if got := ViewFor(c.r, c.err); got != c.want {
			t.Errorf("%+v: %+v, erwartet %+v", c.r, got, c.want)
		}
	}
}
