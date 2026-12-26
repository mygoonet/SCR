#!/bin/sh
# Обёртка для cmd/pluginsetup: тот же путь, что на голом хосте, но внутри образа scr.
# Все монтирования БЕЗ :ro (иначе плагин не может chmod хост и манифесты).
#
#   ./docker-pluginsetup.sh                       # только зонд плагина
#   ./docker-pluginsetup.sh -sign 000011648 -watch 60
#
# Переопределение: SCR_IMAGE (образ), SCR_PROFILE (профиль браузера).
set -e
cd "$(dirname "$0")"

IMAGE=${SCR_IMAGE:-scrp-scr}
PROFILE=${SCR_PROFILE:-$HOME/.config/chromium-gost-scrp}
BIN=${SCR_PLUGINSETUP_BIN:-/tmp/pluginsetup}

# бинарник pluginsetup: собираем на хосте (в образ он не кладётся)
if [ ! -x "$BIN" ] || [ ./cmd/pluginsetup/main.go -nt "$BIN" ]; then
	go build -o "$BIN" ./cmd/pluginsetup
fi

docker run --rm --entrypoint sh \
	-v "$PWD:/src" \
	-v "$BIN:/usr/local/bin/pluginsetup" \
	-v /opt/chromium-gost:/opt/chromium-gost \
	-v /opt/cprocsp:/opt/cprocsp \
	-v /var/opt/cprocsp:/var/opt/cprocsp \
	-v /etc/opt/cprocsp:/etc/opt/cprocsp \
	-v /opt/kontur.plugin:/opt/kontur.plugin \
	-v /etc/chromium:/etc/chromium \
	-v "$PROFILE:/profile" \
	-v "$PWD/screenshots:/screenshots" \
	-e LD_LIBRARY_PATH=/opt/cprocsp/lib/amd64 \
	-e HOME=/root \
	"$IMAGE" -c "
	Xvfb :99 -screen 0 1920x1080x24 -nolisten tcp >/tmp/xvfb.log 2>&1 &
	sleep 3
	export DISPLAY=:99
	rm -f /profile/SingletonLock /profile/SingletonCookie /profile/SingletonSocket
	pluginsetup -userdata /profile -extsrc /src/ext/kontur-plugin -extload /src/ext/kontur-plugin $*
"
