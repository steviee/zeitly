# zeitly – Asking for more time and seeing the remaining time

Date: 2026-12-01 · Status: decided (section 10) · Extends [zeitly-design](2026-12-01-zeitly-design.md) (spec 6.3, 6.5)

UI copy is quoted in English with the German original once in parentheses; the UI ships in
both languages (see the language note in the design spec). Story IDs keep their original
letters, which code comments refer to: **K** = child (German *Kind*), **E** = parents
(German *Eltern*). The decisions in section 10 are also numbered E1–E6; this document
always calls them "decision En".

## 1. What this is about

A child should be able to see at any time how much screen time is left today, and ask for
more time in good time without having to go looking for zeitly. Parents should be able to
decide requests quickly and conveniently, without requests becoming a constant nuisance.

Today (as of main, 84123f0) zeitly offers:

- Warnings at 10, 5 and 1 minute as a critical notification with an "Ask for more time"
  button (DE: „Mehr Zeit anfragen“), followed by a zenity dialog (15/30/60 minutes,
  reason).
- Once after login: "N minutes of screen time left today" (DE: „Heute noch N Minuten
  Bildschirmzeit“).
- The "zeitly" launcher in the app menu: shows the remaining time and offers a request.
- Parents decide in the web UI or via ntfy push with "+15 / +30 / No".
- At most one open request per person; requests expire after 12 hours.

What is missing: an **always-visible remaining time** (no tray icon), a way to ask **after
the lock**, protection against **request spam**, and **faster feedback**.

## 2. What we learned on testbox today

These points constrain the solution and were verified on CachyOS with GNOME 51 on Wayland
(acceptance round 2, `docs/acceptance.md`):

1. **Notifications disappear silently** if the sender name matches a .desktop file but the
   sender does not belong to that app. "zeitly" matched `zeitly.desktop` and was dropped.
   The sender is now called "Screen Time (zeitly)" (DE: „Bildschirmzeit (zeitly)“). Every
   new surface has to take this into account.
2. **Critical notifications stay up** until dismissed. Further ones queue behind them.
   Anyone who ignores the 10-minute warning only sees the 5-minute warning after
   dismissing it.
3. **The lock screen and GDM show no custom UI.** Only text via PAM, and only as an error
   message (`pam_nologin`). Buttons or input are not possible there.
4. **Unlocking goes through the PAM account phase**, but GNOME still lets the user back
   into the session. That is why zeitly ends the session 2 minutes after the lock.
5. **GNOME has no tray.** Without an extension there are no icons in the top bar. On
   testbox only dash-to-dock is installed; `gnome-shell-extension-appindicator`
   (version 66) is in `extra`.
6. Decisions reach the PC on the next sync, i.e. **up to 60 seconds** later. In testing
   this felt sluggish.

## 3. People and goals

**Child** (managed account, no admin): wants to know how much longer they may play, wants
to be able to finish a round, and does not want to be caught off guard.

**Parents** (web UI, ntfy on the phone): want to stay in control, decide quickly, and not
get the same question ten times in one evening.

**Goals**

- Remaining time is visible in the session without a click.
- Asking for more time takes at most two clicks, even shortly after the lock.
- Parents can limit the number of requests per person if they want to.
- Feedback arrives within a few seconds.

**Non-goals**

- Requests on the login screen or lock screen (technically not possible, see 2.3).
- A separate kids' app on the phone (possible later, see decision E4).
- Negotiating in the dialog ("20 instead of 30?"). Parents pick from fixed buttons.

## 4. User stories

### Child

| # | Story | Acceptance |
|---|---|---|
| K1 | As a child, I can always see at the top of the screen how much time I have left today. | Shows "1:25" or "25 min" in the top bar, updated every minute; with "no limit", no number, only an icon. |
| K2 | As a child, I get a warning at 10, 5 and 1 minute that I cannot miss. | The warning also appears over fullscreen; a new warning replaces the previous one instead of queuing behind it. |
| K3 | As a child, I can ask for more time straight from the warning or from the indicator at the top. | Click → choose 15/30/60 + optional reason → confirmation "Request sent". |
| K4 | As a child, I find out within a few seconds whether my parents said yes or no. | On a decision in the UI or via ntfy: message in the session within ≤ 10 s. |
| K5 | As a child, I can see when a request is not possible right now, and why. | Clear sentences: "Without a network …", "There is already an open request", "You have already made 3 requests today", "Please wait another 8 minutes", "Locked by your parents" (DE: „Ohne Netzwerk …“, „Es gibt schon eine offene Anfrage“, „Du hast heute schon 3 Anfragen gestellt“, „Bitte warte noch 8 Minuten“, „Von deinen Eltern gesperrt“). |
| K6 | As a child, I can still ask for more time in the first minutes after the lock. | The "Time's up" lock notification (DE: „Zeit abgelaufen“) also has "Ask for more time"; if the request is approved before the session is ended, the session stays. |
| K7 | As a child whose session was ended, I know what happens next. | On the login screen: "No screen time left today. Back at 04:00." (DE: „Keine Bildschirmzeit mehr für heute. Wieder ab 04:00.“) (exists). |

