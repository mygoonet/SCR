package SCRP

// Файл перенесён из cmd/pluginsetup/main.go (эталонный путь подписания, которым
// 26.12.2026 вручную подписаны 000035223/000035224/000035226 — «Накладная успешно
// подписана») без изменений в логике: скопированы JS-константы и функции
// pfSignFlow, все имена получили префикс pf, чтобы не столкнуться с одноимёнными
// в SCRP/sign.go. Вызывается из MonitorAPI один раз за запуск процесса, сразу
// после инициализации сессии и проверки Контур.Плагина, для одной накладной
// (PLUGIN_SIGN).

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	cdtpage "github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// pfInstallHook — как probeAndSign в cmd/pluginsetup: ставит перехват pfHookJS на
// каждый новый документ, чтобы window.__plugin/__errs заполнялись и после
// перезагрузок страницы (сам pfSignFlow их только читает).
func pfInstallHook(ctx context.Context) error {
	return chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		_, err := cdtpage.AddScriptToEvaluateOnNewDocument(pfHookJS).Do(c)
		return err
	}))
}

const pfKonturID = "momffihklfhkoakghidmkdocdkbfmoac"

var (
	pfShotDir  = "screenshots"
	pfCheckURL = "https://logist.kontur.ru/"
)

const pfReactClickDef = `function reactClick(el){
	var r=el.getBoundingClientRect();
	var x=r.x+r.width/2, y=r.y+r.height/2;
	var o={bubbles:true,cancelable:true,view:window,clientX:x,clientY:y,button:0};
	el.dispatchEvent(new PointerEvent('pointerover',o));
	el.dispatchEvent(new MouseEvent('mouseover',o));
	el.dispatchEvent(new PointerEvent('pointerdown',o));
	el.dispatchEvent(new MouseEvent('mousedown',o));
	el.dispatchEvent(new PointerEvent('pointerup',o));
	el.dispatchEvent(new MouseEvent('mouseup',o));
	el.dispatchEvent(new MouseEvent('click',o));
}`

// modalSearchJS — корень поиска: видимая модалка, иначе весь документ. Спиннер в
// модалке не должен мешать: ищем и в модалке, и в документе.
const pfModalRootJS = `(function(){
	var ms=document.querySelectorAll('[data-tid="modal-container"],[role="dialog"],[role="alertdialog"]');
	for(var i=0;i<ms.length;i++){var r=ms[i].getBoundingClientRect(); if(r.width>0&&r.height>0) return ms[i];}
	return document.body;
})()`

// pfDumpModalTids — печатает все data-tid/data-testid внутри видимой модалки: по ним и
// подбираются селекторы, когда известного data-tid нет (в прошлый раз весь шаг 4-6
// дал NO_CARD / NOT_FOUND / NO_ITEM / NO_BUTTON).
func pfDumpModalTids(ctx context.Context, tag string) {
	fmt.Printf("%s: %s\n", tag, pfEvalStr(ctx, `(function(){
		var m=`+pfModalRootJS+`;
		if(!m) return 'NO_MODAL';
		var out=[];
		var nodes=m.querySelectorAll('[data-tid],[data-testid],button,[role="button"],input');
		for(var i=0;i<nodes.length&&out.length<70;i++){var e=nodes[i];
			out.push((e.getAttribute('data-tid')||e.getAttribute('data-testid')||'-')+'/'+e.tagName+'/'+
				String(e.disabled===true)+'/'+String(e.getAttribute('role')||'-')+'/'+
				(e.innerText||'').replace(/\s+/g,' ').trim().slice(0,40));
		}
		return out.join(' | ');
	})()`))
}

