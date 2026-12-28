# Adding a PC with one command

Status: built.

## Goal

A freshly installed CachyOS PC has no SSH server running, a firewall in front of it and no
key of the zeitly server. Adding it should take one step on the PC and one in the app:

1. Open **Computers → Add computer** in the browser of the new PC and copy the command.
2. Paste it into a terminal and enter the administrator's password.
3. The app shows the PC; assign its accounts.

SSH and the package stay as alternatives, folded away on the same page.

## The command

```sh
curl -sSk --pinnedpubkey 'sha256//…' 'https://zeitly.lan:8443/install/<code>' | sudo sh
```

- `POST /api/v1/devices/enroll` creates the one-time code (120 bits, 30 minutes, in memory)
  and returns the command. `GET /api/v1/devices/enroll/{code}` tells the app whether a PC
  has used it, and which.
- The agent API's certificate is self-signed. curl still checks the pinned public key with
  `-k`, so neither script nor agent can come from another machine.
- `GET /install/{code}` returns the script and `GET /install/{code}/agent` the binary. Both
  need a valid code but do not use it up; only `POST /api/agent/enroll` does. Failed codes
  count towards the same limit as there. An error is answered with a script that prints
  the reason in the server's language, because the answer goes straight into a shell.
- The command works in bash and fish.

## The script

`internal/server/api/install.sh.tmpl`, POSIX sh, everything in `main` so that a script cut
off by a lost connection does nothing. In this order:

1. Refuse without root, on other architectures, and without pacman, systemd or GNOME.
2. Install `libnotify`, `zenity` and `networkmanager` if missing.
3. Download the agent and check its SHA-256. Up to here nothing about an installed agent
   has changed.
4. If the agent belongs to a pacman package, remove the package. Its `pre_remove` stops the
   service and plans `finish-remove` 20 seconds later; the script puts the new binary in
   place at once and cancels that timer. `/var/lib/zeitly` is not part of the package and
   stays.
5. Run `zeitly-agent enroll … --force`, which writes the configuration and the unit and
   starts the service.

Without the `packaged` marker the agent is a server-managed one: it writes its own unit
and pacman hook and updates itself from the server.

## A PC the server already knows

If the PC has a configuration for the same server (same certificate), `enroll` also sends
its device token. A valid code together with a known token keeps the device: same token,
same row in the database, so assignments, rules and history stay, and the agent keeps its
state (minutes not sent yet, warnings, locks). A pending "Remove agent" is dropped. The
token never goes to another server.

An unknown token (the PC was deleted in the app) or none gives a new device whose accounts
are not assigned yet. If the server refuses, the agent goes on with its old configuration.

A reinstalled PC has lost its token and becomes a new device; delete the old one in the app.

## Over SSH

- The password is used for the SSH login as well as for sudo. The key still works.
- If a known host shows another key, the app asks whether the PC was reinstalled, and only
  then forgets the old key (`forget_host_key`).
- Missing packages are installed; without systemd or GNOME nothing is.
