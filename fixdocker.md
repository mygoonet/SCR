# fixdocker — подпись через Docker (VPS, 2026-12-26)

## Результат

Накладная **`000011647` подписана прогоном внутри контейнера** `scr-scr:latest`.
Лог прогона: `/tmp/dk1.log` на VPS.

Подтверждения в логе:

- `ответ плагина: ... "result":[{"id":75,"name":"Crypto-Pro GOST R 34.10-2001 KC1 CSP", "type":"cryptoApi"` —
  плагин ответил из контейнера (не `error`, не `[]`);
- `=== 2. «Подписать без подписи водителя»`, `=== 3. «Подписать» в SidePage: CLICKED-synth`;
- `poa item: clicked: ОБЩЕСТВО С ОГРАНИЧЕННОЙ ОТВЕТСТВЕННОСТЬЮ СТРОИТЕЛЬНАЯ КОМПАНИЯ "ВОСТОКСПЕЦСТРОЙ"`;
- `=== 6. «Сохранить»: CLICKED BUTTON tid=Button__rootElement txt=Сохранить`;
- `TXT: Накладная успешно подписана`;
- `POST https://logist.kontur.ru/api/boxes/.../documents/recipient-primary-signatures` → **200**,
  в ответе `{"signedEntities":[{"transportation"...`.

До этого тем же кодом, но на голом хосте, подписана `000011648` (см. `fixstart.md`).

## Команда, которая сработала (VPS, из `/root/SCR`)

```sh
# бинарник pluginsetup собирается НЕ на VPS (там нет Go): собрать локально и привезти
#   локально: go build -o /tmp/pluginsetup ./cmd/pluginsetup
#             scp /tmp/pluginsetup root@VPS:/tmp/pluginsetup
touch /tmp/pluginsetup          # иначе скрипт решит пересобрать и упадёт без Go

cd /root/SCR && \
  SCR_IMAGE=scr-scr \
  SCR_PROFILE=/root/chromium-profile \
  SCR_PLUGINSETUP_BIN=/tmp/pluginsetup \
  ./docker-pluginsetup.sh -keep -sign 000011647 -watch 60
```

Что значат параметры:

| что | зачем |
|---|---|
| `SCR_IMAGE=scr-scr` | на VPS образ собирается compose'ом в `scr-scr`, а не `scrp-scr` (дефолт скрипта) |
| `SCR_PROFILE=/root/chromium-profile` | профиль, в котором уже лежит **рабочий** NMH-манифест (копия из deb) |
| `SCR_PLUGINSETUP_BIN=/tmp/pluginsetup` | готовый бинарник, в образ он не кладётся |
| `-keep` | **не даём** pluginsetup перезаписать манифест нашим генерируемым (Chrome его отклоняет) |
| `-sign <номер> -watch 60` | после зонда подписать и смотреть на результат 60 с |

## Что обязательно для контейнера

1. **NMH-манифест.** Chromium-Gost при `--user-data-dir` читает ровно один каталог —
   `<user-data-dir>/NativeMessagingHosts/` (доказано `strace -f -e trace=openat`,
   см. `fixstart.md`). `/etc/chromium`, `/etc/opt/chrome`, `/etc/chromium-gost`
   в рантайме не сканируются. Поэтому файл должен лежать в монтируемом профиле:

   ```
   /root/chromium-profile/NativeMessagingHosts/kontur.plugin.json
   ```

   и по содержимому обязан быть **копией манифеста из deb** (берётся из
   `/etc/opt/edge/native-messaging-hosts/kontur.plugin.json`, он не перезаписывается
   нашими прогонами):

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

   Сгенерированный `nmh.go`/`pluginsetup` файл Chrome отклоняет → плагин отвечает
   `connect: Specified native messaging host not found`. Какое именно поле решает —
   не проверялось; рабочий вариант — брать файл deb'а как есть.

2. **Один и тот же путь к хосту внутри и снаружи.** Манифест указывает на
   `/opt/kontur.plugin/kontur.plugin.host`; этот каталог монтируется с хоста
   (`-v /opt/kontur.plugin:/opt/kontur.plugin`), а в образе тот же deb установлен
   по тому же пути — путь в манифестах профиля остаётся валидным и для контейнера.

