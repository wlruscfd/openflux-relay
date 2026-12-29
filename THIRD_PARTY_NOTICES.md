# Third-party notices

`internal/openflux/` is a source copy of selected public packages from OpenFlux public
release commit `5f59937e95c5e8796c678b3244bec48e5db063ba` (2026-12-25), pinned to local
upstream candidate `7927aee08da6a981b03f41d6bee8aa4b1f7467d2` (2026-12-28, nodetunnel close race fix):

- `transport/` and its public transport packages (`registry`, `dion`, `ktalk`, `ktalktls`,
  `yandex`, `mts`, `mailru`, `cupsonline`, `avito`, `oneme`, `okrelay`, `okturn`, `script`,
  `control`, etc.);
- `nodetunnel/`, `network/`, `netbind/`, `utils/`, `share/`.

The upstream copyright and license are in `LICENSE`, `COPYRIGHT` and `NOTICE` in this
repository. `internal/relay/scriptpkgs/*.flux` are the project-signed public script
packages for `bitrix`, `pruffme` and `bitrix-call` pinned from the public transport
catalog commit `a2c10c7a5a264ee3cb01590ef93390ca59815ccf`; their signatures are verified
against the project keys before use.

`sing-box` is not bundled. It is downloaded on demand from the official
`SagerNet/sing-box` GitHub release `v1.14.11` with a pinned SHA-256; `Caddy` for the
optional `provision` command is handled by `internal/provision` with its own pinned
release.
