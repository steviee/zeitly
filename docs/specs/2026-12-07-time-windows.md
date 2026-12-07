# zeitly – Time windows

Date: 2026-12-07 · Status: built; a simple UI is in the template UI until the parent app replaces it · Roadmap item "Time windows" in the README

UI copy is quoted in German; the English texts go into the catalog in `internal/i18n`
like all others.

## 1. What this is about

Today a person has a daily budget, a manual lock and the network rule. Parents also want
to say *when* screen time is allowed: "not before school", "not after 20:00", "a break
for dinner". This spec adds **time windows per weekday**. Outside a window the account is
locked exactly like when the budget is used up: warnings before, lock, terminate after
the grace period, logins refused.

## 2. Decisions (Stephan, 2026-12-07)

| # | Question | Decision |
|---|---|---|
| D1 | Does +15/+30 after the window end extend the window? | **Yes.** |
| D2 | Can the child ask for more time outside a window? | **Yes**, same request flow and ntfy as today. |
| D3 | Windows across midnight? | **No.** A window lies inside one calendar day (00:00–24:00). Several windows per day are allowed, e.g. to force breaks. |
| D4 | Weekdays or school day/weekend? | **Each weekday on its own.** When saving, "für alle Wochentage" applies the edited day to all seven. A day can take over the windows of another day. No other presets. |
| D5 | Copy between persons | The **whole schedule** (all seven days) can be copied from one person to another. |
| D6 | Days without windows | **Allowed all day.** No switch to forbid a whole day. |
| D7 | Warning before a window end | **Own text with the time**, at the same points as the budget warnings (10/5/1 min): „Nutzungszeit endet um 20:00 (noch 10 Minuten)". If the budget runs out first, the existing budget warning. |

## 3. Behaviour

- A weekday **without windows is unrestricted** (all day allowed, D6). A person without
  any windows behaves exactly as today.
- A window is `[from, to)` in local time, minute precision, `00:00 ≤ from < to ≤ 24:00`.
  Windows of one day must not overlap; touching (`14:00–16:00`, `16:00–18:00`) is
  allowed and works as one window.
- Windows use the **calendar day** of the PC's local time, independent of the person's
  daily reset (04:00 by default). Budget and windows are separate limits; whichever ends
  first wins.
- Outside a window: verdict `LockedWindow`. Precedence: manual lock > **window** >
  network > budget.
- Remaining time = min(remaining budget, minutes until the current window ends). That
  makes the 10/5/1-minute warnings, the countdown in the top bar and the status window
  work before a window end without extra code. The warning names what ends (D7): if the
  window ends before the budget, „Nutzungszeit endet um 20:00 (noch 10 Minuten)"
  (`agent.warn.window.title`), otherwise the existing „Noch 10 Minuten Bildschirmzeit". With an unlimited budget and windows
  today, the remaining time is the time until the window end (no longer "unlimited").
- Lock text and PAM message name the next window start: „Nutzungszeit vorbei. Wieder ab
  14:00." (same day) or „… Wieder ab morgen 07:00." / „… Wieder ab Montag 07:00."
  (later day, at most 7 days ahead, else without a time).
- After a window lock the session is terminated after 2 minutes, 5 with an open request
  (same as the budget lock). Unlocking during the grace period is locked again (the
  relock from 494f8de applies to every lock reason).
- Forced breaks fall out of this: `13:00–15:00` and `15:30–20:00` lock at 15:00 and
  allow logins again at 15:30. Warnings re-arm when the lock lifts (as today after a
  grant), so the second window warns again.

### Grants and the window (D1, D2)

- A grant (+15/+30/+60 in the web UI, an approved request via web UI or ntfy) still adds
  budget minutes as today.
- If, at the moment of the grant, the account is **outside a window, or its window ends
  in less than the granted minutes**, the grant also opens the window until
  `now + minutes`. Example: window ends 20:00, at 19:55 the parent grants +30 → usable
  until 20:25. At 15:00 inside a window until 20:00, +30 only adds budget.
- Several extensions: the latest end wins. An extension never shortens anything.
- Requests (D2): the request API keeps refusing only during a manual lock. During a
  window lock the child can ask; `RequestAllowed` in the agent allows `LockedWindow`.
- Manual unlock in the web UI clears a manual lock only; it does not open a window. (A
  parent who wants "now, for 1 hour" grants +60.)

## 4. Data model (server)

Migration `004_time_windows.sql`:

```sql
CREATE TABLE time_window (
    person_id INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
    weekday   INTEGER NOT NULL CHECK (weekday BETWEEN 0 AND 6), -- 0 = Sunday (time.Weekday)
    from_min  INTEGER NOT NULL CHECK (from_min BETWEEN 0 AND 1439),
    to_min    INTEGER NOT NULL CHECK (to_min BETWEEN 1 AND 1440),
    CHECK (from_min < to_min),
    PRIMARY KEY (person_id, weekday, from_min)
);
ALTER TABLE "grant" ADD COLUMN window_until INTEGER; -- Unix seconds, NULL = no window extension
```

The extension lives on the grant row, so both grant paths (`Store.AddGrant` and
`Store.DecideRequest`) set it in the same transaction. Store API:

- `Windows(personID) ([]Window, error)`, `SetWindows(personID, weekday, []Window) error`
  (replaces one day, validates overlap), `SetAllWindows(personID, [7][]Window)` (for
  "alle Wochentage" and copying), `CopySchedule(from, to int64) error`.
- `WindowUntil(personID, now) (time.Time, error)`: the latest `window_until` > now.
- `AddGrant` and `DecideRequest` get the window extension computed by the caller
  (`budget.GrantOpensWindow`, see 6), so the store stays free of time rules.

## 5. Protocol

`protocol.AccountRules` gets two fields:

```go
Windows        []Window `json:"windows,omitempty"`          // the whole week
WindowExtUntil int64    `json:"window_ext_until,omitempty"` // Unix seconds, 0 = none

type Window struct {
    Weekday int `json:"weekday"` // 0 = Sunday
    From    int `json:"from"`    // minutes after midnight
    To      int `json:"to"`      // up to 1440
}
```

The agent gets the whole week, so windows and day changes work offline and across
midnight without a sync. Older agents ignore the fields (no windows enforced until they
update; agents update within a minute of a server deploy). Older servers send none (no
windows).

## 6. budget (pure)

New file `internal/budget/window.go`:

```go
// WindowState is the state of the time windows at now.
type WindowState struct {
    Restricted bool      // today has windows (or an extension is active)
    Open       bool      // inside a window or an extension
    End        time.Time // end of the current window/extension (Open only)
    Next       time.Time // next start (not Open); zero if none within 7 days
}
func Windows(now time.Time, ws []protocol.Window, extUntil int64) WindowState
func GrantOpensWindow(now time.Time, ws []protocol.Window, extUntil int64, minutes int) (until time.Time, ok bool)
func ValidateDay(ws []protocol.Window) error // sorted, inside 0..1440, no overlap
```

- `End` merges touching windows and an extension that overlaps or touches the window.
- `Evaluate(now, r, local, netExpired)`: after the manual lock, check
  `Windows(...)`; `Restricted && !Open` → `LockedWindow`. The early "unlimited →
  Allowed" return moves below this check.
- `Remaining` gets `now`: `Remaining(now, r, local) (min int, unlimited bool)`. If
  `Restricted && Open`, `min = min(budgetLeft, ceil(End-now))` and `unlimited = false`.
  Callers: `internal/agent/loop/loop.go` (2×), `internal/agent/state/state.go`,
  `internal/server/web/pages.go`.
- New `Verdict` value `LockedWindow` with `String() == "locked_window"`. It is appended
  at the end of the enum, so stored and reported values keep their numbers.
- DST: windows are wall-clock minutes; `time.Date` normalises the skipped/repeated hour.
  Tests cover both switch days.

## 7. Agent

- `enforce.Input` gets `NextAllowed time.Time` and `WindowEnd time.Time` (zero when the
  budget ends first), used for the warning text (D7); `lockText` and `state.PamMessage` get a
  `LockedWindow` case with the texts from 3 (`agent.lock.window.title/body`,
  `agent.pam.window`, plus `…_tomorrow` / `…_weekday` variants).
- `terminateAfter`: the 5-minute variant also applies to `LockedWindow` with an open
  request.
- `requestAllowed` (loop): allowed for `LockedWindow`.
- Status window and top bar: the reset line shows „Nutzungszeit bis 20:00" while a window
  limits the day, and „Wieder ab 14:00" while locked by a window
  (`indicator.ViewFor`, `statusdialog`).
- Push (8b20d88) delivers schedule changes and window-opening grants within a second.

## 8. Web UI