3. **Монтирования без `:ro`** (`docker-pluginsetup.sh` уже такие): хосту нужен
   `chmod`/запись в `/var/opt/cprocsp`, профилю — на `Singleton*` и `lockfile`.

   Список, без которого подпись не проходит:

   ```
   /opt/chromium-gost  /opt/cprocsp  /var/opt/cprocsp  /etc/opt/cprocsp
   /opt/kontur.plugin  <профиль Chrome>  <репозиторий>:/src  ./screenshots
   ```

   `/opt/cprocsp*` — из-за них в списке криптопровайдеров появляется
   «Crypto-Pro GOST R 34.10-2001 KC1 CSP»; без них модалка сертификата пуста.

4. **X и окружение** (`docker-pluginsetup.sh` делает сам): `Xvfb :99` внутри
   контейнера, `DISPLAY=:99`, `HOME=/root`,
   `LD_LIBRARY_PATH=/opt/cprocsp/lib/amd64`, и удаление `Singleton*` перед стартом.

5. **Расширение грузится из репозитория**: `-extsrc /src/ext/kontur-plugin
   -extload /src/ext/kontur-plugin`, id `momffihklfhkoakghidmkdocdkbfmoac`
   (задан полем `key` в `manifest.json`, отсюда и стабильность `allowed_origins`).

6. **Перед прогоном убивать старый Chrome** на хосте:
   `pkill -9 -f chromiu[m]-gost`. Иначе новый процесс отдаёт профиль висящему
   браузеру, `pluginsetup` молчит вечно без единой строки в логе (наблюдавалось
   на `ps5.log`). Тот же эффект даёт висящий контейнер `scr-scr` — перед прогоном
   его лучше остановить (`docker stop scr-scr-1`): на 2 ядрах Chrome внутри
   поднимает load до 38 и всё виснет.

## Что ещё не сделано в основном коде

Сейчас подписывает `pluginsetup`; сервис (`scr`) повторит успех только после правок:

1. `SCRP/nmh.go` — писать **один** файл `<USER_DATA_DIR>/NativeMessagingHosts/kontur.plugin.json`
   и больше нигде, содержимое — копия манифеста deb'а (не набор id из нашего профиля).
2. `cmd/pluginsetup/main.go` — убрать `clearManifests` и перебор каталогов: они
   стирают рабочий файл и пишут в места, которые Chrome не смотрит.
3. Критерий успеха зонда — наличие `"result"` в ответе плагина; пустой `[]`
   успехом не считать (из-за этого раньше печаталось ложное «НАЙДЕНО»).
4. `Dockerfile`/`entrypoint.sh`: профиль `USER_DATA_DIR` должен содержать
   `NativeMessagingHosts/kontur.plugin.json` — либо образ кладёт туда копию из deb'а
   (`/etc/opt/edge/native-messaging-hosts/kontur.plugin.json`), либо compose
   монтирует профиль с уже готовым файлом (как в этом прогоне).

## Состояние VPS после прогона

- `pluginsetup` и Chrome завершены, ничего не висит; load в норме;
- контейнер приложения `scr-scr-1` **остановлен** (`docker stop`) и обратно не поднят —
  поднимать перед проверками самого сервиса: `cd /root/SCR && docker compose up -d`;
- `/root/chromium-profile/NativeMessagingHosts/kontur.plugin.json` — копия из deb'а
  (md5 `bfc7397fc0c43321f6432e1218df6ef1`), в системных каталогах
  (`/etc/opt/chrome`, `/etc/chromium-gost`, `/opt/chromium-gost`,
  `<профиль>/Default/NativeMessagingHosts`, `/root/.config/chromium-gost`)
  остались битые сгенерированные копии — на результат не влияют (не сканируются),
  но их стоит затереть той же копией deb'а;
- `/tmp/dk1.log` — лог docker-прогона, `/tmp/ps6.log` — лог прогона на голом хосте,
  `/tmp/nmh.strace` + `/tmp/chr-wrap.sh` — обёртка со strace для диагностики.
