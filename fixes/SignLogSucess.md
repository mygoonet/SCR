# РЕЗУЛЬТАТ 27.12.2026 14:16 — сервис подписал сам. Причина найдена и устранена

**Причина.** Браузер поднимает свою стартовую вкладку `about:blank` активной, а рабочая
вкладка сервиса жила в `document.hidden=true` (проверено CDP: `visibilityState`/`hidden`
по обеим вкладкам — активна именно `about:blank`). Крипто-виджет `PlatformCrypto.Widget`
(**`cdn.kontur.host/environments/Prod/bundles/PlatformCrypto.Widget/files/assets/loader-*.js`**)
грузится лениво **только в видимой вкладке**, поэтому в сервисе он не монтировался вовсе:
за весь прогон — **ноль запросов** к `PlatformCrypto.Widget/files/assets/*`, ноль событий
собственной метрики виджета `metrika.kontur.ru/track-event?c=sign` (в эталоне 7: `start` →
`certificate-waiting` → `powers-waiting` → `client-signing`), и как следствие ни `…/iron/signature/hashes`,
ни команды плагину `crypto.signHash`. Подпись висела на состоянии «Готовим документ».

**Что было исключено дампами** (см. часть 2): тело `POST operations/sign` идентично эталону;
ответ `{"id":…}` 200 идентичен; handshake виджета с расширением (`extension.info`, `plugin.info`,
`crypto.provider.search`) — ответы байт-в-байт те же; `cert.search` и `crypto.provider.cryptopro.getLicense`
в сервисе **есть**; флаги Chromium — 12 против 12, `diff` пуст; перехватчики страницы идентичны;
блокировки cookie/storage — `blockedCookies: 0`; «магазинная» раскладка расширения в профиле
(`Extensions/momffih…/3.2.13_0`) — **не помогла** (A/B замеры идентичны).

**Правка.** `SCRP/signonce.go`: `keepTabActive(ctx)` — `page.BringToFront()` каждые 2 с на время
подписи, `defer stopFront()`. Вкладка перестаёт быть `hidden`, виджет стартует.

**Доказательства из журнала (`scr-svc`, 14:16):** загружены `loader-BYa-RXaC.js`, `widget-Dx_Fh2W8.js`,
`vendors-BA5YYGc9.js`, `consumerExecuted-BozFcyT1.js`; прошли `operations/<id>/…` → `…/status` 200 →
`logist…/crypto-signing/operations/<id>/documents/…` 200 → `POST …/documents/recipient-primary-signatures`
200 с `signedEntities`; на странице `TXT: Накладная успешно подписана`.

**Остаточный риск:** обычный путь монитора (`SCRP/monitor_api.go`, ~868) вкладку не активировал —
там та же ловушка; перенос `keepTabActive` сделан следом (см. историю изменений).

---

# Ниже — ход расследования: лог эталонной подписи и дампы

## Лог эталонной подписи (было до нахождения причины)

Съём **эталонным** кодом `pluginsetup` (`/root/pluginsetup.new` = sha256 `0e3e5677d9b574763e72d4bd8962b5dcb3a6c450a3098002469cc46464b09621`, локально `bin/pluginsetup-linux`) на VPS 212.113.99.207.

| параметр | значение |
|---|---|
| запуск | `systemd-run --unit=pfrec --collect --property=Environment='DISPLAY=:99 LD_LIBRARY_PATH=/opt/cprocsp/lib/amd64 HOME=/root XDG_RUNTIME_DIR=/run/user/0 XDG_SESSION_TYPE=tty DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/0/bus' /root/pluginsetup.new -sign 000035225 -watch 60` |
| контейнеры | остановлены и `--restart=no`; `scr-svc` остановлен; браузер один |
| профиль / вывод | `/root/chromium-profile`, скриншоты `/tmp/pluginsign_*.png` |
| наблюдатель №1 | встроенный `logPluginDiagnosic` (hook `window.fetch`/XHR в верхнем фрейме) — пишет в журнал systemd |
| наблюдатель №2 | `bin/jsondump`-подобный CDP-ретривер (`/tmp/refcap.js`) — **второй CDP-клиент** к тому же Chrome (порт из `/root/chromium-profile/DevToolsActivePort`, SSH-туннель на 47999); пишет Network (коды + **тела ответов**), `Runtime.consoleAPICalled`, `Runtime.exceptionThrown`, `Log.entryAdded` → `/tmp/refcap_out.jsonl` (297 записей) |
| результат | **накладная 000035225 подписана** |

## 1. Итог и доказательства

- `XHR POST 200 https://logist.kontur.ru/api/boxes/2849e025-11cf-414c-88ad-7700163ae113/documents/recipient-primary-signatures :: {"signedEntities":[{"transportationId":"a86ca388-cf11-97c3-a6bd-f2d4306d610e","documentId":{"messageId":"00000000-0000-0000-0000-000000000000","entityId":"4e82663b-4702-945c-fbc0-8bba6d5214b1"},"titleId":"9d88f7f5-752c-6a31-7442-63c88713703b","diadocEntityId":"2346c75f-58f`
- `POST api.kontur.ru/platform-crypto/v1.2/operations/...` → `201` с хэшами документов, затем `200` со `status.code=Completed` (тела — в разделе 4).
- `POST logist.kontur.ru/api/boxes/2849e025-11cf-414c-88ad-7700163ae113/documents/recipient-primary-signatures` → `200`, ответ: `signedEntities` содержит `transportationId=a86ca388-cf11-97c3-a6bd-f2d4306d610e`, `warnings: []`.
- Скриншоты результата: `/tmp/pluginsign_19.png`, `/tmp/pluginsign_20.png` (всего в `/tmp`: 9 файлов).
- Единицы systemd: `pfrec.service: Consumed 31.993s CPU time over 1min 34.514s wall clock time, 772.3M memory peak.`

## 2. Хронология UI (журнал systemd, часы VPS)

