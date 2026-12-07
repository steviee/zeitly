# zeitly – Parent app as a PWA, Web Push instead of ntfy

Date: 2026-12-07 · Status: in progress (phases 0–3a and 5 built) · Planned together with
[time windows](2026-12-07-time-windows.md) · Replaces the ntfy part of
[more-time-and-status-indicator](2026-12-01-more-time-and-status-indicator.md)

UI copy is quoted in German; English texts go into the catalogs (see 7).

## 1. What this is about

The parent web UI is server-rendered Go templates, built for a desktop browser in the
home network. Parents actually act from their phones: a request comes in, they want to
grant +30 in two taps, or lock now. Today that runs through ntfy, a second app with its
own topic and server.

This spec turns the parent UI into an **installable, mobile-first web app (PWA)** on a
small public REST API, adds **sign-in fit for the internet** (passkeys, hardened
sessions), and delivers requests and alerts as **Web Push** to that app. **ntfy is
removed completely.**

Out of scope: the child side (top bar indicator, status window on the PC) stays as it is.

## 2. Architecture

```
  phone / laptop (PWA)                     home network / tailnet
  ─────────────────────        ┌──────────────────────────────────────────────┐
   https://zeitly.deltacity.org │ reverse proxy :443 (TLS, Stephan's)          │
          │  UI + /api/v1       │      │                                       │
          └────────────────────▶│      ▼                                       │
   ◀── Web Push (Apple/Google/  │ zeitly-server :8080  PWA files, /api/v1, SSE │
       Mozilla push services) ──│   │   :8443 agent API (TLS, pinned) ◀── PCs  │
                                │   └─ SQLite                                  │
                                └──────────────────────────────────────────────┘
```

- **Public:** only port 8080 through the proxy: the PWA's files, `/api/v1/*` and the
  live event stream. Nothing else.
- **Internal only:** the agent API `:8443` stays reachable for the PCs in the LAN or
  tailnet, never through the proxy. Agents keep their pinned certificate and the push
  long poll (8b20d88).
- **Outbound:** the server sends Web Push to the browser vendors' push services (HTTPS
  to `*.push.apple.com`, `fcm.googleapis.com`, `updates.push.services.mozilla.com`).
  That needs outbound internet from the VPS, nothing inbound.
- This fits the current setup: the phone only talks to `zeitly.deltacity.org`; all
  nodes talk to each other directly in the LAN (later Tailscale, see README roadmap).
  Running zeitly itself in the tailnet (`tsnet`) stays a later option; it would replace
  the proxy, not this design.

### 2.1 What the server must do differently once it is public

Today's UI was built for the LAN. Before or with the PWA (phase 0, see 10):

- **Login throttling:** per IP and per account, exponential back-off after 5 failures,
  lock for 15 minutes after 20. argon2id with 64 MiB per attempt is also a memory DoS
  vector without it; at most 2 password checks run at a time.
- **Client IP behind the proxy:** `ZEITLY_TRUSTED_PROXY=<proxy IP>`; only then is
  `X-Forwarded-For` used (for throttling and the session list).
- **Cookies:** `__Host-zeitly_session`, `Secure`, `HttpOnly`, `SameSite=Lax`, `Path=/`.
  `Secure` needs HTTPS, so plain-HTTP LAN access to the UI ends; the LAN uses the
  public name too (or the proxy also listens internally).
- **CSRF:** the API accepts state-changing requests only with
  `Content-Type: application/json` and a matching `Origin` (same origin). No form
  posts any more, so no CSRF tokens needed.
- **Headers:** strict CSP (`default-src 'self'`, no inline script), HSTS, frame-ancestors
  none, `Referrer-Policy: same-origin`, as today plus HSTS.
- **Sessions visible and revocable:** "Angemeldete Geräte" in settings, with "Abmelden"
  per device; sessions expire after 30 days unused (rolling), 180 days at most.

## 3. Framework: SvelteKit (Svelte 5), static build, embedded in the Go binary

**Recommendation: Svelte 5 with SvelteKit, `adapter-static` in SPA mode.** Vue 3 would
also work well; Svelte wins here because:

- The app is small (about 8 screens). Svelte compiles to the smallest bundles of the
  mainstream frameworks and needs the least code per screen; that matters for a phone
  app that should open instantly from the home screen.
- SvelteKit brings routing, a first-class **service worker** hook (`src/service-worker`,
  with the list of built files for precaching) and a static build without a Node
  server. Vue would need Vue Router + a PWA plugin on top.