// pfJsClickText кликает в видимой модалке по тексту кнопки (синтетические события +
// el.click()). mode: "synth", "native", "both".
func pfJsClickText(ctx context.Context, text, mode string) string {
	return pfEvalStr(ctx, pfReactClickDef+`(function(txt,mode){
		var m=`+pfModalRootJS+`;
		if(!m) return 'NO_MODAL';
		var all=m.querySelectorAll('*'),cand=[];
		for(var i=0;i<all.length;i++){var e=all[i];
			if((e.innerText||'').replace(/\s+/g,' ').trim()===txt) cand.push(e);
		}
		if(!cand.length) return 'NOT_FOUND';
		var b=cand[0];
		for(var i=1;i<cand.length;i++){ if(b.contains(cand[i])) b=cand[i]; }
		var target=(b.closest&&b.closest('button,[role="button"],a'))||b;
		if(target.disabled) return 'DISABLED';
		target.scrollIntoView({block:'center'});
		if(mode!=='native') reactClick(target);
		if(mode!=='synth') target.click();
		return 'CLICKED '+target.tagName+' tid='+(target.getAttribute('data-tid')||target.getAttribute('data-testid')||'-')+
			' txt='+(target.innerText||'').replace(/\s+/g,' ').trim().slice(0,40);
	})('`+text+`','`+mode+`')`)
}

// pfClickCertCard — выбирает сертификат в модалке: самый вложенный элемент с текстом
// «Действует до» -> ближайший кликабельный предок -> радио/строка.
func pfClickCertCard(ctx context.Context) string {
	return pfEvalStr(ctx, pfReactClickDef+`(function(){
		var m=`+pfModalRootJS+`;
		if(!m) return 'NO_MODAL';
		var all=m.querySelectorAll('*'),best=null;
		for(var i=0;i<all.length;i++){var e=all[i];
			if((e.textContent||'').indexOf('Действует до')!==-1){ if(!best||best.contains(e)) best=e; }
		}
		if(!best) return 'NO_TEXT';
		var row=(best.closest&&best.closest('[data-tid],[data-testid],label,li,[role="radio"]'))||best;
		var inp=row.querySelector('input,button,[role="radio"]');
		var target=inp||row;
		target.scrollIntoView({block:'center'});
		reactClick(target);
		if(target.click) target.click();
		return 'CLICKED '+target.tagName+' tid='+(target.getAttribute('data-tid')||target.getAttribute('data-testid')||'-')+
			' row='+(row.getAttribute('data-tid')||row.getAttribute('data-testid')||row.tagName)+
			' txt='+(row.innerText||'').replace(/\s+/g,' ').trim().slice(0,80);
	})()`)
}

// pfShot — скриншот всей страницы в каталог скриншотов.
func pfShot(ctx context.Context, dir, name string) {
	var buf []byte
	if err := chromedp.Run(ctx, chromedp.FullScreenshot(&buf, 80)); err != nil {
		log.Printf("скриншот %s: %v", name, err)
		return
	}
	p := fmt.Sprintf("%s/%s.png", dir, name)
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		log.Printf("скриншот %s: %v", p, err)
		return
	}
	log.Println("скриншот:", p)
}

// pfSignJS — клик по «Подписать»: input.dispatchMouseEvent на VPS подвешивает CDP-канал.
const pfSignJS = `(function(mode){
	var f=document.querySelector('[data-tid="SidePageFooter__root"]');
	if(!f) return 'NO_FOOTER';
	var s=f.querySelector('[data-tid="Sign"]');
	var b=s?(s.tagName==='BUTTON'?s:(s.querySelector('button')||s)):null;
	if(!b) return 'NO_BTN';
	var r=b.getBoundingClientRect();
	if(r.width===0||r.height===0) return 'ZERO';
	b.scrollIntoView({block:'center'});
	var x=r.left+r.width/2, y=r.top+r.height/2;
	var o={bubbles:true,cancelable:true,clientX:x,clientY:y,button:0,view:window};
	if(mode==='synth'){
		b.dispatchEvent(new PointerEvent('pointerover',o));
		b.dispatchEvent(new PointerEvent('pointerenter',o));
		b.dispatchEvent(new PointerEvent('pointerdown',o));
		b.dispatchEvent(new MouseEvent('mousedown',o));
		b.dispatchEvent(new PointerEvent('pointerup',o));
		b.dispatchEvent(new MouseEvent('mouseup',o));
		b.dispatchEvent(new MouseEvent('click',o));
	} else {
		b.click();
	}
	return 'CLICKED-'+mode+' '+(b.tagName||'')+' '+(b.innerText||'').replace(/\s+/g,' ').trim().slice(0,40);
})`

