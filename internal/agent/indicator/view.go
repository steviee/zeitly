package indicator

import (
	"fmt"

	"github.com/steviee/zeitly/internal/agent/sock"
)

// ViewFor macht aus der Antwort des Agenten, was die Anzeige zeigt.
func ViewFor(r sock.Response, err error) View {
	if err != nil {
		return View{Label: "", Info: "zeitly ist gerade nicht erreichbar"}
	}
	switch {
	case r.Verdict == "locked_manual":
		return View{Label: "gesperrt", Info: "Von deinen Eltern gesperrt"}
	case r.Verdict == "locked_network":
		return View{Label: "kein Netz", Info: "Keine Netzwerkverbindung"}
	case r.Unlimited:
		return View{Info: "Heute ohne Zeitlimit"}
	}
	v := View{Label: Label(r.RemainingMin), CanRequest: !r.RequestOpen && !r.RequestBlocked && !r.Offline}
	v.Info = fmt.Sprintf("Heute noch %s Bildschirmzeit", minutesText(r.RemainingMin))
	switch {
	case r.RequestOpen:
		v.Info += " · Anfrage ist unterwegs"
	case r.Offline:
		v.Info += " · Anfragen gerade nicht möglich"
	}
	return v
}

// Label formatiert Restminuten kurz: „25 min“, „1:05 h“.
func Label(min int) string {
	if min < 60 {
		return fmt.Sprintf("%d min", min)
	}
	return fmt.Sprintf("%d:%02d h", min/60, min%60)
}

func minutesText(n int) string {
	if n == 1 {
		return "1 Minute"
	}
	if n < 60 {
		return fmt.Sprintf("%d Minuten", n)
	}
	if n%60 == 0 {
		return fmt.Sprintf("%d Stunden", n/60)
	}
	return fmt.Sprintf("%d h %d min", n/60, n%60)
}