### Parents

| # | Story | Acceptance |
|---|---|---|
| E1 | As a parent, I get a request as a push and decide with one tap. | ntfy with "+15 / +30 / No" (DE: „Nein“) (exists). |
| E2 | As a parent, I can see in the request how much time the child has had today. | Push text: "Alex wants 30 more minutes. Used 2 h 10 min today, 40 min of it Minecraft." (DE: „Alex möchte 30 Minuten mehr. Heute 2 h 10 min genutzt, davon 40 min Minecraft.“) |
| E3 | As a parent, I can set per person how often they may ask. | Optional settings "Requests per day" and "Pause after denial", off by default (unlimited). |
| E4 | As a parent, I can switch off requests for today. | Button "No more requests today" (DE: „Heute keine Anfragen mehr“) in the overview and in the push after a denial. |
| E5 | As a parent, I can see that my child can see the remaining time. | The PC page shows "Status indicator: active / not installed / switched off". |

## 5. Where the remaining time is shown

| Option | How | Pro | Con |
|---|---|---|---|
| **A. AppIndicator** | The agent installs `gnome-shell-extension-appindicator` and enables it system-wide; a small process per session (`zeitly-agent indicator`, autostarted via `/etc/xdg/autostart`) shows an icon with the remaining time and an "Ask for more time" menu. | Proven extension, also works on KDE (StatusNotifierItem); our code stays Go. | Text next to the icon is limited with AppIndicator (label only, depending on version); a child can switch the extension off in "Extensions" unless it is locked. |
| **B. Own GNOME Shell extension** | `zeitly@zeitly` shows "1:25" directly in the bar, with a request menu; talks to the agent over the existing socket. | Nicest presentation, time directly visible, could also show warnings prominently itself. | May break with every GNOME release (every 6 months); JavaScript instead of Go; maintenance effort. |
| **C. Notifications only** | As today, plus warnings replace each other, plus confirmations. | No new code in the shell process. | Remaining time not always visible (K1 not met). |

**Recommendation: A**, with C as the foundation (notifications remain the main channel).
The extension is **enabled and locked** for managed accounts via dconf
(`/etc/dconf/db/local.d/` plus `locks`), so a child cannot switch it off. If the extension
is off anyway, everything keeps working, just without the indicator; the agent reports
this (E5). B remains an option for later in case A's label is not enough.

The indicator process is a part of the desired state like the others (spec 6.6): the
`gnome-shell-extension-appindicator` package, the dconf file and lock, and the autostart
file. "Remove" reverts all of it.

## 6. Flows

### 6.1 Normal

1. Remaining time runs down; the indicator at the top shows it.
2. At 10 min: critical notification "10 minutes left" (DE: „Noch 10 Minuten“) with "Ask
   for more time". At 5 and 1 min the new warning **replaces** the old one (same
   notification ID via `notify-send -r` or `replaces_id`), so nothing gets stuck in the
   queue (2.2).
3. Click → dialog → request to the server. Confirmation "Request for 30 minutes sent"
   (DE: „Anfrage über 30 Minuten ist unterwegs“). The indicator shows "Request pending"
   (DE: „Anfrage offen“).
4. Parents decide. The server wakes the agent (see 6.6), which shows "+30 minutes approved"
   (DE: „+30 Minuten genehmigt“) or "Request denied" (DE: „Anfrage abgelehnt“) within
   ≤ 10 s.

### 6.2 After the lock (grace phase)

- At 0 the session is locked; the "Time's up" notification also contains "Ask for more
  time". Because the lock screen covers it, the child sees it after unlocking (GNOME does
  let them back into the session, see 2.4).
- If the request is approved **before** the session is ended (2 minutes), the session stays.
- New: while a request is open, the time until the session is ended is extended to
  **5 minutes** (decision E2), so parents have time to respond. The session stays locked.

