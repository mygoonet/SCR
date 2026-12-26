# fixstart — почему плагин не подписывает (2026-12-26)

## Симптом
Подписание доходит до UI-пути (`«Подписать»: CLICKED-synth`), модалка сертификата
не появляется: в метриках Контюра `getCertificatesListIsFailure`, `plugin-fault`.
Плагин отвечает: `connect: Specified native messaging host not found`.

## Причина 1: ложный критерий успеха в pluginsetup
`cmd/pluginsetup/main.go`, режим подбора каталогов:

```go
if resp != "" && !strings.Contains(resp, "not found") && !strings.Contains(resp, "\\\"error\\\"") {
    fmt.Println("НАЙДЕНО: ...")
```

Пустой ответ `[]` (плагин не ответил вовсе) проходит фильтр → «НАЙДЕНО» печатается
даже когда хост не найден ни в одном каталоге. Все прогоны «работает» — ложные.
Нужный критерий: в `resp` есть `result` (список криптопровайдеров), либо хотя бы
`kontur-plugin-response` без `error`.

## Причина 2: манифест NMH не там, где его читает Chromium-Gost
- deb ставит манифест в `/etc/chromium/native-messaging-hosts/kontur.plugin.json`
  — его Chromium-Gost и сканирует → на голом хосте подпись работала.
- `pluginsetup` в режиме подбора вызывает `clearManifests`, который **удаляет**
  системный манифест перед каждой пробой, и пишет свои в **подкаталоги**
  `<профиль>/NativeMessagingHosts/<id>/` — подкаталоги по id Chrome не сканирует.
  Итог: после первого же прогона pluginsetup хост не находится нигде.
- В образе манифест лежит в `/etc/opt/chrome/native-messaging-hosts/` — Chromium-Gost
  его не смотрит; `/etc/chromium` монтируется с хоста, где манифест стёрт прогонами.

Правка: писать манифест в `/etc/chromium/native-messaging-hosts/kontur.plugin.json`
и `/etc/chromium-gost/native-messaging-hosts/kontur.plugin.json` (файл в корне каталога,
`name`/`path`/`type`/`allowed_origins`), системные манифесты не удалять.
То же в основном коде: `SCRP/nmh.go` сейчас пишет в `<profile>/NativeMessagingHosts/<id>/`
— перенести на системные каталоги (или дублировать).

## Причина 3: монтирования `:ro` в docker-compose.yml
pluginsetup не может `chmod` хоста и перезаписать манифесты. Убрать `:ro` у всех
томов (сделано в `docker-compose.yml`, коммит не сделан).

## Готовые артефакты
- `docker-pluginsetup.sh` — обёртка: образ `scrp-scr`, все пути без `:ro`,
  Xvfb + DISPLAY, `LD_LIBRARY_PATH=/opt/cprocsp/lib/amd64`,
  `-userdata /profile -extsrc /src/ext/kontur-plugin -extload ...`.
- `docker-compose.local.yml` — профиль из `~/.config/chromium-gost-scrp`.
- Проверено в контейнере: сам хост исполняется (`echo -n "" | kontur.plugin.host`
  → exit 0, `ldd` без «not found»), расширение грузится
  (`service_worker chrome-extension://momffihklfhkoakghidmkdocdkbfmoac/`).

## Порядок проверки (один прогон, ~40 с)
1. Написать манифест в `/etc/chromium/native-messaging-hosts/` и
   `/etc/chromium-gost/native-messaging-hosts/`.
2. `pluginsetup -keep -userdata <профиль> -extsrc <ext> -extload <ext>` —
   в `ответ:` должно быть `result` со списком криптопровайдеров (Crypto-Pro GOST KC1),
   а не `error` и не `[]`.
3. Только после этого `pluginsetup -all -keep -sign <номер> -watch 60`.

## РЕШЕНО на голом VPS (2026-12-26 09:27, без Docker)

Накладная `000011648` **подписана**: лог `/tmp/ps6.log` — «Накладная успешно
подписана», `POST /api/boxes/.../documents/recipient-primary-signature` 200,
`crypto-signing/operations/...` 200. Скрин `/tmp/pluginsign_04.png`.