- Runes (`$state`, `$derived`) keep state simple without a store library.

Build and delivery:

- `web/` in the repo holds the SvelteKit app. `npm run build` outputs static files,
  which the Go server embeds (`//go:embed`) and serves with an SPA fallback. **The
  production image stays one static Go binary**; Node is only a build stage in the
  Dockerfile.
- No UI component kit; a small own set of components and CSS custom properties (the
  current look: wordmark `zeitly_`, teal `#52D6BA`). This keeps the bundle small and
  avoids licence questions.
- Versions are pinned to the current stable releases at build time (Svelte 5.x,
  SvelteKit, Vite). Release notes were inconsistent in my search for "SvelteKit 3"; I
  check the official changelog before starting and record the versions here.
- Licence: the app is part of zeitly, **AGPL-3.0** like everything else. Only
  dependencies under MIT, BSD, ISC or Apache-2.0.

## 4. Sign-in

- **Passkeys first** (WebAuthn, Go library `go-webauthn/webauthn`): after the next
  password login, the setup card (8.1) offers „Passkey anlegen" (Face ID,
  fingerprint, Windows Hello). Then sign-in is one tap. Supported in Safari since iOS 16
  and in all current browsers; needs HTTPS with a real certificate, which the proxy provides.
- **Password stays** as fallback and for the first setup (argon2id as today), with the
  throttling from 2.1. Several passkeys per parent; list and delete them in settings.
- RP ID is the public host name (`zeitly.deltacity.org`), taken from `ZEITLY_PUBLIC_URL`.
  Changing the host name invalidates passkeys; the settings page says so.
- **Setup** (first parent) as today, but only from the LAN or with a setup code printed
  in the server log, so nobody on the internet can claim a fresh installation.
- Additional parents: invite link with a one-time code (24 h) instead of typing a
  password for them.
- The PWA keeps the session cookie; no tokens in `localStorage`.

## 5. REST API `/api/v1`

JSON, same origin, session cookie. Small and resource-shaped; every screen needs one
GET. Documented as OpenAPI 3.1 in `docs/api/openapi.yaml`, tested in Go.

| Method and path | Purpose |
|---|---|
| `GET /api/v1/me` | parent, language, server language, push state |
| `GET /api/v1/overview` | persons with today's state, open requests, device problems |
| `GET/PATCH/DELETE /api/v1/persons/{id}`, `POST /api/v1/persons` | person and rules |
| `POST /api/v1/persons/{id}/grant` `{minutes}` | +15/+30/+60 (opens a time window, see windows spec) |
| `POST /api/v1/persons/{id}/lock` `{until?}`, `POST …/unlock` | manual lock |
| `GET/PUT /api/v1/persons/{id}/schedule` | time windows, all 7 days (windows spec) |
| `POST /api/v1/persons/{id}/schedule/copy` `{from}` | copy a schedule from another person |
| `GET /api/v1/persons/{id}/usage?days=7\|30` | history and apps |
| `GET /api/v1/requests`, `POST /api/v1/requests/{id}/decide` `{approve, minutes}` | requests |
| `GET/POST /api/v1/action/{token}` | a request from a notification, decided without a session (8.3) |
| `GET /api/v1/persons/{id}/timeline?day=` | the day's chronicle (8.3) |
| `DELETE /api/v1/persons/{id}/grants/{gid}` | undo a grant within two minutes (8) |
| `GET/PATCH/DELETE /api/v1/devices/{id}`, wizard endpoints | PCs (wizard as today, server-side SSH) |
| `GET/PATCH /api/v1/settings`, app rules, parents, invites | settings |
| `GET/DELETE /api/v1/sessions/{id}`, `/api/v1/passkeys/…` | sign-in management |
| `POST/DELETE /api/v1/push/subscriptions` | Web Push subscriptions |
| `GET /api/v1/events` | live updates (Server-Sent Events) |

**Live updates:** `GET /api/v1/events` is an SSE stream that sends `changed` whenever the
hub (8b20d88) fires or new usage minutes arrive. The open app refetches the current
screen. No polling, no WebSocket.

Every successful change still wakes the agents (hub), so a grant reaches the PC within a
second.

## 6. Web Push instead of ntfy

### 6.1 What gets pushed

| Event | Push | Default |
|---|---|---|
| Child asks for more time | „Elijah möchte 30 Minuten mehr" + reason | on |
| PC offline > 30 min while a child is logged in, or agent problem | „elios ist seit 30 Minuten offline" | on |
| Time used up / window ended | „Elijah: Bildschirmzeit für heute aufgebraucht" | off |
| Agent update failed, clock skew | as a device problem | on |

