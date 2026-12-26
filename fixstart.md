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

## Состояние основного кода
- `3f6ce29` клики из pluginsetup перенесены в `SCRP/sign.go`/`check.go`.
- `04ab9d7` `SCRP/nmh.go` — манифест в профиль (нужно перенести на системные каталоги).
- `1da1edf` синтаксис селектора сертификатов.
- Монитор доходит до `«Подписать»: CLICKED-synth`, дальше упирается в плагин.
