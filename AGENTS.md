# AGENTS.md

Guide for AI coding agents (and humans in a hurry) working on zeitly. For what zeitly is
and how to run it, read [README.md](README.md); for how the parts fit together, read
[docs/architecture.md](docs/architecture.md).

## What this repository is

zeitly is screen time for family PCs running CachyOS with GNOME: one daily budget per kid across every PC at
home. Three programs, one repository, one version number:

| Part | Where | What it is |
|---|---|---|
| `zeitly-agent` | `cmd/zeitly-agent`, `internal/agent/…` | Static Go binary, runs as root on every kid's PC (systemd). Measures, warns, locks, denies logins via PAM, keeps its desired state. |
| `zeitly-server` | `cmd/zeitly-server`, `internal/server/…` | Go server for the home network (Docker or package). SQLite, agent API (HTTPS, pinned cert), JSON API for the app, installs agents over SSH. |
| parent app | `web/` | SvelteKit PWA (static build), embedded into the server and served at `/`. |

Shared Go packages used by both sides: `internal/protocol` (wire types),
`internal/budget` (limits and lock verdict, pure), `internal/i18n` (all texts, English
and German).

## Where things are

```
cmd/zeitly-agent/          agent entry point and subcommands (run, pam-check, enroll, …)
cmd/zeitly-server/         server entry point; env variables documented at the top of main.go
internal/agent/loop/       the agent's main loop (measure → evaluate → enforce → sync → save)
internal/agent/reconcile/  desired state on the PC: PAM, polkit, groups, files; each part can check, apply, remove itself
internal/agent/sys/        thin adapters to logind, NetworkManager, idle, user sessions (fakes in fake.go)
internal/agent/state/      persistent agent state in /var/lib/zeitly
internal/agent/syncclient/ client for the server's agent API
internal/agent/sock/       local Unix socket for dialog, indicator, PAM check
internal/agent/indicator/  top-bar indicator (StatusNotifierItem)
internal/agent/window/     GTK 4 / libadwaita status window (embedded GJS script)
internal/agent/statusdialog/  status launcher with zenity fallback
internal/agent/locale/     language per account
internal/enforce/          warn/lock/terminate state machine (pure)
internal/netwatch/         network-loss grace period and countdown (pure)
internal/usage/            which apps run, from systemd cgroup scopes
internal/server/api/       agent API: sync, requests, long poll, binary updates, enroll
internal/server/web/       JSON API /api/v1 for the app, login, setup, add-computer wizard
internal/server/webapp/    serves the embedded app build (dist/app)
internal/server/store/     SQLite store; schema in migrations/*.sql
internal/server/provision/ installs/removes the agent over SSH
internal/server/notify/    ntfy push and one-time action links
internal/server/tlsutil/   self-signed cert for the agent API
web/src/routes/            app pages; web/src/lib/ API client, state, i18n
docs/                      specs, OpenAPI, install and release guides (index: docs/README.md)
deploy/                    Dockerfile and compose files
packaging/aur/             PKGBUILD, systemd units for the packages
site/                      the project page on GitHub Pages (static HTML; .github/workflows/pages.yml)
```

Every Go package starts with a package comment that says what it does and which spec
section it implements: `go doc ./internal/<pkg>` is a quick way in.

## Build and test

```sh
make test            # go vet + go test -race ./...  (run before every PR)
make all             # bin/zeitly-agent and bin/zeitly-server
make app             # build the parent app into internal/server/webapp/dist/app
cd web && npm ci && npm run check && npm test   # app type check and unit tests
cd web && npm run test:e2e                      # Playwright against a mocked API
```

CI (`.github/workflows/ci.yml`) runs the Go job, the app job and an image build. All must
be green before a merge; there is no bypass.

Go version comes from `go.mod`. The binaries are built with `CGO_ENABLED=0`; keep them
static (no cgo dependencies).

## Rules

- **Never write real domains, host names, IP addresses or personal data** into code,
  docs, tests or screenshots. Use `example.com`, `zeitly.example`, `192.0.2.x` and
  made-up kids (Mia, Ben).
- **English** for code, comments, docs, commit messages and screenshots. User-facing
  text always goes through `internal/i18n` (agent and server) or `web/src/lib/i18n`
  (app), in English *and* German.
- **Pure where possible.** `budget`, `enforce` and `netwatch` take time as an argument
  and do no I/O. The agent loop reaches the system only through interfaces in
  `internal/agent/sys`, so tests use fakes and injected clocks. Keep it that way.
- **The agent runs as root on someone else's PC.** Every reconcile part must be able to
  remove exactly its own change again; errors in the PAM check allow the login (fail
  open); never trust a UID from a socket message (use `SO_PEERCRED`).
- **Wire format is language-neutral.** `internal/protocol` carries codes, not texts;
  each side renders them in its own language.
- **Schema changes** go in a new numbered file in `internal/server/store/migrations/`;
  never edit an old one.
- **API changes** for the app: update `docs/api/openapi.yaml` in the same PR.
- **main only takes pull requests**, one change per PR. Disclose AI help in the PR and
  add a `Co-Authored-By` line (see [CONTRIBUTING.md](CONTRIBUTING.md)).
- After a larger milestone, update README.md.

## Gotchas

- **Target platform:** only CachyOS with GNOME (Wayland, GDM, logind, NetworkManager) is
  supported and tested. The agent relies on GNOME specifics (systemd app scopes, the
  AppIndicator extension, GTK 4); KDE Plasma and other desktops don't work yet (#13).

- The repository uses **SHA-256 git objects**. Clone it fresh (`git clone
  https://github.com/steviee/zeitly`); tools that assume SHA-1 (some checkout actions,
  older libraries) fail. CI clones with plain git for that reason.
- Without `make app` the server embeds an empty app and says so at `/`. Go tests don't
  need the app build.
- Specs in `docs/specs/` are numbered by date; code comments cite them as
  "spec 6.4" (the design spec) or by name ("status-window spec").
- `internal/agent/window/status-window.js` is GJS, not browser JavaScript.
