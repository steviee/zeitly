package i18n

// German texts of the agent; see agent_en.go for the comments.
func init() {
	register(DE, map[string]string{
		"agent.minutes.one":   "%d Minute",
		"agent.minutes.other": "%d Minuten",
		"agent.hours.one":     "%d Stunde",
		"agent.hours.other":   "%d Stunden",
		"agent.hours_minutes": "%d h %d min",

		"agent.notify.app":            "Bildschirmzeit (zeitly)",
		"agent.notify.request_button": "Mehr Zeit anfragen",

		"agent.message.title":         "Nachricht von %s",
		"agent.message.title_parents": "Nachricht von deinen Eltern",
		"agent.message.read":          "Gelesen",
		"agent.window.messages.title": "Nachrichten",
		"agent.window.messages.from":  "Von %s um %s",

		"agent.warn.title": "Noch %s Bildschirmzeit",
		"agent.warn.body":  "Danach wird die Sitzung gesperrt.",
		// Time windows: the window ends before the budget.
		"agent.warn.window.title": "Nutzungszeit endet um %s (noch %s)",

		"agent.net.title":     "Keine Netzwerkverbindung",
		"agent.net.countdown": "Sperre in %s.",

		"agent.lock.budget.title": "Bildschirmzeit für heute aufgebraucht",
		"agent.lock.budget.body":  "Wieder ab %s.",
		"agent.lock.manual.title": "Gesperrt",
		"agent.lock.manual.body":  "Von deinen Eltern gesperrt.",
		"agent.lock.network.body": "Die Sitzung wurde gesperrt.",
		"agent.lock.can_request":  "Du kannst noch mehr Zeit anfragen.",
		"agent.lock.window.title": "Nutzungszeit vorbei",
		"agent.lock.window.body":  "Wieder %s.",
		"agent.lock.window.none":  "Gerade keine Nutzungszeit.",

		"agent.when.today":    "ab %s",
		"agent.when.tomorrow": "ab morgen %s",
		"agent.when.weekday":  "ab %s %s",
		"agent.weekday.0":     "Sonntag",
		"agent.weekday.1":     "Montag",
		"agent.weekday.2":     "Dienstag",
		"agent.weekday.3":     "Mittwoch",
		"agent.weekday.4":     "Donnerstag",
		"agent.weekday.5":     "Freitag",
		"agent.weekday.6":     "Samstag",

		"agent.login.remaining": "Heute noch %s Bildschirmzeit",

		"agent.request.approved.one":   "+%d Minute genehmigt",
		"agent.request.approved.other": "+%d Minuten genehmigt",
		"agent.request.denied":         "Anfrage abgelehnt",
		"agent.request.sent.title":     "Anfrage gesendet",
		"agent.request.sent.body":      "Anfrage über %d Minuten ist unterwegs. Du bekommst Bescheid.",
		"agent.request.failed.title":   "Anfrage nicht gesendet",

		"agent.dialog.title":   "Mehr Zeit anfragen",
		"agent.dialog.text":    "Wie viel Zeit möchtest du zusätzlich?",
		"agent.dialog.minutes": "Minuten",
		"agent.dialog.reason":  "Grund (optional)",

		"agent.status.not_managed":          "Dieses Konto wird von zeitly nicht verwaltet.",
		"agent.status.locked_manual":        "Von deinen Eltern gesperrt.",
		"agent.status.locked_window":        "Nutzungszeit vorbei. Wieder %s.",
		"agent.status.offline":              "Keine Netzwerkverbindung.",
		"agent.status.unlimited":            "Heute ohne Zeitlimit.",
		"agent.status.remaining.one":        "Heute noch %d Minute Bildschirmzeit.",
		"agent.status.remaining.other":      "Heute noch %d Minuten Bildschirmzeit.",
		"agent.status.remaining_open.one":   "Heute noch %d Minute Bildschirmzeit. Deine Anfrage ist unterwegs.",
		"agent.status.remaining_open.other": "Heute noch %d Minuten Bildschirmzeit. Deine Anfrage ist unterwegs.",
		"agent.status.ask":                  "Mehr Zeit anfragen",
		"agent.status.close":                "Schließen",
		"agent.status.unreachable":          "zeitly ist gerade nicht erreichbar.",

		"agent.reqerr.limit_one":    "Du hast heute schon eine Anfrage gestellt.",
		"agent.reqerr.limit":        "Du hast heute schon %s Anfragen gestellt.",
		"agent.reqerr.pause_one":    "Bitte warte noch eine Minute, bevor du wieder fragst.",
		"agent.reqerr.pause":        "Bitte warte noch %s Minuten, bevor du wieder fragst.",
		"agent.reqerr.disabled":     "Heute sind keine Anfragen mehr möglich.",
		"agent.reqerr.offline":      "Ohne Netzwerkverbindung kann keine Zeit angefragt werden.",
		"agent.reqerr.locked":       "Während einer Sperre kann keine Zeit angefragt werden.",
		"agent.reqerr.already_open": "Es gibt schon eine offene Anfrage.",
		"agent.reqerr.not_managed":  "Dieses Konto wird von zeitly nicht verwaltet.",
		"agent.reqerr.other":        "Die Anfrage hat nicht geklappt: %s",

		"agent.indicator.title":           "Bildschirmzeit",
		"agent.indicator.request":         "Mehr Zeit anfragen …",
		"agent.indicator.unreachable":     "zeitly ist gerade nicht erreichbar",
		"agent.indicator.locked":          "gesperrt",
		"agent.indicator.locked_info":     "Von deinen Eltern gesperrt",
		"agent.indicator.window_info":     "Nutzungszeit vorbei, wieder %s",
		"agent.indicator.offline":         "kein Netz",
		"agent.indicator.offline_info":    "Keine Netzwerkverbindung",
		"agent.indicator.unlimited":       "Heute ohne Zeitlimit",
		"agent.indicator.remaining":       "Heute noch %s Bildschirmzeit",
		"agent.indicator.request_open":    "Anfrage ist unterwegs",
		"agent.indicator.request_offline": "Anfragen gerade nicht möglich",
		"agent.indicator.open":            "Bildschirmzeit öffnen",

		"agent.pam.budget":      "Keine Bildschirmzeit mehr für heute. Wieder ab %s.",
		"agent.pam.manual":      "Von deinen Eltern gesperrt.",
		"agent.pam.window":      "Nutzungszeit vorbei. Wieder %s.",
		"agent.pam.window_none": "Gerade keine Nutzungszeit.",
		"agent.pam.network":     "Keine Netzwerkverbindung. Anmeldung erst wieder mit Netzwerk.",
		"agent.pam.generic":     "Anmeldung von zeitly gesperrt.",

		"agent.desktop.name":    "zeitly",
		"agent.desktop.comment": "Bildschirmzeit anzeigen und mehr Zeit anfragen",
	})
}

