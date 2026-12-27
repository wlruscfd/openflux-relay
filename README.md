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
openflux-relay client-link --profile FILE|-
openflux-relay control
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

### Нативный интерфейс Windows (WPF)

В каталоге `windows/OpenFluxRelay` находится нативное WPF-окно серверной стороны Relay для
Windows. Оно использует существующее ядро и CLI `openflux-relay.exe`; Windows/Linux CLI
продолжают работать как раньше.

Сборка:

```powershell
powershell -ExecutionPolicy Bypass -File windows/build.ps1
```

Результат: `dist/windows/OpenFluxRelay.exe` и `dist/windows/openflux-relay.exe` рядом (GUI
ищет CLI рядом с собой, через `OPENFLUX_RELAY_CLI` или в `bin\`), а также Linux CLI
`dist/linux/openflux-relay`. Для сборки GUI используется установленный WPF .NET Framework
4.x и компилятор C# (Visual Studio Build Tools Roslyn или системный csc); XAML-тема
`Theme.xaml` встроена в ресурсы.

Запуск: `dist\windows\OpenFluxRelay.exe`. Профили и настройки серверов хранятся локально в
`%LOCALAPPDATA%\OpenFluxRelay\gui\state.bin` (переопределяется `OPENFLUX_RELAY_GUI_DATA_DIR`):
файл зашифрован DPAPI для текущего пользователя и ограничен ACL. Профили переживают
перезапуск. Импорт клиентского профиля в главном окне отсутствует.

Возможности окна:

- список профилей выхода и создание профиля с полями выбранного транспорта (DION,
  Контур.Толк, МТС Линк, Телемост, Яндекс Документы/Волга/Мультипоток, Доски, Mail.ru,
  Cups.online, Avito, MAX, OK, Direct, Bitrix24, Pruffme, Bitrix24 Звонок);
- выход в интернет через этот ПК или через свой сервер Naive+QUIC (сервер выбирается из
  настроенных в форме «Настроить сервер»);
- запуск, остановка, индикация состояния и журнал. Запуск идёт через служебный режим CLI
  `openflux-relay control`: команда запуска с профилем передаётся JSON по stdin (секреты не
  попадают в argv), состояние «Работает» выставляется только после события готовности
  ядра `exit ready`, остановка передаёт `{"command":"stop"}` и дожидается завершения
  процесса/`sing-box` и очистки временных файлов. При закрытии окна активный процесс
  останавливается, а дочерние процессы удерживаются в Windows Job Object;
- журнал редактирует секреты (`quic://`, `openflux://` и поля `token/password/secret`);
- «Копировать для клиента» доступно только после проверки `openflux-relay client-link`:
  подтверждённая ссылка формируется в реальном формате текущего Android-клиента
  `openflux://import?data=<base64url-json>` (`ProfileDeepLink.parse`/intent
  `openflux://import`) с `mode: "manual"`, `transport` и `doc_url`. Поддерживаются простые
  профили без дополнительных параметров/секретов: DION, Контур.Толк, МТС Линк, Телемост,
  Яндекс Документы (`yandex`), Яндекс Волга (`volga`), Доски, Mail.ru, Cups.online, Avito,
  Bitrix24, Pruffme. Для `yandex` в payload передаётся пустой raw-transport, потому что
  текущий `ProfileDeepLink.parse` сопоставляет `ManualTransport.YANDEX` именно пустому
  значению (а строка `"yandex"` попадает в DYNAMIC). Для MAX/OK, `yandex_multistream`,
  Direct, `script`/Bitrix24 Звонка и профилей с токенами, сессиями, e2e, кодеками или
  параметрами кнопка недоступна с причиной. Панельные ключи Relay не выпускает; серверный
  `naive_link`, SSH-поля и секреты установки в клиентскую ссылку не входят;
- «Настроить сервер» вызывает существующий `openflux-relay provision` (`--plan`, затем
  только по явному нажатию «Установить» `--apply`) с авто-режимом Caddy (поддерживается
  существующий Caddy на общем 443 через managed import). Форма задаёт SSH-хост/порт/
  пользователя/ключ и домен; используется строгий `known_hosts`
  `%USERPROFILE%\.ssh\known_hosts`. План и результат показываются в форме; изменение полей
  инвалидирует план. Успешный результат сохраняет Naive-ссылку в защищённом локальном
  хранилище и добавляет сервер в список; секреты установки остаются в штатном
  `provision`/`access.json`;
- «sing-box» в нижней строке открывает отдельную проверку кэша `singbox status` и кнопку
  явной загрузки `singbox install`; автоматической загрузки и встраивания нет;
- анимации соответствуют `OpenFlux-Relay-Motion.md` (формы 120/160/100 мс, маршрут
  160/260 мс, маркер выбора 180 мс, результат проверки 120 мс, подтверждение копирования
  80/1000/120 мс), реализованы на WPF-анимациях по фактическим событиям, без WebView и
  фоновых циклов. При отключённых в Windows анимациях (`SystemParameters.ClientAreaAnimation`)
  пространственные переходы пропускаются, состояние и фокус обновляются сразу;
- клавиатурная навигация: Tab/стрелки, циклический фокус внутри форм, Esc закрывает форму
  и возвращает фокус вызвавшей кнопке.

Служебный протокол `control` и `client-link`:

```text
stdin:  {"command":"start","mode":"direct|naive","profile":{...}}
        {"command":"stop"}
stdout: {"event":"ready|log|error|stopped",...} (NDJSON)
client-link --profile - читает профиль из stdin и печатает {"available":bool,"link":"openflux://import?data=...","reason":"..."}
```

Формат `openflux://import?data=<base64url-json>` проверяется в `internal/relay` отдельным
воспроизводимым контрактным тестом: JSON содержит только безопасные поля `name`, `mode`
(`manual`), `control_url`, `key_token`, `transport`, `doc_url`, `max_token`, `max_uid`,
`mtu`, `dns_upstream`, `force_bootstrap_dns`, `auto_reconnect`; base64url без паддинга;
синтетический DION разбирается контрактным парсером, повторяющим `ProfileDeepLink.kt`, а
также проверяется в Win GUI после реальной записи в буфер обмена.

Проверки GUI: `OpenFluxRelay.exe --ui-test <каталог>` прогоняет локальные UI-сценарии
(создание/сохранение/чтение профилей, запуск/остановка/ошибка/смена профиля через реальный
CLI, анимации и reduced motion, размеры 650×520 и 850×550, клавиатура, форма сервера через
тестовый адаптер, отсутствие секретов в журнале) и сохраняет `ui-test-results.json` и
PNG-снимки. `--verify-store <каталог> <файл>` отдельным процессом читает сохранённые
профили. Реальный SSH-узел и чужие сессии эти проверки не затрагивают: сценарий формы
сервера использует локальный тестовый адаптер поверх того же интерфейса, а штатный
`provision` покрыт тестами Go (включая существующий Caddy).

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
