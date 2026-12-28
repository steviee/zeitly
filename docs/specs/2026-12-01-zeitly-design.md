# zeitly – Design

Date: 2026-12-01 · Status: draft for approval

> **UI languages.** zeitly ships its user-facing texts in English and German. The language
> follows the locale: any German locale (`de`, `de_DE`, `de_AT`, `de_CH`, …) selects German,
> everything else selects English. On the PCs this is decided per account (the session's
> locale); in the web UI by the browser language, with a switcher to override it; push
> messages to parents use a server setting. All texts live in `internal/i18n`. Where this
> document quotes UI copy, it gives the English wording and, once, the German original in
> parentheses.

## 1. What this is about

zeitly is a screen-time manager for Linux PCs on a home network (initially CachyOS/Arch
with GNOME on Wayland). In a web UI, parents see how long and with what their children use
the PCs, set daily limits, step in with a lock, and approve requests for extra time. On
every PC an agent enforces the rules, even without a network connection.

**Why:** GNOME ships screen time (Wellbeing) and parental controls (malcontent). Both work
only locally on each PC, cannot be viewed or controlled remotely, and have no budget that
spans several PCs. The trigger was kid-pc: Ben plays for several hours a day, and the
parents want to see and limit that without walking up to the third floor every time.

## 2. Goals, non-goals, anti-goals

**Goals (MVP)**
- Show usage time per person: in total and per app/game (Steam, Flatpak, GNOME apps,
  Minecraft launchers, other launchers via rules).
- A daily limit per person that applies across all of that person's PCs.
- Parental intervention: lock immediately (optionally until a given time), grant extra time.
- Warnings before time runs out, with the option to ask for more time. Parents get the
  request on their phone and decide there or in the web UI.
