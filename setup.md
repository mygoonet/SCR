# setup.md — Контур.Плагин и подпись на новой машине

Всё, что нужно, чтобы `cmd/pluginsetup` (зонд плагина) и `cmd/signstep` (подпись) работали
на другой Linux-машине. Проверено на двух машинах 2026-12-25:

| машина | ОС | плагин | чем ставился |
|---|---|---|---|
| VPS `100.67.130.90` | Ubuntu | 4.16.0.6195 | `dpkg -i` (сработал штатно) |
| локальная | Arch | 4.16.0.6195 | `dpkg-deb -x` + перенос файлов (`dpkg -i` падает) |

## 1. Что должно быть на машине

1. **КриптоПро CSP** с контейнером сертификата. Проверяется так:
   ```bash
   /opt/cprocsp/bin/amd64/csptest -keyset -enum_cont -fqcn -verifyc
   ```
   Ожидаем `AcquireContext: OK` и список контейнеров (на рабочих машинах: `\\.\HDIMAGE\my_cert_2027`).
   В AUR-зависимостях пакета это `cryptopro-csp-k1`.
2. **Браузер**: chromium-gost / chrome / chromium. Путь нужен флагу `-browser`.
3. **Контур.Плагин** (deb, ниже) — нативный хост `/opt/kontur.plugin/kontur.plugin.host`.
4. **Расширение** Контур.Плагина для браузера.

## 2. Скачать deb

```bash
wget -O kontur.plugin_amd64.deb \
  https://api.kontur.ru/drive/v1/public/diag/files/kontur.plugin.admin.003256.deb
sha256sum kontur.plugin_amd64.deb   # f4f39cfdd9178d2daa9eac2e32925c64f6c67e359277758b06a3bd28f980731b
```

Это тот же файл, что берёт AUR-пакет `kontur-plugin` (pkgver `4.16.0.6195-1`),
зависимости там: `gtk3`, `cryptopro-csp-k1`, `jacartauc`.

## 3. Установить

### Debian / Ubuntu / Astra
```bash
sudo dpkg -i kontur.plugin_amd64.deb
```
`postinst` сам создаёт `/etc/opt/skbkontur/plugin` и `/var/tmp/skbkontur/plugin/metrics`,
делает `chmod 755 /opt/kontur.plugin/pkcs11`, ставит юниты
`kontur.plugin.assistant.{service,timer}` и включает таймер.

### Arch (dpkg -i не проходит)
`dpkg -i` падает на хардлинке `./usr/lib/mozilla/native-messaging-hosts/kontur.plugin.json`
(у нас `/usr/lib64` — симлинк в `/usr/lib`):
```
cannot create hard link './usr/lib/mozilla/native-messaging-hosts/kontur.plugin.json': No such file or directory
```
Ставим распаковкой (то же делает AUR-PKGBUILD: `bsdtar -xf data.tar.gz -C $pkgdir/`):
```bash
dpkg-deb -x kontur.plugin_amd64.deb /tmp/kpex
sudo cp -a /tmp/kpex/opt/kontur.plugin/. /opt/kontur.plugin/
sudo cp -a /tmp/kpex/etc/opt/chrome/native-messaging-hosts/kontur.plugin.json /etc/opt/chrome/native-messaging-hosts/
sudo cp -a /tmp/kpex/etc/chromium/native-messaging-hosts/kontur.plugin.json   /etc/chromium/native-messaging-hosts/
sudo mkdir -p /etc/opt/edge/native-messaging-hosts
sudo cp -a /tmp/kpex/etc/opt/edge/native-messaging-hosts/kontur.plugin.json   /etc/opt/edge/native-messaging-hosts/
sudo mkdir -p /usr/lib64/mozilla/native-messaging-hosts
sudo cp -a /tmp/kpex/usr/lib64/mozilla/native-messaging-hosts/kontur.plugin.json /usr/lib64/mozilla/native-messaging-hosts/
sudo install -Dm644 /tmp/kpex/lib/systemd/system/kontur.plugin.assistant.service /etc/systemd/system/
sudo install -Dm644 /tmp/kpex/lib/systemd/system/kontur.plugin.assistant.timer   /etc/systemd/system/
sudo chmod 755 /opt/kontur.plugin/pkcs11
sudo systemctl daemon-reload && sudo systemctl enable --now kontur.plugin.assistant.timer
```
Хардлинк `/usr/lib/mozilla/... → /usr/lib64/mozilla/...` на Arch не нужен — это один и тот же каталог.
Проще всего: `yay -S kontur-plugin` (тот же 4.16.0.6195).

> Если хост-бинарник запущен, `cp` даст `Text file busy` — сначала закрыть браузер:
> `pkill -f 'pluginsetup -userd[a]ta'` (или сам chromium).