// Statusfenster (Spezifikation status-window).
func init() {
	register(DE, map[string]string{
		"agent.window.left":               "heute noch übrig",
		"agent.window.reset":              "wieder %s ab %s",
		"agent.window.until":              "Nutzungszeit bis %s",
		"agent.window.locked_window.body": "Wieder %s. Du kannst noch mehr Zeit anfragen, sonst endet die Sitzung in %d min.",
		"agent.window.used":               "%d von %d Minuten genutzt",
		"agent.window.request.title":      "Mehr Zeit anfragen",
		"agent.window.request.amount":     "Wie viel?",
		"agent.window.request.reason":     "Grund (optional)",
		"agent.window.request.send":       "Anfrage senden",
		"agent.window.pending.title":      "Anfrage über %d Minuten ist unterwegs",
		"agent.window.pending.body":       "Du bekommst gleich Bescheid. Gesendet um %s.",
		"agent.window.apps.title":         "Heute genutzt",
		"agent.window.apps.none":          "Heute noch nichts genutzt.",
		"agent.window.locked.body":        "Wieder ab %s. Du kannst noch mehr Zeit anfragen, sonst endet die Sitzung in %d min.",
		"agent.window.offline":            "zeitly ist gerade nicht erreichbar. Frag deine Eltern direkt.",
		"agent.window.ok":                 "OK",
	})
}