- `extension: /root/chromium-profile/Default/Extensions/momffihklfhkoakghidmkdocdkbfmoac/3.2.13_0 (файлов 3, каталогов 1)`
- `OK host: /opt/kontur.plugin/kontur.plugin.host`
- `manifest: /root/chromium-profile/NativeMessagingHosts/kontur.plugin.json`
- `2026/12/27 07:46:37 хук зарегистрирован на новые документы`
- `цель: service_worker chrome-extension://momffihklfhkoakghidmkdocdkbfmoac/background.js`
- `цель: service_worker chrome-extension://jabjbhgjaidecageckilhonbggakppme/background.js`
- `цель: background_page chrome-extension://pbefkdcndngodfeigfdgiodgnmbgcfha/_generated_background_page.html`
- `цель: background_page chrome-extension://iifchhfnnmpdbibifmljnfjhpififfog/_generated_background_page.html`
- `Контур.Плагин (momffihklfhkoakghidmkdocdkbfmoac) в целях: true`
- `--- процессы плагина ---`
- `2999232 /opt/kontur.plugin/kontur.plugin.host chrome-extension://momffihklfhkoakghidmkdocdkbfmoac/`
- `2999247 /opt/kontur.plugin/kontur.plugin.host chrome-extension://momffihklfhkoakghidmkdocdkbfmoac/`
- `2999262 /opt/kontur.plugin/kontur.plugin.host chrome-extension://momffihklfhkoakghidmkdocdkbfmoac/`
- `2999277 /opt/kontur.plugin/kontur.plugin.host chrome-extension://momffihklfhkoakghidmkdocdkbfmoac/`
- `2026/12/27 07:46:57 === 0. плагин ответил, подписываем 000035225`
- `2026/12/27 07:47:02 === 1. меню строки открыто`
- `2026/12/27 07:47:04 === 2. «Подписать без подписи водителя»`
- `2026/12/27 07:47:04 === 3. «Подписать» в SidePage: CLICKED-synth BUTTON Подписать`
- `2026/12/27 07:47:06 === 4. модалка сертификата`
- `tids модалки (до выбора): modal-content/DIV/false/dialog/Выбор сертификата Сертификат Тип сертифи | Sticky__root/DIV/false/-/Выбор сертификата | ModalHeader__root/DIV/false/-/Выбор сертификата | modal-close/BUTTON/false/-/ | Gapped__vertical/DIV/false/-/Сертификат Тип сертификата: физическое л | Gap`
- `2026/12/27 07:47:06 cert card: CLICKED DIV tid=certificateDatesBlock row=certificateDatesBlock txt=Действует до 17 февраля 2027`
- `tids модалки (после «Выбрать»): modal-content/DIV/false/dialog/Выбор доверенности | Sticky__root/DIV/false/-/Выбор доверенности | ModalHeader__root/DIV/false/-/Выбор доверенности | modal-close/BUTTON/false/-/ | Spinner__root/DIV/false/-/ | Sticky__root/DIV/false/-/ | ModalFooter__root/DIV/false/-/`
- `2026/12/27 07:47:08 === 5. модалка доверенности`
- `2026/12/27 07:47:10 === 6. «Сохранить»: CLICKED BUTTON tid=Button__rootElement txt=Сохранить`
- `tids модалки (после «Сохранить»): modal-content/DIV/false/dialog/Проверяем компоненты Проверяем необходим | Sticky__root/DIV/false/-/Проверяем компоненты | ModalHeader__root/DIV/false/-/Проверяем компоненты | MiniModal__icon/DIV/false/-/ | Spinner__root/DIV/false/-/ | MiniModal__title/DIV/false/-/Пр`
- `----- t+3s -----`
- `visible modals = 2`
- `PM_IN cadesplugin_loaded`
- `----- t+6s -----`
- `visible modals = 2`
- `PM_IN cadesplugin_loaded`
- `----- t+9s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+12s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `shot: /tmp/pluginsign_04.png`
- `----- t+15s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+18s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+21s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+24s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+27s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+30s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+33s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+36s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+39s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+42s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+45s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+48s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+51s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+54s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `----- t+57s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `shot: /tmp/pluginsign_19.png`
- `----- t+60s -----`
- `visible modals = 0`
- `PM_IN cadesplugin_loaded`
- `shot: /tmp/pluginsign_20.png`
- `========== СЕТЕВОЕ (перехват XHR/postMessage) ==========`
- `PM_IN cadesplugin_loaded XHR GET 200 https://logist.kontur.ru/api/feature-flags/for-organization/2849e025-11cf-414c-88ad-7700163ae113?featureName=kl_epl_502_enabled&featureName=kl_use_dep :: {"kl_epl_502_enabled":false,"kl_use_departments_in_etrn":false,"kl_the_widget":true,"kl_referral_program_link`
- `========== ОШИБКИ СТРАНИЦЫ ==========`

## 3. Сеть: полная цепочка с кодами (ретривер №2, UTC)

Фильтр: `api.kontur.ru` (widget/`platform-crypto`) и `logist.kontur.ru/api`. `204` — preflight `OPTIONS` (CORS), за ним идёт сам запрос.

