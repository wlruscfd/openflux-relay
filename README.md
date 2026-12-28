# openflux-relay

Консольный ПК-выход OpenFlux для Windows и Linux с нативным WPF-окном для Windows. Трафик клиентов приходит через выбранный транспорт и уходит в интернет с этого компьютера. Сервер и панель OpenFlux не нужны, права администратора в обычном режиме тоже.

По желанию исходящий трафик можно направить через отдельный `sing-box` с Naive+QUIC. `sing-box` в утилиту не встроен: она скачивает официальную сборку и проверяет её SHA-256.

## Место среди репозиториев

| Репозиторий | Связь |
| --- | --- |
| [openflux-server](https://github.com/wlruscfd/openflux-server) | Источник публичного ядра в `internal/openflux/` |
| [openflux-app](https://github.com/wlruscfd/openflux-app) | Android-клиент, который подключается к этому выходу и импортирует `openflux://import` |
| [openflux-transports](https://github.com/wlruscfd/openflux-transports) | Подписанные пакеты `bitrix`, `pruffme` и `bitrix-call` |

## Быстрый старт

```sh
go build -o openflux-relay ./cmd/openflux-relay
./openflux-relay selftest
./openflux-relay exit --profile profile.json
```

`selftest` проверяет выход внутри компьютера, без внешнего транспорта. Профиль читается из файла или stdin (`-`). Ссылки, токены и пароли в аргументах отклоняются. В Linux файл профиля должен быть закрыт от других пользователей: `chmod 600`. Для Windows GUI и импорта профиля в Android см. [docs/windows-gui.md](docs/windows-gui.md).

## Команды

| Команда | Что делает |
| --- | --- |
| `exit` | Выход через сеть этого ПК |
| `naive` | Выход через отдельный `sing-box` с Naive+QUIC. При сбое трафик напрямую не уходит |
| `singbox install`, `status`, `path` | Загрузка и проверка официальной сборки |
| `provision` | Настройка Naive+QUIC на своём сервере |
| `client-link` | Проверенная ссылка `openflux://import` для Android |
| `control` | Служебный stdin/stdout-протокол запуска и остановки для Windows GUI |
| `selftest` | Локальная проверка выхода |
| `version` | Версия |

Параметры, форматы профиля, поддерживаемые транспорты, протокол `control`/`client-link` и версии `sing-box` описаны в [docs/commands.md](docs/commands.md).

## Сборка и проверка

```sh
go vet ./...
go test ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o openflux-relay.exe ./cmd/openflux-relay
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o openflux-relay ./cmd/openflux-relay
```

Из корня рабочей папки те же бинарники собирает `../tools/Build-Component.ps1 -Component relay -Source openflux-relay -GoOs windows -GoArch amd64` (и `-GoOs linux`). GUI и оба CLI сразу собирает:

```powershell
powershell -ExecutionPolicy Bypass -File windows/build.ps1
```

## Структура

| Путь | Содержимое |
| --- | --- |
| `cmd/openflux-relay` | Точка входа, CLI, `control` и `client-link` |
| `internal/relay` | Выход, профили, запуск `sing-box`, встроенные пакеты |
| `internal/provision` | Установка на сервер по SSH, existing Caddy |
| `internal/openflux` | Копия публичного ядра, руками не менять |
| `windows/OpenFluxRelay` | WPF-окно серверной стороны Relay |
| `windows/build.ps1` | Сборка GUI, Windows CLI и Linux CLI |
| `UPSTREAM.json`, `tools/sync-openflux.ps1` | Коммит ядра, сверка и обновление копии |
| `docs/commands.md`, `docs/windows-gui.md` | Справочник команд и Windows GUI |

Проверить, что копия совпадает с закреплённым коммитом, можно при наличии локального репозитория сервера:

```powershell
./tools/sync-openflux.ps1 -Check -Upstream ../server
```

## Ограничения

- Режим `raw` требует root в Linux и WinDivert в Windows. Naive работает только с режимом `proxy`.
- Адреса loopback как цель соединения отклоняются.
- Ссылки `openflux://` с согласованием сессии не поддерживаются; `client-link` экспортирует только простые профили без секретов.
- WPF GUI работает под Windows; на Linux доступны CLI и `provision`.

## Лицензия

GNU GPL v3.0 или новее. Тексты и авторство: [LICENSE](LICENSE), [COPYRIGHT](COPYRIGHT), [NOTICE](NOTICE), [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
