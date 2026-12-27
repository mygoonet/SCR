#!/usr/bin/env bash
# Деплой scr-svc на боевой хост.
#
# Порядок ВАЖЕН:
#   1) остановить ВСЕ контейнеры Docker и снять с них restart-политику — на хосте
#      живёт дубль того же сервисa (compose-проект scr, контейнер scr-scr-1), он
#      подписывает те же накладные тем же аккаунтом Конттура и вешает настоящий
#      прогон на «Готовим документ»;
#   2) убить осиротевшие chromium (иначе SingletonLock в профиле и браузер не
#      поднимется);
#   3) залить бинарь и перезапустить сервис.
#
# Использование: ./deploy.sh            — собрать из рабочего дерева и задеплоить
#               SKIP_BUILD=1 ./deploy.sh — залить уже собранный /tmp/scr-svc
set -euo pipefail

HOST="${DEPLOY_HOST:-root@212.113.99.207}"
KEY="${DEPLOY_KEY:-$HOME/.ssh/deploy_scr}"
UNIT="${DEPLOY_UNIT:-scr-svc}"
PROFILE="${DEPLOY_PROFILE:-/root/chromium-profile}"
LOCAL_BIN="${LOCAL_BIN:-/tmp/scr-svc}"

sq() { ssh -o BatchMode=yes -i "$KEY" -o IdentitiesOnly=yes "$HOST" "$@"; }

if [ "${SKIP_BUILD:-0}" != "1" ]; then
	echo "=== go vet / go build"
	gofmt -l SCRP main.go
	go vet . ./SCRP/
	go build -o "$LOCAL_BIN" .
fi
echo "=== локальный бинарь: $(md5sum "$LOCAL_BIN" | cut -c1-32)"

echo "=== scp -> $HOST:/root/$UNIT.new"
scp -q -o BatchMode=yes -i "$KEY" -o IdentitiesOnly=yes "$LOCAL_BIN" "$HOST:/root/$UNIT.new"

echo "=== 1) контейнеры Docker: стоп + restart=no"
sq 'set -x; docker ps -q | xargs -r docker update --restart=no; docker ps -q | xargs -r docker stop; echo "осталось запущенных: $(docker ps -q | wc -l)"'

echo "=== 2) осиротевшие chromium: стоп"
sq "pkill -f 'chromium-go[t]/chrome' || true; pkill -f 'load-e[x]tension=/src' || true; sleep 2; rm -f $PROFILE/Singleton*; echo chromium-\$(ps -eo args | grep -ac '[c]hromium-gost/chrome')"

echo "=== 3) бинарь и рестарт $UNIT"
sq "mv /root/$UNIT.new /root/$UNIT && chmod +x /root/$UNIT && md5sum /root/$UNIT | cut -c1-32 && systemctl restart $UNIT && sleep 10 && systemctl is-active $UNIT"

echo "=== последние строки журнала"
sq "journalctl -u $UNIT --since '-15 s' --no-pager | tail -4 | cut -c1-170"