```
04:46:58  200  https://logist.kontur.ru/api/auth/settings
04:46:58  200  https://logist.kontur.ru/api/contextual-tours/views?tourName=FirstShowDiadocOrgsListFakeTourName&tourName=EpdReadyInfoBlockFakeTourName&tour
04:46:58  200  https://logist.kontur.ru/api/feature-flags/for-organization/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0?featureName=kl_old_interface_user&featureNa
04:46:58  200  https://logist.kontur.ru/api/user/boxes
04:46:58  200  https://logist.kontur.ru/api/organization/ready-to-register-by-diadoc-box
04:46:58  204  https://wsd-fingerprint.kontur.ru/api/v2/fingerprint
04:46:58  204  https://wsd-fingerprint.kontur.ru/api/v2/fingerprint
04:46:58  200  https://wsd-fingerprint.kontur.ru/api/v2/fingerprint
04:46:58  200  https://wsd-fingerprint.kontur.ru/api/v2/fingerprint
04:47:01  200  https://logist.kontur.ru/api/user/boxes/2849e025-11cf-414c-88ad-7700163ae113/permissions
04:47:01  200  https://logist.kontur.ru/api/widget/config?bundleId=ebf2fa02-4817-4d34-ae40-38cce268cc1b
04:47:01  200  https://logist.kontur.ru/api/feature-flags/for-organization/3ee28ed5-7a75-4b38-aae0-978342dd1ca4?featureName=kl_epl_reports&featureName=kl_e
04:47:01  200  https://logist.kontur.ru/api/feature-flags/for-organization/2849e025-11cf-414c-88ad-7700163ae113?featureName=kl_epl_502_enabled&featureName=
04:47:01  200  https://logist.kontur.ru/api/boxes/2849e025-11cf-414c-88ad-7700163ae113/tariff-expiration-banner
04:47:01  200  https://logist.kontur.ru/api/transportations/changes/negotiate?negotiateVersion=1
04:47:01  200  https://logist.kontur.ru/api/entities/changes/negotiate?negotiateVersion=1
04:47:02  204  https://logist-api.kontur.ru/v1/docflows/forwarders-receipts/search
04:47:02  204  https://logist-api.kontur.ru/v1/transportation-orders/search
04:47:02  204  https://logist-api.kontur.ru/v1/docflows/forwarding-orders/search
04:47:02  200  https://logist.kontur.ru/api/boxes/2849e025-11cf-414c-88ad-7700163ae113/transportations
04:47:02  200  https://logist-api.kontur.ru/v1/transportation-orders/search
04:47:02  200  https://logist-api.kontur.ru/v1/docflows/forwarders-receipts/search
04:47:02  200  https://logist-api.kontur.ru/v1/docflows/forwarding-orders/search
04:47:04  200  https://logist.kontur.ru/api/signing-settings/Transportation
04:47:04  200  https://logist.kontur.ru/api/widget/config?bundleId=PlatformCrypto.Widget
04:47:04  204  https://api.kontur.ru/platform-crypto/v1.2/widget/metadata
04:47:04  200  https://api.kontur.ru/platform-crypto/v1.2/widget/metadata
04:47:05  204  https://api.kontur.ru/platform-crypto/v1.2/widget/scenario/Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill
04:47:05  200  https://api.kontur.ru/platform-crypto/v1.2/widget/scenario/Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill
04:47:05  204  https://wsd-fingerprint.kontur.ru/api/v2/fingerprint
04:47:05  204  https://wsd-fingerprint.kontur.ru/api/v2/fingerprint
04:47:05  204  https://api.kontur.ru/platform-crypto/v1.2/onboardings?scenario=Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill
04:47:05  200  https://wsd-fingerprint.kontur.ru/api/v2/fingerprint
04:47:05  200  https://api.kontur.ru/platform-crypto/v1.2/onboardings?scenario=Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill
04:47:05  200  https://wsd-fingerprint.kontur.ru/api/v2/fingerprint
04:47:05  204  https://api.kontur.ru/notarius-ex/v1/users/scenario/certs
04:47:05  200  https://api.kontur.ru/notarius-ex/v1/users/scenario/certs
04:47:05  204  https://m4d-api.kontur.ru/widget/v1/environment
04:47:06  204  https://api.kontur.ru/platform-crypto/v1.2/certificates?scenario=Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill
04:47:06  200  https://api.kontur.ru/platform-crypto/v1.2/certificates?scenario=Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill
04:47:06  200  https://m4d-api.kontur.ru/widget/v1/environment
04:47:07  204  https://api.kontur.ru/platform-crypto/v1.2/organizations/resource/3ee28ed5-7a75-4b38-aae0-978342dd1ca4/inn?resourceType=logistics.organizati
04:47:07  200  https://api.kontur.ru/platform-crypto/v1.2/organizations/resource/3ee28ed5-7a75-4b38-aae0-978342dd1ca4/inn?resourceType=logistics.organizati
04:47:08  204  https://m4d-api.kontur.ru/widget/v1/feature-flags
04:47:08  200  https://m4d-api.kontur.ru/widget/v1/feature-flags
04:47:08  204  https://m4d-api.kontur.ru/widget/v1/paper-poas/representative
04:47:08  204  https://m4d-api.kontur.ru/widget/v1/list/by-scope
04:47:08  204  https://m4d-api.kontur.ru/widget/v1/operations/by-scope
04:47:08  200  https://m4d-api.kontur.ru/widget/v1/paper-poas/representative
04:47:08  200  https://m4d-api.kontur.ru/widget/v1/operations/by-scope
04:47:08  200  https://m4d-api.kontur.ru/widget/v1/list/by-scope
04:47:10  200  https://logist.kontur.ru/api/boxes/2849e025-11cf-414c-88ad-7700163ae113/transportations/a86ca388-cf11-97c3-a6bd-f2d4306d610e/recipient/docum
04:47:10  204  https://api.kontur.ru/platform-crypto/v1.2/limits?scenario=Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill&confirmationType=Iron
04:47:10  200  https://api.kontur.ru/platform-crypto/v1.2/limits?scenario=Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill&confirmationType=Iron
04:47:10  204  https://api.kontur.ru/platform-crypto/v1.2/operations/sign
04:47:10  200  https://api.kontur.ru/platform-crypto/v1.2/operations/sign
04:47:11  204  https://api.kontur.ru/platform-crypto/v1.2/operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a203-083210224674/iron/signatu
04:47:11  200  https://api.kontur.ru/platform-crypto/v1.2/operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a203-083210224674/iron/signatu
04:47:11  204  https://api.kontur.ru/platform-crypto/v1.2/operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a203-083210224674/iron/signatu
04:47:11  201  https://api.kontur.ru/platform-crypto/v1.2/operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a203-083210224674/iron/signatu
04:47:15  204  https://api.kontur.ru/platform-crypto/v1.2/operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a203-083210224674/status
04:47:15  200  https://api.kontur.ru/platform-crypto/v1.2/operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a203-083210224674/status
04:47:15  200  https://logist.kontur.ru/api/crypto-signing/operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a203-083210224674/documents/c
04:47:16  200  https://logist.kontur.ru/api/boxes/2849e025-11cf-414c-88ad-7700163ae113/documents/recipient-primary-signatures
04:47:17  200  https://logist.kontur.ru/api/boxes/2849e025-11cf-414c-88ad-7700163ae113/documents/fetch?ids=a86ca388-cf11-97c3-a6bd-f2d4306d610e
04:48:02  204  https://logist-api.kontur.ru/v1/docflows/forwarders-receipts/search
04:48:02  204  https://logist-api.kontur.ru/v1/docflows/forwarding-orders/search
04:48:02  200  https://logist-api.kontur.ru/v1/docflows/forwarding-orders/search
04:48:02  200  https://logist-api.kontur.ru/v1/docflows/forwarders-receipts/search
```
Сбои сети за прогон (шторм недоступных контурных сервисов — **есть и в эталоне, к подписи отношения не имеет**):

