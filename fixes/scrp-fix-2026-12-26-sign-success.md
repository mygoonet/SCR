# Подписание накладной 000035227 на голом хосте — успешный прогон 2026-12-26

Машина: VPS `212.113.99.207` (Ubuntu 22.04, Go на хосте **не установлен**, Xvfb `:99`).
Деплой-дерево на хосте: `/root/SCR` (git `3acc382`). Профиль браузера: `/root/chromium-profile`.
Локальное дерево (где правится код): `/home/visa/SCRP`, `origin = github.com/mygoonet/SCR`.

## 1. Что было сломано до прогона (и как починено)

| что | как выглядело | починка |
|---|---|---|
| удалён NMH-манифест плагина `/etc/opt/chrome/native-messaging-hosts/kontur.plugin.json` (удалили мы, решив что нужен `/etc/chromium/...`) | в логе: `pluginCheckResult … hasExtension:true, extensionVersion:3.2.13, hasPlugin:false, ok:false`, ответ расширения `{"type":"connect","message":"Specified native messaging host not found."}`; в модалке «Выбор сертификата» → «Настройте компьютер. Установите Контур.Плагин» | манифест восстановлен в **обоих** каталогах: `/etc/opt/chrome/native-messaging-hosts/` (его и читает Chromium-Gost на хосте) и `/etc/chromium/native-messaging-hosts/`; содержимое по [fixdocker.md §5](fixdocker.md:95), `path=/opt/kontur.plugin/kontur.plugin.host`, 3 `allowed_origins` |
| бинарь `pluginsetup` на хосте отсутствовал | — | Go на хосте нет → собрано **локально** и загружено: `GOOS=linux GOARCH=amd64 go build -o /tmp/pluginsetup.new ./cmd/pluginsetup` + `scp` в `/root/pluginsetup.new` ([fixdocker.md §8](fixdocker.md:155)) |
| неверные флаги запуска (взяты из рецепта §7, он о другой версии) | `flag provided but not defined: -email` | в этом дереве у `cmd/pluginsetup` флаги `-sign -userdata -watch -probe -keep -loadext -browser -hostbin -extsrc -extload -extdst`; логин не нужен — куки в профиле |
| неверный путь расширения | `ls: /opt/kontur-plugin/manifest.json: No such file or directory` (`/opt/kontur-plugin` есть только **внутри образа**, не на хосте) | использовать дефолт из репо: `/root/SCR/ext/kontur-plugin` (manifest.json 1012 байт) — т.е. **не** переопределять `-extsrc/-extload` |
| юнит `ep.hcs.service` отсутствует (`Unit ep.hcs.service not found`) | — | не нужен для подписи, игнорируем |
| `/etc/chromium-gost/chromium-gost_container.params` отсутствует, нигде на хосте не найден | — | в этом прогоне не потребовалось: подпись прошла, криптопровайдер определился |

Отдельная ловушка оболочки: `pkill -f pluginsetup.new` и `pkill -f 'chromium-gost.*chromium-profile'`
убивают **собственный** ssh-shell (регулярка совпадает со строкой самой команды) → `ssh`
возвращает 255, команда не выполняется. Правильно: паттерны через `[-]`
(`'pluginsetup[.]new'`, `'chromium-g[-]ost'`) и **не** писать реальный путь в той же
команде, где убиваем; либо убивать по PID.

## 2. Команда прогона (ровно один прогон, одна попытка подписи)

```bash
cd /root/SCR && rm -rf /tmp/kshots35227c && mkdir -p /tmp/kshots35227c && \
  setsid nohup env DISPLAY=:99 SCREENSHOT_DIR=/tmp/kshots35227c \
  /root/pluginsetup.new -sign=000035227 -userdata=/root/chromium-profile -watch=240 \
  > /tmp/ps35227c.log 2>&1 < /dev/null &
```

Лог: `/tmp/ps35227c.log`. Скриншоты: `/tmp/kshots35227c/`.

Признаки живого плагина в начале лога (их не было ни в одной неудачной попытке):

```
extension: /root/chromium-profile/Default/Extensions/momffihklfhkoakghidmkdocdkbfmoac/3.2.13_0 (файлов 3, каталогов 1)
OK host: /opt/kontur.plugin/kontur.plugin.host
Контур.Плагин (momffihklfhkoakghidmkdocdkbfmoac) в целях: true
2825515 /opt/kontur.plugin/kontur.plugin.host chrome-extension://momffihklfhkoakghidmkdocdkbfmoac/
```

