# Перенос SCR на новый хост

Проверено на `108.165.33.252` (Ubuntu 26.04 LTS, x86_64) — накладная `000011646` подписана.
Ниже: что копировать, в каком порядке и две ловушки, из- которых подпись не работает.

## 1. Пакеты и ключи

```bash
apt-get update && apt-get install -y git docker.io docker-compose-v2 ca-certificates
systemctl enable --now docker
```

Публичные ключи — в `/root/.ssh/authorized_keys` (`umask 077`, режим `600`).
RSA-ключ (`ssh-rsa`, SHA-1) сервер не принимает: в `sshd -T pubkeyacceptedalgorithms` нет `ssh-rsa`.
Работают ed25519.

## 2. Что копировать с старого хоста

| путь | размер | зачем |
|---|---|---|
| `/opt/chromium-gost` | 393M | браузер с ГОСТ — `CHROME_PATH` из `.env` |
| `/opt/cprocsp` | 110M | КриптоПро CSP |
| `/opt/kontur.plugin` | 36M | нативный хост Контур.Плагина (`kontur.plugin.host`) |
| `/var/opt/cprocsp` | ~320K | контейнеры ключей, сторы, `dsrf`, `lmk` |
| `/etc/opt/cprocsp` | ~110K | `license.ini`, `config64.ini`, `apparmor.d` |
| `/etc/chromium` | ~32K | `native-messaging-hosts` |
| профиль Chromium | ~210M | сессия Контура + расширение; см. `USER_DATA_DIR` |

Копировать стримом через рабочую станцию (прямой ssh между серверами не нужен):

```bash
ssh OLD "tar czf - -C /opt chromium-gost" | ssh NEW "tar xzf - -C /opt"
```

**Осторожно с `dirname`:** `dirname /opt/` даёт `/`, а не `/opt` — из-за этого архив
разворачивался в корень. Передавай целевой каталог как есть, без слэша на конце.

## 2a. Что нужно на локальной машине (рабочей станции)

Те же каталоги, что и на сервере, но профиль — в домашнем каталоге пользователя, а не в `/root`:

| локальный путь | размер | статус на станции | откуда брать |
|---|---|---|---|
| `/opt/chromium-gost` | 393M | есть | сервер: `tar czf - -C /opt chromium-gost` |
| `/opt/cprocsp` | 110M | есть | сервер: `-C /opt cprocsp` |
| `/opt/kontur.plugin` | 36M | есть | сервер: `-C /opt kontur.plugin` |
| `/var/opt/cprocsp` | ~320K | есть | сервер: `-C /var/opt cprocsp` |
| `/etc/opt/cprocsp` | ~108K | есть | сервер: `-C /etc/opt cprocsp` |
| `/etc/chromium` | ~32K | есть | сервер: `-C /etc chromium` |
| `~/.config/chromium-gost-scrp` | ~210M | есть | **локальный** (на сервере он `/root/chromium-profile`) |
| `~/.cprocsp` | — | нет | не нужен: стора там нет, всё в `/var/opt/cprocsp/users/<user>/stores` |

Практические моменты для станции:

- Локально всё работает под пользователем `visa`, поэтому КриптоПро ищет контейнер и стор
  в `/var/opt/cprocsp/keys/visa/` и `/var/opt/cprocsp/users/visa/` — копия из сервера
  (`keys/visa`, `users/visa`) подходит как есть, перекладывать в `root/` не нужно.
  На сервере наоборот нужно `root/` (см. раздел 5).
- Профиль бери **локальный**, не с сервера: на станции он новее по содержимому сессии и
  связан с `USER_DATA_DIR` голого хоста (`~/.config/chromium-gost-scrp`).
- `/opt/cprocsp/bin/amd64/cpconfig` не существует — утилиты лежат в `/opt/cprocsp/sbin/amd64/`
  (`cpconfig`), а `certmgr`/`csptest` — в `bin/amd64/`.
- Профиль и `/var/opt/cprocsp` принадлежат пользователю (`keys/visa` — `visa:visa`, режим `700`):
  копируй под тем же uid, иначе КриптоПро не прочитает контейнер.
- Рабочий контейнер — локальный вариант `keys/visa/02309132.000`
  (`md5 primary.key=3bee782b`, `masks.key=c5d54e88`). Его и тащи на сервер.

Native messaging: копируй только `kontur.plugin.json` и `ru.cryptopro.nmcades.json`.
Симлинки на `browserpass`, `rutoken`, KDE Plasma на новом хосте битые.

## 3. Код и `.env`