## 4. Каталоги конфигурации — обязательны

Без них хост пишет `PLUGIN[0x0000006C] available directory not found`, виджет рапортует
«не удалось получить список установленных криптопровайдеров», и модалка выбора сертификата
не появляется:
```bash
mkdir -p ~/.config/kontur.plugin ~/.config/kontur.plugin.logs        # под пользователем, который запускает браузер
sudo mkdir -p /etc/opt/kontur.plugin /var/log/kontur.assistant
sudo mkdir -p /var/tmp/skbkontur/plugin/metrics                      # делает postinst на deb
```

## 5. Манифесты нативного хоста

Должны лежать в каталогах браузера (их кладёт пакет):
```bash
ls /etc/opt/chrome/native-messaging-hosts/kontur.plugin.json \
   /etc/chromium/native-messaging-hosts/kontur.plugin.json
```
Внутри: `"path": "/opt/kontur.plugin/kontur.plugin.host"`, `type: stdio`,
`allowed_origins` с id расширений. Если браузер не видит хост («Specified native messaging
host not found») — скопировать манифест ещё и в `~/.config/<профиль>/NativeMessagingHosts/`.

## 6. Расширение

В репозитории лежит распакованное расширение `ext/kontur-plugin`
(`manifest.json` с полем `key` → стабильный id `momffihklfhkoakghidmkdocdkbfmoac`).
Грузится так:
```bash
--load-extension=/путь/к/SCRP/ext/kontur-plugin
```
В `cmd/pluginsetup` это флаг `-extload`. Проверка id из ключа:
`sha256(base64decode(manifest.key))[:32]` → буквы `a-p`.

## 7. Проверка

```bash
go build -o /tmp/pluginsetup ./cmd/pluginsetup
/tmp/pluginsetup -userdata ~/.config/chromium-gost-scrp \
  -browser /opt/chromium-gost/chromium-gost \
  -extload ./ext/kontur-plugin \
  -keep -sign 000011649 -watch 60
```
Что должно быть в выводе:
1. `цель расширения: service_worker chrome-extension://momffihklfhkoakghidmkdocdkbfmoac/…`
2. `ответ плагина: [… "Crypto-Pro GOST R 34.10-2001 KC1 CSP" …]`
3. `=== 0. плагин ответил, подписываем …`, затем шаги `=== 1…6`
4. `cert card: CLICKED …`, `choose: CLICKED BUTTON …Выбрать`, `poa item: clicked: …`,
   `=== 6. «Сохранить»: CLICKED …`, модалка «Подписываем документ»
5. В логе сети — метрика `c=waybills&a=signWaybill` с `"result":"success"`

Скриншоты пишутся в `$SCREENSHOT_DIR` (`pluginsign_after_choose.png`, `pluginsign_after_save.png`).

Замечания по коду, выученные на этих машинах:
- клик по кнопкам — только JS (`jsClickText`/`clickSignJS` в `cmd/pluginsetup/main.go`):
  `chromedp.MouseClickXY` (`input.dispatchMouseEvent`) на VPS подвешивал CDP-канал;
- кликать надо **после** загрузки списка: пока в модалке `Spinner__root`, всё даёт
  `NO_CARD`/`NOT_FOUND`;
- аналитика `sentry.kontur.host`, `tp.kontur.ru`, `ntf.kontur.ru` блокируется
  (`network.SetBlockedURLs`) — иначе запросы висят до TCP-таймаута и подпись не доходит
  до конца ~2.5 минуты вместо ~1.5.

## 8. Хедless / сервер

На машине без монитора нужен X-дисплей (диалоги Контур.Плагина требуют X, иначе
`gtk_init_check failed`):
```bash
Xvfb :99 -screen 0 1920x1080x24 -nolisten tcp &
export DISPLAY=:99
```
На VPS это делает юнит (на Arch-машине `xvfb.service` не было — Xvfb поднимали руками).
Прогон подписи по systemd-примеру: `/etc/systemd/system/pluginsign.service`
(`Environment=DISPLAY=:99`, `ExecStart=/root/SCR/pluginsetup -all=true -keep=true -sign <номер> -watch 150`,
лог в `/root/SCR/screenshots/`).

## 9. Быстрая диагностика

| симптом | причина |
|---|---|
| `PLUGIN[0x0000006C] available directory not found` | нет каталогов из п.4 |
| `Specified native messaging host not found` | нет манифеста NMH для этого браузера |
| `access is denied for the current domain` | расширение не в `allowed_origins` (грузим `-extload` из `ext/`) |
| «не удалось получить список установленных криптопровайдеров» | CSP/каталоги/аналитика, которая держит страницу |
| `Text file busy` при копировании | хост запущен, закрыть браузер |
| `gtk_init_check failed` | нет DISPLAY (Xvfb) |