- ?: 24
- net::ERR_ABORTED: 8
- net::ERR_BLOCKED_BY_ORB: 2

## 4. Тела ответов `api.kontur.ru/platform-crypto/v1.2/*` (ключ к пониманию)

**`widget/metadata`** (size=1164)

```json
{"widgetsMetadata":{"Portal.CertificatesList.Widget":{"widgetUrl":"https://cdn.kontur.host/environments/Prod/bundles/Portal.CertificatesList.Widget/files/assets/loader-BsXZKgDw.js","importDependencies":{"apiUrl":"https://api.kontur.ru","prolongationApiUrl":"https://cabinet-certificates-list.kontur.ru","cabinetUrl":"https://cabinet.kontur.ru","trackerUrl":"https://metrika.kontur.ru","trackerEnv":"prod","defaultInstallDiskUrl":"https://install.kontur.ru/kontur?fast","addHostToTrustedUrl":"https://help.kontur.ru/content/components/AddToTrusted_User.exe","isDeveloperEnv":"false","wsdFingerprintUrl":"https://wsd-fingerprint.kontur.ru"}},"AccessConfirmWidget":{"widgetUrl":"https://cdn.kontur.host/environments/Prod/bundles/AccessConfirmWidget/files/assets/loader-BaknI5-t.js","importDependencies":{"apiUrl":"https://api.kontur.ru/access-confirm/v1"}},"m4d-widget":{"widgetUrl":"https://cdn.kontur.host/environments/Prod/bundles/m4d-widget/files/assets/loader-D6WLeHTX.js","importDependencies":{"apiUrl":"https://m4d-api.kontur.ru/widget/v1/","otelGateUrl":"https://hercules.kontur.ru/frontend-gate/"}}},"otelGateUrl":"https://hercules.kontur.ru/frontend-gate/"}
```

**`widget/scenario/Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill`** (size=131)

```json
{"userId":"2bbfd625-aec7-4a19-84aa-8bf0256bf5a0","powerOfAttorneyParameters":{"poaTypes":["b2b"],"continueWithoutPoaEnabled":true}}
```

**`onboardings?scenario=Logistics.PlatformCrypto.Web.Sign.ElectronicWaybi`** (size=932)

```json
{"allowedOnboardings":[{"type":"GosKeyLE","appStoreUrl":"https://apps.apple.com/ru/app/id1566096745","googlePlayUrl":"https://play.google.com/store/apps/details?id=ru.gosuslugi.goskey","appGalleryUrl":"https://appgallery.huawei.com/#/app/C104297607","ruStoreUrl":"https://apps.rustore.ru/app/ru.gosuslugi.goskey"},{"type":"GosKeyPersonNonQual","appStoreUrl":"https://apps.apple.com/ru/app/id1566096745","googlePlayUrl":"https://play.google.com/store/apps/details?id=ru.gosuslugi.goskey","appGalleryUrl":"https://appgallery.huawei.com/#/app/C104297607","ruStoreUrl":"https://apps.rustore.ru/app/ru.gosuslugi.goskey"},{"type":"GosKeyPersonQual","appStoreUrl":"https://apps.apple.com/ru/app/id1566096745","googlePlayUrl":"https://play.google.com/store/apps/details?id=ru.gosuslugi.goskey","appGalleryUrl":"https://appgallery.huawei.com/#/app/C104297607","ruStoreUrl":"https://apps.rustore.ru/app/ru.gosuslugi.goskey"},{"type":"Iron"}]}
```

**`certificates?scenario=Logistics.PlatformCrypto.Web.Sign.ElectronicWayb`** (size=478)

```json
{"certificates":[{"thumbprint":"7a890a82b28e9569daf02fe35fa37737e2b3a64a","subject":{"fio":"Сичкарук Евгений Александрович","post":"","innLE":"","personInn":"382703546533","organization":""},"issuer":{"issuerCN":"ООО \"Сертум-Про\""},"validFrom":"2026-02-17T07:10:24+00:00","validTo":"2027-02-17T07:20:24+00:00","engineTypes":["Iron"],"confirmationTypes":["Iron"],"ownerType":"Person","validationType":"Qualified","needPowers":true,"isQualified":true,"hasBuiltInLicense":true}]}
```

**`organizations/resource/3ee28ed5-7a75-4b38-aae0-978342dd1ca4/inn?resour`** (size=32)

```json
{"organizationInn":"3808199294"}
```

**`limits?scenario=Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill&co`** (size=80)

```json
{"maxDocumentsCount":1000,"maxTotalSize":1073741824,"maxDocumentSize":209715200}
```

**`operations/sign`** (size=82)

```json
{"id":"2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a203-083210224674"}
```

**`operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a20`** (size=234)

```json
{"clientSigningType":"CmsWithSignedProperties","hashAlgorithmOid":"1.2.643.7.1.1.2.2","documentsHashes":[{"documentId":"0763deba-d1e6-45ce-8c7a-8b9ea521c172","hash":"398349004CAD62E4673395E1C9C5AB90762B917631AA89EDCB6F401630149BF4"}]}
```

**`operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a20`** (size=262)

```json
{"id":"2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd724-62ed-4e7f-a203-083210224674","status":{"code":"Completed","reason":"","message":""},"results":[{"id":"258f7a80-9db0-4a10-9622-ed1ef5021e99","size":3458,"correlationId":"c00df4ce-0aab-4918-95ca-acaabf792ee4"}]}
```

