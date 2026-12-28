# Changelog

All notable changes to zeitly. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), versions follow
[Semantic Versioning](https://semver.org/) as described in
[docs/releasing.md](docs/releasing.md). Server, agent and parent app share one version.

## [Unreleased]

## [0.2.0] - 2026-12-28

### Added

- **Add a PC with one command.** Computers → Add computer shows a command to paste into a
  terminal on the new PC. It downloads the agent from your server, installs missing
  packages and connects the PC; no SSH, no key, no package. The app notices by itself.
  The command works once, for 30 minutes, and checks that it talks to your server.
- The same command moves a PC from the `zeitly-agent` package to the agent from your
  server, which then keeps it up to date. Accounts, rules and history stay.
- Adding a PC over SSH works with a password too, not only with the server's key.

### Changed

- Connecting a PC again to the same server (`zeitly-agent enroll --force`) keeps it as the
  same computer instead of creating a second one.

### Fixed

- Adding a PC over SSH: missing packages are now really installed, and a PC without GNOME
  is refused before anything is installed.
- Adding a reinstalled PC over SSH no longer needs an edit of `known_hosts` on the
  server: the app asks whether it was reinstalled.
- Failed SSH connections say why (not reachable, login refused).

## [0.1.1] - 2026-12-28

### Fixed

- Black screen at boot with GDM automatic login while a kid is locked: the PAM check no
  longer applies to the automatic login. The PC logs in, locks at once, shows the reason
  and returns to the login screen after two minutes.
- The reason for a lock also shows when GNOME is still starting, and wakes the monitors.
- A lock from before a shutdown no longer ends the first session after the next start
  at once and without a reason.
- Rules changed while a PC was off apply as soon as its network is up, not one or two
  minutes after the login.

## [0.1.0] - 2026-12-13

The first release.

### Added

- Agent for CachyOS/Arch with GNOME: one daily budget per kid across all PCs, time per
  app, warnings at 10, 5 and 1 minute, lock and logout, login denial via PAM, offline
  enforcement with grace period and countdown, status indicator and status window.
- Server as a Docker container with SQLite: agent API over HTTPS with a pinned
  certificate, adding PCs over SSH, self-update of the agents.
- Parent app as an installable web app (PWA) at `/`, in English and German: Today,
  requests, a kid's day, schedule, history, rules, computers, settings; JSON API
  `/api/v1` with live updates; pull to refresh.
- Time windows per weekday, enforced on the PCs.
- Messages to a kid, optionally with read receipt and sound.
- Requests for more time, answered from the app or from an ntfy push message.
- Releases: tarballs with the docs and checksums for the agent (x86_64) and the server
  (x86_64, aarch64), the image `ghcr.io/steviee/zeitly` for amd64 and arm64.
- Arch packages for every release: prebuilt `zeitly-agent-bin` (x86_64) and
  `zeitly-server-bin` (x86_64, aarch64) as release assets, installed by
  `scripts/install-arch.sh` without a compiler; the source PKGBUILD in
  `packaging/aur/zeitly` builds `zeitly-agent` and `zeitly-server` (not on the AUR yet). A packaged agent
  does not update itself, connects to the server with `zeitly-agent enroll` and a
  one-time code from the app (Computers → Add computer → Installed from a package),
  and `pacman -R` takes back all its changes.
- Guide for setting up the server: Docker, Debian/Ubuntu, Raspberry Pi, Proxmox LXC,
  without Docker, Arch ([docs/install-server.md](docs/install-server.md)).

[Unreleased]: https://github.com/steviee/zeitly/compare/v0.2.0...main
[0.2.0]: https://github.com/steviee/zeitly/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/steviee/zeitly/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/steviee/zeitly/releases/tag/v0.1.0