Per parent and per device (phone, laptop) in settings: on/off per row.

### 6.2 How

- Standard **Web Push** (RFC 8030, payload encryption RFC 8291, VAPID RFC 8292). The
  server creates its VAPID key pair on first start (in the data directory, like the
  SSH key). Go library: one of the maintained `webpush-go` forks (e.g. `ergochat`
  fork v2), or the ~200 lines of RFC 8291 ourselves; decided at implementation after
  checking maintenance.
- Payload in the **Declarative Web Push** format (title, body, `navigate` URL, actions),
  so Safari (iOS/iPadOS 18.4+, macOS Safari 18.5+) shows it even without the service
  worker running. Chrome, Firefox and Edge do not support it yet, so the service worker
  handles the same JSON in its `push` event (WebKit designed the format for exactly
  this fallback).
- **Actions:** on Android/desktop Chrome and Edge the notification carries „+15",
  „+30", „Nein". Each action calls `POST /api/v1/requests/{id}/decide` from the service
  worker with a one-time token from the payload (existing token table, 12 h), so it
  works even with an expired session. **iOS shows no notification action buttons for
  web apps**; tapping opens the app directly on that request with big buttons (one more
  tap).
- **iOS needs the app on the home screen** (since iOS 16.4; since iOS 26 "Add to Home
  Screen" opens as a web app by default). The app explains this once on iPhone with a
  short illustrated hint, and asks for notification permission **only after a tap on
  „Benachrichtigungen einschalten"** (Safari and Chrome require a user gesture; asking
  on load is bad practice).
- Subscriptions are stored per parent and per device with the device's language; dead
  ones (HTTP 404/410 from the push service) are deleted.
- Push texts are written in the subscription's language (see 7), not one server
  language.

### 6.3 Removing ntfy

- Delete `internal/server/notify/ntfy.go`, the ntfy settings, the `ZEITLY_PUBLIC_URL`
  use for ntfy buttons, and the `/a/` action pages; keep the one-time tokens (now for
  push actions). Migration deletes the `ntfy_*` settings rows.
- README, compose file and settings page lose all ntfy parts.
- A server that had ntfy configured shows a one-time hint after the update: „ntfy wird
  nicht mehr unterstützt. Schalte Benachrichtigungen in der App ein."

## 7. Languages

- **German for `de-*` (DACH: de-DE, de-AT, de-CH, also de-LI, de-LU), English for
  everything else**, chosen from `navigator.languages` on first start; switchable in
  settings, stored per parent.
- Catalogs as JSON in `web/src/lib/i18n/{de,en}.json`, one flat key space; a Go test
  checks both catalogs have the same keys (as `internal/i18n` does for the server).
- Server-side texts (push, lock texts on the PC) stay in `internal/i18n`.
- Dates and durations with `Intl.DateTimeFormat` / `Intl.RelativeTimeFormat` and the
  24-hour clock for German.
- Informal „du" towards the child (as now), neutral towards parents („Elijah möchte …",
  „Zeit gewähren").

## 8. App structure and UX

Every screen is made for phones first (Stephan, 2026-12-07): it works one-handed at
320 px width, tap targets are at least 44 px, yes/no settings are switches whose whole
row toggles, long forms keep their save button in reach, and nothing scrolls sideways.
Wide screens get the same screens with a side bar.

Guidelines followed: Apple Human Interface Guidelines and Material 3 for mobile layout,
WCAG 2.2 AA, web.dev PWA checklist. In practice:

- **Flat: two levels at most.** A bottom tab bar with four tabs, and person and device
  details as one scrolling page each:
  1. **Heute**: one card per child (see 8.3): one big number for the time left today,
     a line saying when and why the day ends, a day bar, and the actions „+15", „+30",
     „Sperren" directly on the card. Open requests on top, highlighted. A setup card
     (8.1) sits above the children until it is done or dismissed.
  2. **Anfragen**: open requests with „+15/+30/+60/Nein", below the last 14 days.
  3. **Geräte**: PCs with online state and problems; „PC hinzufügen" (wizard).
  4. **Einstellungen** in four groups: **Konto** (passkeys, signed-in devices,
     language), **Familie** (parents, invites), **Benachrichtigungen**, **Erweitert**
     (app rules, server, about/licence).
  Person page: Heute (with the day's chronicle, 8.3) → Zeitplan (windows) → Verlauf
  (7/30 days, apps) → Regeln.
- Badge on the „Anfragen" tab (and the app icon via the Badging API where supported).
- Touch targets at least 44×44 pt, thumb-reachable primary actions at the bottom, safe
  areas (`env(safe-area-inset-*)`), light and dark mode from the system,
  `prefers-reduced-motion` respected, visible focus, labels on every icon button.
- Destructive actions (delete person, uninstall agent) confirm in a sheet.
- **„Sperren" never fires on one tap.** It opens a small sheet whose big first button is
  „Jetzt sperren", with „30 Minuten" and „bis …" below: two taps, no typing. A lock
  reaches the PC within a second, so an undo would come too late for the child.
- **Grants** (+15/+30/+60) fire on one tap and show a „Rückgängig" toast for 10 seconds
  that pauses while focused (WCAG 2.2.1); undo is `DELETE /api/v1/persons/{id}/grants/{gid}`,
  accepted up to two minutes after the grant.
- Offline: the app shell opens offline from the cache and shows the last loaded state
  with a banner „Offline, Stand 14:32"; actions are disabled until online (no queued
  grants that arrive hours later).
- **Words:** the UI never says „Budget" or „Agent". The daily limit is „Zeit pro Tag",
  the agent is „zeitly auf dem PC". Every child state has a word and an icon, colour
  only on top (WCAG 1.4.1): „spielt gerade", „gesperrt", „Zeit aufgebraucht",
  „außerhalb der Zeitfenster, ab 14:00", „PC aus", „nicht am PC".
- Manifest: name „zeitly", `display: standalone`, theme colour teal, maskable icons.
  **Icons always use the full wordmark „zeitly_", never a lone „z"** (a standalone „Z"
  reads as a war-propaganda symbol). On the small home-screen icon the wordmark sits on
  two lines or uses a smaller size; no letter-only variant.
- The desktop browser gets the same app with a wider layout (tab bar becomes a side bar).

### 8.1 Setting up: one card, three steps

The first sign-in would otherwise stack three asks (passkey, install, notifications). One
card on „Heute" lists them as steps that tick off, in an order that puts first what
parents install the app for:

- iPhone/iPad in Safari: 1 „Zum Home-Bildschirm" (needed for notifications), 2
  „Benachrichtigungen einschalten" (only inside the installed app), 3 „Passkey anlegen".
- Everywhere else: 1 „Benachrichtigungen einschalten", 2 „App installieren" (where the
  browser offers it), 3 „Passkey anlegen".

The card can be dismissed; the same steps stay reachable in Einstellungen. The
passkey offer after a password login (section 4) is this card's step, not a separate
dialog.

### 8.2 Offering the install

Yes, the site offers itself for the home screen, but the way differs by platform (state
December 2026):

- **Android (Chrome, Edge, Samsung Internet) and desktop Chrome/Edge:** the app catches
  `beforeinstallprompt` and shows its own button „App installieren" (on „Heute" as a
  dismissible card, and in settings). Chrome is shipping the newer `navigator.install()`
  and is testing an `<install>` element; the app uses `navigator.install()` when present
  and falls back to the saved `beforeinstallprompt` event. After installing, the card
  disappears (`appinstalled`, `display-mode: standalone`).
- **iPhone/iPad (Safari):** there is no install prompt and no `beforeinstallprompt`;
  installing only works through Share → „Zum Home-Bildschirm". Since iOS 26 a site added
  that way always opens as a web app. The app therefore shows an **instruction card**
  with the two steps and the share icon, once after the first sign-in, and again from
  settings. Because **Web Push on iOS only works in the installed app**, the card says
  so: „Für Benachrichtigungen: zeitly zum Home-Bildschirm hinzufügen."
- Inside the installed app the card is never shown. „Benachrichtigungen einschalten"
  appears only there on iOS, everywhere on other platforms.
- Firefox for Android installs via its menu; the card shows the matching hint.

### 8.3 From the UX review (2026-12-07)

