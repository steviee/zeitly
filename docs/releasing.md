# Versions and releases

## Version numbers

- zeitly uses [Semantic Versioning](https://semver.org/): git tags `vMAJOR.MINOR.PATCH`
  on `main`, starting with `v0.1.0`.
- **One version for everything.** The server ships the agent binary and updates the
  agents itself, and the parent app is embedded in the server. So server, agent and app
  always carry the same number.
- **Before 1.0** a new MINOR version may change the agent protocol, the API or the
  database in incompatible ways; a PATCH version never does. From 1.0 on, only a MAJOR
  version may.
- **Compatibility rule for packaged agents:** a server of version X.Y serves every agent
  of X.Y (any patch level). Agents from the AUR update with the system, not with the
  server, so they may lag a few patch versions behind.
- The binaries get the version at build time (`-X main.version=…`) from
  `git describe`, without the leading `v` (`make version`):
  - on a tag: `0.1.0`,
  - after a tag: `0.1.0-3-gabc1234` (three commits later),
  - with local changes: `…-dirty`,
  - without any tag: the short commit hash.
- Release candidates are tagged `v0.2.0-rc.1`; their GitHub release is marked as a
  pre-release and the image gets no `latest` tag.

## Making a release

1. Move the entries under `## [Unreleased]` in [CHANGELOG.md](../CHANGELOG.md) to a new
   section `## [0.1.0] - YYYY-MM-DD` and add its link at the bottom. Merge that via a PR.
2. Tag the merge commit on `main` and push the tag:
   ```bash
   git tag -a v0.1.0 -m "zeitly 0.1.0"
   git push origin v0.1.0
   ```
3. The [release workflow](../.github/workflows/release.yml) then checks that tag, `make
   version` and the changelog agree, runs the tests, and
   - builds `zeitly-agent-0.1.0-linux-x86_64.tar.gz`,
     `zeitly-server-0.1.0-linux-x86_64.tar.gz` and
     `zeitly-server-0.1.0-linux-aarch64.tar.gz` plus `sha256sums.txt` (`make app dist`),
   - creates a **draft** GitHub release with the changelog section as notes,
   - pushes the image `ghcr.io/steviee/zeitly:0.1.0` (plus `:0.1` and `:latest`) for
     linux/amd64 and linux/arm64.
4. Check the draft release and publish it on GitHub.
5. Update the AUR packages (below).

Installing and updating the server: [install-server.md](install-server.md).

## AUR packages

The PKGBUILD in [`packaging/aur/zeitly/`](../packaging/aur/zeitly) builds both packages
from the release's source tarball, with the same version:

- **zeitly-agent** (x86_64): the agent in `/usr/lib/zeitly/`, its systemd unit, a pacman
  hook and the marker `/usr/lib/zeitly/packaged`. With the marker the agent does not
  update itself and leaves unit and hook to the package. The PC connects with
  `zeitly-agent enroll` and a one-time code from the app; `pacman -R` runs
  `zeitly-agent uninstall` first, which takes back PAM, polkit and the rest.
- **zeitly-server** (x86_64, aarch64): the server as a systemd service, plus the x86_64
  agent it hands out over SSH. See [install-server.md](install-server.md#arch-linux).

The two do not depend on each other: the agent goes on the PCs, the server on the home
server. Both need the same version only so that the server can hand out its agent;
packaged agents of the same MINOR version work with the server (see above).

Updating the packages for a release (on an Arch machine):

```bash
cd packaging/aur/zeitly
# set pkgver=0.1.0, pkgrel=1
updpkgsums                     # fills in sha256sums, incl. the release tarball
makepkg -f && namcap PKGBUILD *.pkg.tar.zst
makepkg --printsrcinfo > .SRCINFO
```

Then copy all files of the directory except `README.md` into the AUR repository
(`ssh://aur@aur.archlinux.org/zeitly.git`), commit and push. Commit the updated
PKGBUILD here too.