## 5. Тела ответов `logist.kontur.ru/api/*` (подпись документа)

**`auth/settings`** (size=270)

```
{"authority":"https://identity.kontur.ru","clientId":"kl.storehouse.web_authV2","responseType":"code","scope":"openid profile kl.storehouse.web_authV2 kl.public.api kl.transportations.orders.public.api kl.transportations.trip-specifications.api auth.sid offline_access"}
```

**`contextual-tours/views?tourName=FirstShowDiadocOrgsListFakeTourName&to`** (size=191)

```
[{"tourName":"FirstShowDiadocOrgsListFakeTourName","viewedAt":"2026-05-06T11:11:23.6372897+00:00"},{"tourName":"EpdReadyInfoBlockFakeTourName","viewedAt":"2026-09-13T08:54:08.6316699+00:00"}]
```

**`feature-flags/for-organization/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0?fe`** (size=52)

```
{"kl_old_interface_user":true,"kl_openreplay":false}
```

**`user/boxes`** (size=2415)

```
{"actual":[{"organization":{"orgId":"3ee28ed5-7a75-4b38-aae0-978342dd1ca4","inn":"3808199294","kpp":"380801001","diadocBoxId":"2849e025-11cf-414c-88ad-7700163ae113","fullName":"Общество с ограниченной ответственностью Строительная Компания \"Востокспецстрой\"","shortName":"ООО СК \"ВОСТОКСПЕЦСТРОЙ\"","orgRoles":["consignor","consignee","carrier"],"orgFeatures":[{"featureName":"work_mode","value":"production"},{"featureName":"bill_mode","value":"default"},{"featureName":"roaming_mode","value":"Fa…
```

**`organization/ready-to-register-by-diadoc-box`** (size=2)

```
[]
```

**`user/boxes/2849e025-11cf-414c-88ad-7700163ae113/permissions`** (size=1646)

```
{"employee":{"isAdmin":true,"transportationWorkMode":"TransportationEmployee","eplWorkMode":"SectionDisabled","permittedRoles":["employee","organization-admin"],"permittedDuties":["consignor","consignee","carrier","administrator"],"permittedOperations":["admininvite","trn-create-edit","trn-sign","trn-archive","trn-pass-to-sign","trn-pass-to-driver","trn-sign-primary-documents","trn-pass-to-other-organization","trn-section-watch","trn-create","trn-edit","trn-employee-report-download","poa.api.poa…
```

**`widget/config?bundleId=ebf2fa02-4817-4d34-ae40-38cce268cc1b`** (size=581)

```
{"widgetUrl":"https://cdn.kontur.host/environments/Prod/bundles/voc-widget/files/assets/loader-BHgFgEyL.js","importDependencies":{"apiUrl":"https://ntf.kontur.ru/onboarding/api/v1/","authProxyApiUrl":"https://api.kontur.ru/api-gateway/VoC/onboarding/api/v1/","authUrl":"https://auth.kontur.ru","formsWidgetUrl":"https://forms.kontur.ru/widget/loader","otelGateUrl":"https://hercules.kontur.ru/frontend-gate/","metrikaOrigin":"https://metrika.kontur.ru","fingerprintOrigin":"https://wsd-fingerprint.ko…
```

**`feature-flags/for-organization/3ee28ed5-7a75-4b38-aae0-978342dd1ca4?fe`** (size=622)

```
{"kl_epl_reports":false,"kl_epl_t1_id_visibility":false,"kl_vehicle_handbook":true,"kl_widget_goskey":true,"kl_trip_registries_X5":false,"kl_transportation_use_universal_message":false,"kl_epl_show_format_mismatch_error":false,"kl_candy_form_order_request":true,"kl_dont_use_forwarding_order":false,"kl_settings_external_drivers_copy_guid":false,"kl_insight_reports":true,"kl_create_etrn_from_transportation_order":true,"kl_create_etrn_from_forwarding_order":true,"kl_m4d_widget_by_scope":true,"kl_m4…
```

**`feature-flags/for-organization/2849e025-11cf-414c-88ad-7700163ae113?fe`** (size=717)

```
{"kl_epl_502_enabled":false,"kl_use_departments_in_etrn":false,"kl_the_widget":true,"kl_referral_program_link":true,"kl_the_widget_candy_forms":true,"kl_the_widget_etrn_t1":true,"kl_the_widget_etrn_t2_t4":true,"kl_the_widget_etrn_t3":true,"kl_the_widget_etrn_t5":true,"kl_the_widget_etrn_t6":true,"kl_the_widget_etrn_t7":true,"kl_the_widget_etrn_t8":true,"kl_the_widget_etrn_cancel_sign":true,"kl_the_widget_etrn_mass_signing":true,"kl_the_widget_epl_p1":true,"kl_the_widget_epl_p2":true,"kl_the_widg…
```

**`boxes/2849e025-11cf-414c-88ad-7700163ae113/tariff-expiration-banner`** (size=49)

```
{"isExhausted":false,"statusCode":"haveResource"}
```

**`transportations/changes/negotiate?negotiateVersion=1`** (size=316)

```
{"negotiateVersion":1,"connectionId":"L0rvIrL7GqzBxr_FiBl2aw","connectionToken":"BFn6Vzn-FELrpA7eXkE8tA","availableTransports":[{"transport":"WebSockets","transferFormats":["Text","Binary"]},{"transport":"ServerSentEvents","transferFormats":["Text"]},{"transport":"LongPolling","transferFormats":["Text","Binary"]}]}
```

**`entities/changes/negotiate?negotiateVersion=1`** (size=316)

```
{"negotiateVersion":1,"connectionId":"0qGj936XetHklXtBYKN1gg","connectionToken":"1Y2c9xQYSPQTRYQ7hcC_Sg","availableTransports":[{"transport":"WebSockets","transferFormats":["Text","Binary"]},{"transport":"ServerSentEvents","transferFormats":["Text"]},{"transport":"LongPolling","transferFormats":["Text","Binary"]}]}
```