- Once time is up, managed accounts cannot log in. Unmanaged accounts (e.g. the parents')
  still log in normally on the same PC.
- Losing the network on a PC starts a countdown to a lock (section 6.4).
- Add PCs in the web UI; zeitly sets up the agent over SSH.
- The agent maintains a desired state and repairs drift itself, e.g. after OS updates.

**Non-goals (possible later; the data model should allow them)**
- Weekly budget, different budgets per weekday.
- Limits per app/game, allowed time windows ("not after 9 pm").
- Measuring "in the foreground" instead of "running" (needs a GNOME Shell extension).
- Other desktops (KDE), other distributions, Windows/macOS.
- Access from outside the home: later as an option via VPN. Never directly from the internet.
- Multi-tenancy.

**Anti-goals (would be a failure even if it technically works)**
- zeitly changes the managed accounts themselves: password, lock status, shell. The account
  stays "vanilla". The only exception is group memberships that the admin explicitly
  chooses via a switch (6.6).
- Parents or other unmanaged accounts are restricted or measured.
- A server outage (update, restart) locks children out.
- Lock, re-login and another lock run as a loop.
- A child can switch off enforcement without root privileges.

## 3. Terms

| Term | Meaning |
|---|---|
| **Person** | Someone with rules (budget, hardening). zeitly has no "child" category. |
| **PC** | A Linux device with the agent installed. |
| **Account** | A Linux user account on a PC (UID ≥ 1000). Either *unmanaged*, or *managed* and then assigned to exactly one person. A person can have accounts on several PCs. |
| **Budget** | Allowed usage minutes per day for a person. "No limit" is allowed (then usage is only measured). |
| **Day** | Starts at the person's reset time (default 04:00), in the server's time zone. |
| **Grant** | Extra minutes for a person on a given day (from a request or added by hand). |
| **Desired state** | The system configuration that the agent establishes and maintains on its PC (6.6). |

## 4. Approaches

| | Approach | Assessment |
|---|---|---|
| **A** ✅ | Own agent and own server, both in Go. The agent measures, enforces and maintains the desired state; it fetches rules over HTTP. | Covers every requirement directly: budget across PCs, offline enforcement, network countdown, requests. The most custom code. |
| B | Build on Timekpr-nExT, with the server controlling it remotely. | Measuring and locking already exist, but only per PC. Budget across PCs, network countdown and requests would have to be built alongside, and Timekpr brings its own dialogs. Two systems in the end. |
| C | Desired state via Ansible, plus a lean Python service for enforcement. | Python and Ansible on the client can break with updates. Nothing gets repaired without a network. Also two mechanisms. |

**Chosen: A** (confirmed by the maintainer).

## 5. Architecture

```
┌─ Docker container (LAN) ───────────────┐          ┌─ PC (CachyOS/GNOME) ───────────────────┐
│ zeitly-server (Go, single binary)      │◄─HTTPS───│ zeitly-agent (Go, root, systemd)       │
│  · Web UI (server-rendered, htmx)      │  pull,   │  · Measuring: logind + cgroup scopes   │
│  · Agent API                           │  ~60 s   │  · Enforcement: warning/lock/PAM       │
│  · SQLite (/data)                      │          │  · Network watch (countdown)           │
│  · ntfy push to parents                │          │  · Establish/repair desired state      │
│  · SSH only for initial install ───────┼─────────►│  · Helper processes in user session    │
└────────────────────────────────────────┘          └────────────────────────────────────────┘
```

- **Pull model:** The agent checks in with the server about every 60 s, delivers usage data
  and events, and fetches rules, desired state, grants and commands (locks). The server
  never opens connections to agents, except over SSH for installation and uninstallation.
- **Offline first:** The agent makes every decision locally based on the last known state
  and buffers usage data until the server is reachable again.
- **Transport, two ports:**
  - **Agent API** over HTTPS with a self-signed certificate that the server generates on
    first start. The agent receives the fingerprint during installation and pins it.
    Authentication via a device token (bearer), one per PC.
  - **Web UI and ntfy actions** over HTTP on the home network, because phone browsers and
    ntfy actions reject self-signed certificates. Anyone who wants TLS puts their own
    reverse proxy in front.
  *(My decision: this way tokens cannot be sniffed on the LAN, and the UI stays usable on a
  phone without certificate warnings.)*
- **Reachability:** home network only (the maintainer's decision). Access via VPN is a
  later option; the server is never exposed directly to the internet.

## 6. Agent

A static Go binary `/usr/lib/zeitly/zeitly-agent`, run as the systemd service
`zeitly-agent.service` (root, `Restart=always`). State lives in `/var/lib/zeitly/`
(configuration, certificate pin, token, last server state, buffer), readable by root only.

### 6.1 Measuring

Every minute, for managed accounts only:

- **Total time:** A minute counts if the account has a logind session with `Active=yes`,
  `IdleHint=no` and `LockedHint=no`, and someone used it in the last 3 minutes. So a
  background session after fast user switching does not count, nor does a locked or idle
  screen. The 3 minutes are the agent's own: it asks Mutter for the time since the last
  keyboard or mouse input (`org.gnome.Mutter.IdleMonitor.GetIdletime`) and doesn't rely on
  the account's "Blank screen" setting, which a kid can set to "Never" (Stephan,
  2026-12-07). Apps that keep the desktop awake (gnome-session's idle inhibitor: videos,
  most games) keep counting, which is intended. If the desktop can't be asked, the minute
  counts as before.
- **Per app:** The agent reads the account's app scopes from
  `/sys/fs/cgroup/user.slice/user-<uid>.slice/user@<uid>.service/app.slice/`. Confirmed on
  kid-pc: `app-gnome-<desktop-id>-<pid>.scope`, `app-flatpak-<app-id>-<n>.scope`,
  `app-steam-app<appid>-<pid>.scope`, `app-<name>-<pid>.scope`. Every app running during
  the minute gets the minute; apps count in parallel, so the per-app sum ≠ total time.
  What is measured is "running", not "in the foreground". Per-app time only counts under
  the same condition as total time (session active, not idle). A game left open overnight
  therefore does not count.
- **Names:** The agent derives an app key and a display name:
  - `app-gnome-*` and `app-flatpak-*` → `Name=` from the matching `.desktop` file.
  - `app-steam-app<ID>` → `"name"` from `steamapps/appmanifest_<ID>.acf` in the account's
    Steam library (including additional libraries from `libraryfolders.vdf`).
  - **Rules for child processes** inside a scope, because launchers start their game as a
    child process (Minecraft as `java` in the scope of the Modrinth or Prism launcher;
    Heroic/GOG and Lutris start Wine processes). A rule maps a command line to its own app
    key (e.g. `java … net.minecraft…` → "Minecraft"). The rules live on the server, can be
    extended in the UI and are distributed to the agents. Shipped by default: Minecraft
    (Modrinth, Prism, official launcher), Heroic, Lutris, Steam.
  - Fallback: the scope name.

### 6.2 Budget and sync

- The server is the source of truth for **a person's daily usage across all PCs**. On
  every sync the agent receives, per managed account: `budget`, `grants`, `used_total`
  (all PCs, as known to the server), `locked_until`, reset time.
- Local remaining time = `budget + grants − used_total − local_since_last_sync`.
- **Parallel use counts once:** If a person is active on two PCs in the same minute, that
  is one minute of usage. Agents report minutes with a timestamp (minute boundary); the
  server counts each minute once per person. Per app and per PC, every report stays
  visible. *(My decision: a person can only sit in one place.)*
- **At boot** the network usually comes up after the agent. The agent then syncs as soon as
  it is up (checked every 2 seconds) and applies the rules at once, not with the next
  minute.
- If the server is unreachable but the network is up, the agent keeps calculating with the
  last known state. If the same person uses two PCs at the same time during this period,
  the budget can be exceeded by that parallel time. This is accepted.
  *(My decision: this drops the idea of time slices. Since losing the network leads to the
  countdown anyway, the remaining "server gone" case is rare and harmless, and without
  slices things stay much simpler.)*
- After a day change without server contact, the agent starts with the last known daily
  budget and `used = 0`.
- Clock: children without admin rights cannot change the system time. On server contact
  the agent compares its clock with the server; if it is off by more than 5 minutes, it
  reports this as an event.

### 6.3 Enforcement

For every managed account with a limited budget:

| Remaining time | Action |
|---|---|
| 10, 5, 1 min | Notification (`critical`, also shown over fullscreen) with the remaining time and a button "Ask for more time" (DE: „Mehr Zeit anfragen“) |
| 0 | Lock the session (`loginctl lock-session`) and show a "Time's up" notification (DE: „Zeit abgelaufen“) |
| 0 + 2 min | End the session (`loginctl terminate-session`). This frees the login screen so other accounts can log in. |

- **Login lock via PAM:** A check program `/usr/lib/zeitly/pam-check` is hooked into every
  login path as `account required pam_exec.so …`: GDM with password, GDM without password
  (`nopasswdlogin`), TTY login and SSH. Not GDM autologin: when PAM denies an automatic
  login, GDM shows neither the greeter nor the message and the PC seems to hang at boot.
  An automatic login therefore goes through, the agent locks the session at once and ends
  it after 2 minutes, and GDM then shows the greeter, where the check denies with the message. It asks the agent locally (Unix
  socket) and denies only if the account is managed and has no time left or is locked.
  For all other accounts it always returns success. If the agent is unreachable, the
  program evaluates the last saved state in `/var/lib/zeitly/`. If that is missing too, it
  lets the login through ("fail open"), so a broken agent never locks anyone out. root and
  unmanaged accounts are never affected. A managed account with admin rights is enforced
  as well; the UI then warns that it can bypass zeitly (see the "No admin" switch).
- The denial shows an understandable message, e.g. "No screen time left today. Back at
  04:00." (DE: „Keine Bildschirmzeit mehr für heute. Wieder ab 04:00.“). How GDM displays
  PAM messages is for the builder to check.
- **Lock now from the web UI:** Acts like remaining time 0. Optionally with an end time,
  otherwise until the parents release it.
- **Precedence:** A manual lock from the web UI overrides everything else. A grant does not
  lift it; only "Unlock" in the UI or reaching its end time does. No time requests are
  possible during a manual lock. Next comes the network lock (6.4), then the budget.
  *(My decision: a deliberate parental decision should not be lifted in passing by
  approving a request.)*
- **Grant after the budget ran out:** Lifts the budget lock on the next sync. A session that
  has already ended stays ended.
- Whether unlocking the lock screen also goes through the PAM account phase is unknown.
  Ending the session after 2 minutes makes the solution independent of that.

### 6.4 Network loss (variant C)

- The agent monitors the PC's connectivity itself through NetworkManager over D-Bus, with
  rtnetlink as fallback. "Connection gone" means: no active device with link, or no default
  route. The "server unreachable" case is covered by 6.2.
- As soon as the connection is gone and a managed account is active:
  1. **2-minute grace period**, without notice (router restart, Wi-Fi hiccup).
  2. Then a **15-minute countdown** with a notification ("No network connection – lock in
     15 minutes", DE: „Keine Netzwerkverbindung – Sperre in 15 Minuten“) and repeats at 5
     and 1 minute.
  3. After that, as for remaining time 0 (lock, end session). The PAM lock applies until
     the connection is back.
- When the connection returns, countdown and lock are lifted; normal remaining time applies
  again. Every interruption is reported as an event with its duration and shown in the UI.
- Grace period and countdown are configurable per person (default 2 and 15 min).
- Applies only to people with a limited budget; "no limit" is never locked.
- The state (start of the outage, countdown expired) is stored in `/var/lib/zeitly/`. A
  reboot does not reset it: if the countdown has expired, login stays locked for the
  affected accounts until the connection is back. If it is still running, it continues
  after the reboot. That rules out a "reboot, get another 15 minutes" loop. *(My decision.)*
- Without a network there are never any grants.

### 6.5 Helper processes in the user session

Notifications and dialogs run in the account's session. The agent starts them as that
account with `DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/<uid>/bus`:
- Notifications: `notify-send -u critical -a zeitly -A request="Ask for more time" …`.
  The click is reported back on stdout.
- Request dialog: `zenity --forms` with a choice of 15/30/60 min and an optional reason.
- Status view: a `.desktop` launcher "zeitly" (installed by the desired state) uses zenity
  to show the remaining time and an "Ask for more time" button. It talks to the agent
  over a Unix socket that only managed accounts can access. The socket identifies the
  calling account via `SO_PEERCRED`.
- After login, one notification with today's remaining time.
- Parents' answer → notification "+30 min approved" (DE: „+30 min genehmigt“) or "Request
  denied" (DE: „Anfrage abgelehnt“).
- Requests are only possible online; offline, the dialog says so.
- At most one open request per person.

### 6.6 Desired state (reconciler)

The server delivers a desired state per PC made of base parts (always) and switches
(selectable per person or per PC). The agent checks it at startup, every 5 minutes and via
a pacman hook after every transaction. It restores any drift and reports it as a
"repaired: …" event. When a switch is turned off, the agent reverts exactly its own change.
Every file managed by zeitly carries a header comment.

| Part | Kind | Content |
|---|---|---|
| Agent unit | Base | `zeitly-agent.service` enabled and running |
| Agent version | Base | If the version differs from the server's, the agent downloads the new binary over the pinned connection, checks the SHA-256 from the sync response and restarts. No separate offline signature: the server has root SSH access to the PCs anyway, so a compromised server is root even without an agent update. *(My decision, risk knowingly accepted.)* |
| PAM lines | Base | `pam_exec` line in every login path (6.3) |
| pacman hook | Base | `/etc/pacman.d/hooks/zeitly.hook` triggers the check |
| Server SSH key | Base | The server's public key in `authorized_keys` of the provisioning user (for later uninstallation and emergencies) |
| Status launcher | Base | `.desktop` file for managed accounts |
| **Lock network** | Switch (person) | polkit rule: the person's managed accounts may not change NetworkManager (on/off, editing connections); optionally also remove them from the `network` group |
| **No admin** | Switch (person) | The person's accounts are not in `wheel` |
| **Updates allowed** | Switch (person) | sudoers exception `pacman -Syu` (and `--noconfirm`) for the person's accounts |
| **Automatic updates** | Switch (PC) | systemd timer `pacman -Syu --noconfirm` + `flatpak update --system` daily, `Persistent=true` |

Group changes are the only change to the account itself and only happen when the admin
selects the switch. sudoers and polkit files are validated before writing (`visudo -cf`,
syntax check). If a check fails, nothing is written and an error is reported.

### 6.7 Tamper protection (assumptions)

- Managed accounts have no root privileges. The "No admin" switch provides that; without
  it the UI warns clearly.
- The agent runs as root. Children cannot stop it, change the clock or modify
  configuration files.
- Out of scope: live USB, BIOS, a second operating system, other people's accounts. The UI
  shows a hint (BIOS password, boot order).

## 7. Server

A Go binary in a Docker image. Data in SQLite under `/data` (volume), which also holds the
SSH key, certificate and agent binaries. Configured via environment variables and the UI.

### 7.1 Data model (sketch)

- `admin` – parent login (name, argon2id password hash)
- `person` – name, reset time, switches (lock network, no admin, updates allowed),
  network grace period and countdown
- `budget_rule` – person, kind (`daily`; later `weekly`, `weekday`), minutes or `null` = no
  limit. *(A table instead of a column, so the weekly budget can be added without a rework.)*
- `device` – hostname, SSH target and user, token hash, agent version, last seen,
  "Automatic updates" switch, desired-state status
- `account` – PC, UID, username, person (`null` = unmanaged)
- `app` – app key, display name, kind (steam/flatpak/desktop/rule), optional icon
- `app_rule` – pattern for child processes → app key
- `usage` – person, PC, account, day, app key (or `_total`), minutes. One upsert per minute,
  so repeated deliveries are idempotent (the agent sends minute IDs).
- `grant` – person, day, minutes, reason, granted by
- `lock` – person, from, until (`null` = until released), locked by
- `request` – person, PC, minutes, reason, status, decision, timestamps
- `event` – PC, kind (network down/back, lock, repaired, clock skew, agent error), data, time

### 7.2 Web UI

Server-rendered (Go templates + htmx), usable on mobile, in English and German (see the
language note at the top).

- **Overview:** per person, used/remaining today, current PC and running app, status
  (active / locked / offline / network countdown); buttons "Lock", "+15/+30/+60". Open
  requests at the top.
- **Person:** history (7/30 days, total and per app), budget, reset time, switches,
  assigned accounts, events.
- **PCs:** list with online status, agent version and desired state (ok / repaired /
  error). "Add PC" wizard, "Remove agent" button.
- **Requests:** open and history.
- **Settings:** parent logins, ntfy target, app rules.

### 7.3 Adding a PC (provisioning)

1. From its first start the server has its own SSH key pair. The UI shows the public key
   with instructions to add it for the target user (root or a sudo user). zeitly does not
   store passwords. If sudo needs a password, it is entered once in the wizard, kept in
   memory for this run only and discarded afterwards.
2. The server connects over SSH, checks the prerequisites (Arch-based, systemd, GNOME,
   `notify-send`, `zenity`, architecture) and lists the accounts (UID ≥ 1000, without
   `nologin`).
3. The admin assigns each account "unmanaged" or a person (or creates a new person).
4. The server copies the agent binary, configuration (server URL, certificate pin, token)
   and systemd unit, enables the service and waits for the first sync. From then on the
   agent establishes the desired state itself.
5. **Uninstallation:** The agent reverts every part of the desired state and then removes
   itself (triggered over SSH or as a command during sync).

Account assignments can be changed in the UI at any time. The agent reports new accounts
on the PC; they start out "unmanaged", and the UI points this out.

### 7.4 Notifying the parents

Via ntfy (self-hosted or ntfy.sh; topic and access token configurable in the UI; the UI
recommends an access-protected topic). A request creates a push message with action
buttons "+15", "+30", "No" (DE: „Nein“) that call the server on the home network via an
HTTP action. Every action URL contains a random one-time token (128 bits) that is valid
only for this one request and expires with its decision or after 12 hours. Anyone reading
the topic can therefore decide at most this one request. Away from home the message
arrives, but the buttons only work on the home network (later via VPN). The message also
contains a link to the UI. Other events (network down, agent offline > 1 h) can optionally
be pushed as well.

### 7.5 Agent API (sketch)

- `POST /api/agent/sync` – agent → server: minute usage, events, accounts, desired-state
  status, version. Response: rules per account (6.2), desired state, app rules, commands,
  answers to requests.
- `POST /api/agent/request` – time request
- `GET /api/agent/binary/<version>` – agent update
- All with bearer token and HTTPS (pinned).

## 8. Constraints

- Reference system kid-pc: CachyOS, kernel 7.3, GNOME 51 on Wayland, systemd/logind,
  NetworkManager, btrfs + snapper + snap-pac, `notify-send` (libnotify 0.8.9, with
  `--action`), `zenity`, `malcontent` 0.14 (not used), root login by key only.
- root's login shell is fish. Provisioning must therefore use `bash` or `sh -c`
  explicitly.
- Server: runs as a Docker container on the LAN, possibly on one of the managed PCs. If the
  server's PC is off, 6.2 applies.

## 9. Left to the builder

- Package structure, libraries (SSH, SQLite driver, D-Bus), build and release of the agent
  binary.
- How the PAM line gets into the login paths (own file via `include` or a direct line)
  – as long as it survives updates or the reconciler repairs it.
- Exact detection of "connection gone" (NetworkManager state vs. carrier vs. default route).
- Retention of minute data (suggestion: minutes for 30 days, then daily totals).
- UI design within the scope of 7.2.

## 10. Acceptance (scenarios on a test VM with CachyOS/GNOME)

1. Add a PC with two accounts: one managed (budget 20 min), one unmanaged.
2. In the managed account, start a Steam game and Minecraft → the UI shows both with names
   and minutes; total time only counts while the session is active and not idle.
3. Warnings at 10/5/1 min, request via the notification → ntfy push → "+15" → remaining
   time goes up, the child gets the confirmation.
4. Time runs out → lock → session ended after 2 min → login of the managed account is
   denied with a message (GDM with and without password, TTY, SSH) → the unmanaged account
   logs in normally.
5. Pull the cable → countdown after 2 min → lock after 15 min; plug the cable back in
   before it expires → countdown ends, normal operation.
6. Stop the server container → the agent keeps counting with the last known state, no
   lock; after the restart it delivers the buffered minutes (no double counting).
7. Delete the PAM file and polkit rule by hand → repaired within 5 min, event in the UI.
   A `pacman -Syu` that overwrites `/etc/pam.d/*` → repaired immediately.
8. Turn off the "Lock network" switch → polkit rule removed, group restored.
9. Uninstall the agent → the PC is back in its original state, no zeitly files left.
10. A person with accounts on two PCs: usage on both counts against one budget;
    simultaneous use in the same minute counts once.
11. Manual lock until 20:00, then grant "+15" → login stays locked until 20:00.
12. Pull the cable, let the countdown expire, reboot → login of the managed account stays
    locked; plug the cable in → login possible.