A review with a UX designer persona and a parent persona
([review](https://claude.ai/artifact/B9WnLbZNBpYaSYUpfKZkSe)) added these rules:

- **Answer from the notification in one step.** The notification opens
  `/r/<token>`: a sheet with the request and „+15/+30/+60/Nein" that works **without a
  session** through `GET/POST /api/v1/action/{token}` (the one-time token from the push
  payload). This covers the iPhone, whose web app notifications have no action
  buttons, and expired sessions. With a session the decision carries the parent's name,
  otherwise „per Benachrichtigung".
- **Who was quicker.** When the other parent decided first, the app says so: „Sandra
  hat schon 30 Minuten genehmigt" (409 with the decision), and the follow-up push
  closes the notification on every other device.
- **One number on the child's card.** The big number is the smaller of time left and
  time until the window ends (`ends_at`). Below it one line: „endet 16:30 durch das
  Zeitfenster" or „… durch die Zeit pro Tag" (`ends_by`). The bar shows the day as a
  timeline with that end as a mark, not a percentage of the daily time.
- **The day's chronicle.** The person page shows what happened today in plain words,
  newest first: „19:55 +30 Minuten von Papa, Zeitfenster bis 20:25 verlängert",
  „20:25 Bildschirm gesperrt: außerhalb der Zeitfenster (elios)", spans of use,
  requests with the child's words, who decided. `GET /api/v1/persons/{id}/timeline?day=`.
- **Schedule sheet:** the days to apply a window to are chips (Mo … So) with the
  shortcuts „Mo–Fr" and „Sa–So", instead of a checkbox „für alle Wochentage". „bis
  Mitternacht" is a switch, not „24:00".

Later, each in its own spec after phase 3:

- **„Heute anders"** for holidays and exceptions: one day follows another weekday's
  windows, or none, without editing the schedule.
- **Short answers to the child** when declining („Erst nach dem Essen", „Morgen
  wieder"), shown in the status window on the PC.

## 9. Interplay with time windows

The [time windows spec](2026-12-07-time-windows.md) keeps its model, protocol, budget
and agent parts unchanged. Its **web UI part (8) moves into the PWA**: the person page
gets the „Zeitplan" section with the weekday rows, the edit sheet for one day („Fenster
hinzufügen", „von Montag übernehmen", „für alle Wochentage speichern", „ganztägig
erlauben") and „Zeitplan von … kopieren". The old Go template UI gets no windows UI.

## 10. Order of work

| Phase | Content | Estimate |
|---|---|---|
| 0 | Hardening for the public UI: throttling, trusted proxy, secure cookies, HSTS, setup only from LAN/with code. Ships first, on its own, because the UI is already public. **Done:** PR 3, merged and deployed on 2026-12-07. | ½ day |
| 1 | Time windows: model, protocol, budget, agent (windows spec 4–7). **Done:** PR 4 (and the template UI for windows in PR 5). | 1 day |
| 2 | `/api/v1` with tests and OpenAPI, SSE events. **Built:** [`docs/api/openapi.yaml`](../api/openapi.yaml); the add-computer wizard lives under `/api/v1/wizard`. | 1½ days |
| 3 | PWA: shell, sign-in (password, passkeys), Heute, Anfragen, person page incl. Zeitplan, Geräte, Einstellungen, i18n. Split in two: **3a built** in [`web/`](../../web), first served at `/app/` beside the old UI: everything with password sign-in, installable (manifest, icons with the whole wordmark, offline shell). **3b next:** passkeys and invites for a second parent. | 3–4 days |
| 4 | Web Push, push settings, ntfy removed | 1–1½ days |
| 5 | Old template UI removed and the app moved from `/app/` to `/` (Stephan, 2026-12-07: the app is reached directly at `/`), README, screenshots, acceptance round on elios and two phones (iPhone home-screen app, Android Chrome). **Built**, ahead of 3b and 4: `/app/…` answers with a 301 to the same path at `/`; `/app/service-worker.js` serves a worker that unregisters itself and reloads its pages, so a copy installed at `/app/` lands on `/`. The manifest's `start_url` and `scope` are `/`; its `id` stays `/app/`, so browsers treat it as the same installed app. The acceptance round on phones is still open. | 1 day |

About 8–10 working days in total. Each phase ends deployed on the VPS and checked on
elios; each phase is its own PR.

## 11. Decisions

All decided by Stephan on 2026-12-07; no open points left.

- **P1 – old template UI:** removed in phase 5, once the PWA covers everything. There is
  one UI to maintain, and no read-only LAN copy is kept.
- **P2 – passkeys:** optional. They are offered after every password login until one
  exists or the parent says „Nicht mehr fragen". The password stays as a way to sign in.
- **P3 – who gets pushes:** every parent who turned them on, on every device where they
  turned them on. When one parent decides a request, a follow-up push closes the
  notification on the other devices.
- The windows spec has no open points left (D6 and D7 were decided on 2026-12-07).
