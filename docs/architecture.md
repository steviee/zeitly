# Architecture

A short map of zeitly's moving parts: who talks to whom, who may do what, and where the
state lives. The full reasoning is in the
[design spec](specs/2026-12-01-zeitly-design.md); this page is the overview.

## The pieces

```mermaid
flowchart LR
    subgraph phone["Parent's phone or desktop"]
        app["Parent app (PWA)<br/>web/ · SvelteKit"]
    end
    subgraph server["zeitly-server (home network)"]
        http[":8080 HTTP<br/>app + JSON API /api/v1<br/>+ SSE /api/v1/events"]
        agentapi[":8443 HTTPS<br/>agent API /api/agent/*<br/>self-signed, pinned"]
        db[("SQLite<br/>ZEITLY_DATA")]
        http --- db
        agentapi --- db
    end
    subgraph pc["Each kid's PC"]
        agent["zeitly-agent run<br/>root, systemd"]
        ui["indicator · status window<br/>(as the kid, in the session)"]
        pam["PAM: zeitly-agent pam-check"]
        agent <-- "Unix socket<br/>/run/zeitly/agent.sock" --> ui
        pam -- socket --> agent
    end
    ntfy["ntfy<br/>(push, to be replaced by Web Push)"]

    app <-- "HTTPS via your reverse proxy<br/>or plain HTTP at home" --> http
    agent -- "sync every minute,<br/>long poll for changes" --> agentapi
    server -. "SSH, only while adding<br/>or removing a PC" .-> pc
    server -- "time requests" --> ntfy
    ntfy -- "approve / decline links" --> http
```

| Piece | Code | Runs as |
|---|---|---|
| Agent | `cmd/zeitly-agent`, `internal/agent/*` | root, one systemd service per PC; helper processes as the kid in their session |
| Server | `cmd/zeitly-server`, `internal/server/*` | one process (Docker container or systemd service) |
| Parent app | `web/`, embedded by `internal/server/webapp` | static files in the parent's browser, installable as a PWA |
| Shared | `internal/protocol`, `internal/budget`, `internal/i18n` | linked into both binaries |

## One minute in the life of the agent

`internal/agent/loop` runs this once a minute:

1. **Measure.** `internal/usage` reads which apps each account has open from the systemd
   cgroup scopes GNOME starts them in. Locked screens and three minutes without input
   don't count (`internal/agent/sys/idle.go`).
2. **Evaluate.** `internal/budget` turns the last rules from the server plus the minutes
   used into "minutes left" and a lock verdict (budget, time windows, manual lock).
   `internal/netwatch` adds the network-loss countdown.
3. **Enforce.** `internal/enforce` decides warnings (10, 5, 1 min), locking the screen
   and ending the session; the loop carries the actions out via logind.
4. **Sync.** `internal/agent/syncclient` sends minutes, events, accounts and the state
   of each reconcile part to `POST /api/agent/sync` and gets the rules back. A parallel
   long poll (`GET /api/agent/wait`) wakes the agent at once when a parent grants time,
   locks or sends a message. After the start the agent asks every two seconds until the
   network is up and the first sync worked, then applies the rules at once, so changes made
   while the PC was off take effect before a game is running.
5. **Save.** `internal/agent/state` writes everything to `/var/lib/zeitly`, so a restart
   neither repeats a warning nor lifts a lock, and unsent minutes are kept.

Every five minutes `internal/agent/reconcile` checks the desired state of the machine
(PAM hook, polkit rules, groups, linger, sudo for updates, the server's SSH key, the
indicator extension, …) and repairs drift, for example after an OS update.

The PAM check (`zeitly-agent pam-check`, from `pam_exec`) asks the running agent over the
socket whether an account may log in. Any error allows the login.

## Who may do what

| Who | Authenticates with | May |
|---|---|---|
| Parent (app) | password → session cookie; first setup only from the home network or with the setup code from the server log | everything in `/api/v1`: kids, budgets, windows, requests, locks, messages, adding PCs |
| ntfy action link | one-time token in the URL | approve or decline one specific request |
| Agent | device token (in `/var/lib/zeitly/config.json`) over HTTPS with the server's certificate pinned by SHA-256 | report its own PC's usage, fetch its rules, ask for more time on behalf of a kid, download agent updates |
| New PC | one-time code from the app; the command pins the server's key | fetch the install script and the agent (`GET /install/{code}`), trade the code for a device token (`POST /api/agent/enroll`) |
| Server on a PC | SSH key, limited by `from=` to `ZEITLY_SSH_FROM` | install or remove the agent; passwords live only in memory for one run |
| Kid on the PC | Unix socket, UID from `SO_PEERCRED` | see their own status, ask for more time, mark messages read |

## Where the state lives

| State | Where | Owner |
|---|---|---|
| Kids, accounts, rules, time windows, usage per minute and app, requests, messages, events, parents, sessions | SQLite `zeitly.db` in `ZEITLY_DATA` (default `/data`), schema in `internal/server/store/migrations/` | server, source of truth |
| Agent API key pair and certificate, server SSH key | `ZEITLY_DATA` | server |
| Last rules from the server, warning/lock memory, network state, unsent minutes and events | `/var/lib/zeitly/` on each PC | agent; lets the PC enforce offline |
| Connection to the server (URL, token, certificate fingerprint) | `/var/lib/zeitly/config.json` | agent |
| Runtime: socket, PAM message | `/run/zeitly/` | agent |
| Agent binary and status window script | `/usr/lib/zeitly/` (`packaged` marker when installed from a package) | agent / package manager |
| App language and dismissed hints | the browser's `localStorage` (`zeitly.*` keys) | app |

The server is the source of truth for rules and usage; each agent keeps enough to
enforce on its own when the network is gone. Used minutes from every PC of a kid add up
on the server and come back in the rules as `used_min`, which is how one budget spans
several PCs.

## Further reading

- [docs/README.md](README.md): index of all docs and specs
- [api/openapi.yaml](api/openapi.yaml): the app's JSON API
- [install-server.md](install-server.md): running the server
- [releasing.md](releasing.md): versions, releases, packages