**`boxes/2849e025-11cf-414c-88ad-7700163ae113/transportations`** (size=41243)

```
{"items":[{"id":"46aed84b-1e24-abc1-1ed1-25e01a734012","waybillNumber":"0000256294","waybillDate":"25.12.2026","orderNumber":"Без номера","orderDate":"2026-12-25T00:00:00+00:00","cargoName":"Сборный груз","isTrashed":false,"participants":[{"participantId":"86ea2015-2836-42b1-8fbb-a08b3584ae4f","name":"ООО \"ИНК-СЕРВИС\"","inn":"3849037856","roles":["Consignor","Consignee"]},{"participantId":"2849e025-11cf-414c-88ad-7700163ae113","name":"ООО СК \"ВОСТОКСПЕЦСТРОЙ\"","inn":"3808199294","roles":["Ca…
```

**`signing-settings/Transportation`** (size=118)

```
{"scenario":"Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill","organizationResourceType":"logistics.organization"}
```

**`widget/config?bundleId=PlatformCrypto.Widget`** (size=373)

```
{"widgetUrl":"https://cdn.kontur.host/environments/Prod/bundles/PlatformCrypto.Widget/files/assets/loader-BYa-RXaC.js","importDependencies":{"apiUrl":"https://api.kontur.ru","trackerUrl":"https://metrika.kontur.ru","trackerEnv":"prod","isDeveloperEnv":"false","telemetryKey":"12568b6f-5f40-f6be-854d-6c288fd0691f"},"otelGateUrl":"https://hercules.kontur.ru/frontend-gate/"}
```

**`boxes/2849e025-11cf-414c-88ad-7700163ae113/transportations/a86ca388-cf`** (size=14976)

```
{"generatedTitles":[{"document":{"fileId":"0763deba-d1e6-45ce-8c7a-8b9ea521c172","correlationId":"c00df4ce-0aab-4918-95ca-acaabf792ee4"},"title":{"parentId":{"messageId":"00000000-0000-0000-0000-000000000000","entityId":"4e82663b-4702-945c-fbc0-8bba6d5214b1"},"contentLocation":{"contentBase64":"PD94bWwgdmVyc2lvbj0iMS4wIiBlbmNvZGluZz0id2luZG93cy0xMjUxIj8+CjzU4OnrIMjk1ODp6z0iT05fVFJOQUNMUFBSSU5fMkJNLTk2ODY0MjkzNzItOTY4NjAxMDAwLTIwMjMwOTIwMDIyODU1MzA4MDAyMF8yQk0tOTY5MDA2Njg3Ni05NjkwMDEwMDAtMjAyMzA5…
```

**`crypto-signing/operations/2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-581bd72`** (size=4612)

```
MIINfgYJKoZIhvcNAQcCoIINbzCCDWsCAQExDDAKBggqhQMHAQECAjALBgkqhkiG9w0BBwGgggjxMIII7TCCCJqgAwIBAgIQYPZ1k2Q4m45K1r0nAZxqeDAKBggqhQMHAQEDAjCCAXMxGzAZBgkqhkiG9w0BCQEWDGNhQHNlcnR1bS5ydTEYMBYGBSqFA2QBEg0xMTE2NjczMDA4NTM5MRUwEwYFKoUDZAQSCjY2NzMyNDAzMjgxCzAJBgNVBAYTAlJVMTMwMQYDVQQIDCo2NiDQodCy0LXRgNC00LvQvtCy0YHQutCw0Y8g0L7QsdC70LDRgdGC0YwxITAfBgNVBAcMGNCV0LrQsNGC0LXRgNC40L3QsdGD0YDQszE+MDwGA1UECQw10YPQuy4g0JzQsNC70L7Qv9GA0YPQtNC90LDRjywg0YHRgtGALiA1LCDQvtGE0LjRgSA3MTUxMDAuBgNVBAsMJ9Cj0LTQvtGB0YLQvtCy0LXR…
```

**`boxes/2849e025-11cf-414c-88ad-7700163ae113/documents/recipient-primary`** (size=338)

```
{"signedEntities":[{"transportationId":"a86ca388-cf11-97c3-a6bd-f2d4306d610e","documentId":{"messageId":"00000000-0000-0000-0000-000000000000","entityId":"4e82663b-4702-945c-fbc0-8bba6d5214b1"},"titleId":"9d88f7f5-752c-6a31-7442-63c88713703b","diadocEntityId":"2346c75f-58f8-4a67-81ba-6060a118a72b"}],"notSignedEntities":[],"warnings":[]}
```

**`boxes/2849e025-11cf-414c-88ad-7700163ae113/documents/fetch?ids=a86ca38`** (size=3952)

```
{"transportations":[{"id":"a86ca388-cf11-97c3-a6bd-f2d4306d610e","waybillNumber":"000035225   ","waybillDate":"26.12.2026","orderNumber":"Без номера","orderDate":"2026-12-26T00:00:00+00:00","cargoName":"Груз №1","isTrashed":false,"participants":[{"participantId":"f325f6a0-c527-4ede-988e-fb5af9148d67","name":"ООО \"Автотест ГО\"","inn":"9690066876","roles":["Consignor"]},{"participantId":"2849e025-11cf-414c-88ad-7700163ae113","name":"ООО СК \"ВОСТОКСПЕЦСТРОЙ\"","inn":"3808199294","roles":["Carrie…
```

## 6. Консоль / исключения / Log-записи (ретривер №2, все фреймы)

- [console/error] x2: `Support center initialization error: Loading error: failed to load Support Center`
- [log/error] x2: `Failed to load resource: the server responded with a status of 401 ()`
- [console/error] x1: `iS: in scenario web fail to get data Failed to fetch (ntf.kontur.ru)
    at dC (https://logist.kontur.ru/static/js/kl[CUF1VL9oKzOsHIQN].js:71:163260)
    at Obj`
- [log/error] x1: `Connecting to 'https://wsd-fingerprint.kontur.ru/api/v2/fingerprint' violates the following Content Security Policy directive: "connect-src https://api.kontur.r`
- [log/error] x1: `Fetch API cannot load https://wsd-fingerprint.kontur.ru/api/v2/fingerprint. Refused to connect because it violates the document's Content Security Policy.`

