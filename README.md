<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <img src="docs/assets/logo-light.svg" alt="zeitly" width="340">
  </picture>
</h1>

<p align="center"><b>Screen time for the family PCs at home — one daily budget per kid, across every CachyOS machine.</b></p>

> [!NOTE]
> zeitly currently works **only on CachyOS with GNOME** (Wayland). KDE Plasma, other
> desktops and other distributions are not supported yet ([#13](https://github.com/steviee/zeitly/issues/13)).

<p align="center">
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue"></a>
  <img alt="Target: CachyOS" src="https://img.shields.io/badge/target-CachyOS-00AA88?logo=cachyos&logoColor=white">
  <img alt="Desktop: GNOME" src="https://img.shields.io/badge/desktop-GNOME-4A86CF?logo=gnome&logoColor=white">
  <img alt="Languages: English, Deutsch" src="https://img.shields.io/badge/UI-English%20%7C%20Deutsch-555">
</p>

<table>
  <tr>
    <td width="33%"><img src="docs/screenshots/app-today.png" alt="The parent app's Today screen: Ben asks for 30 more minutes with +15, +30, +60 and No; one card per kid with the time left, the day's time windows and quick buttons"></td>
    <td width="33%"><img src="docs/screenshots/app-kid.png" alt="Mia's day: active on gaming-pc, 46 minutes left, what she has open, +15/+30/+60, Lock, and a chronicle of the day"></td>
    <td width="33%"><img src="docs/screenshots/app-history.png" alt="Mia's history: screen time of the last 7 days as bars and the most used apps"></td>
  </tr>
  <tr>
    <td align="center">Today: requests and every kid at a glance</td>
    <td align="center">A kid's day, live</td>
    <td align="center">History: days and apps</td>
  </tr>
</table>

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
  or the status menu; you approve +15 / +30 or decline in the app on your phone or straight from a
  push notification. Today the push goes through [ntfy](https://ntfy.sh); Web Push
  straight from the app will replace it (see [Roadmap](#roadmap)).
- **Lock now.** One click locks a kid's session on every PC, until a time you choose.
- **"Dinner is ready."** Send a kid a message from the app; it pops up on the PC they're
  using. Ask for a read receipt and it stays on screen until they click "Read" — and the
  app shows when they did. Optionally with a sound.
- **Time windows.** Say *when* screen time is allowed, per weekday and with several
  windows a day ("07:00–08:00, 14:00–20:00"), so there's no gaming before school and a
  forced break at dinner. Outside a window the PC locks like when the budget is used
  up, with warnings that name the time ("Screen time ends at 20:00"). Kids can still
  ask, and a +30 after the window end extends the window too. Days without windows are
  free.
- **Fair warnings, no surprises.** The remaining time sits in the top bar; warnings at
  10, 5 and 1 minute; then the screen locks and the session ends two minutes later.
- **A status window for the kid.** One native GTK 4 / libadwaita window on the PC shows
  how much of today is left, what the time went to, whether a request is pending or was
  declined, and when they may ask again. Without GTK 4 it falls back to simple zenity
  dialogs.
- **An app that feels like one.** The parent app installs to the home screen, updates
  live while it's open and refreshes with a pull from the top, like a native app.
- **Works offline.** Each PC enforces the rules on its own. Pulling the network cable
  doesn't buy extra time: after a short grace period a countdown starts.
- **Vanilla accounts.** Kids keep normal accounts; parents on the same PC are never
  affected. zeitly only touches what it needs (PAM, polkit, a few config files) and
  repairs those after OS updates.

<table>
  <tr>
    <td colspan="3"><img src="docs/screenshots/warning.png" alt="Warning ten minutes before the end, with an 'Ask for more time' button; the remaining time sits in the top bar"></td>
  </tr>
  <tr>
    <td colspan="3" align="center">On the kid's PC: remaining time in the top bar, warning with "Ask for more time"</td>
  </tr>
  <tr>
    <td width="33%"><img src="docs/screenshots/status-window.png" alt="The status window on the kid's PC: an unread message with a Read button, 46 minutes left, a pending request for 30 more minutes and today's apps"></td>
    <td width="33%"><img src="docs/screenshots/app-message.png" alt="Sending Mia a message from the parent app: quick picks, a read receipt and sound"></td>
    <td width="33%"><img src="docs/screenshots/app-schedule.png" alt="Mia's schedule: time windows per weekday, with buttons to change Mon–Fri or Sat–Sun at once"></td>
  </tr>
  <tr>
    <td align="center">The status window on the PC</td>
    <td align="center">A message to a kid</td>
    <td align="center">Time windows per weekday</td>
  </tr>
</table>

zeitly is a hurdle, not a fortress — see [Limits](#limits). It's meant for families who
talk about screen time, not for locking down an adversary.

## How it works

```
     push (ntfy, later Web Push)    parent app (PWA)
                      ▲                          │
                      │                          ▼
            ┌──────────────────────────────────────────┐
            │ zeitly-server  (Docker, home network)     │
            │ app :8080 · agent API :8443 (TLS) · DB    │
            └──────────────────────────────────────────┘
                 ▲ sync every minute; grants, locks and messages are pushed at once (long poll)
     ┌───────────┼──────────────────┬──────────────────┐
┌─────────┐ ┌─────────┐        ┌─────────┐
│ zeitly- │ │ zeitly- │   …    │ zeitly- │   one agent per PC (root, systemd):
│ agent   │ │ agent   │        │ agent   │   measures, warns, locks, denies login
└─────────┘ └─────────┘        └─────────┘   via PAM, keeps its desired state
```

- **zeitly-server** runs as a single Docker container in your home network: the parent
  app (an installable web app for phones and desktops), the JSON API behind it
  ([OpenAPI](docs/api/openapi.yaml), with live updates over server-sent events), the API
  for the agents (HTTPS with a pinned self-signed certificate) and a SQLite database.
- **zeitly-agent** runs on every PC. It counts minutes per account and app from the
  systemd scopes GNOME starts apps in (locked screens and 3 minutes without input don't count), enforces
  the budget even without network, and refuses logins for locked accounts via PAM —
  while other accounts can still log in.
- **Adding a PC** is done from the app over SSH: zeitly checks the machine, lists its
  accounts, you pick which ones belong to which kid (or "not managed"), and it installs
  the agent. Everything else the agent sets up and keeps in shape by itself.

The UI speaks **English and German**. On the PCs, the language follows each account's
locale (any German locale like `de_DE`, `de_AT`, `de_CH` → German, otherwise English);
the app follows your phone's or browser's language, or the choice in its settings.

## Quick start

**Requirements:** a machine for the server with Docker (any OS), and PCs running
**CachyOS with GNOME** (Wayland, GDM, systemd, NetworkManager). Plain Arch with GNOME
should work but is untested; KDE Plasma and other desktops don't work yet
([#13](https://github.com/steviee/zeitly/issues/13)).

This is the quickest way with Docker and the source. For the prebuilt image, a
Raspberry Pi, a Proxmox container, a server without Docker or the Arch package, see
**[Setting up the server](docs/install-server.md)**.

1. Set the two addresses in a file `deploy/.env` (or directly in
   [`deploy/docker-compose.yml`](deploy/docker-compose.yml)):
   - `ZEITLY_PUBLIC_URL` — the app as seen from your home network, e.g.
     `http://zeitly.lan:8080` (the buttons in push messages link here),
   - `ZEITLY_AGENT_URL` — the agent API, e.g. `https://zeitly.lan:8443`.

   If the app is published through a reverse proxy (HTTPS from outside), also set
   `ZEITLY_TRUSTED_PROXY` to the proxy's IP. zeitly then uses the real client address
   for login throttling, sets `Secure` `__Host-` cookies and HSTS over HTTPS, and allows
   the first setup only from the home network. Publish only port 8080; the agent API
   (8443) stays inside the home network. If the proxy runs on the same machine, set
   `ZEITLY_HTTP_BIND=127.0.0.1` so the app is no longer reachable over plain HTTP in
   the home network (where a password could be read on the Wi-Fi), and use the HTTPS
   address at home too (and as `ZEITLY_PUBLIC_URL`).
   Optional: `ZEITLY_SSH_FROM` (IPs/CIDRs) limits the server's SSH key on the PCs to
   connections from those addresses (`from="…"` in `authorized_keys`).
2. Start it:
   ```bash
   docker compose -f deploy/docker-compose.yml up -d --build
   ```
3. Open `http://zeitly.lan:8080` from the home network and create the first parent
   login. (From outside, the server log shows a one-time `/setup?code=…` link.) On your
   phone, add the app to the home screen ("Add to Home Screen" / "Install app").
4. **Computers → Add computer:** zeitly shows its SSH public key. Add it to
   `~/.ssh/authorized_keys` of `root` (or a sudo user) on the PC, enter the host name,
   assign accounts to kids, done. New accounts on a PC show up later as "New account – not assigned yet".

   **Or with the package:** install the prebuilt `zeitly-agent-bin` package of the newest
   release on the PC with [`scripts/install-arch.sh`](scripts/install-arch.sh) (no
   compiler needed; not on the AUR yet):
   `curl -fsSL https://raw.githubusercontent.com/steviee/zeitly/main/scripts/install-arch.sh | bash -s -- agent`. Then choose **Installed from a package → Show command** in the same screen and run the
   command it shows on the PC (`sudo zeitly-agent enroll …`, a one-time code). Then
   assign the PC's accounts on its page. The agent then updates with pacman.
5. Optional: **Settings → Notifications (ntfy)** — enter an ntfy server and topic to get
   requests as push messages with +15 / +30 / No buttons. Each button carries a
   one-time token that expires after 12 hours. Anyone who knows the topic can read
   the messages and use the buttons, so pick a long random topic (or protect it with
   an access token). This step goes away once Web Push from
   the app is built; ntfy is then removed.

**Removing zeitly from a PC:** "Remove agent" on the computer's page. On the next sync the
agent reverts all its changes and deletes itself. Via SSH:
`/usr/lib/zeitly/zeitly-agent uninstall`. With the package, `sudo pacman -R zeitly-agent`
reverts all changes too.

Without Docker from the source: `make all`, place the agent binary as `<bin>/zeitly-agent-<version>`, and
start `bin/zeitly-server` with `ZEITLY_DATA`, `ZEITLY_BIN`, `ZEITLY_PUBLIC_URL`,
`ZEITLY_AGENT_URL` and, behind a proxy, `ZEITLY_TRUSTED_PROXY`.

## Limits

zeitly raises the bar; it doesn't make a PC tamper-proof.

- **Managed accounts must not be admins.** The "No admin" switch removes them from
  `wheel` and keeps it that way; without it the UI warns you.
- **Booting from a USB stick bypasses zeitly.** A BIOS/UEFI password and a locked boot
  order help.
- **"Running", not "in front".** zeitly measures time in an active, unlocked session.
  After 3 minutes without keyboard or mouse the time stops, whatever the kid set in
  GNOME. Apps that keep the screen awake keep it running: a video, and a game left open
  that does so (most do).
- **Server down:** agents keep counting with the last known state and sync later. If a
  kid uses two PCs at the same time during that window, the budget can be exceeded by
  that time.
- **Fail-open login:** if the agent binary is missing but its PAM lines remain, logins
  are allowed rather than locking everyone out.
- **User services:** zeitly ends a kid's sessions, and forbids managed accounts to turn
  on lingering (which would keep their user services running without a session).
- **Unlocking the lock screen** shows zeitly's message, but GNOME lets the user back in.
  That's why zeitly ends the session two minutes after locking.

## Roadmap

zeitly works today on CachyOS with GNOME and is being tested at home. Next up:

- [x] **Packages and releases:** versioned releases with tarballs (server also for
      arm64), a prebuilt image on GitHub Container Registry (amd64, arm64), prebuilt Arch packages
      `zeitly-agent-bin` (connects with a one-time code, no SSH) and `zeitly-server-bin`
      as release assets for x86_64 and aarch64, source PKGBUILD too (AUR upload pending)
      ([#16](https://github.com/steviee/zeitly/issues/16), [releasing](docs/releasing.md),
      [server setup](docs/install-server.md)).
- [ ] **Arch Linux + GNOME in general,** tested beyond CachyOS (plain Arch, EndeavourOS).
- [ ] **Weekly budget** in addition to the daily limit; per-weekday limits.
- [x] **Time windows** ("not after 21:00", "not before school"): set per weekday on a
      kid's page, enforced on the PCs with warnings, login denial and extension by
      grants ([spec](docs/specs/2026-12-07-time-windows.md)).
- [x] **Parent app as a PWA,** installable on phones
      ([spec](docs/specs/2026-12-07-pwa-and-web-push.md)): Today with one card per kid,
      requests, a kid's day with its chronicle, schedule, history and rules, adding PCs,
      settings; German and English, on the JSON API `/api/v1`
      ([OpenAPI](docs/api/openapi.yaml)) with live updates. It replaced the old web UI
      and is served at `/`.
- [x] **Messages to a kid** ([spec](docs/specs/2026-12-12-messages.md)): a short text
      from the app as a desktop notification on the kid's PC, optionally with a read
      receipt ("Read" button, stays until clicked) and a sound; read on one PC, it
      disappears from the others. The app shows the state, the chronicle the reads.
- [x] **Status window on the PC** ([spec](docs/specs/2026-12-06-status-window.md)):
      one GTK 4 / libadwaita window instead of a row of zenity dialogs, with time left,
      today's apps and the state of a request; the top bar menu opens it.
- [x] **Pull to refresh** in the parent app.
- [ ] **Web Push** from the app instead of ntfy: requests and alerts arrive as
      notifications of the installed app, with +15 / +30 / No; ntfy, its settings and
      its action pages are removed ([spec, section 6](docs/specs/2026-12-07-pwa-and-web-push.md#6-web-push-instead-of-ntfy)).
- [ ] **Passkeys and invites** for a second parent.
- [ ] **zeitly on your phone, from anywhere — via Tailscale.** Answer requests and lock
      PCs while you're out, without opening a single port:
      - the server joins your tailnet itself (`tsnet`) and gets a real HTTPS certificate
        (`zeitly.<tailnet>.ts.net`); works behind CGNAT/DS-Lite, nothing exposed to the
        internet, and the buttons in push messages work on the road too;
      - the parent app then works on the road the same way;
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
make app dist  # release tarballs and sha256sums.txt in dist/
```

Versions follow SemVer with one number for server, agent and app, taken from the git tag
(`make version`); pushing a tag `vX.Y.Z` builds a draft GitHub release and the image on
GHCR. Changes are listed in [CHANGELOG.md](CHANGELOG.md); the steps are in
[docs/releasing.md](docs/releasing.md).

The parent app lives in [`web/`](web) (SvelteKit, Svelte 5, static build). `npm run build`
writes it into `internal/server/webapp/dist/app`, which the server embeds and serves at
`/`; the Docker image builds it in a Node stage. Old `/app/…` links redirect to `/`.
While working on it, `npm run dev` serves it with hot reload and forwards `/api` to a
running server (`ZEITLY_DEV_API`, default `http://localhost:8080`). `npm run check` type-checks it,
`npm test` runs its unit tests (Vitest) and `npm run test:e2e` drives it in a browser against a
mocked API (Playwright; once `npx playwright install chromium`, or `PW_CHANNEL=chrome` to use an
installed Chrome). `node scripts/screenshots.mjs` takes the app screenshots in this README
with made-up demo data.

Both binaries are static (`CGO_ENABLED=0`). On the PCs the agent only needs systemd,
logind, NetworkManager, `notify-send`, `zenity` and `runuser`; the status window also
uses `gjs` with GTK 4 and libadwaita where they are installed (GNOME has them). Some agent packages are
Linux-only and need a Linux machine to test.

Design and decisions: [docs/](docs/README.md).

## AI disclosure

zeitly was largely written with Claude (Anthropic) under human direction. The
maintainer decided what to build, reviewed every change, tested it on real machines and
merged it. Commits written with Claude carry a `Co-Authored-By: Claude` line, so you can
see which ones.

The code has had a security review, also done with Claude, and its high and medium
findings are fixed. It has **not** had an independent external audit. zeitly runs as
root on the PCs, so read [Limits](#limits) and judge for yourself before you install it.

Contributions are welcome, AI-assisted ones too: see [CONTRIBUTING.md](CONTRIBUTING.md).
For a map of the code, start with [docs/architecture.md](docs/architecture.md) and
[AGENTS.md](AGENTS.md) (also read by coding agents; `llms.txt` lists the key docs).

## License

[GNU Affero General Public License v3.0](LICENSE). You may use, change and share zeitly
freely; if you run a modified version as a service for others, you must publish your
changes under the same license.

---

If zeitly is useful to you, a ⭐ on [GitHub](https://github.com/steviee/zeitly) helps others find it.
