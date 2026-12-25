#!/bin/sh
# Контур.Плагин поднимает свой диалог через GTK. Без X-дисплея он падает на
# старте, и подпись не создаётся, при этом путь подписания в UI проходит целик
# (модалка закрывается), поэтому рапортовали ложное «накладная подписана».
# Признак в логах плагина: ERROR | init | gtk_init_check failed
# (см. fixes/scrp-fix-2026-12-25.md).
#
# Поднимаем виртуальный X и экспортируем DISPLAY до старта scr.
XVFB_DISPLAY=${SCR_XVFB_DISPLAY:-:99}
XVFB_GEOMETRY=${SCR_XVFB_GEOMETRY:-1920x1080x24}

# Убираем протухший сокет после предыдущего запуска контейнера
# (/tmp примонтирован с хоста, сокет может пережить рестарт).
rm -f "/tmp/.X11-unix/X${XVFB_DISPLAY#:}"

Xvfb "$XVFB_DISPLAY" -screen 0 "$XVFB_GEOMETRY" -nolisten tcp >/tmp/xvfb.log 2>&1 &
XVFB_PID=$!

i=0
while [ ! -e "/tmp/.X11-unix/X${XVFB_DISPLAY#:}" ] && [ "$i" -lt 50 ]; do
	i=$((i + 1))
	sleep 0.2
done

if [ ! -e "/tmp/.X11-unix/X${XVFB_DISPLAY#:}" ]; then
	echo "entrypoint: Xvfb не поднялся (DISPLAY=$XVFB_DISPLAY), см. /tmp/xvfb.log" >&2
fi

export DISPLAY=$XVFB_DISPLAY
exec scr "$@"
