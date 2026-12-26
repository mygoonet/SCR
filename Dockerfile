FROM node:22-bookworm-slim AS frontend-builder
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json* ./
RUN npm ci --legacy-peer-deps || npm install --legacy-peer-deps
COPY frontend/ ./
RUN npm run build

FROM golang:1.26-bookworm AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend-builder /src/frontend/dist ./frontend/dist
RUN CGO_ENABLED=0 go build -o /scr .

FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates fonts-liberation libasound2 libatk-bridge2.0-0 libatk1.0-0 \
    libcups2 libdbus-1-3 libdrm2 libgbm1 libgtk-3-0 libpcsclite1 libxft2 \
    libnspr4 libnss3 libx11-xcb1 libxcomposite1 \
    libxdamage1 libxrandr2 xdg-utils xvfb \
    && rm -rf /var/lib/apt/lists/*

# Контур.Плагин ищет каталоги своей конфигурации и без них не может определить
# «remote config path» (в логе хоста: PLUGIN[0x0000006C] available directory not
# found), из-за чего виджет рапортует «не удалось получить список установленных
# криптопровайдеров» и модалка выбора сертификата не появляется. Пустые каталоги
# убирают ошибку — подпись создаётся (2026-12-25, fixes/scrp-fix-2026-12-25.md).
RUN mkdir -p /root/.config/kontur.plugin /root/.config/kontur.plugin.logs \
    /etc/opt/kontur.plugin /var/log/kontur.assistant

# Контур.Плагин из официального deb (тот же файл, что берёт AUR kontur-plugin 4.16.0.6195;
# sha256 f4f39cfdd9178d2daa9eac2e32925c64f6c67e359277758b06a3bd28f980731b).
# В control зависимостей нет, но postinst зовёт systemctl, которого в debian:bookworm-slim
# нет — он падает с exit 1 после распаковки, поэтому `|| true` и его шаги вручную
# (каталоги + chmod pkcs11). Файлы пакета при этом установлены. details: setup.md
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl \
    && curl -fsSL -o /tmp/kontur.plugin_amd64.deb \
        https://api.kontur.ru/drive/v1/public/diag/files/kontur.plugin.admin.003256.deb \
    && (dpkg -i /tmp/kontur.plugin_amd64.deb || true) \
    && mkdir -p /etc/opt/skbkontur/plugin /var/tmp/skbkontur/plugin/metrics \
    && chmod 755 /opt/kontur.plugin/pkcs11 \
    && rm -f /tmp/kontur.plugin_amd64.deb \
    && rm -rf /var/lib/apt/lists/* \
    && ls -l /opt/kontur.plugin/kontur.plugin.host /etc/opt/chrome/native-messaging-hosts/kontur.plugin.json

# Контур.Плагин как распакованное расширение: браузер грузит его --load-extension
# (в headless=new расширение не поднимается, поэтому при EXT_LOAD_PATH scr идёт
# с Xvfb). Без него модалка выбора сертификата не появляется. details: fixdocker.md
COPY ext/kontur-plugin /opt/kontur-plugin

COPY --from=builder /scr /usr/local/bin/scr
COPY --from=builder /src/frontend/dist /frontend/dist
COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh

RUN mkdir -p /home/app/.config/chromium-gost-scrp

ENV CHROME_PATH=/opt/chromium-gost/chromium-gost
ENV USER_DATA_DIR=/home/app/.config/chromium-gost-scrp
ENV EXT_LOAD_PATH=/opt/kontur-plugin
ENV CERT_USER="Сичкарук Евгений Александрович"
# Диалог Контур.Плагина рисуется через GTK — нужен X (см. entrypoint.sh).
ENV DISPLAY=:99

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
