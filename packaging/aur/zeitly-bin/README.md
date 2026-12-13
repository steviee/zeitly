# Arch package base `zeitly-bin`

`zeitly-agent-bin` and `zeitly-server-bin` from the prebuilt release tarballs: the
static Go binaries, nothing is compiled. Same files and behaviour as the source build in
[`../zeitly`](../zeitly); they provide and conflict with `zeitly-agent` and
`zeitly-server`.

The release workflow builds both for x86_64 and aarch64 with
[`../../build-bin-packages.sh`](../../build-bin-packages.sh) and attaches them to the
GitHub release; [`scripts/install-arch.sh`](../../../scripts/install-arch.sh) installs
them. `zeitly-agent.service`, `zeitly-agent.install` and `zeitly.hook` are links to the
files in `../zeitly`; for an AUR upload, copy them as real files.
