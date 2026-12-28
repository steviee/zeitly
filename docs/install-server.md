# Setting up the zeitly server

The server is one program: the parent app, the API for the agents on the PCs and a
SQLite database. It needs very little (a Raspberry Pi is plenty) and should run
**inside your home network**, always on. This guide shows the common ways to run it:

| Where | How | Section |
|---|---|---|
| Any Linux machine with Docker (mini PC, NAS, home server) | Docker image | [Docker](#docker) |
| Debian/Ubuntu machine or VM in your home network | Docker, or without Docker | [Debian or Ubuntu](#debian-or-ubuntu) |
| Raspberry Pi 4/5 (64-bit OS) | Docker image or arm64 binary | [Raspberry Pi](#raspberry-pi) |
| Proxmox | LXC container | [Proxmox](#proxmox-lxc-container) |
| Without Docker, any systemd Linux | release tarball | [Without Docker](#without-docker-systemd) |
| Arch Linux | package `zeitly-server` | [Arch Linux](#arch-linux) |

Afterwards: [first start](#first-start), [adding PCs](#adding-pcs),
[updates and backups](#updates-and-backups).

## What the server needs

- **Two ports.** `8080` serves the parent app (HTTP). `8443` is the API for the agents
  (HTTPS with a self-signed certificate that the agents pin). Every PC must reach `8443`;
  your phone and browsers reach `8080`. Never forward `8443` to the internet.
- **A fixed address.** Give the machine a fixed IP in your router (DHCP reservation) or a
  name in your home network, e.g. `zeitly.lan`. The PCs store the agent address when
  they are added, so it should not change.
- **Two settings** with that address:
  - `ZEITLY_PUBLIC_URL`, the app as seen from your home network, e.g.
    `http://zeitly.lan:8080` (links in push messages point here),
  - `ZEITLY_AGENT_URL`, the agent API as the PCs reach it, e.g.
    `https://zeitly.lan:8443`.
- **A data directory** that survives updates. It holds the database, the server's
  certificate and its SSH key. If the certificate is lost, every PC has to be added
  again: back it up (see [below](#updates-and-backups)).

All settings:

| Variable | Meaning | Default |
|---|---|---|
| `ZEITLY_PUBLIC_URL` | Address of the app in your home network | – |
| `ZEITLY_AGENT_URL` | Address of the agent API for the PCs | – (adding PCs is off without it) |
| `ZEITLY_HTTP` | Listen address of the app | `:8080` |
| `ZEITLY_HTTP_BIND` | Docker Compose only: host address the app's port is published on | `0.0.0.0` |
| `ZEITLY_AGENT_HTTPS` | Listen address of the agent API | `:8443` |
| `ZEITLY_TRUSTED_PROXY` | IPs/CIDRs of a reverse proxy in front of the app | – |
| `ZEITLY_SSH_FROM` | Only accept the server's SSH key on the PCs from these IPs/CIDRs | – |
| `ZEITLY_DATA` | Data directory | `/data` (Docker), `/var/lib/zeitly-server` (service) |
| `ZEITLY_BIN` | Directory with the agent binary `zeitly-agent-<version>` | set by image and package |
| `TZ` | Time zone for days, resets and time windows | `Europe/Berlin` in the image |

## Docker

Works on any 64-bit Linux with Docker (x86_64 or arm64). The image
`ghcr.io/steviee/zeitly` is built for every release.

1. Create a directory, e.g. `/opt/zeitly`, with this `compose.yaml` (the same as
   [`deploy/docker-compose.image.yml`](../deploy/docker-compose.image.yml)):

   ```yaml
   services:
     zeitly:
       image: ghcr.io/steviee/zeitly:${ZEITLY_VERSION:-latest}
       restart: unless-stopped
       ports:
         - "${ZEITLY_HTTP_BIND:-0.0.0.0}:8080:8080" # parent app
         - "8443:8443" # agent API, home network only
       environment:
         ZEITLY_PUBLIC_URL: "${ZEITLY_PUBLIC_URL}"
         ZEITLY_AGENT_URL: "${ZEITLY_AGENT_URL}"
         ZEITLY_TRUSTED_PROXY: "${ZEITLY_TRUSTED_PROXY:-}"
         TZ: "${TZ:-Europe/Berlin}"
       volumes:
         - zeitly-data:/data
   volumes:
     zeitly-data:
   ```

2. Put your addresses into `.env` next to it:

   ```bash
   ZEITLY_PUBLIC_URL=http://192.168.1.10:8080
   ZEITLY_AGENT_URL=https://192.168.1.10:8443
   # ZEITLY_VERSION=0.2.0   # pin a version instead of latest
   ```

3. Start it and look at the log:

   ```bash
   docker compose up -d
   docker compose logs -f
   ```

Continue with the [first start](#first-start).

To build the image from the source instead (e.g. for changes of your own), use
[`deploy/docker-compose.yml`](../deploy/docker-compose.yml):
`docker compose -f deploy/docker-compose.yml up -d --build`.

## Debian or Ubuntu

For a mini PC, an old laptop or a VM in your home network (Debian 12/13, Ubuntu 22.04
or newer). "VPS" here means a machine in your home network: a server at a hosting
company outside it only works if the PCs reach it through a VPN such as WireGuard or
Tailscale, because the agents need port `8443`.

**With Docker** (simplest):

```bash
sudo apt update
sudo apt install docker.io docker-compose-v2   # Debian 13 / Ubuntu 24.04
# Debian 12: install Docker from Docker's own repository instead
#            (https://docs.docker.com/engine/install/debian/)
```

Then follow [Docker](#docker).

**Without Docker:** follow [Without Docker](#without-docker-systemd) with the
`x86_64` tarball.

## Raspberry Pi

A Raspberry Pi 4 or 5 with a **64-bit** Raspberry Pi OS (Bookworm or newer) is enough;
the server uses a few tens of MB of memory. 32-bit systems are not supported.

- **With Docker:** install Docker with `curl -fsSL https://get.docker.com | sh` (or from
  Docker's repository), then follow [Docker](#docker). The image has an arm64 variant;
  Docker picks it by itself.
- **Without Docker:** follow [Without Docker](#without-docker-systemd) with the
  `aarch64` tarball.

The server still hands out the x86_64 agent to the PCs; the tarball and the image
contain it.

Use a good SD card or, better, an SSD, and keep a [backup](#updates-and-backups) of the
data directory.

## Proxmox (LXC container)

A small Debian container is enough: 1 core, 512 MB RAM, 4 GB disk.

1. In the Proxmox shell, download the Debian 13 template and create the container
   (adjust ID, storage and network):

   ```bash
   pveam update
   pveam download local debian-13-standard_13.1-1_amd64.tar.zst   # see pveam available
   pct create 120 local:vztmpl/debian-13-standard_13.1-1_amd64.tar.zst \
     --hostname zeitly --cores 1 --memory 512 --rootfs local-lvm:4 \
     --net0 name=eth0,bridge=vmbr0,ip=dhcp --unprivileged 1 --onboot 1
   pct start 120
   pct enter 120
   ```

   Give the container a fixed IP (DHCP reservation in your router, or `ip=` above).

2. Inside the container, either:
   - **without Docker** (recommended in LXC): follow
     [Without Docker](#without-docker-systemd); or
   - **with Docker:** turn on `nesting` and `keyctl` for the container first
     (`pct set 120 --features nesting=1,keyctl=1`, then restart it), install
     Docker as under [Debian or Ubuntu](#debian-or-ubuntu) and follow [Docker](#docker).

A full VM works as well; then treat it like any [Debian](#debian-or-ubuntu) machine.

## Without Docker (systemd)

The release tarballs contain the server, the agent it hands out, a systemd unit, a
settings file and this guide (`docs/`). Replace `0.2.0` with the current version and pick `x86_64` or `aarch64`.

```bash
VERSION=0.2.0
ARCH=x86_64        # or aarch64 (Raspberry Pi)
BASE=https://github.com/steviee/zeitly/releases/download/v$VERSION
curl -fLO $BASE/zeitly-server-$VERSION-linux-$ARCH.tar.gz
curl -fLO $BASE/sha256sums.txt
sha256sum -c --ignore-missing sha256sums.txt
tar xzf zeitly-server-$VERSION-linux-$ARCH.tar.gz
cd zeitly-server-$VERSION-linux-$ARCH

sudo install -Dm755 zeitly-server /usr/bin/zeitly-server
sudo install -Dm755 bin/zeitly-agent-$VERSION /usr/lib/zeitly-server/bin/zeitly-agent-$VERSION
sudo install -Dm644 zeitly-server.sysusers /usr/lib/sysusers.d/zeitly-server.conf
sudo systemd-sysusers
sudo install -Dm644 zeitly-server.service /etc/systemd/system/zeitly-server.service
sudo install -Dm640 zeitly-server.env /etc/zeitly/server.env
sudo nano /etc/zeitly/server.env        # set ZEITLY_PUBLIC_URL and ZEITLY_AGENT_URL
sudo systemctl daemon-reload
sudo systemctl enable --now zeitly-server
journalctl -u zeitly-server -f
```

The service runs as user `zeitly` and keeps its data in `/var/lib/zeitly-server`.

## Arch Linux

Every GitHub release has ready Arch packages for x86_64 and aarch64
(`zeitly-server-bin`, `zeitly-agent-bin`), with the docs in `/usr/share/doc`. No
compiler is needed. The packages are not on the AUR yet.

The script [`scripts/install-arch.sh`](../scripts/install-arch.sh) installs the newest
release's package after checking its checksum (run it as your normal user; it uses
sudo for pacman):

```bash
curl -fsSL https://raw.githubusercontent.com/steviee/zeitly/main/scripts/install-arch.sh | bash -s -- server
sudoedit /etc/zeitly/server.env
sudo systemctl enable --now zeitly-server
```

Or install the package from the [release page](https://github.com/steviee/zeitly/releases)
directly, e.g. `sudo pacman -U https://github.com/steviee/zeitly/releases/download/v0.2.0/zeitly-server-bin-0.2.0-1-x86_64.pkg.tar.zst`.
To build from source instead: `install-arch.sh server --source`, or `makepkg -s` in
[`packaging/aur/zeitly`](../packaging/aur/zeitly).

Files and paths are the same as in [Without Docker](#without-docker-systemd).

## First start

1. Open the app from your home network, e.g. `http://192.168.1.10:8080`, and create the
   first parent login. From outside the home network this only works with the one-time
   link `/setup?code=…` from the server log.
2. On your phone, add the app to the home screen ("Add to Home Screen" / "Install app").
3. Optional: **Settings → Notifications (ntfy)** for push messages with +15 / +30 / No.

**Reverse proxy (optional).** To use the app with HTTPS or from outside, put a reverse
proxy (Caddy, nginx, Traefik) in front of port `8080` only and set
`ZEITLY_TRUSTED_PROXY` to the proxy's IP. zeitly then uses the real client address for
login throttling, sets secure cookies and HSTS, and allows the first setup only from the
home network. Port `8443` stays inside the home network. If the proxy runs on the same
machine, let the app listen on localhost only, so nobody in the home network uses it
over plain HTTP: `ZEITLY_HTTP_BIND=127.0.0.1` in `.env` with Docker,
`ZEITLY_HTTP=127.0.0.1:8080` in `/etc/zeitly/server.env` without. A minimal Caddyfile:

```
zeitly.example.org {
    reverse_proxy 192.168.1.10:8080
}
```

## Adding PCs

The PCs run CachyOS (or, untested, Arch Linux) with GNOME.

**With one command** (recommended, works right after installing the PC):

1. Open zeitly in the browser of the PC: **Computers → Add computer**.
2. Copy the command, paste it into a terminal on the PC and enter the password of the
   administrator account:

   ```bash
   curl -sSk --pinnedpubkey 'sha256//…' 'https://192.168.1.10:8443/install/…' | sudo sh
   ```

3. The app shows the PC. Assign its accounts to your kids.

The command works once, for 30 minutes. It checks the server's key, fetches the agent from
your server, installs missing packages and connects the PC. The PC only needs to reach
port `8443`; nothing on it has to be open. From then on the server updates the agent.

On a PC that already has zeitly, the command renews the agent and keeps accounts, rules and
history. It also replaces an installed `zeitly-agent` package, so that the server updates
the agent instead of pacman. A PC that was reinstalled shows up as a new computer; remove
the old one on its page.

**Over SSH:** the same page, **Over SSH instead**. The PC needs a running SSH server that
its firewall lets through (`sudo systemctl enable --now sshd`, `sudo ufw allow ssh`).
Enter its name and an administrator account with its password, or add the server's SSH
key to the account first. The server installs the agent and keeps it up to date.

**With the package:** for PCs where pacman should update the agent. Install the package of
the newest release as your normal user (not on the AUR yet):

```bash
curl -fsSL https://raw.githubusercontent.com/steviee/zeitly/main/scripts/install-arch.sh | bash -s -- agent
```

Then open **Computers → Add computer → The zeitly-agent package is installed** and run the
command shown there. `sudo pacman -R zeitly-agent` takes back all changes.

## Updates and backups

**Updating:**

- Docker: `docker compose pull && docker compose up -d` (or set `ZEITLY_VERSION` to the
  new version first).
- Without Docker: install the new tarball as above, remove the old
  `/usr/lib/zeitly-server/bin/zeitly-agent-<old version>`, then
  `sudo systemctl restart zeitly-server`.
- Arch: run `scripts/install-arch.sh` again (it installs the newest release), or update
  with the system once the packages are on the AUR.

PCs added over SSH update their agent by themselves within a few minutes. PCs with the
package update with pacman; a server of version X.Y works with every agent of X.Y.

**Backups:** the data directory is all that matters (`zeitly.db`, the certificate and
the SSH key). Stop the server for a consistent copy, or use `sqlite3 zeitly.db
".backup copy.db"` while it runs.

- Docker: `docker run --rm -v zeitly_zeitly-data:/data -v "$PWD":/backup alpine tar czf /backup/zeitly-data.tgz -C /data .`
  (the volume name is `<directory>_zeitly-data`; see `docker volume ls`).
- Without Docker or Arch: `sudo tar czf zeitly-data.tgz -C /var/lib/zeitly-server .`

To move the server to another machine, restore the data directory there and keep the
same address (or change `ZEITLY_AGENT_URL` and add the PCs again).
