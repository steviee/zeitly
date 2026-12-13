# AUR package zeitly-agent (draft)

Not on the AUR yet. What is missing before the first upload, and how to update the
package for a release: [docs/releasing.md](../../../docs/releasing.md#aur-package-zeitly-agent)
and [issue #16](https://github.com/steviee/zeitly/issues/16).

The unit `zeitly-agent.service` must match `reconcile.UnitContent` (without the
"managed by zeitly" header), plus `ConditionPathExists` so it only starts once the PC is
connected to a server.
