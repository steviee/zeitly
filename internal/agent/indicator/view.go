package indicator

import (
	"fmt"
	"time"

	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/i18n"
)

// now is the clock for "Back …" phrases; replaceable in tests.
var now = time.Now

// ViewFor turns the agent's answer into what the indicator shows, in
// language l.
func ViewFor(l i18n.Lang, r sock.Response, err error) View {
	v := View{Title: l.T("agent.indicator.title"), RequestLabel: l.T("agent.indicator.request"),
		OpenLabel: l.T("agent.indicator.open")}
	if err != nil {
		v.Info = l.T("agent.indicator.unreachable")
		return v
	}
	switch {
	case r.Verdict == "locked_manual":
		v.Label, v.Info = l.T("agent.indicator.locked"), l.T("agent.indicator.locked_info")
		return v
	case r.Verdict == "locked_network":
		v.Label, v.Info = l.T("agent.indicator.offline"), l.T("agent.indicator.offline_info")
		return v
	case r.Verdict == "locked_window":
		v.Label = l.T("agent.indicator.locked")
		v.Info = l.T("agent.lock.window.title")
		if r.WindowNext > 0 {
			v.Info = l.T("agent.indicator.window_info", l.When(now(), time.Unix(r.WindowNext, 0)))
		}
		v.CanRequest = !r.RequestOpen && !r.RequestBlocked && !r.Offline
		if r.RequestOpen {
			v.Info += " · " + l.T("agent.indicator.request_open")
		}
		return v
	case r.Unlimited:
		v.Info = l.T("agent.indicator.unlimited")
		return v
	}
	v.Label = Label(r.RemainingMin)
	if r.WindowEnd > 0 {
		v.Reset = l.T("agent.window.until", time.Unix(r.WindowEnd, 0).Format("15:04"))
	} else if r.NextBudgetMin > 0 && r.ResetAt > 0 {
		v.Reset = l.T("agent.window.reset", duration(l, r.NextBudgetMin), time.Unix(r.ResetAt, 0).Format("15:04"))
	}
	v.CanRequest = !r.RequestOpen && !r.RequestBlocked && !r.Offline
	v.Info = l.T("agent.indicator.remaining", duration(l, r.RemainingMin))
	switch {
	case r.RequestOpen:
		v.Info += " · " + l.T("agent.indicator.request_open")
	case r.Offline:
		v.Info += " · " + l.T("agent.indicator.request_offline")
	}
	return v
}

// Label formats remaining minutes briefly: "25 min", "1:05 h". The format
// reads the same in English and German.
func Label(min int) string {
	if min < 60 {
		return fmt.Sprintf("%d min", min)
	}
	return fmt.Sprintf("%d:%02d h", min/60, min%60)
}

// duration spells out remaining minutes: "25 minutes", "2 hours",
// "1 h 5 min".
func duration(l i18n.Lang, n int) string {
	switch {
	case n < 60:
		return l.N("agent.minutes", n)
	case n%60 == 0:
		return l.N("agent.hours", n/60)
	}
	return l.T("agent.hours_minutes", n/60, n%60)
}
