package SCRP

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// pluginProbeJS — запрос списка криптопровайдеров через content script
// Контур.Плагина. Порт шага 0 из cmd/pluginsetup/main.go (probeJS): там он
// единственное место, где мы явно убеждаемся, что канал
// страница → content script → kontur.plugin.host жив. Отвечает за ~1 с,
// три дубля с шагом 2.5 с страхуют от холодного service worker расширения.
const pluginProbeJS = `new Promise((res) => {
	const seen = [];
	window.addEventListener('message', (e) => {
		const s = typeof e.data === 'string' ? e.data : JSON.stringify(e.data);
		if (s && s.indexOf('kontur-plugin-response') >= 0) seen.push(s);
	});
	let n = 0;
	const send = () => {
		n++;
		window.postMessage({
			type: 'kontur-plugin-request',
			sessionId: 'diag' + n,
			request: { type: 'crypto.getCryptoProviders', sessionId: 'diag' + n, commandId: n },
		}, '*');
	};
	send();
	setTimeout(send, 2500);
	setTimeout(send, 5000);
	setTimeout(() => res(JSON.stringify({
		replies: seen.length,
		first: seen.length ? seen[0].slice(0, 240) : '',
		url: location.href,
	})), 9000);
})`

// pluginDiagResult — ответ страницы на pluginProbeJS.
type pluginDiagResult struct {
	Replies int    `json:"replies"`
	First   string `json:"first"`
	URL     string `json:"url"`
}

// DiagnosePlugin шлёт текущей странице запрос плагину и возвращает сводку
// ответа. Ошибка — это либо утонувший CDP-вызов, либо ноль ответов плагина
// (расширение не загружено, хост не поднят, манифест нативного хоста не найден).
func DiagnosePlugin(ctx context.Context) (pluginDiagResult, error) {
	var raw string
	// 20 с с запасом: сам промис живёт 9 с, service worker расширения может
	// просыпаться дольше первого ответа.
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := chromedp.Run(pctx, chromedp.Evaluate(pluginProbeJS, &raw,
		func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			p.AwaitPromise = true
			return p
		}))
	if err != nil {
		return pluginDiagResult{}, fmt.Errorf("запрос плагину: %w", err)
	}
	var res pluginDiagResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return pluginDiagResult{}, fmt.Errorf("разбор ответа плагина: %w (сырой ответ: %.200s)", err, raw)
	}
	if res.Replies == 0 {
		return res, fmt.Errorf("плагин молчит: 0 ответов на crypto.getCryptoProviders (страница %.120s)", res.URL)
	}
	return res, nil
}

// logPluginDiagnosic логирует проверку плагина; при молчании плагина дублирует
// в Telegram — без ответа плагина подписание гарантированно упрётся в
// «Готовим документ», и знать это надо на старте, а не после 12-минутного таймаута.
func logPluginDiagnosic(ctx context.Context, tel *TelegramClient, where string) {
	res, err := DiagnosePlugin(ctx)
	if err != nil {
		log.Printf("PluginDiag (%s): плагин НЕ отвечает: %v", where, err)
		if tel != nil {
			tel.Sendf("⚠️ PluginDiag (%s): Контур.Плагин не отвечает: %v", where, err)
		}
		return
	}
	log.Printf("PluginDiag (%s): плагин отвечает, ответов=%d, первый: %s", where, res.Replies, res.First)
}