> The UI for time windows is built in the new parent app, see
> [pwa-and-web-push](2026-12-07-pwa-and-web-push.md) section 9. The Go template UI gets
> no windows UI. What follows describes the screens; the PWA spec gives the layout.

### 8.1 Person page – new card „Zeitfenster"

Between „Heute" and „Letzte 7 Tage". A row per weekday, Monday first:

```
Montag     07:00–08:00  14:00–20:00                       [Bearbeiten]
Dienstag   ganztägig                                       [Bearbeiten]
…
[Zeitplan von … kopieren ▾]  [Kopieren]
```

- „Heute" shows the current state: „Im Zeitfenster bis 20:00" / „Gesperrt bis 14:00
  (Zeitfenster)".
- **Bearbeiten** opens `/persons/{id}/windows/{weekday}`: a list of from/to pairs
  (`<input type="time">`, no JavaScript needed), „+ Fenster" adds an empty row (server
  side: the form has three empty rows; empty rows are ignored), a remove checkbox per
  row, and:
  - „Fenster von [Wochentag ▾] übernehmen" (D4): fills the form from another day
    (a GET parameter `from=<weekday>`, nothing is saved until „Speichern").
  - Checkbox „Für alle Wochentage speichern" (D4).
  - „Ganztägig erlauben" removes all windows of that day.
- Validation errors (overlap, from ≥ to) re-render the form with the message; nothing is
  saved partially.

### 8.2 Copy a schedule (D5)

On the person page: „Zeitplan von [Person ▾] kopieren" replaces this person's whole
schedule with the other person's (confirmation via `data-confirm`, like delete). The
select lists the other persons; persons without windows show „(ganztägig)".

### 8.3 Overview

The person row gets the window state as a second line when restricted today
(„bis 20:00" / „ab 14:00").

### 8.4 Grant feedback

When a grant opens a window, the event and the ntfy confirmation say so: „+30 Minuten,
Zeitfenster bis 20:25 verlängert".

### 8.5 In the parent app

The PWA spec (section 8.3) changes two details for the app: days are picked as chips
with the shortcuts „Mo–Fr" and „Sa–So", and midnight is a switch „bis Mitternacht".

## 9. Edge cases

- **Clock:** the agent uses its local clock; the existing clock-skew event (> 5 min
  against the server) shows tampering. Children have no admin rights (switch „Keine
  Adminrechte").
- **Agent offline:** windows keep working; an extension granted while offline arrives
  with the next sync.
- **Schedule changed while the child is outside a window:** the push syncs, `Evaluate`
  returns Allowed, the lock lifts like after a grant.
- **Window starts while nobody is logged in:** nothing to do; PAM allows logins again.
- **Several accounts / PCs of one person:** windows belong to the person; every PC
  evaluates them on its own clock.
- **Reset at 04:00 vs. windows:** independent. A window `00:00–01:00` on Saturday is
  Saturday's, even though the zeitly day still is Friday's for the budget.

## 10. Tests

- `budget`: `Windows` (before/inside/between/after, touching windows, extension
  overlapping and outside, next start tomorrow and in 3 days, none within 7 days, DST
  both directions), `GrantOpensWindow` (outside, inside close to end, inside far from
  end, existing longer extension), `ValidateDay`, `Evaluate` precedence with windows,
  `Remaining` capped by window end and with unlimited budget.
- `enforce`: window warning text vs. budget warning text, window lock text, warnings re-armed for the second window, terminate 5 min
  with an open request.
- `agent/loop`: PAM refuses outside a window with the next start; request allowed during
  a window lock; window ends between two ticks → lock at the next tick (and right away on
  push).
- `server/store`: migration, `SetWindows` validation, `CopySchedule`, `window_until` on
  both grant paths.
- `server/api`: rules carry windows and extension; grant at 19:55 opens until 20:25.
- `server/web`: edit form, „für alle Wochentage", take over from another day, copy
  schedule, overlap error.

## 11. Order of work

1. `budget` + `protocol` (pure, fully tested).
2. Store migration and API rules.
3. Agent: enforce texts, PAM, request rule, status window/indicator lines.
4. UI: in the parent app (PWA spec, phase 3).
5. Deploy to the VPS, test on elios: window end with warnings, forced break, login
   outside a window, +30 after window end, offline across midnight.

Estimate: 1½–2 days including tests and the elios round.

## 12. Open points

None. O1 and O2 were decided as D6 and D7 on 2026-12-07.
