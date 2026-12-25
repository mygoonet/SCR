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

# Убираем протухший сокет и лок-файл после предыдущего запуска контейнера
# (/tmp примонтирован с хоста, они переживают рестарт; без снятия лока Xvfb
# отказывается стартовать: "Server is already active for display 99").
# Если дисплей занят по-настоящему — пробуем следующий номер.
start_xvfb() {
	n=$1
	rm -f "/tmp/.X${n}-lock" "/tmp/.X11-unix/X${n}"
	Xvfb ":${n}" -screen 0 "$XVFB_GEOMETRY" -nolisten tcp >/tmp/xvfb.log 2>&1 &
	XVFB_PID=$!
	i=0
	while [ ! -e "/tmp/.X11-unix/X${n}" ] && [ "$i" -lt 50 ]; do
		i=$((i + 1))
		sleep 0.2
	done
	[ -e "/tmp/.X11-unix/X${n}" ]
}

BASE=${XVFB_DISPLAY#:}
OK=0
for n in $(seq "$BASE" $((BASE + 5))); do
	if start_xvfb "$n"; then
		XVFB_DISPLAY=":$n"
		OK=1
		break
	fi
	disown 2>/dev/null
done

if [ "$OK" -ne 1 ]; then
	echo "entrypoint: Xvfb не поднялся ни на одном дисплее с :$BASE, см. /tmp/xvfb.log" >&2
	cat /tmp/xvfb.log >&2
fi

export DISPLAY=$XVFB_DISPLAY
exec scr "$@"
