# openflux-relay

[Русский](README.md) | **English**

Standalone PC exit / relay for Windows and Linux. Receives OpenFlux tunnel traffic from clients (`dion` by default, plus `mailru`, `cupsonline`, `avito`, `telemost`, `ktalk`, `ok`, `mts`, `script`, and bundled signed packages `bitrix`, `pruffme`, `bitrix-call`) and forwards it locally (`exit` with `--mode proxy` via gVisor or `--mode raw`) or through your own `sing-box` Naive+QUIC VPS (`naive`). Includes a native WPF desktop UI for Windows.

## Place in OpenFlux

- Embeds a pinned subset of public [openflux-server](https://github.com/wlruscfd/openflux-server) packages under `internal/openflux/` (tracked by [`UPSTREAM.json`](UPSTREAM.json)) and project-signed packages (`bitrix` 1.1.4, `pruffme` 1.3.2, `bitrix-call` 1.5.4) from [openflux-transports](https://github.com/wlruscfd/openflux-transports).
- `client-link` and the Windows GUI export simple manual profiles as `openflux://import?data=...` links compatible with [openflux-app](https://github.com/wlruscfd/openflux-app).

## Quick start

Build and run a non-root gVisor exit (`--mode proxy`):

```bash
go build -o openflux-relay ./cmd/openflux-relay

# On Unix the profile file must not be group/world-readable (chmod 600)
./openflux-relay exit --profile ./profile.conf

# Or pass the profile via stdin
cat profile.conf | ./openflux-relay exit --profile -

# Run the local end-to-end loopback self-test
./openflux-relay selftest
```

## Build and verification

```bash
go build ./...
go vet ./...
go test ./...
```

On Windows, build both the WPF desktop app (`OpenFluxRelay.exe`) and Windows/Linux CLI binaries (`openflux-relay.exe`, `openflux-relay`):

```powershell
powershell -ExecutionPolicy Bypass -File windows/build.ps1
```

Verify `internal/openflux/` against a local `openflux-server` checkout (`-Commit <sha>` to update):

```powershell
./tools/sync-openflux.ps1 -Check -Upstream ../server
```

## Layout

| Path | Purpose |
| --- | --- |
| `cmd/openflux-relay/` | CLI entry point (`exit`, `naive`, `singbox`, `provision`, `client-link`, `control`, `selftest`, `version`) |
| `internal/relay/` | Transport factory, `proxy`/`raw` exit modes, `sing-box` runner, bundled `.flux` packages |
| `internal/provision/` | SSH provisioning of a Naive+QUIC VPS (Caddy + `sing-box`) |
| `internal/openflux/` | Pinned public core snapshot from `UPSTREAM.json` (do not edit manually) |
| `windows/` | Native Windows WPF GUI (`OpenFluxRelay/`) and `build.ps1` |
| `docs/` | Detailed [commands (RU)](docs/commands.md) and [Windows GUI guide (RU)](docs/windows-gui.md) |
| `tools/` | `sync-openflux.ps1` sync tool alongside `UPSTREAM.json` |

## Documentation and limitations

- Subcommand details (`naive`, `singbox`, `provision`, `control`, `client-link`, profile formats) are documented in [docs/commands.md](docs/commands.md) (Russian).
- WPF build, DPAPI encrypted profile storage, and automated UI tests are in [docs/windows-gui.md](docs/windows-gui.md) (Russian).
- **No inline secrets in argv:** URLs, links, and profile JSON must be supplied via a protected file (`0600` on Unix) or `stdin` (`-`).
- **`naive` mode:** only runs with `--mode proxy` (`l4`). The `sing-box v1.14.11` (`libcronet`) binary is not bundled; it is downloaded separately with SHA-256 verification and never falls back to direct egress without `--allow-direct-fallback`.
- **Transports:** obsolete transports (`yandex`, `vyandex`/`volga`, `yandex_multistream`, `boards`, `oneme`/`max`, `direct`) are rejected.

## License

GNU General Public License v3.0 or later. See [LICENSE](LICENSE), [COPYRIGHT](COPYRIGHT), [NOTICE](NOTICE), and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