### Что оказалось настоящей причиной
Не каталог и не `description`, а **содержимое манифеста**. Сгенерированный
`nmh.go`/pluginsetup файл Chrome отклонял (поэтому и «host not found» — Chrome
не регистрирует невалидный манифест). Работает файл деба, байт-в-байт:

```json
{
  "name": "kontur.plugin",
  "description": "Kontur.Plugin",
  "path": "/opt/kontur.plugin/kontur.plugin.host",
  "type": "stdio",
  "allowed_origins": [
    "chrome-extension://hnhppcgejeffnbnioloohhmndpmclaga/",
    "chrome-extension://nejicfcnfnecdilmajlppdcgbjilgeec/",
    "chrome-extension://akpjpngckapnibajopggmfhnchfpnkkf/",
    "chrome-extension://momffihklfhkoakghidmkdocdkbfmoac/",
    "chrome-extension://kbeplgmhdbgnbpfkcmndbhjfadkhinhn/",
    "chrome-extension://nhbmmgegnhdhkcclaandbaipceebnckc/"
  ]
}
```

Единственный каталог, который реально открывает этот Chromium-Gost при
`--user-data-dir` (видно по `strace -f -e trace=openat`, `/tmp/nmh.strace`):

```
openat(AT_FDCWD, "<user-data-dir>/NativeMessagingHosts/kontur.plugin.json", O_RDONLY) = 222
```

Системные `/etc/chromium`, `/etc/opt/chrome`, `/etc/chromium-gost` в этом рантайме
**не сканируются вообще** (в strace — ни одного открытия). Предыдущий вывод про
«deb-манифест в /etc/chromium читают» — неверный, убираем.

### Правки, которые из этого следуют
1. `SCRP/nmh.go`: писать ОДИН файл `<userdata>/NativeMessagingHosts/kontur.plugin.json`
   и больше нигде; содержимое — копия манифеста деба (поле `description` обязательно,
   `allowed_origins` — 6 id Контюра, а не id расширений из нашего профиля).
   Разница «наш файл / файл деба» не разложена до конкретного поля — не гадаем,
   берём файл деба как есть.
2. Убрать `clearManifests` и перебор каталогов в `cmd/pluginsetup/main.go`.
3. Критерий успеха зонда: в ответе есть `"result"` (список CSP), а не `"error"`.
4. Профиль на VPS (`/root/chromium-profile`) должен переживать перезапуск: Chrome
   читает NMH только из него.

Команда, которой это получилось (на голом хосте, Xvfb :99):

```sh
cp /etc/opt/edge/native-messaging-hosts/kontur.plugin.json \
  /root/chromium-profile/NativeMessagingHosts/kontur.plugin.json
DISPLAY=:99 /tmp/pluginsetup -keep -userdata /root/chromium-profile \
  -extsrc /root/SCR/ext/kontur-plugin -extload /root/SCR/ext/kontur-plugin \
  -sign 000011648 -watch 60
```

Перед прогоном обязательно убивать старый Chrome (`pkill -9 -f chromiu[m]-gost`) —
иначе новый процесс отдаёт профиль существующему браузеру и chromedp висит
вечно без единой строки в логе (было с `ps5.log`).

### Состояние VPS после прогона
- контейнер `scr-scr-1` **остановлен** (`docker stop`) — он поднимал свой
  Chromium-Gost и загружал 2 ядра до load 38; поднимать обратно перед docker-тестами;
- в `/root/chromium-profile/NativeMessagingHosts/` и `/etc/chromium/native-messaging-hosts/`
  лежит файл деба; в `/etc/opt/chrome`, `/etc/chromium-gost`, `/opt/chromium-gost`,
  `Default/NativeMessagingHosts`, `/root/.config/chromium-gost` — наши битые копии,
  их надо затереть той же копией деба;
- `/tmp/chr-wrap.sh` — обёртка со strace для повторной диагностики.

## Состояние основного кода
- `3f6ce29` клики из pluginsetup перенесены в `SCRP/sign.go`/`check.go`.
- `04ab9d7` `SCRP/nmh.go` — манифест в профиль (нужно перенести на системные каталоги).
- `1da1edf` синтаксис селектора сертификатов.
- Монитор доходит до `«Подписать»: CLICKED-synth`, дальше упирается в плагин.
