# openflux-relay

Лёгкая консольная утилита ПК-выхода OpenFlux для Windows и Linux. В обычном режиме она
поднимает standalone exit через публичный Go transport registry OpenFlux и l4-выход
(`proxy`, без root/администратора): трафик клиентов завершается на ПК и выходит через
обычную сеть ПК, без OpenFlux-сервера и панели. В режиме Naive+QUIC исходящие соединения
выхода идут через локальный loopback endpoint отдельно запущенного `sing-box` с
официальной зафиксированной сборкой и `libcronet`. `sing-box` не встраивается в бинарник
утилиты и не поставляется вместе с ним.

## Сборка и проверка

```sh
go build ./...
go test ./internal/relay ./cmd/openflux-relay ./internal/provision
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o openflux-relay.exe ./cmd/openflux-relay
GOOS=linux   GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o openflux-relay     ./cmd/openflux-relay
```

## Команды

```text
openflux-relay exit --profile FILE|- [--mode proxy|raw] [--mtu N] [--local-ip IP] [--debug]
openflux-relay naive --profile FILE|- --naive-profile FILE|- [--allow-direct-fallback] [options]
openflux-relay singbox install|status|path [--platform auto] [--cache-dir DIR] [--json]
openflux-relay provision [options]
openflux-relay selftest
openflux-relay version
```

### `exit`: обычный standalone exit

`--profile` читает транспортный профиль из защищённого файла или stdin (`-`). Ссылки,
URL, JSON и любые секреты нельзя передавать аргументами: такие значения отклоняются.
На Unix файл профиля должен быть недоступен группе и остальным (`chmod 600`); символические
ссылки отклоняются. Содержимое профиля, токены и URL не выводятся в логи.

По умолчанию используется `--mode proxy` — l4-режим: gVisor принимает TCP-потоки из
транспорта и переподключает их через сеть ПК; root/администратор не нужны. `--mode raw`
включает платформенный raw-socket режим (Linux — root и правило подавления RST; Windows —
WinDivert). Стандартные ограничения gVisor сохраняются, включая отклонение loopback-адресов
в качестве пункта назначения на боевом маршруте.

Поддерживаются штатные транспорты публичного registry: `yandex`, `vyandex` (`volga`),
`boards`, `mailru`, `cupsonline`, `avito`, `telemost`, `ktalk`, `dion`, `oneme` (`max`),
`ok`, `direct`, `script`, `mts`, `yandex_multistream`; официально подписанные встроенные
script-пакеты `bitrix`, `pruffme`, `bitrix-call` проверяются по подписи проекта.

Профиль может быть:

- JSON в формате мобильного профиля OpenFlux (`transport`, `doc_url`, `max_token`,
  `max_uid`, `doc_urls`, `tokens`, `session`, `avito_cookies`, `e2e_encryption`,
  `key_token`, `mtu`, ...);
- JSON с явными полями `transport`, `url`, `doc_url`, `params`, `codec`, `mtu`;
- INI-подобным `.conf` с секцией `[Transport "..."]` (`Type`, `URL`, `Params`, ...);
- простым `openflux://` профилем с одним классическим транспортом (negotiated/stream
  ссылки не поддерживаются).

### `naive`: выход через отдельный `sing-box` (Naive+QUIC)

`--naive-profile` (или поле `naive_link`/`naive_profile` в защищённом профиле) принимает
ссылку `quic://<user>:<pass>@<domain>:443#<label>` (алиас `naive+quic://`). Логин и пароль
читаются из файла/stdin, URL-декодируются и не попадают в argv, логи или ошибки.
`sing-box` запускается отдельным процессом с временным конфигом `0600` в приватном
каталоге; конфиг содержит только loopback `socks` inbound `127.0.0.1:<свободный порт>` и
`naive` outbound с `quic:true` и проверкой публичного TLS (`tls.server_name`).

Перед объявлением готовности утилита:

1. скачивает/проверяет официальную сборку `sing-box` (см. ниже);
2. проверяет `sing-box version`, теги `with_naive_outbound`/`with_purego` и наличие
   `libcronet`;
3. проверяет конфиг `sing-box check -c`;
4. запускает процесс, ждёт TCP-listen на loopback и (по умолчанию) выполняет тестовый
   HTTPS GET через SOCKS5 (`--naive-check-url`, по умолчанию `https://example.com/`;
   пустое значение отключает проверку);
5. при остановке завершает процесс, при таймауте убивает его, проверяет закрытие порта и
   удаляет временный конфиг.

Режим Naive работает только с `--mode proxy` (l4), чтобы трафик не мог обойти `sing-box`
через raw-socket. При отказе `sing-box`/Naive утилита завершается с ошибкой и не переводит
трафик напрямую. Прямой выход возможен только при явном `--allow-direct-fallback`.

### `singbox`: загрузка и кеш официальной сборки

Зафиксирован `sing-box v1.14.11` (purego-сборка с `libcronet`):

| Платформа | Архив | SHA-256 |
| --- | --- | --- |
| `windows-amd64` | `sing-box-1.14.11-windows-amd64.zip` | `8cccfc8e6c8f1fe5c52095f62140b86c0b507a94b94010db4281b7dec7c27405` |
| `windows-arm64` | `sing-box-1.14.11-windows-arm64.zip` | `a5f7c429fd35d258310f47ecd5a2ba94e1758dd41ae7ef2608072389010c3312` |
| `linux-amd64` | `sing-box-1.14.11-linux-amd64.tar.gz` | `4ee312005becc6cdb9315508f42238d2908eac62cde895d2000aa278ec7feeec` |
| `linux-arm64` | `sing-box-1.14.11-linux-arm64.tar.gz` | `ec4d676f4f92b6f75065eb9b8e5ea9a3f4181d0624ba1517b5bebd4409bf4182` |

Архивы скачиваются с официальных GitHub Releases SagerNet/sing-box, SHA-256 проверяется
до распаковки; из архива извлекаются только `sing-box`/`sing-box.exe` и
`libcronet.so`/`libcronet.dll`. Кеш хранится по платформе в пользовательском каталоге:
`<UserCacheDir>/openflux-relay/sing-box/1.14.11/<platform>/`; при повторном запуске
проверяются SHA-256 файлов и манифест `.verified.json`. `libcronet` остаётся рядом с
бинарником `sing-box`.

### `provision`: установка Naive+QUIC на сервер владельца

Команда делегирует `internal/provision` (реализация `relay-provision`): Caddy на TCP 443
отдаёт статический сайт/обратный прокси и TLS, `sing-box` `naive` inbound работает на
UDP/443 (Naive+QUIC), выбирается один из ~10 статических шаблонов при первой установке,
предусмотрены план/проверка/применение/откат. Использует те же зафиксированные версии
`sing-box v1.14.11` и `Caddy v2.11.9`. Секреты передаются через файл/stdin, не через argv.

### `selftest`: сквозная локальная проверка выхода

Поднимает локальный echo-сервер на не-loopback IPv4-адресе машины, поднимает exit в
режиме `proxy` через тестовый in-process транспорт, проводит SYN/данные через gVisor и
проверяет эхо. Loopback-адреса не используются намеренно: боевой gVisor-маршрут сохраняет
ограничение martian-пакетов для loopback. Дедлайн Dial — 8 секунд, общий — 15 секунд.

## Переиспользование публичного кода

Каталог `internal/openflux/` содержит выборочную копию публичного серверного кода
OpenFlux из релиза `5f59937` (public release 2026-12-25): `transport/registry` и штатные
транспорты, `nodetunnel`, `network`, `netbind`, `utils`, `share`; внутренняя карусель,
`server/internal`, панель и секреты не включены. Подпись/лицензия проекта сохранены в
`LICENSE`, `COPYRIGHT`, `NOTICE` и `THIRD_PARTY_NOTICES.md`.
