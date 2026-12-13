# Arch package base `zeitly`

Not on the AUR yet (it does not accept new accounts at the moment). Every release has
prebuilt packages from [`../zeitly-bin`](../zeitly-bin), which
[`scripts/install-arch.sh agent|server`](../../../scripts/install-arch.sh) installs. This
directory builds from source (`install-arch.sh --source`), or by hand:

```bash
makepkg -s
sudo pacman -U zeitly-agent-*.pkg.tar.zst     # on a kid's PC
sudo pacman -U zeitly-server-*.pkg.tar.zst    # on the server
```

One PKGBUILD, two packages of the same version:

- **zeitly-agent** for the kids' PCs (x86_64, GNOME). It installs the agent, its systemd
  unit, a pacman hook and the marker `/usr/lib/zeitly/packaged`, so the agent does not
  update itself. The PC connects to the server with `zeitly-agent enroll` and a one-time
  code from the app. `pacman -R zeitly-agent` takes back all its changes first.
- **zeitly-server** for the home server (x86_64 or aarch64, e.g. a Raspberry Pi): the
  server with the parent app as a systemd service (user `zeitly`, data in
  `/var/lib/zeitly-server`, settings in `/etc/zeitly/server.env`), plus the matching
  x86_64 agent binary for adding PCs over SSH.

How to update and upload the packages for a release:
[docs/releasing.md](../../../docs/releasing.md#aur-packages). Server setup:
[docs/install-server.md](../../../docs/install-server.md).

`zeitly-agent.service` must match `reconcile.UnitContent` (without the "managed by
zeitly" header) plus `ConditionPathExists`, so it only starts once the PC is connected;
a Go test checks that.
