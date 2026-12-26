package SCRP

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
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

// signHookJS — перехват postMessage/XHR/console на странице подписи (порт
// hookJS из cmd/pluginsetup/main.go). Ставится до клика «Подписать»; буферы
// читаются drainSignHook внутри waitSignResult. Перехват живёт до перезагрузки
// страницы, поэтому ставится на каждой попытке.
const signHookJS = `(function(){
	window.__errs = window.__errs || [];
	window.__plugin = window.__plugin || [];
	function push(arr, s){ if(arr.length<200) arr.push(s); }
	function fmt(a){
		if (typeof a==='string') return a;
		if (a instanceof Error) return a.name+': '+(a.message||'')+' | '+String(a.stack||'').replace(/\s+/g,' ').slice(0,300);
		try { var j=JSON.stringify(a); if(j==='{}'&&a&&a.fault){ return 'fault='+JSON.stringify(a.fault).slice(0,600); } return j; } catch(e){ return String(a); }
	}
	['error','warn'].forEach(function(lvl){
		var orig = console[lvl];
		console[lvl] = function(){
			var parts=[]; for(var i=0;i<arguments.length;i++){ parts.push(fmt(arguments[i])); }
			push(window.__errs, lvl.toUpperCase()+': '+parts.join(' ').slice(0,400));
			return orig && orig.apply(console, arguments);
		};
	});
	window.addEventListener('error', function(e){ push(window.__errs, 'WINDOW_ERROR: '+(e.message||'')+' @'+(e.filename||'').slice(0,90)); });
	window.addEventListener('unhandledrejection', function(e){
		var r=e.reason; var t='';
		try { t = fmt(r); } catch(err){ t=String(r); }
		push(window.__errs, 'REJECTION: '+String(t).slice(0,900));
	});
	var XO = XMLHttpRequest.prototype.open;
	var XS = XMLHttpRequest.prototype.send;
	XMLHttpRequest.prototype.open = function(m, u){ this.__u = String(u); this.__m = m; return XO.apply(this, arguments); };
	XMLHttpRequest.prototype.send = function(){
		var x = this; var low = (x.__u||'').toLowerCase();
		var want = low.indexOf('sign')!==-1||low.indexOf('crypt')!==-1||low.indexOf('poa')!==-1||
		             low.indexOf('deed')!==-1||low.indexOf('cert')!==-1||low.indexOf('trust')!==-1;
		if (want) { x.addEventListener('loadend', function(){
			var body=''; try { body = (typeof x.response==='string'? x.response : JSON.stringify(x.response)) || ''; } catch(e){ body='[нечитаемый ответ]'; }
			push(window.__plugin, 'XHR '+x.__m+' '+x.status+' '+(x.__u||'').slice(0,150)+' :: '+String(body).slice(0,700));
		}); }
		return XS.apply(this, arguments);
	};
	var opm = window.postMessage.bind(window);
	window.postMessage = function(){
		try { var m = arguments[0]; var s = (typeof m==='string')? m : JSON.stringify(m);
			if (s && s.indexOf('lugin')!==-1) push(window.__plugin, 'PM_OUT '+s.slice(0,900)); } catch(e){}
		return opm.apply(window, arguments);
	};
	window.addEventListener('message', function(ev){
		try { var d = ev.data; if(!d) return;
			var s = (typeof d==='string')? d : JSON.stringify(d);
			if (s && s.indexOf('lugin')!==-1) push(window.__plugin, 'PM_IN '+s.slice(0,900)); } catch(e){}
	}, true);
	return 'hooked';
})()`

// signHookDrainJS — забирает и очищает буферы перехвата (splice: следующий
// снимок содержит только новые строки).
const signHookDrainJS = `(function(){
	var p = (window.__plugin || []).splice(0);
	var e = (window.__errs || []).splice(0);
	return JSON.stringify({ plugin: p, errs: e });
})()`

// installSignHook ставит перехват на текущую страницу и очищает буферы.
// Возвращает статус JS ('hooked') для журнала.
func installSignHook(ctx context.Context) string {
	var out string
	if err := runEvalTimeout(ctx, signHookJS, &out); err != nil {
		return "HOOK_ERROR: " + err.Error()
	}
	drainSignHook(ctx)
	return out
}

// drainSignHook выгружает буферы перехвата одной строкой для журнала. Пусто —
// тоже результат: значит за период страница не слала сообщений плагину и
// не сообщала об ошибках (именно это мы и ищем на шаге «Готовим документ»).
func drainSignHook(ctx context.Context) string {
	var raw string
	if err := runEvalTimeout(ctx, signHookDrainJS, &raw); err != nil {
		return "перехват не читается: " + err.Error()
	}
	var res struct {
		Plugin []string `json:"plugin"`
		Errs   []string `json:"errs"`
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return fmt.Sprintf("разбор буфера не удался: %v (raw: %.200s)", err, raw)
	}
	if len(res.Plugin) == 0 && len(res.Errs) == 0 {
		return "перехват пуст: страница не слала сообщений плагину, ошибок console/window нет"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "сообщений плагину=%d ошибок=%d", len(res.Plugin), len(res.Errs))
	for i, s := range res.Plugin {
		if i >= 8 {
			fmt.Fprintf(&b, " ...ещё %d", len(res.Plugin)-8)
			break
		}
		fmt.Fprintf(&b, " | PM %.700s", s)
	}
	for i, s := range res.Errs {
		if i >= 6 {
			fmt.Fprintf(&b, " ...ещё %d", len(res.Errs)-6)
			break
		}
		fmt.Fprintf(&b, " | ERR %.400s", s)
	}
	return b.String()
}