```bash
git clone https://github.com/mygoonet/SCR.git /root/SCR   # --depth 1 + git fetch --unshallow
mkdir -p /root/SCR/screenshots /root/SCR/tmp
```

`.env` (переносится как есть, `docker-compose.yml` его читает):

```
CHROME_PATH=/opt/chromium-gost/chromium-gost
USER_DATA_DIR=/home/app/.config/chromium-gost-scrp
CERT_USER="Сичкарук Евгений Александрович"
#TG_CHAT / TG_TOKEN — выключены
```

Telegram: в `SCRP/types.go` зашитых дефолтов больше нет — токен и chat только из `TG_*`,
иначе `TelegramClient.Send` сразу возвращает `nil` (`SCRP/telegram.go`).
`api.telegram.org` с этих хостов недоступен, поэтому выключено.

## 4. Сборка и запуск

```bash
cd /root/SCR && docker compose build && docker compose up -d
```

Ожидаемый старт в логе:

```
Browser: chromium поднят
PluginDiag (startSession): плагин отвечает, ответов=3
MonitorAPI запущен. Тикер: 6m0s
initSession: already logged in
```

## 5. Две ловушки с сертификатом (`CertificateNotFound`)

Обе — потому что внутри контейнера процесс идёт под `root` (`HOME=/root`), а на хосте
данные лежат в каталогах пользователя `visa`.

1. **Контейнер ключа.** КриптоПро ищет его в `/var/opt/cprocsp/keys/<user>/`.
   Нужно, чтобы `02309132.000` лежал в `keys/root/`:
   ```bash
   cp -a /var/opt/cprocsp/keys/visa/02309132.000 /var/opt/cprocsp/keys/root/
   ```
   Проверка: `docker exec scr-scr-1 /opt/cprocsp/bin/amd64/csptest -keyset -enum_cont -fqcn`
   → `\\.\HDIMAGE\02309132@…`, `[ErrorCode: 0x00000000]`.

2. **Стор сертификата.** `certmgr -dest uMy` под root давал `0x8010002c` (стор пуст),
   хотя под `visa` сертификат виден (`CN=Сичкарук Евгений Александрович`,
   `Serial 0x60F6759364389B8E4AD6BD27019C6A78`). Лечится копированием сторов:
   ```bash
   cp -a /var/opt/cprocsp/users/visa/. /var/opt/cprocsp/users/root/
   ```
   Проверка: `docker exec scr-scr-1 /opt/cprocsp/bin/amd64/certmgr -list -dest uMy`
   → `Subject: … CN=Сичкарук Евгений Александрович`, `[ErrorCode: 0x00000000]`.

Оба пути (`/var/opt/cprocsp`) смонтированы в контейнер, поэтому правки на хосте
переживают `docker compose up --force-recreate`. В образе/`entrypoint.sh` этого нет —
при чистом хосте шаги повторить вручную.

Ещё: контейнер `primary.key`/`masks.key` на старом хосте отличались от локальных
(`md5`: local `3bee782b`/`c5d54e88`, старый хост `2e21b462`/`3d362d5a`). Взят локальный
вариант — с ним подпись проходит.

## 6. Сеть

Проверить OCSP/CRL Let's Encrypt (на старом хосте их нехватка давала
`ERR_CERT_UNABLE_TO_CHECK_REVOCATION` на навигации):

```bash
for h in r10.i.lencr.org r11.i.lencr.org x1.i.lencr.org logist.kontur.ru auth.kontur.ru; do
  printf '%-22s ' "$h"; curl -s -o /dev/null -m 8 -w '%{http_code}\n' "https://$h/"
done
```

На новом хосте все пять → `200`. `o.lencr.org`/`c.lencr.org` не резолвятся — это нормально,
они в `SetBlockedURLs` (`SCRP/scraper.go`) и так не нужны.

## 7. Признак успеха

```
Sign: Контур подтвердил подпись: …
[накладная 000011646] >>> Накладная 000011646 подписана (накладная ушла из выборки «На подпись»)
```

## 8. Автодеплой

`.github/workflows/deploy.yml` — `on: push: branches: [master]`: `git pull --ff-only`,
`docker compose stop scr`, `build`, `up -d`, `image prune -f`. Хост берётся из секрета
`VPS_HOST` — надо переключить его на новый сервер, иначе пуши продолжат деплоиться на старый.

Ручной эквивалент — те же четыре команды по ssh. `docker compose build` на VM с 4 ГБ и
высоким load демон кладёт: сначала убедиться, что load низкий (`uptime`).