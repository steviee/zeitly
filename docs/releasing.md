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
   - builds `zeitly-agent-0.1.0-linux-x86_64.tar.gz` and
     `zeitly-server-0.1.0-linux-x86_64.tar.gz` plus `sha256sums.txt` (`make app dist`),
   - creates a **draft** GitHub release with the changelog section as notes,
   - pushes the image `ghcr.io/steviee/zeitly:0.1.0` (plus `:0.1` and `:latest`).
4. Check the draft release and publish it on GitHub.
5. Update the AUR package (below).

On the server: set `ZEITLY_VERSION=0.1.0` and use the image from GHCR, or keep building
from source with `docker compose … up -d --build`.

## AUR package `zeitly-agent`

The PKGBUILD lives in [`packaging/aur/zeitly-agent/`](../packaging/aur/zeitly-agent).
It builds the agent from the release's source tarball, installs it to
`/usr/lib/zeitly/zeitly-agent` with a systemd unit and a marker file
`/usr/lib/zeitly/packaged`.

**Still a draft:** before the first upload the agent needs a package mode, see
[issue #16](https://github.com/steviee/zeitly/issues/16): no self-update when the
marker exists, the unit from the package instead of one in `/etc/systemd/system`,
connecting to the server without SSH, and a clean `pacman -R`.

Updating the package for a release (on an Arch machine):

```bash
cd packaging/aur/zeitly-agent
# set pkgver=0.1.0, pkgrel=1
updpkgsums                     # fills in sha256sums from the release tarball
makepkg -f && namcap PKGBUILD *.pkg.tar.zst
makepkg --printsrcinfo > .SRCINFO
```

Then copy `PKGBUILD`, `.SRCINFO`, `zeitly-agent.install` and `zeitly-agent.service`
into the AUR repository (`ssh://aur@aur.archlinux.org/zeitly-agent.git`), commit and
push. Commit the same PKGBUILD here too.
