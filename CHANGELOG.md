# Changelog

All notable changes to zeitly. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), versions follow
[Semantic Versioning](https://semver.org/) as described in
[docs/releasing.md](docs/releasing.md). Server, agent and parent app share one version.

## [Unreleased]

First release candidate, planned as 0.1.0.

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
- Release tooling: `make dist`, CI workflow, release workflow (tarballs, checksums,
  image on GHCR) and a draft PKGBUILD for the AUR.

[Unreleased]: https://github.com/steviee/zeitly/commits/main
