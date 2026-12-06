# zeitly – Status window instead of zenity

Date: 2026-12-06 · Status: implemented (67d9dde), acceptance round 3 in `docs/acceptance.md` · Extends
[more-time-and-status-indicator](2026-12-01-more-time-and-status-indicator.md)

UI copy is quoted in German, the language of the mockup; the English texts follow the
existing catalog in `internal/i18n`.

## 1. What this is about

All four steps of the more-time spec are on main: warnings replace each other, request
limits, fast feedback and the status indicator in the top bar. What still feels
improvised is everything the child clicks through after that: the status launcher and the
request use three zenity dialogs in a row (question → form with a combo box → info box).
The child never sees how much of today is used, what the time went to, or why a request
is not possible until after a failed attempt.

This spec replaces those zenity dialogs with **one native status window** (GTK 4 +
libadwaita) and adds one line and one menu item to the top bar menu.

## 2. Mockup

![Status window in five states and the top bar menu](../mockups/more-time/overview.png)

Rendered with GTK 4.24 and libadwaita 1.10 in elijah's session on elios
(`docs/mockups/more-time/mockup.py`, real widgets, sample data). From left to right:

1. **Ask**: remaining time, today's budget as a bar, request with 15/30/60 and an optional
   reason, today's apps.
2. **Pending**: spinner with "Anfrage über 30 Minuten ist unterwegs", time sent, optional
   no withdraw button (decision 8.2; the mockup still shows one).
3. **Approved**: banner "+30 Minuten genehmigt", remaining time and bar updated.
4. **Blocked**: the reason is shown *before* asking ("Bitte warte noch 8 Minuten …"),
   controls disabled.
5. **Locked (grace phase)**: "Bildschirmzeit für heute aufgebraucht", the request stays
   possible for the 2 (with an open request 5) minutes until the session ends.

Bottom: the top bar menu (approximation, GNOME draws the real one): remaining time, the
next reset as a second line, "Mehr Zeit anfragen …" and new "Bildschirmzeit öffnen".

Further states without their own image: manual lock ("Von deinen Eltern gesperrt", no
request section), offline ("zeitly ist gerade nicht erreichbar. Frag deine Eltern
direkt."), no network (countdown to the lock), unlimited (no bar, no request), not managed.

## 3. Behaviour

- **One window, one instance.** Opened from the top bar menu, the notification button
  "Mehr Zeit anfragen", and the "zeitly" launcher. If it is already open it comes to the
  front. From "Mehr Zeit anfragen" it opens with the focus on the request section.
- **Live.** While open, it asks the agent every 5 seconds over the existing socket. A
  decision therefore shows up in the open window within the same ≤ 10 s as the
  notification (K4); the notification is still sent.
- **The window never decides anything.** The agent and the server check as today; the
  window only shows their answer. A request that fails anyway shows the sentence from
  `RequestErrorText` inline instead of an error box.
- **Closing does nothing.** No background process; the indicator stays the always-visible
  part.

## 4. Technology

The agent is a static Go binary (`CGO_ENABLED=0`) and should stay one. Options for the
window:

| Option | Pro | Con |
|---|---|---|
| **A. GJS script** (`/usr/lib/zeitly/status-window.js`, embedded in the agent binary and written by the desired state) | GJS is a dependency of gnome-shell, so it is there wherever the indicator works; GTK 4 and libadwaita are too. Agent stays static. Can talk to the socket with `Gio.SocketClient`. | Second language (JavaScript) in the repo, needs its own small tests. |
| B. gotk4 (Go bindings, cgo) | All Go. | cgo and dynamic linking against GTK for the whole agent, or a second binary; much longer builds; breaks the simple self-update. |
| C. Python + PyGObject | Quick to write (the mockup is Python). | `python-gobject` is not guaranteed to be installed; one more package in the desired state. |

**Recommendation: A.** If GJS or libadwaita is missing (non-GNOME desktop), the agent falls
back to the zenity dialogs of today, so nothing is lost.

## 5. What the agent has to deliver additionally

`status` on the socket gets more fields (all optional, older windows ignore them):

| Field | Purpose |
|---|---|
| `used_min`, `budget_min` | bar "95 von 120 Minuten genutzt" (budget including today's grants) |
| `reset_at`, `next_budget_min` | "ab 04:00 wieder 2 h" |
| `apps` (name, icon, minutes, top 5) | "Heute genutzt" (decision 8.1) |
| `request` (minutes, sent_at) | pending state |
| `blocked_reason` (code as from the server) | blocked state before the first click |
| `choices` | the minute buttons (today fixed 15/30/60) |
| `grace_until` | locked state: when the session ends |
| `decision`, `decision_minutes`, `decision_at` | banner "+30 Minuten genehmigt" / "Anfrage abgelehnt" |

Most of it the agent already has from the rules. New in the rules from the server
(`protocol.AccountRules`): the blocked reason (before, it only came as the answer to a failed
request), the open request's minutes and time, and the person's top 5 apps today across all
devices (the agent only knows its own, unsent minutes). The last decision (`decision`,
`decision_minutes`, `decision_at`) the agent remembers in memory, so an open window can show
the banner.

## 6. Top bar menu

- Second, dimmed line under the remaining time: "ab 04:00 wieder 2 h".
- New item "Bildschirmzeit öffnen" (opens the window).
- "Mehr Zeit anfragen …" opens the window at the request instead of the zenity form.

## 7. Implementation steps

1. Agent: extra status fields, unit-tested with the existing socket tests.
2. GJS window with the states from section 2, embedded and installed as part of the
   desired state (`status-window.js`, launcher points to it), zenity as fallback.
3. Indicator menu: second line, "Bildschirmzeit öffnen", request opens the window.
4. Acceptance on elios in elijah's session: every state from section 2 reached for real,
   decision via web UI and ntfy shows up in the open window.

## 8. Decisions (the maintainer, 2026-12-06)

| # | Question | Decision |
|---|---|---|
| 1 | Show today's apps to the child? | **Yes**, top 5 |
| 2 | Withdraw an open request? | **Not for now** |
| 3 | Light/dark | follows the system, no own theme |
