# zeitly documentation

| Document | What it is |
|---|---|
| [architecture.md](architecture.md) | A one-page overview: the pieces and how they talk, the agent's loop, who may do what, where state lives. |
| [specs/2026-12-01-zeitly-design.md](specs/2026-12-01-zeitly-design.md) | The design spec: goals, architecture, agent and server behaviour, data model and acceptance scenarios. Start here. |
| [specs/2026-12-01-more-time-and-status-indicator.md](specs/2026-12-01-more-time-and-status-indicator.md) | Follow-up spec for asking for more time, the always-visible remaining time in the top bar, request limits and faster feedback. |
| [specs/2026-12-06-status-window.md](specs/2026-12-06-status-window.md) | One native GTK 4 / libadwaita status window instead of the zenity dialogs, with mockup ([mockups/more-time](mockups/more-time/)). Implemented. |
| [specs/2026-12-07-time-windows.md](specs/2026-12-07-time-windows.md) | Time windows per weekday: when screen time is allowed, enforced on the PCs. Implemented. |
| [specs/2026-12-07-pwa-and-web-push.md](specs/2026-12-07-pwa-and-web-push.md) | The parent app as an installable PWA (SvelteKit) on the JSON API, and Web Push instead of ntfy. App built and served at `/`; Web Push and passkeys still open. |
| [specs/2026-12-12-messages.md](specs/2026-12-12-messages.md) | Messages from the parents to a kid's PC, optionally with a read receipt and a sound. Implemented. |
| [api/openapi.yaml](api/openapi.yaml) | The JSON API `/api/v1` behind the parent app. |
| [superpowers/plans/2026-12-01-zeitly.md](superpowers/plans/2026-12-01-zeitly.md) | The original task-by-task implementation plan, kept as a historical record. |
| [install-server.md](install-server.md) | Setting up the server: Docker, Debian/Ubuntu, Raspberry Pi, Proxmox, without Docker, Arch; updates and backups. |
| [specs/2026-12-13-packages.md](specs/2026-12-13-packages.md) | Packages: the agent from the AUR, connecting it with a one-time code, what changes in package mode. |
| [specs/2026-12-28-one-command-install.md](specs/2026-12-28-one-command-install.md) | Adding a PC with one command from the app: agent and script come from the server; also replaces the package. Implemented. |
| [releasing.md](releasing.md) | Version numbers (SemVer, one version for server, agent and app), how to make a release, and the AUR package. |
| [acceptance.md](acceptance.md) | Log of the acceptance runs on a real CachyOS/GNOME test machine, with bugs found and open points. |