## 3. Шаги подписи: время → действие → селектор

| время | шаг | нажатый элемент (из лога) |
|---|---|---|
| 14:54:50 | 0. плагин ответил, подписываем 000035227 | — |
| 14:54:56 | 1. меню строки накладной открыто | `⋮` в строке списка |
| 14:54:57 | 2. пункт меню «Подписать без подписи водителя» | пункт popup-меню |
| 14:54:58 | 3. кнопка в SidePage | `CLICKED-synth BUTTON Подписать` |
| 14:55:00 | 4. модалка «Выбор сертификата», карточка сертификата | `CLICKED DIV tid=certificateDatesBlock txt=Действует до 17 февраля 2027` |
| 14:55:01 | 4b. подтверждение выбора | `CLICKED BUTTON tid=Button__rootElement txt=Выбрать` |
| 14:55:03 | 5. модалка доверенности | — |
| 14:55:04 | 6. «Сохранить» | `CLICKED BUTTON tid=Button__rootElement txt=Сохранить` |

Дамп модалки до выбора (`tids модалки (до выбора)`): `modal-content` / `Sticky__root` /
`ModalHeader__root` с текстом «Выбор сертификата Сертификат Тип сертифи…».

## 4. Критерий успеха (чем подтверждать)

1. **Текстовый маркер Конттура** (главный, подтверждён этим прогоном): в модалке после
   «Сохранить» последовательно:
   - `Подписываем документ. Документ подписывается на вашем устройстве. Не закрывайте вкладку до завершения…`
   - `Подписание документов`
   - **`Накладная успешно подписана`** ← успех (`/tmp/ps35227c.log`, строка 159)
2. Закрытие модалки **без** этого текста успехом не является (на этом старый код и врапортовал
   «подписана» по 0000256294 трижды).
3. Косвенный маркер здоровья плагина из метрик страницы: `pluginCheckResult` c
   `hasPlugin:true, ok:true` (в неудачных прогонах `hasPlugin:false, ok:false`).

## 5. Метрика успеха в API `transportations` (снято 2026-12-26)

Снимки: `/tmp/tr_before_ref.json` = 65584 Б (11:22Z, до подписи), `/tmp/tr_now.json` =
68965 Б (12:14Z, после). Оба сняты `cmd/jsondump` (собирается локально `GOOS=linux`,
на VPS: env из `/root/SCR/.env` + `USER_DATA_DIR=/root/chromium-profile
CHROME_PATH=/opt/chromium-gost/chromium-gost`, `-out=/tmp/tr_now.json`).
Эндпоинт `GET /api/boxes/2849e025-11cf-414c-88ad-7700163ae113/transportations`, список в
`items[]`; элемент опознаётся по `number` — **с хвостовыми пробелами** (`"000035227   "`),
нужен `TrimSpace`. У элемента 000035227 изменилось 87 листьев; существенное:

| JSON-путь (внутри `items[i]`) | было | стало |
|---|---|---|
| `status` | `ReceptionWaitDriverApprove` | `DeliveryWaitDriverApprove` |
| `possibleActions[0].name` | **`carrier-sign-reception`** (погрузка) | **`carrier-sign-delivery`** (разгрузка) |
| `receptionMetadata/recipient/actionDate` | `null` | **`2026-12-26T11:55:11.0357736Z`** — момент нашего «Сохранить» |
| `receptionMetadata/recipient/{firstName,lastName,middleName}` | `null` | `Евгений Сичкарук Александрович` (наш подписант) |
| `receptionMetadata/recipient/isInvalidSignature` | `null` | `false` |
| `receptionMetadata/recipient/isRejected` | `null` | `false` |
| `receptionMetadata/recipientTitleInfo/powerOfAttorney/metadata/registrationNumber` | `null` | `c7d6c764-264a-4c48-a2ad-96fba8b8cb06` (МЧД) |
| `receptionMetadata/recipientTitleInfo/powerOfAttorney/statusVerification/statusType` | `null` | `IsValid` |
| `deliveryMetadata/sender/actionDate` | `null` | `2026-12-26T11:59:37.2359205Z` |
| `deliveryMetadata/*`, `deliveryRevisionsMetadata/0/*` | отсутствовали | заполнены (`titleVersion=kl_trn_mt_05_01`) |
| `modifiedAt` | `07:52:06.59Z` | `11:59:45.54Z` |

