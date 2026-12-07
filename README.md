<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo-light.svg" alt="zeitly" width="340">
  </picture>
</h1>

<p align="center"><b>Screen time for the family PCs at home — one daily budget per kid, across every Linux machine.</b></p>

<p align="center">
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue"></a>
  <img alt="Platform: Arch Linux + GNOME" src="https://img.shields.io/badge/platform-Arch%20%2B%20GNOME-1793d1">
  <img alt="Languages: English, Deutsch" src="https://img.shields.io/badge/UI-English%20%7C%20Deutsch-555">
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/overview-light.png">
    <img src="docs/screenshots/overview.png" alt="zeitly web UI: open request and today's screen time per kid" width="820">
  </picture>
</p>

## Why zeitly?

Kids don't use *a* computer. They use the gaming PC in their room, the laptop in the
living room and the old desktop in the basement — Steam, Minecraft launchers, browsers,
whatever is installed. Built-in parental controls (like GNOME's) work per machine and
can't be checked or changed from elsewhere. So a time limit on one PC just means
switching to the next one, and every "can I have 15 more minutes?" means walking up
three floors to type a password.

zeitly fixes that:

- **One budget per kid, across all PCs.** Minutes used on any machine count against
  the same daily limit. Two PCs at once don't count twice.
- **See what they actually do.** Time per app and game, including Steam, GOG/Heroic,
  Flatpaks and other launchers — not just "the computer was on".
- **"More time, please" — answered from your phone.** Kids ask right from the warning
  or the status menu; you approve +15 / +30 or decline in the web UI or straight from a
  push notification ([ntfy](https://ntfy.sh)).
- **Lock now.** One click locks a kid's session on every PC, until a time you choose.
- **Time windows.** Say *when* screen time is allowed, per weekday and with several
  windows a day ("07:00–08:00, 14:00–20:00"), so there's no gaming before school and a
  forced break at dinner. Outside a window the PC locks like when the budget is used
  up, with warnings that name the time ("Screen time ends at 20:00"). Kids can still
  ask, and a +30 after the window end extends the window too. Days without windows are
  free.
- **Fair warnings, no surprises.** The remaining time sits in the top bar; warnings at
  10, 5 and 1 minute; then the screen locks and the session ends two minutes later.
- **Works offline.** Each PC enforces the rules on its own. Pulling the network cable
  doesn't buy extra time: after a short grace period a countdown starts.
- **Vanilla accounts.** Kids keep normal accounts; parents on the same PC are never
  affected. zeitly only touches what it needs (PAM, polkit, a few config files) and
  repairs those after OS updates.

<table>
  <tr>
    <td colspan="2"><img src="docs/screenshots/warning.png" alt="Warning ten minutes before the end, with an 'Ask for more time' button; the remaining time sits in the top bar"></td>
  </tr>
  <tr>
    <td colspan="2" align="center">On the kid's PC: remaining time in the top bar, warning with "Ask for more time"</td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/person.png" alt="A kid's page: today, last 7 and 30 days, time per app"></td>
    <td width="50%"><img src="docs/screenshots/request.png" alt="An open request with +15, +30 and No"><br><br><p align="center"><img src="docs/screenshots/dialog.png" alt="The status dialog on the PC" width="260"></p></td>
  </tr>
  <tr>
    <td align="center">Per-kid view: days, apps and games</td>
    <td align="center">A request, and the dialog kids ask from</td>
  </tr>
</table>

zeitly is a hurdle, not a fortress — see [Limits](#limits). It's meant for families who
talk about screen time, not for locking down an adversary.

## How it works

```
             your phone (ntfy push)         your browser
                      ▲                          │
                      │                          ▼
            ┌──────────────────────────────────────────┐
            │ zeitly-server  (Docker, home network)     │
            │ web UI :8080 · agent API :8443 (TLS) · DB │
            └──────────────────────────────────────────┘
                 ▲ sync every minute; grants and locks are pushed at once (long poll)
     ┌───────────┼──────────────────┬──────────────────┐
┌─────────┐ ┌─────────┐        ┌─────────┐
│ zeitly- │ │ zeitly- │   …    │ zeitly- │   one agent per PC (root, systemd):
│ agent   │ │ agent   │        │ agent   │   measures, warns, locks, denies login
└─────────┘ └─────────┘        └─────────┘   via PAM, keeps its desired state
```

- **zeitly-server** runs as a single Docker container in your home network: the web UI,
  the parent app at `/app/` (an installable web app, see below), a JSON API for it ([OpenAPI](docs/api/openapi.yaml), with live updates
  over server-sent events), the API for the agents (HTTPS with a pinned self-signed
  certificate) and a SQLite database.
- **zeitly-agent** runs on every PC. It counts minutes per account and app from the
  systemd scopes GNOME starts apps in (idle and locked screens don't count), enforces
  the budget even without network, and refuses logins for locked accounts via PAM —
  while other accounts can still log in.
- **Adding a PC** is done from the web UI over SSH: zeitly checks the machine, lists its
  accounts, you pick which ones belong to which kid (or "not managed"), and it installs
  the agent. Everything else the agent sets up and keeps in shape by itself.

The UI speaks **English and German**. On the PCs, the language follows each account's
locale (any German locale like `de_DE`, `de_AT`, `de_CH` → German, otherwise English);
the web UI follows your browser or the switcher in the footer
([German screenshot](docs/screenshots/overview-de.png)).

## Quick start

**Requirements:** a machine for the server with Docker (any OS), and PCs running
**CachyOS or Arch Linux with GNOME** (Wayland, GDM, systemd, NetworkManager).

1. Set the two addresses in a file `deploy/.env` (or directly in
   [`deploy/docker-compose.yml`](deploy/docker-compose.yml)):
   - `ZEITLY_PUBLIC_URL` — the web UI as seen from your home network, e.g.
     `http://zeitly.lan:8080` (the buttons in push messages link here),
   - `ZEITLY_AGENT_URL` — the agent API, e.g. `https://zeitly.lan:8443`.

   If the web UI is published through a reverse proxy (HTTPS from outside), also set
   `ZEITLY_TRUSTED_PROXY` to the proxy's IP. zeitly then uses the real client address
   for login throttling, sets `Secure` `__Host-` cookies and HSTS over HTTPS, and allows
   the first setup only from the home network. Publish only port 8080; the agent API
   (8443) stays inside the home network.
2. Start it:
   ```bash
   docker compose -f deploy/docker-compose.yml up -d --build
   ```
3. Open `http://zeitly.lan:8080` from the home network and create the first parent
   login. (From outside, the server log shows a one-time `/setup?code=…` link.)
4. **Computers → Add computer:** zeitly shows its SSH public key. Add it to
   `~/.ssh/authorized_keys` of `root` (or a sudo user) on the PC, enter the host name,
   assign accounts to kids, done. New accounts on a PC show up later as "New account – not assigned yet".
5. Optional: **Settings → Notifications (ntfy)** — enter an ntfy server and topic to get
   requests as push messages with +15 / +30 / No buttons. Each button carries a
   one-time token that expires after 12 hours.

**Removing zeitly from a PC:** "Remove agent" on the computer's page. On the next sync the
agent reverts all its changes and deletes itself. Via SSH:
`/usr/lib/zeitly/zeitly-agent uninstall`.

Without Docker: `make all`, place the agent binary as `<bin>/zeitly-agent-<version>`, and
start `bin/zeitly-server` with `ZEITLY_DATA`, `ZEITLY_BIN`, `ZEITLY_PUBLIC_URL`,
`ZEITLY_AGENT_URL` and, behind a proxy, `ZEITLY_TRUSTED_PROXY`.

## Limits

zeitly raises the bar; it doesn't make a PC tamper-proof.

- **Managed accounts must not be admins.** The "No admin" switch removes them from
  `wheel` and keeps it that way; without it the UI warns you.
- **Booting from a USB stick bypasses zeitly.** A BIOS/UEFI password and a locked boot
  order help.
- **"Running", not "in front".** zeitly measures time in an active, non-idle session.
  Idle or locked screens don't count; a game left running in an active session does.
- **Server down:** agents keep counting with the last known state and sync later. If a
  kid uses two PCs at the same time during that window, the budget can be exceeded by
  that time.
- **Fail-open login:** if the agent binary is missing but its PAM lines remain, logins
  are allowed rather than locking everyone out.
- **Unlocking the lock screen** shows zeitly's message, but GNOME lets the user back in.
  That's why zeitly ends the session two minutes after locking.

## Roadmap

zeitly works today on CachyOS with GNOME and is being tested at home. Next up:

- [ ] **Packages:** an AUR package for the agent (`zeitly-agent`) as an alternative to
      SSH provisioning, and a prebuilt server image on GitHub Container Registry.
- [ ] **Arch Linux + GNOME in general,** tested beyond CachyOS (plain Arch, EndeavourOS).
- [ ] **Weekly budget** in addition to the daily limit; per-weekday limits.
- [x] **Time windows** ("not after 21:00", "not before school"): set per weekday on a
      kid's page, enforced on the PCs with warnings, login denial and extension by
      grants ([spec](docs/specs/2026-12-07-time-windows.md)).
- [ ] **Parent app as a PWA** with Web Push instead of ntfy, installable on phones
      ([spec](docs/specs/2026-12-07-pwa-and-web-push.md)). Done so far: the JSON API
      `/api/v1` ([OpenAPI](docs/api/openapi.yaml)) with live updates, answering a request
      straight from a notification, a day's chronicle per kid, and signed-in browsers
      that can be listed and signed out, and the app itself at `/app/` (SvelteKit, in
      [`web/`](web)): Heute with one card per kid, requests, a kid's day, schedule,
      history and rules, adding PCs, settings; installable, German and English.
      Next: passkeys and invites for a second parent, then Web Push, then the app
      replaces the old web UI at `/`.
- [ ] **zeitly on your phone, from anywhere — via Tailscale.** Answer requests and lock
      PCs while you're out, without opening a single port:
      - the server joins your tailnet itself (`tsnet`) and gets a real HTTPS certificate
        (`zeitly.<tailnet>.ts.net`); works behind CGNAT/DS-Lite, nothing exposed to the
        internet, and the ntfy buttons work on the road too;
      - the parent app (PWA, above) then works on the road the same way;
      - the agent API stays reachable only for the PCs. Exposing the server via DynDNS and
        port forwarding is deliberately not the recommended path.
- [ ] **More languages** — the texts live in [`internal/i18n`](internal/i18n); contributions welcome.
- [ ] Later: other desktops (KDE Plasma) and distributions.

Ideas and bug reports: [GitHub issues](https://github.com/steviee/zeitly/issues).

## Development

```bash
make test   # go vet and go test -race
make all    # bin/zeitly-agent and bin/zeitly-server, static binaries
make image  # Docker image
```

The parent app lives in [`web/`](web) (SvelteKit, Svelte 5, static build). `npm run build`
writes it into `internal/server/webapp/dist/app`, which the server embeds; the Docker
image builds it in a Node stage. While working on it, `npm run dev` serves it with hot
reload and forwards `/api` to a running server (`ZEITLY_DEV_API`, default
`http://localhost:8080`). `npm run check` type-checks it.

Both binaries are static (`CGO_ENABLED=0`). On the PCs the agent only needs systemd,
logind, NetworkManager, `notify-send`, `zenity` and `runuser`. Some agent packages are
Linux-only and need a Linux machine to test.

Design and decisions: [docs/](docs/README.md).

## License

[GNU Affero General Public License v3.0](LICENSE). You may use, change and share zeitly
freely; if you run a modified version as a service for others, you must publish your
changes under the same license.