> Ошибок виджета `PlatformCrypto.Widget` и исключений в iframe виджета **нет**; CSP-ошибка на `wsd-fingerprint.kontur.ru` присутствует и здесь, и в неудачных прогонах сервиса — не признак отказа подписи.

## 7. Контраст с прогоном сервиса (`scr-svc`, `SIGN_ONLY=1`, та же 000035225)

| шаг | эталон (этот лог) | сервис (прогон 10:11–10:12, `scr-svc`) |
|---|---|---|
| шаги 1–6, выбор сертификата, «Сохранить» | есть | есть, формулировки совпадают |
| `POST platform-crypto/v1.2/operations/sign` | `200` + `{"id":"2bbfd625-…"}` | `200` |
| `GET platform-crypto/v1.2/operations/<id>` | `201` с `documentsHashes` (хэш для подписи) | **нет ни одного запроса** |
| команда плагину `crypto.signHash` | есть (архив метрик: 4 упоминания — ручные прогоны) | **нет** (0 за все прогоны сервиса) |
| `GET logist…/api/crypto-signing/operations/<id>/documents/…` | `200` | **нет** |
| `POST …/documents/recipient-primary-signatures` | `200` `signedEntities` | **нет** |
| консоль/исключения виджета | нет | нет (только CSP `wsd-fingerprint`) |
| процесс `kontur.plugin.host` | жив, запросы подписи доходят | жив, `futex_do_wait` 9 потоков, за 8 с ноль syscall — команда не приходила |
| `GET …/api/boxes/.../documents?status=waitSigning` | 30+ раз (листает очередь) | ровно **1** раз — и ни одного после «Сохранить» |

## 8. Вывод
- HTTP-слой сервиса идентичен эталону вплоть до создания операции: обрыв **после** `operations/sign` — виджет не получает хэши и не зовёт плагин; ни одной ошибки с его стороны.
- Значит расхождение в том, **чем виджет получает команду продолжать**: в эталоне после `operations/sign` следует `GET operations/<id>` (201 с хэшами) — в сервисе этот запрос не появляется вообще.
- Гипотезы, которые проверяет пункт 1 (дампировать тела в сервисе и сравнить побайтово): ответ `operations/sign` в сервисе может отличаться (например, другой `confirmationType`/ошибка в теле при `200`); либо виджету не хватает сообщения от расширения (`postMessage`-мост `cadesplugin_loaded` → `window.cryptoCadesProxy`), которое в эталоне обеспечивают **расширения плагина** (`PM_IN cadesplugin_loaded` в журнале эталона); либо в сервисе вкладка виджета работает без `Runtime.enable`-адекватного `Page.addScriptToEvaluateOnNewDocument`-порядка (у сервиса навигация выполняется **до** входа в `ctx`).
- Минимальная проверка пункта 1: включить в сервисе `Network.getResponseBody` для `operations/sign` и `GET operations/<id>` и сравнить JSON с разделом 4; параллельно — проверить, видит ли сервис `PM_IN cadesplugin_loaded` (в сервисе слушатель `MessageReceived` есть, в журнале сервиса таких строк не было).

---

# ЧАСТЬ 2. Пункт 1 — дамп тел в самом сервисе и сравнение с эталоном

Замер 27.12.2026, VPS 212.113.99.207. Сервис `scr-svc` (`SIGN_ONLY=1`, `PLUGIN_SIGN=` — берёт первую из 7, реально всегда `000035225`).

## 9. Что добавлено в сервис для наблюдаемости (без commit)

`SCRP/signonce.go`, `startNetLog`:
- `NET BODY <код> <url> :: <тело ответа>` — `Network.getResponseBody` по `LoadingFinished`, запрашивается **внутри `chromedp.Run(... ActionFunc)`** (из самого слушателя CDP запрашивать нельзя: `invalid context`);
- `NET POST <url> :: <тело запроса>` — `Network.GetRequestPostData` по `RequestWillBeSent` для `POST`/`PUT`;
- фильтр `watch`: `platform-crypto`, `crypto-signing`, `recipient-primary-signatures`, `signing-settings`, `widget/config`, `recipient/documents/title`.

`SCRP/pluginflow.go`: периодический дрейн `window.__errs`/`window.__plugin` переведён на `splice(0)` — раньше один и тот же буфер печатался каждый тик и забивал журнал.

Внешний наблюдатель (для эталона и для сервиса, вторым CDP-клиентом к тому же Chrome): `/tmp/refcap.js` (сеть + тела + консоль + исключения + postData), `/tmp/frames.js` (`postMessage` в main-world каждого фрейма через `Runtime.evaluate` по `contextId`).

Флаги Chromium **идентичны**: 12 флага в сервисе и 12 в эталоне, `diff` пуст. Перехватчики страницы тоже идентичны (оба закрывают только `XMLHttpRequest` и `window.postMessage`, `fetch` виджета не трогает).

## 10. Тела `operations/sign`: сервис vs эталон — совпадают

```
ЭТАЛОН: {"scenario":"Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill","certificate":{"thumbprint":"7a890a82b28e9569daf02fe35fa37737e2b3a64a","confirmationType":"Iron"},"documents":[{"id":"00e7618f-f3cf-4abc-a164-d183d551d57c"}],"powers":{"Discriminator":"ElectronicPoa","poaNumber":"c7d6c764-264a-4c48-a2ad-96fba8b8cb06","principalInn":"3808199294","representativeInn":"382703546533"}}
СЕРВИС: {"scenario":"Logistics.PlatformCrypto.Web.Sign.ElectronicWaybill","certificate":{"thumbprint":"7a890a82b28e9569daf02fe35fa37737e2b3a64a","confirmationType":"Iron"},"documents":[{"id":"47f26cf1-3a19-4170-9ff0-306a55d07dbb"}],"powers":{"Discriminator":"ElectronicPoa","poaNumber":"c7d6c764-264a-4c48-a2ad-96fba8b8cb06","principalInn":"3808199294","representativeInn":"382703546533"}}
ответ эталона: {"id":"2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-…"}   (200)
ответ сервиса: {"id":"2bbfd625-aec7-4a19-84aa-8bf0256bf5a0-…"}   (200)
```
Отличается только `documents[].id` (новый `fileId` на каждый прогон — это ожидаемо). Ответы `limits`, `certificates`, `widget/*`, `organizations/.../inn`, `signing-settings`, `widget/config` в сервисе такие же по структуре, значения те же.

