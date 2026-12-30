# openflux-relay

**Русский** | [English](README.en.md)

Автономная серверная сторона выхода OpenFlux (relay / exit) для ПК на Windows и Linux: принимает туннельный трафик OpenFlux от клиентов и выпускает его локально (`exit`, режим `proxy` на gVisor или `raw`) либо через собственный сервер `sing-box` Naive+QUIC (`naive`). Поддерживает нативный графический интерфейс WPF для Windows.

## Место в OpenFlux

- Использует публичный срез пакетов из [openflux-server](https://github.com/wlruscfd/openflux-server) (`internal/openflux/`, ревизия зафиксирована в [`UPSTREAM.json`](UPSTREAM.json)) и подписанные JS-пакеты (`bitrix` 1.1.4, `pruffme` 1.3.2, `bitrix-call` 1.5.4) из [openflux-transports](https://github.com/wlruscfd/openflux-transports).
- Транспорт по умолчанию — `dion`; также поддерживаются `mailru`, `cupsonline`, `avito`, `telemost`, `ktalk`, `ok`, `mts`, `script` и встроенные подписанные пакеты (`bitrix`, `pruffme`, `bitrix-call`).
- Команда `client-link` и Windows GUI экспортируют простые ручные профили в ссылку `openflux://import?data=...` для [openflux-app](https://github.com/wlruscfd/openflux-app).

## Быстрый старт

Сборка и запуск локального выхода без root (`--mode proxy`):

```bash
go build -o openflux-relay ./cmd/openflux-relay

# На Unix файл профиля не должен быть доступен группе/остальным (chmod 600)
./openflux-relay exit --profile ./profile.conf

# Альтернативно передать профиль через stdin, чтобы не светить пути
cat profile.conf | ./openflux-relay exit --profile -

# Сквозная локальная самопроверка выхода
./openflux-relay selftest
```

## Сборка и проверка

```bash
go build ./...
go vet ./...
go test ./...
```

На Windows сборка WPF-интерфейса (`OpenFluxRelay.exe`) вместе с CLI для Windows (`openflux-relay.exe`) и Linux:

```powershell
powershell -ExecutionPolicy Bypass -File windows/build.ps1
```

Сверка замороженной копии ядра с публичным `openflux-server` (читает без записи; `-Commit <sha>` для обновления):

```powershell
./tools/sync-openflux.ps1 -Check -Upstream ../server
```

## Структура репозитория

| Путь | Назначение |
| --- | --- |
| `cmd/openflux-relay/` | Точка входа CLI (`exit`, `naive`, `singbox`, `provision`, `client-link`, `control`, `selftest`, `version`) |
| `internal/relay/` | Фабрика транспортов, выход `proxy`/`raw`, оркестрация `sing-box` и встроенные `.flux` |
| `internal/provision/` | SSH-развёртывание Naive+QUIC сервера (Caddy + `sing-box`) |
| `internal/openflux/` | Копия публичного среза ядра из `UPSTREAM.json` (не править вручную) |
| `windows/` | Исходники WPF GUI (`OpenFluxRelay/`) и скрипт сборки `build.ps1` |
| `docs/` | Подробные [команды](docs/commands.md) и описание [Windows GUI](docs/windows-gui.md) |
| `tools/` | `sync-openflux.ps1` и настройки синхронизации в `UPSTREAM.json` |

## Документация и ограничения

- Полное описание подкоманд (`naive`, `singbox`, `provision`, `control`, `client-link`, формат профилей) — в [docs/commands.md](docs/commands.md).
- Сборка, хранение профилей через DPAPI и UI-тесты — в [docs/windows-gui.md](docs/windows-gui.md).
- **Секреты в аргументах запрещены:** ссылки/JSON/URL должны поступать через файл (`0600` на Unix) или `stdin`.
- **Режим `naive`:** работает только с `--mode proxy`; бинарник `sing-box v1.14.11` (`libcronet`) не встраивается и загружается отдельно с проверкой SHA-256. Прямой выход при отказе возможен только с явным `--allow-direct-fallback`.
- **Транспорты:** устаревшие типы (`yandex`, `vyandex`/`volga`, `yandex_multistream`, `boards`, `oneme`/`max`, `direct`) отклоняются.

## Лицензия

GNU General Public License v3.0 or later. См. [LICENSE](LICENSE), [COPYRIGHT](COPYRIGHT), [NOTICE](NOTICE) и [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
