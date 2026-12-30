# Third-party notices

`internal/openflux/` is a source copy of selected public packages from OpenFlux public
release commit `5f59937e95c5e8796c678b3244bec48e5db063ba` (2026-12-25), synced to
`openflux-server` `main` commit `d031a60d0866f448e31ce7b71fe919746d79ee3a` (2026-12-30):

- `transport/` and its public transport packages (`registry`, `dion`, `ktalk`, `ktalktls`,
  `yandex` (Telemost only), `mts`, `mailru`, `cupsonline`, `avito`, `okrelay`, `okturn`,
  `script`, `control`, etc.);
- `nodetunnel/`, `network/`, `netbind/`, `utils/`, `share/`.

The upstream copyright and license are in `LICENSE`, `COPYRIGHT` and `NOTICE` in this
repository. `internal/relay/scriptpkgs/*.flux` are the project-signed public script
packages for `bitrix` (1.1.4), `pruffme` (1.3.2) and `bitrix-call` (1.5.4) pinned from the
public transport catalog commit `26e16e50f617e1be223c9ac04add31d4023e2e4d` (2026-12-30);
their signatures are verified against the project keys before use.

`sing-box` is not bundled. It is downloaded on demand from the official
`SagerNet/sing-box` GitHub release `v1.14.11` with a pinned SHA-256; `Caddy` for the
optional `provision` command is handled by `internal/provision` with its own pinned
release.