**Строгий критерий успеха подписи погрузки** (в `items[i]` по `TrimSpace(number)`):

1. `receptionMetadata.recipient.actionDate != null` **и** `recipient.isInvalidSignature == false`
   **и** `recipient.isRejected == false`;
2. закрепление этапа: в `possibleActions[]` нет `carrier-sign-reception` и есть `carrier-sign-delivery`;
3. для разгрузки — симметрично `deliveryMetadata.sender.actionDate` + исчезновение `carrier-sign-delivery`.

Критерием **не** является исчезновение из списка: документ остаётся в `items[]` со
`statusText = «Ожидает подписи водителя»` (статусы `*WaitDriverApprove`) — он ждёт подпись
водителя. На «не пропала из списка» старый код и врапортовал «не подписана после 3 попыток»
по уже подписанной накладной.

Что подписывать дальше — берётся из `possibleActions[].name`: `carrier-sign-reception` =
погрузка, `carrier-sign-delivery` = разгрузка. Отсюда «подписывать два раза»: после погрузки
тот же элемент переходит к `carrier-sign-delivery`.

## 6. План переноса в сервис (правки ещё не внесены)

1. `SCRP/monitor_api.go`: при разборе `items[]` сохранять в заметку `status`,
   `possibleActions[].name`, `receptionMetadata.recipient.actionDate`,
   `deliveryMetadata.sender.actionDate` (числа `number` — через `TrimSpace`).
2. Выбор действия: подписывать только если в `possibleActions` есть нужный `name`;
   тип подписи (погрузка/разгрузка) определять по нему, а не по наличию в списке.
3. Проверка успеха после кликов: перезапросить `transportations` и сверить по разделу 5
   (`actionDate` появился + `isInvalidSignature/isRejected == false` + действие исчезло из
   `possibleActions`). Уведомление в Telegram — только при этом условии.
4. Не «переподписывать», если `actionDate` уже заполнен: это чужой этап (водитель/получатель).
5. `SCRP/sign.go`: `waitSignResult` уже переписан локально на текстовый критерий
   («успешно подписан») — оставить как UI-уровень, финальное слово за API-проверкой.

## 7. Не проверено

- Поведение `carrier-sign-delivery` (разгрузка) прогоном не подтверждено — снимки покрывают
  только погрузку.
- При каком статусе документ перестаёт попадать в выборку «На подпись».
- Правки `SCRP/sign.go`, `SCRP/monitor_api.go`, `SCRP/scraper.go` — только локально
  (`/home/visa/SCRP`), на VPS не задеплоены; коммитов/пушей нет.

---

## 8. Статус на конец смены 2026-12-26

- Session-файл (передать следующему агенту, начать с `read`): `/home/visa/.pi/agent/sessions/-home-visa-SCRP/2026-12-26_06-56-03_577cf586-3892-4d8e-983f-01a528724914.jsonl`
- Коммиты в `master`: `41306d3` (этап по possibleActions + подтверждение по actionDate), `f6544fd` (000035224 убрана из игнора), `664a5a8` (000035227 добавлена в игнор).
- VPS: деплой `/root/SCR`; автодеплой = GitHub Actions `.github/workflows/deploy.yml` (SSH: `git pull --ff-only`, `docker compose stop/build/up -d`). Локальное дерево VPS спрятано в `git stash` («auto-deploy-41306d3: local scrubs+fixdocker.md») — там старые scp-копии, восстанавливать не нужно.
- Проверено прогоном: погрузка (`carrier-sign-reception`) подписывается — 000035227, `receptionMetadata.recipient.actionDate = 2026-12-26T11:55:11Z`, в модалке «Накладная успешно подписана».
- НЕ проверено: разгрузка (`carrier-sign-delivery`). SidePage «Подписание накладной» содержит форму выгрузки (Прибытие/Убытие/Масса брутто/Количество мест/Фактическое состояние/Оговорки); после клика «Подписать» модалка «Выбор сертификата» не появляется, попытка уходит в дедлайн и цикл повторяется. Поэтому документ временно в игноре.
- Следующий шаг: снять DOM и скриншот SidePage разгрузки (какие поля/отметки обязательны, активна ли кнопка) и дополнить флоу подписания, затем убрать 000035227 из игнора и проверить подтверждение по `deliveryMetadata.sender.actionDate`.
- Логи: `docker logs -f scr-scr-1` на VPS; доступ `ssh -i ~/.ssh/deploy_scr -o IdentitiesOnly=yes root@212.113.99.207`.