// pfHookJS — перехват console/XHR/fetch/postMessage (страница <-> content script <-> хост).
const pfHookJS = `(function(){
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

// pfProbeJS — 4 запроса криптопровайдерами через content script плагина.
const pfProbeJS = `new Promise((res) => {
	const seen = [];
	window.addEventListener('message', (e) => {
		const s = typeof e.data === 'string' ? e.data : JSON.stringify(e.data);
		if (s && s.indexOf('kontur-plugin-response') >= 0) seen.push(s.slice(0, 400));
	});
	let n = 0;
	const send = () => {
		n++;
		window.postMessage({
			type: 'kontur-plugin-request',
			sessionId: 'pp' + n,
			request: { type: 'crypto.getCryptoProviders', sessionId: 'pp' + n, commandId: n },
		}, '*');
	};
	send();
	setTimeout(send, 3000);
	setTimeout(send, 6000);
	setTimeout(send, 9000);
	setTimeout(() => res(JSON.stringify(seen)), 14000);
})`

func pfClickSignJS(ctx context.Context, mode string) string {
	script := pfSignJS + "('" + mode + "')"
	for i := 0; i < 10; i++ {
		var raw string
		chromedp.Run(ctx, chromedp.Evaluate(script, &raw))
		if strings.HasPrefix(raw, "CLICKED") {
			return raw
		}
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	return ""
}

func pfWaitJS(ctx context.Context, cond string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var ok bool
		if err := chromedp.Run(ctx, chromedp.Evaluate(cond, &ok)); err != nil {
			return err
		}
		if ok {
			return nil
		}
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	return fmt.Errorf("timeout %s: %s", timeout, strings.Join(strings.Fields(cond), " "))
}

func pfEvalStr(ctx context.Context, js string) string {
	var s string
	if err := chromedp.Run(ctx, chromedp.Evaluate(js, &s)); err != nil {
		return "EVAL_ERR: " + err.Error()
	}
	return s
}

func pfJsQuote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

func pfOneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

// pfDumpTargets печатает загруженные расширения: если pfKonturID нет среди целей,
// Chrome не видит Контур.Плагин, и подпись смысла не имеет.
func pfDumpTargets(ctx context.Context) {
	ts, err := chromedp.Targets(ctx)
	if err != nil {
		fmt.Println("цели: ", err)
		return
	}
	found := false
	for _, t := range ts {
		if strings.HasPrefix(t.URL, "chrome-extension://") || strings.HasPrefix(t.URL, "devtools://") {
			fmt.Println("цель:", t.Type, pfOneLine(t.URL, 100))
		}
		if strings.Contains(t.URL, pfKonturID) {
			found = true
		}
	}
	fmt.Println("Контур.Плагин ("+pfKonturID+") в целях:", found)
}

func pfPluginProcs() {
	if out, err := exec.Command("pgrep", "-a", "kontur.plugin").CombinedOutput(); err == nil && strings.TrimSpace(string(out)) != "" {
		fmt.Println("--- процессы плагина ---")
		fmt.Println(strings.TrimSpace(string(out)))
	}
}

// probeAndSign — ОДИН браузер: зонд плагина, затем шаги подписи. Флаги запуска взяты
// из probeOne (без headless — в headless=new расширение не поднимается), поэтому

// pfSignFlow — путь подписи: носитель, строка накладной, меню, «Подписать без подписи
// водителя», «Подписать», сертификат, доверенность, наблюдение.
func pfSignFlow(ctx context.Context, number string, watchSec int) error {
	chromedp.Run(ctx, chromedp.Navigate("https://logist.kontur.ru/box-selection"))
	chromedp.Run(ctx, chromedp.Sleep(3*time.Second))
	deadline := time.Now().Add(90 * time.Second)
	var carrier string
	for time.Now().Before(deadline) {
		chromedp.Run(ctx, chromedp.Evaluate(`(function(){
			var b=document.querySelectorAll('[data-tid="OrgItemRoleButton"] button');
			for(var i=0;i<b.length;i++){if(b[i].textContent.trim()==='Перевозчик'){b[i].click();return 'ok';}}
			return 'no';})()`, &carrier))
		if carrier == "ok" {
			break
		}
		chromedp.Run(ctx, chromedp.Sleep(1*time.Second))
	}
	log.Printf("carrier: %s", carrier)
	if carrier != "ok" {
		fmt.Println("page:", pfEvalStr(ctx, `(document.title||'')+' | '+(location.href||'')`))
		fmt.Println("body:", pfEvalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,900) : 'NO BODY')`))
		return fmt.Errorf("не выбран носитель «Перевозчик»")
	}
	// В эталоне браузер стартует с чистого box-selection, где список открыт на
	// вкладке «На подпись». Внутри монитора SPA сохраняет предыдущую вкладку
	// (монитор ходит по «В пути»/«Архив»), и нужной накладной в таблице нет —
	// жмём вкладку явно.
	// Проверено живьём (прозондировано в чистой вкладке того же профиля):
	// <org>/carrier сам открывает /carrier/sign/waybill, где список «На подпись»
	// с нужными накладными; сам переключатель «На подпись» — это <p> без детей,
	// а не a/button, поэтому искали по листовым элементам с точным текстом.
	// Navigate на URL, где вкладка уже стоит, SPA не перезагружает — остаётся
	// фильтр от предыдущего прогона монитора, и нужный номер в DOM не рендерится.
	base := pfEvalStr(ctx, `(function(){var m=location.pathname.match(/^\/([0-9a-f-]{36})\//);return m?('https://'+location.host+'/'+m[1]+'/carrier'):'';})()`)
	if base != "" {
		chromedp.Run(ctx, chromedp.Navigate("about:blank"))
		chromedp.Run(ctx, chromedp.Sleep(time.Second))
		chromedp.Run(ctx, chromedp.Navigate(base))
		log.Printf("PluginFlow: навигация на список: %s", base)
	}
	// точный клик по листовому элементу с заданным текстом
	clickLeaf := func(txt string) string {
		return pfEvalStr(ctx, `(function(){
			var want=`+pfJsQuote(txt)+`;
			var all=document.querySelectorAll('*');
			for(var i=0;i<all.length;i++){
				var e=all[i];
				if(e.children.length>0) continue;
				if((e.textContent||'').replace(/\s+/g,' ').trim()!==want) continue;
				var t=e;
				for(var d=0;d<4&&t;d++){ if(t.tagName==='A'||t.tagName==='BUTTON'||t.getAttribute&&t.getAttribute('role')==='tab') break; t=t.parentElement; }
				(t||e).click(); e.click();
				return 'ok:'+((t||e).tagName);
			}
			return 'no';})()`)
	}
	if err := pfWaitJS(ctx, `document.querySelectorAll('[data-tid="TableRow"]').length > 0`, 60*time.Second); err != nil {
		fmt.Println("body:", pfEvalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,900) : 'NO BODY')`))
		return fmt.Errorf("таблица: %w", err)
	}
	log.Printf("PluginFlow: «На подпись»: %s", clickLeaf("На подпись"))
	chromedp.Run(ctx, chromedp.Sleep(2*time.Second))
	log.Printf("PluginFlow: «Накладные»: %s", clickLeaf("Накладные"))
	chromedp.Run(ctx, chromedp.Sleep(3*time.Second))
	if err := pfWaitJS(ctx, fmt.Sprintf(`(function(){var n=document.querySelectorAll('[data-tid="WaybillNumber"]');for(var i=0;i<n.length;i++){if((n[i].textContent||'').replace(/\s+/g,' ').trim().indexOf(%s)!==-1)return true;}return false;})()`, pfJsQuote(number)), 20*time.Second); err != nil {
		// запрошенной накладной уже нет (её подписали) — берём первую из списка
		fmt.Println("номера в таблице:", pfOneLine(pfEvalStr(ctx, `(function(){var a=[];var n=document.querySelectorAll('[data-tid="WaybillNumber"]');for(var i=0;i<n.length;i++)a.push(n[i].textContent.replace(/\s+/g,' ').trim());return a.join(' | ');})()`), 800))
		fmt.Println("href:", pfEvalStr(ctx, `location.href`))
		first := pfEvalStr(ctx, `(function(){var n=document.querySelector('[data-tid="WaybillNumber"]');return n?n.textContent.replace(/\s+/g,' ').trim():'';})()`)
		if first == "" || first == number {
			return fmt.Errorf("накладной %s нет в таблице: %w", number, err)
		}
		log.Printf("накладной %s в таблице нет, берём первую: %s", number, first)
		number = first
	}

	var menuRes string
	chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(`(function(num){
		var nums=document.querySelectorAll('[data-tid="WaybillNumber"]');
		for(var i=0;i<nums.length;i++){
			if(nums[i].textContent.trim()!==num) continue;
			var tr=nums[i].closest('[data-tid="TableRow"]'); if(!tr) return 'no row';
			var ra=tr.querySelector('[data-tid="RowActions"]'); if(!ra) return 'no actions';
			var b=ra.querySelector('button[aria-controls]'); if(!b) return 'no button';
			b.click(); return 'ok';
		}
		return 'not found';
	})(%s)`, pfJsQuote(number)), &menuRes))
	if menuRes != "ok" {
		return fmt.Errorf("меню строки: %s", menuRes)
	}
	log.Println("=== 1. меню строки открыто")
	chromedp.Run(ctx, chromedp.Sleep(1200*time.Millisecond))
	fmt.Println("пункты меню:", pfEvalStr(ctx, `(function(){
		var r=document.querySelector('[data-tid="Popup__root"]');
		if(!r) return 'NO_POPUP';
		var out=[];
		r.querySelectorAll('[data-tid]').forEach(function(e){
			var t=(e.innerText||'').replace(/\s+/g,' ').trim().slice(0,60);
			if(t) out.push((e.getAttribute('data-tid')||'-')+' = '+t);
		});
		return out.join('\n');
	})()`))

	if err := pfWaitJS(ctx, `document.querySelector('[data-tid="Popup__root"] [data-tid="SignWithoutDriverSignature"]') !== null`, 10*time.Second); err != nil {
		return fmt.Errorf("пункт меню: %w", err)
	}
	chromedp.Run(ctx, chromedp.Evaluate(pfReactClickDef+`(function(){reactClick(document.querySelector('[data-tid="Popup__root"] [data-tid="SignWithoutDriverSignature"]'));return 1;})()`, nil))
	log.Println("=== 2. «Подписать без подписи водителя»")

	if err := pfWaitJS(ctx, `document.querySelector('[data-tid="SidePageFooter__root"] [data-tid="Sign"]') !== null`, 20*time.Second); err != nil {
		return fmt.Errorf("сайдпейдж: %w", err)
	}
	certSel := `document.querySelector("[data-testid^=\"certifcateCard_\"]") !== null || /Действует до/.test(document.body.innerText)`
	clicked := pfClickSignJS(ctx, "synth")
	if clicked == "" {
		fmt.Println("body:", pfEvalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,600) : 'NO BODY')`))
		return fmt.Errorf("кнопка «Подписать» не найдена")
	}
	log.Println("=== 3. «Подписать» в SidePage:", clicked)
	if err := pfWaitJS(ctx, certSel, 30*time.Second); err != nil {
		if again := pfClickSignJS(ctx, "native"); again != "" {
			log.Println("native-клик:", again)
			if err := pfWaitJS(ctx, certSel, 30*time.Second); err != nil {
				log.Printf("модалка сертификата так и не появилась: %v", err)
			}
		}
	}

	certOK := true
	shotsDir := os.Getenv("SCREENSHOT_DIR")
	if shotsDir == "" {
		shotsDir = "/tmp"
	}
	os.MkdirAll(shotsDir, 0o755)
	// виджет Контюра поднимает список сертификатов медленно (бывало ~2.5 минуты после
	// клика: сначала ошибка «не удалось получить список криптопровайдеров», потом успех)
	if err := pfWaitJS(ctx, certSel, 60*time.Second); err != nil {
		fmt.Println("page:", pfEvalStr(ctx, `(document.title||'')+' | '+(location.href||'')`))
		fmt.Println("body:", pfEvalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,1200) : 'NO BODY')`))
		log.Printf("WARN cert modal: %v", err)
		certOK = false
	}
	if certOK {
		log.Println("=== 4. модалка сертификата")
		pfDumpModalTids(ctx, "tids модалки (до выбора)")
		log.Println("cert card:", pfClickCertCard(ctx))
		chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))
		log.Println("choose:", pfJsClickText(ctx, "Выбрать", "both"))
		pfShot(ctx, shotsDir, "pluginsign_after_choose")
		pfDumpModalTids(ctx, "tids модалки (после «Выбрать»)")

		if err := pfWaitJS(ctx, `document.querySelector('[data-tid="scoped-poa-list-item"]') !== null`, 20*time.Second); err != nil {
			log.Printf("WARN poa modal: %v", err)
		}
		log.Println("poa item:", pfEvalStr(ctx, pfReactClickDef+`(function(){
			var i=document.querySelector('[data-tid="scoped-poa-list-item"]');
			if(!i) return 'NO_ITEM';
			reactClick(i); if(i.click) i.click();
			return 'clicked: '+(i.innerText||'').replace(/\s+/g,' ').trim().slice(0,80);
		})()`))
		log.Println("=== 5. модалка доверенности")
		chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))
		saved := pfJsClickText(ctx, "Сохранить", "both")
		if !strings.HasPrefix(saved, "CLICKED") {
			saved = pfEvalStr(ctx, pfReactClickDef+`(function(){
				var b=document.querySelector('[data-tid="continue-with-poa-button"]');
				if(!b) return 'NO_BUTTON ('+saved+')';
				var btn=b.tagName==='BUTTON'?b:(b.querySelector('button')||b);
				if(btn&&btn.disabled) return 'DISABLED';
				reactClick(btn); if(btn.click) btn.click(); return 'clicked';
			})()`)
		}
		log.Println("=== 6. «Сохранить»:", saved)
		pfShot(ctx, shotsDir, "pluginsign_after_save")
		pfDumpModalTids(ctx, "tids модалки (после «Сохранить»)")
	}

	for t := 1; t*3 <= watchSec; t++ {
		chromedp.Run(ctx, chromedp.Sleep(3*time.Second))
		fmt.Printf("\n----- t+%ds -----\n%s\n", t*3, pfEvalStr(ctx, `(function(){
			var out=[];
			var vis=function(e){var r=e.getBoundingClientRect();return r.width>0&&r.height>0;};
			var ms=document.querySelectorAll('[role="dialog"],[data-tid="modal-container"]');
			var n=0;
			for(var i=0;i<ms.length;i++){
				if(!vis(ms[i])) continue; n++;
				out.push('MODAL tid='+(ms[i].getAttribute('data-tid')||'-')+' :: '+(ms[i].innerText||'').replace(/\s+/g,' ').trim().slice(0,400));
			}
			out.push('visible modals = '+n);
			var lines=(document.body.innerText||'').split('\n');
			var seen={};
			for(var L=0;L<lines.length;L++){
				var ln=(lines[L]||'').replace(/\s+/g,' ').trim();
				if(!ln||ln.length>160||seen[ln]) continue;
				var low=ln.toLowerCase();
				if(low.indexOf('ошиб')!==-1||low.indexOf('не удалось')!==-1||low.indexOf('лагин')!==-1||
				   low.indexOf('подпис')!==-1||low.indexOf('крипто')!==-1||low.indexOf('гост')!==-1||
				   low.indexOf('отказ')!==-1||low.indexOf('настро')!==-1){
					seen[ln]=1; out.push('TXT: '+ln);
				}
			}
			return out.join('\n');
		})()`))
		fmt.Println("errs+plugin:", pfEvalStr(ctx, `(function(){
			var a=(window.__errs||[]).concat(window.__plugin||[]);
			return a.length? a.join('\n') : '(пусто)';
		})()`))
		if t == 4 || t*3 == watchSec || t*3 == watchSec-3 {
			var buf []byte
			if err := chromedp.Run(ctx, chromedp.FullScreenshot(&buf, 80)); err == nil {
				name := fmt.Sprintf("%s/pluginsign_%02d.png", shotsDir, t)
				if err := os.WriteFile(name, buf, 0o644); err == nil {
					fmt.Println("pfShot:", name)
				}
			}
		}
	}

	fmt.Println("\n========== СЕТЕВОЕ (перехват XHR/postMessage) ==========")
	fmt.Println(pfOneLine(pfEvalStr(ctx, `(function(){
		var a=window.__plugin||[];
		return a.length? a.slice(-60).join('\n') : '(пусто)';
	})()`), 6000))
	fmt.Println("\n========== ОШИБКИ СТРАНИЦЫ ==========")
	fmt.Println(pfOneLine(pfEvalStr(ctx, `(function(){
		var a=window.__errs||[];
		return a.length? a.slice(-40).join('\n') : '(пусто)';
	})()`), 4000))
	return nil
}