## 11. Где именно расходятся состояния виджета

Порядок HTTP после «Сохранить» (оба прогона, `NET`):

| шаг | эталон (`pfpm`, 08:31) | сервис (`scr-svc`, 08:27 journal) |
|---|---|---|
| `POST operations/sign` | 200 | 200 |
| `GET …/operations/<id>/iron/signature/hashes` | **200** | **нет** |
| `POST …/operations/<id>/iron/signature/upload` | **201** | нет |
| `GET …/operations/<id>/status` | 200 | нет |
| `POST logist…/crypto-signing/operations/<id>/documents/<doc>/result` | 200 | нет |
| `POST …/documents/recipient-primary-signatures` | 200 `signedEntities` | нет |

Команды, которые реально получил `kontur.plugin.host` (метрики `/var/tmp/skbkontur/plugin/metrics`, файлы — UUID, внутри JSON с `"action":"…"`):

| команда | эталон 08:29–08:33 | сервис 08:37–08:41 |
|---|---|---|
| `crypto.getCryptoProviders` | 4 (наш проб) | 3 (наш проб) |
| `plugin.info` | 4 | 1 |
| `crypto.provider.search` | 6 | 1 |
| `cert.search` | **6** | **0** |
| `crypto.provider.cryptopro.getLicense` | **2** | **0** |
| `crypto.signHash` | **2** | **0** |

`postMessage` виджета (main world вкладки, `/tmp/frames.js`):

```
ЭТАЛОН 08:31:04  OUT kontur-toolbox-request commandId=1 extension.info        → ответ
                 OUT commandId=2 plugin.info        → ответ (байт-в-байт как в сервисе)
                 OUT commandId=3 crypto.provider.search → ответ (тот же CSP: id 75, CryptoPro GOST 5.0)
                 OUT commandId=4 crypto.signHash hashes=[{1.2.643.7.1.1.2.2: hex…}] → ответ с подписью MIINfgYJKoZIhvcNAQcC…
СЕРВИС 08:27:10  OUT commandId=1 extension.info        → ответ
                 OUT commandId=2 plugin.info        → ответ
                 OUT commandId=3 crypto.provider.search → ответ
                 (дальше тишина)
```
Ответы `extension.info` (`{"id":"momffihklfhkoakghidmkdocdkbfmoac","state":1,"type":"chrome","version":"3.2.13"},"isNewExtension":true`) и `plugin.info` (`{"architecture":"x86_64","buildType":"stable","clientId":"a8b572b8-…","denied":false,"platform":"linux","pluginVersion":"4.16.0.6195"}`) в сервисе и эталоне **совпадают посимвольно** (кроме `sessionId`).

Ещё один маркер: собственный трекер виджета `metrika.kontur.ru/track-event?c=sign&…` (`id=335`, `url=about:blank`) в эталоне даёт состояния
`a=start` → `a=render&l=certificate-waiting` → `a=render&l=powers-waiting` → `a=render&l=client-signing`
(7 событий), в сервисе — **0 событий**. При этом модалка виджета в сервисе показывается и её текст: `Готовим документ / Нам нужно немного времени, чтобы подготовить документ к подписанию`, а в эталоне в тот же момент — `Проверяем компоненты / Проверяем необходимые компоненты для подписи`.

Отдельно: в эталоне в страницу приходит `{"type":"listen-ready-response","operationResult":{"success":true,"value":{"listen":true}}}`, в сервисе за прогон такого сообщения нет. Строки `listen-ready` нет ни в бандле `PlatformCrypto.Widget` (`loader-BYa-RXaC.js` + chunkи), ни в расширениях профиля — то есть генерирует её не крипто-виджет.

## 12. Вывод по пункту 1

1. Разрыв локализован точнее: виджет в сервисе **не переходит от `crypto.provider.search` к `cert.search`/`getLicense`/`signHash`** и не делает `…/iron/signature/hashes`. Всё, что происходит до этой точки (HTTP, тела запросов и ответов, handshake с расширением, флаги Chromium, перехватчики страницы), — идентично эталону.
2. Значит дело не в теле `operations/sign`, не в сертификате, не в МЧД, не в лицен CSP и не в флагах — эти версии проверены и отсеяны дампами.
3. Виджет в сервисе не отправляет вообще ничего из своей телеметрии (`c=sign`, `id=335`) и остаётся на состоянии «Готовим документ», тогда как эталон в том же месте уже в «Проверяем компоненты». Это единственный независимо наблюдаемый признак, что в сервисе отличается **сам момент запуска/привязки виджета**, а не его ответ на подпись.

## 13. Следующая проверка (ещё не выполнена)

В `NET FAIL` CDP не отдаёт URL, поэтому заблокированные запросы виджета в текущих логах невидимы. Что нужно снять в обоих режимах внешним наблюдателем:
- `Network.responseReceivedExtraInfo` → `blockedCookies[]` (причины блокировки cookie/storage для `metrika.kontur.ru`, `cdn.kontur.host`, `about:blank`-фрейма виджета);
- `Network.largestContentfulPaint`/`webSocketCreated` + `loadingFailed.unreachableUrl` (URL у сбойных запросов);
- `Page.frameAttached`/`frameScheduledNavigation` с `about:blank`-фреймом виджета: есть ли он в сервисе и какие у него `securityOrigin`.

Проверяемая гипотеза: в сервисе фрейм виджета (`url=about:blank`, third-party контекст) получает заблокированные third-party cookies/storage, из-за чего трек/инициализация виджета не завершается, и его state machine не доходит до `cert.search`. Косвенное указание — нулевая виджетовая телеметрия и отсутствие `listen-ready-response` только в сервисе.
