package i18n

// English texts of the agent: notifications, dialogs, the status indicator,
// the status launcher and login denials. Written for children: short and
// friendly.
func init() {
	register(EN, map[string]string{
		// Durations.
		"agent.minutes.one":   "%d minute",
		"agent.minutes.other": "%d minutes",
		"agent.hours.one":     "%d hour",
		"agent.hours.other":   "%d hours",
		"agent.hours_minutes": "%d h %d min",

		// Notification sender. It must not match a .desktop file name such
		// as "zeitly", or GNOME silently drops the notification.
		"agent.notify.app":            "Screen time (zeitly)",
		"agent.notify.request_button": "Ask for more time",

		// Messages from the parents (messages spec).
		"agent.message.title":         "Message from %s",
		"agent.message.title_parents": "Message from your parents",
		"agent.message.read":          "Read",
		"agent.window.messages.title": "Messages",
		"agent.window.messages.from":  "From %s at %s",

		// Warnings before the lock (10/5/1 minutes left).
		"agent.warn.title": "%s of screen time left",
		"agent.warn.body":  "After that, your session will be locked.",
		// Time windows: the window ends before the budget. Args: clock time,
		// spelled-out minutes.
		"agent.warn.window.title": "Screen time ends at %s (%s left)",

		// Network loss.
		"agent.net.title":     "No network connection",
		"agent.net.countdown": "Locking in %s.",

		// Lock notices.
		"agent.lock.budget.title": "Screen time is up for today",
		"agent.lock.budget.body":  "Back at %s.",
		// Locked outside the time windows. %s is a When phrase
		// ("at 14:00", "tomorrow at 07:00", "on Monday at 07:00").
		"agent.lock.window.title": "Screen time is over for now",
		"agent.lock.window.body":  "Back %s.",
		"agent.lock.window.none":  "No screen time right now.",

		// When phrases for the next window start (see Lang.When).
		"agent.when.today":        "at %s",
		"agent.when.tomorrow":     "tomorrow at %s",
		"agent.when.weekday":      "on %s at %s",
		"agent.weekday.0":         "Sunday",
		"agent.weekday.1":         "Monday",
		"agent.weekday.2":         "Tuesday",
		"agent.weekday.3":         "Wednesday",
		"agent.weekday.4":         "Thursday",
		"agent.weekday.5":         "Friday",
		"agent.weekday.6":         "Saturday",
		"agent.lock.manual.title": "Locked",
		"agent.lock.manual.body":  "Locked by your parents.",
		"agent.lock.network.body": "Your session has been locked.",
		"agent.lock.can_request":  "You can still ask for more time.",

		// Shown once when a session starts.
		"agent.login.remaining": "%s of screen time left today",

		// The "more time" flow.
		"agent.request.approved.one":   "+%d minute approved",
		"agent.request.approved.other": "+%d minutes approved",
		"agent.request.denied":         "Request denied",
		"agent.request.sent.title":     "Request sent",
		"agent.request.sent.body":      "Your request for %d minutes is on its way. You'll hear back soon.",
		"agent.request.failed.title":   "Request not sent",

		// Request dialog (zenity).
		"agent.dialog.title":   "Ask for more time",
		"agent.dialog.text":    "How much extra time would you like?",
		"agent.dialog.minutes": "Minutes",
		"agent.dialog.reason":  "Reason (optional)",

		// Status dialog of the zeitly launcher.
		"agent.status.not_managed":          "This account is not managed by zeitly.",
		"agent.status.locked_manual":        "Locked by your parents.",
		"agent.status.locked_window":        "Screen time is over for now. Back %s.",
		"agent.status.offline":              "No network connection.",
		"agent.status.unlimited":            "No time limit today.",
		"agent.status.remaining.one":        "%d minute of screen time left today.",
		"agent.status.remaining.other":      "%d minutes of screen time left today.",
		"agent.status.remaining_open.one":   "%d minute of screen time left today. Your request is on its way.",
		"agent.status.remaining_open.other": "%d minutes of screen time left today. Your request is on its way.",
		"agent.status.ask":                  "Ask for more time",
		"agent.status.close":                "Close",
		"agent.status.unreachable":          "zeitly can't be reached right now.",

		// Why a request could not be sent.
		"agent.reqerr.limit_one":    "You've already sent a request today.",
		"agent.reqerr.limit":        "You've already sent %s requests today.",
		"agent.reqerr.pause_one":    "Please wait one more minute before asking again.",
		"agent.reqerr.pause":        "Please wait %s more minutes before asking again.",
		"agent.reqerr.disabled":     "No more requests are possible today.",
		"agent.reqerr.offline":      "You can't ask for time without a network connection.",
		"agent.reqerr.locked":       "You can't ask for time while you're locked.",
		"agent.reqerr.already_open": "You already have an open request.",
		"agent.reqerr.not_managed":  "This account is not managed by zeitly.",
		"agent.reqerr.other":        "The request didn't work: %s",

		// Status indicator in the top bar.
		"agent.indicator.title":           "Screen time",
		"agent.indicator.request":         "Ask for more time …",
		"agent.indicator.unreachable":     "zeitly can't be reached right now",
		"agent.indicator.locked":          "locked",
		"agent.indicator.locked_info":     "Locked by your parents",
		"agent.indicator.window_info":     "Screen time is over, back %s",
		"agent.indicator.offline":         "offline",
		"agent.indicator.offline_info":    "No network connection",
		"agent.indicator.unlimited":       "No time limit today",
		"agent.indicator.remaining":       "%s of screen time left today",
		"agent.indicator.request_open":    "Request on its way",
		"agent.indicator.request_offline": "Requests not possible right now",
		"agent.indicator.open":            "Open screen time",

		// Login denials (shown by GDM, login and SSH).
		"agent.pam.budget":      "No screen time left for today. Back at %s.",
		"agent.pam.window":      "Screen time is over for now. Back %s.",
		"agent.pam.window_none": "No screen time right now.",
		"agent.pam.manual":      "Locked by your parents.",
		"agent.pam.network":     "No network connection. You can sign in again once the network is back.",
		"agent.pam.generic":     "Sign-in blocked by zeitly.",

		// Status launcher zeitly.desktop.
		"agent.desktop.name":    "zeitly",
		"agent.desktop.comment": "Show screen time and ask for more time",
	})
}

// Status window (status-window spec). Formatted by the window script, which
// knows %s, %d and %%.
func init() {
	register(EN, map[string]string{
		"agent.window.left":               "left today",
		"agent.window.reset":              "back to %s at %s",
		"agent.window.until":              "screen time until %s",
		"agent.window.locked_window.body": "Back %s. You can still ask for more time, otherwise the session ends in %d min.",
		"agent.window.used":               "%d of %d minutes used",
		"agent.window.request.title":      "Ask for more time",
		"agent.window.request.amount":     "How much?",
		"agent.window.request.reason":     "Reason (optional)",
		"agent.window.request.send":       "Send request",
		"agent.window.pending.title":      "Request for %d minutes on its way",
		"agent.window.pending.body":       "You'll hear back shortly. Sent at %s.",
		"agent.window.apps.title":         "Used today",
		"agent.window.apps.none":          "Nothing used yet today.",
		"agent.window.locked.body":        "Back at %s. You can still ask for more time, otherwise the session ends in %d min.",
		"agent.window.offline":            "zeitly can't be reached right now. Ask your parents directly.",
		"agent.window.ok":                 "OK",
	})
}