### 6.3 After the session is ended

- The login screen shows the reason (exists). A request is not possible from there. The
  child asks in person or some other way (decision E4).
- Parents can grant time at any point; login works again after the next sync.

### 6.4 Offline

- **Server gone, network up:** remaining time keeps running with the last known state
  (exists). Requests are not possible: "zeitly can't be reached right now. Ask your
  parents directly." (DE: „zeitly ist gerade nicht erreichbar. Frag deine Eltern
  direkt.“) The indicator shows a small offline sign.
- **Network gone:** countdown as before; the indicator shows "No network – lock in 12 min"
  (DE: „Kein Netz – Sperre in 12 min“). Requests are not possible. Without a network there
  are never any grants (spec 6.4).
- Requests are not buffered offline and sent later: a request from an hour ago is useless
  to parents and confusing to the child.

### 6.5 Manual lock

There are no requests during a manual lock (exists). The indicator shows "Locked until
20:00" or "Locked" (DE: „Gesperrt bis 20:00“ / „Gesperrt“).

### 6.6 Faster feedback

Today the agent picks up decisions on the per-minute sync. New: **while a request is open,
the agent syncs every 5 seconds** (only the lightweight part: rules and decisions, no
minutes), for at most 12 hours. This is simpler and more robust than a persistent
connection from the server to the agent and fits the pull model (spec 5).

## 7. Limits against spam

Children should be able to ask (decision E3): by default there is no limit apart from "one
open request at a time". Parents can enable limits per person. Enforced on the server; the
agent only displays the reason:

| Rule | Default | Configurable |
|---|---|---|
| Open requests at a time | 1 | no |
| Requests per day | unlimited | yes, optionally 1–20 |
| Pause after denial | none | yes, optionally in minutes |
| Pause after approval | 0 | no |
| Minutes per request | 15, 30 or 60 | choice configurable |
| Reason | optional, max. 200 characters | – |
| "No more requests today" | off | button for parents, applies until the day changes |
| Open request expires | after 12 h | – (token lifetime) |

Expired requests do not count against the daily limit; denied ones do.

## 8. Texts (selection)

- Warning: "10 minutes of screen time left" / "After that the session will be locked."
  (DE: „Noch 10 Minuten Bildschirmzeit“ / „Danach wird die Sitzung gesperrt.“)
- Locked: "Today's screen time is used up" / "You can still ask for more time."
  (DE: „Bildschirmzeit für heute aufgebraucht“ / „Du kannst noch mehr Zeit anfragen.“)
- Confirmed: "Request for 30 minutes sent. You'll hear back shortly."
  (DE: „Anfrage über 30 Minuten ist unterwegs. Du bekommst gleich Bescheid.“)
- Yes: "+30 minutes approved" · No: "Request denied"
- Limit: "You have already made 3 requests today."
  (DE: „Du hast heute schon 3 Anfragen gestellt.“)
- Pause: "Please wait another 8 minutes before asking again."
  (DE: „Bitte warte noch 8 Minuten, bevor du wieder fragst.“)
- Switched off: "No more requests are possible today."
  (DE: „Heute sind keine Anfragen mehr möglich.“)

Sender name of all notifications: "Screen Time (zeitly)" (see 2.1). The exact wording in
both languages lives in `internal/i18n`.

## 9. Implementation steps

1. **Warnings replace each other** (`replaces_id`), lock message with request button,
   5-minute grace while a request is open. Small, agent only.
2. **Spam limits** on the server (database, API responses with a reason, settings on the
   person page, "No more requests today"). Push text with today's usage (E2).
3. **Fast feedback** (5-second sync while a request is open).
4. **Status indicator** via AppIndicator as a desired-state part, including the dconf lock,
   reporting to the server (E5) and acceptance on testbox.

Each step is useful on its own and is verified on testbox.

## 10. Decisions (the maintainer, 2026-12-01)

| # | Question | Decision |
|---|---|---|
| E1 | Status indicator via AppIndicator (A) or an own shell extension (B)? | **AppIndicator** |
| E2 | Extend the time until the session is ended while a request is open (2 → 5 min)? | **Yes** |
| E3 | Default limits against spam? | **No.** Children should be able to ask; limits only as an option per person in the admin UI |
| E4 | Requests without a PC (web page on the phone)? | **No** |
| E5 | Install the `gnome-shell-extension-appindicator` package and enable it permanently for managed accounts? | **Yes** |
| E6 | Indicator for unmanaged accounts too? | **No** |
