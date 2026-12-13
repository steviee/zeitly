#!/usr/bin/env bash
# Install the zeitly Arch packages straight from the GitHub repository, while
# they are not on the AUR yet.
#
#   curl -fsSL https://raw.githubusercontent.com/steviee/zeitly/main/scripts/install-arch.sh | bash -s -- agent
#   curl -fsSL https://raw.githubusercontent.com/steviee/zeitly/main/scripts/install-arch.sh | bash -s -- server
#
# By default it installs the prebuilt package of the newest GitHub release
# (zeitly-agent-bin / zeitly-server-bin, built from packaging/aur/zeitly-bin):
# no compiler, Go or Node needed; the download is checked against the
# release's sha256sums.txt.
#
# Options:
#   agent | server   which package to install (on a kid's PC / on the server)
#   --source         build from source instead (packaging/aur/zeitly; installs
#                    git, base-devel, go, nodejs); also used when there is no
#                    published release yet
#   --ref <ref>      release tag (or, with --source, a branch) to install
#                    (default: the newest release tag)
#   --keep           keep the build directory
#
# Run it as your normal user, not as root: makepkg refuses root, and the
# script asks sudo only for pacman. See docs/install-server.md.
set -euo pipefail

# Everything runs from main, called on the last line: with "curl ... | bash"
# bash has read the whole script before anything runs.
main() {

REPO=${ZEITLY_REPO:-https://github.com/steviee/zeitly.git}
RELEASES=${ZEITLY_RELEASES:-https://github.com/steviee/zeitly/releases/download}
what=""
ref=""
mode=bin
keep=0

die() { echo "zeitly: $*" >&2; exit 1; }
usage() {
  echo "usage: install-arch.sh agent|server [--source] [--ref <tag or branch>] [--keep]"
  echo "  agent   on a kid's PC;  server   on the home server"
  exit 2
}

while [[ $# -gt 0 ]]; do
  case $1 in
    agent|server) what=$1 ;;
    --source) mode=source ;;
    --ref) [[ $# -ge 2 ]] || die "--ref needs a value"; ref=$2; shift ;;
    --keep) keep=1 ;;
    -h|--help) usage ;;
    *) die "unknown argument: $1 (use agent or server)" ;;
  esac
  shift
done
[[ -n $what ]] || die "say what to install: agent (on a kid's PC) or server"
[[ $EUID -ne 0 ]] || die "run this as your normal user, not as root (it uses sudo for pacman)"
if ! command -v pacman >/dev/null || ! command -v makepkg >/dev/null; then
  die "this needs Arch Linux or an Arch-based system (pacman, makepkg)"
fi
arch=$(uname -m)
case $arch in
  x86_64) ;;
  aarch64) [[ $what == server ]] || die "the agent runs on x86_64 only" ;;
  *) die "not supported: $arch" ;;
esac

if [[ -z $ref ]]; then
  command -v git >/dev/null || sudo pacman -S --needed --noconfirm git
  ref=$(git ls-remote --tags --refs --sort=-v:refname "$REPO" 'v[0-9]*' | head -n1 | sed 's|.*refs/tags/||')
  if [[ -z $ref ]]; then
    echo "==> No release yet: building from the source of main"
    ref=main
    mode=source
  fi
fi

work=$(mktemp -d -t zeitly-build.XXXXXX)
cleanup() {
  if [[ $keep -eq 1 ]]; then
    echo "==> Build directory kept: $work"
  else
    rm -rf -- "$work"
  fi
}
trap cleanup EXIT

if [[ $mode == bin ]]; then
  [[ $ref == v[0-9]* ]] || die "prebuilt packages exist only for release tags like v0.1.0 (or use --source)"
  ver=${ref#v}
  pkgname=zeitly-$what-bin
  echo "==> Downloading the prebuilt package from release $ref"
  if ! curl -fsSL -o "$work/sha256sums.txt" "$RELEASES/$ref/sha256sums.txt"; then
    echo "==> Release $ref has no prebuilt files (not published yet?): building from source"
    mode=source
  else
    pkgfile=$(grep -oE "$pkgname-$ver-[0-9]+-$arch\.pkg\.tar\.zst" "$work/sha256sums.txt" | head -n1 || true)
    [[ -n $pkgfile ]] || die "release $ref has no $pkgname package for $arch (or use --source)"
    curl -fSL --progress-bar -o "$work/$pkgfile" "$RELEASES/$ref/$pkgfile" || die "download failed: $pkgfile"
    (cd "$work" && grep " $pkgfile\$" sha256sums.txt | sha256sum -c -) || die "checksum mismatch, nothing installed"
    pkgdir=$work
    pkgver=$ver
  fi
fi

if [[ $mode == source ]]; then
  echo "==> Installing git and base-devel if missing (sudo)"
  sudo pacman -S --needed --noconfirm git base-devel
  echo "==> Fetching zeitly $ref"
  git clone --quiet --depth 1 --branch "$ref" "$REPO" "$work/zeitly"
  pkgdir="$work/zeitly/packaging/aur/zeitly"
  pkgver=$(sed -n 's/^pkgver=//p' "$pkgdir/PKGBUILD")
  pkgname=zeitly-$what
  # The PKGBUILD downloads the release's source tarball. Put the checked-out
  # source there under the same name instead, so any tag or branch builds.
  git -C "$work/zeitly" archive --format=tar.gz --prefix="zeitly-$pkgver/" HEAD > "$pkgdir/zeitly-$pkgver.tar.gz"
  echo "==> Building from source (makepkg asks sudo for go, nodejs and npm)"
  (cd "$pkgdir" && makepkg -s --noconfirm --needed)
fi

shopt -s nullglob
pkgs=("$pkgdir/$pkgname-$pkgver"-*.pkg.tar.zst)
[[ ${#pkgs[@]} -gt 0 ]] || die "makepkg built no $pkgname package"
pkg=${pkgs[0]}

args=(-U "$pkg")
if [[ $what == agent && -e /usr/lib/zeitly/zeitly-agent ]] && ! pacman -Qo /usr/lib/zeitly/zeitly-agent >/dev/null 2>&1; then
  # An agent installed over SSH from the app: the package takes over its files.
  echo "==> Replacing the agent installed over SSH"
  args+=(--overwrite '/usr/lib/zeitly/*')
fi
echo "==> Installing $(basename "$pkg") (sudo)"
if [[ -t 0 ]]; then
  sudo pacman "${args[@]}"
elif { : </dev/tty; } 2>/dev/null; then
  # /dev/tty can be readable but still fail to open (ENXIO) when there is
  # no controlling terminal, e.g. ssh without -t; so try to open it.
  # Run as "curl ... | bash": pacman's questions go to the terminal, not
  # to the pipe.
  # shellcheck disable=SC2024 # the redirect is meant for the user, not root
  sudo pacman "${args[@]}" </dev/tty
else
  sudo pacman --noconfirm "${args[@]}"
fi

echo
if [[ $what == agent ]]; then
  cat <<'MSG'
Done. Now connect this PC to your zeitly server:
  in the app: Computers -> Add computer -> Installed from a package -> Show command,
  then run the command shown there on this PC (sudo zeitly-agent enroll ...).
MSG
else
  cat <<'MSG'
Done. Now set the server's addresses and start it:
  sudoedit /etc/zeitly/server.env        # ZEITLY_PUBLIC_URL and ZEITLY_AGENT_URL
  sudo systemctl enable --now zeitly-server
  journalctl -u zeitly-server -f
See https://github.com/steviee/zeitly/blob/main/docs/install-server.md
MSG
fi
}

main "$@"
