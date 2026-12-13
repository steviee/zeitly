#!/usr/bin/env bash
# Build the prebuilt Arch packages (packaging/aur/zeitly-bin) from the release
# tarballs in a dist directory, for x86_64 and aarch64. Nothing is compiled:
# makepkg only repackages the static binaries, so one x86_64 Arch machine (or
# the archlinux container in the release workflow) builds both architectures.
#
#   packaging/build-bin-packages.sh <version> <dist-dir>
#
# Must run as a normal user on Arch (makepkg). Writes the .pkg.tar.zst files
# into <dist-dir>.
set -euo pipefail

ver=${1:?version, e.g. 0.1.0}
dist=$(realpath "${2:?dist directory with the release tarballs}")
src=$(dirname "$(realpath "$0")")/aur/zeitly-bin
[[ $ver != *-* ]] || { echo "pre-release $ver: no Arch packages (pkgver cannot contain '-')" >&2; exit 0; }

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
for arch in x86_64 aarch64; do
  b="$work/$arch"
  mkdir -p "$b"
  cp -L "$src"/* "$b/"
  sed -i "s/^pkgver=.*/pkgver=$ver/" "$b/PKGBUILD"
  cp "$dist"/zeitly-*-"$ver"-linux-"$arch".tar.gz "$b/"
  sed "s/^CARCH=.*/CARCH=\"$arch\"/" /etc/makepkg.conf > "$b/makepkg.conf"
  (cd "$b" && PKGDEST="$dist" makepkg --config makepkg.conf -f --noconfirm --nodeps)
done
ls -l "$dist"/*.pkg.tar.zst
