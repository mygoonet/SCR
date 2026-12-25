package main

// signstep: проходит путь подписания до конца (меню строки -> Подписать ->
// сертификат -> Выбрать -> доверенность -> Сохранить) и с этого момента
// подробно дампит: модалки, тексты ошибок, консоль браузера и сетевые ответы,
// чтобы понять, где реально ломается криптоподпись (Контур.Плагин).
//
// Запуск:
//   CHROME_PATH=/usr/bin/chromium-gost-stable \
//   USER_DATA_DIR=/home/visa/.config/chromium-gost-scrp \
//   CERT_USER="Сичкарук Евгений Александрович" \
//   ./signstep <номер> [секунд_наблюдения]

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const reactClickDef = `function reactClick(el){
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

// signstepHeadless — новый headless: в классическом расширения не загружаются.
func signstepHeadless() chromedp.ExecAllocatorOption {
	return chromedp.Flag("headless", "new")
}

// modalSearchJS — корень поиска: видимая модалка, иначе весь документ. Спиннер в
// модалке не должен мешать: ищем и в модалке, и в документе.
const modalRootJS = `(function(){
	var ms=document.querySelectorAll('[data-tid="modal-container"],[role="dialog"],[role="alertdialog"]');
	for(var i=0;i<ms.length;i++){var r=ms[i].getBoundingClientRect(); if(r.width>0&&r.height>0) return ms[i];}
	return document.body;
})()`

// dumpModalTids — печатает все data-tid/data-testid внутри видимой модалки: по ним и
// подбираются селекторы, когда известного data-tid нет (в прошлый раз весь шаг 4-6
// дал NO_CARD / NOT_FOUND / NO_ITEM / NO_BUTTON).
func dumpModalTids(ctx context.Context, tag string) {
	fmt.Printf("%s: %s\n", tag, evalStr(ctx, `(function(){
		var m=`+modalRootJS+`;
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

// jsClickText кликает в видимой модалке по тексту кнопки (синтетические события +
// el.click()). mode: "synth", "native", "both".
func jsClickText(ctx context.Context, text, mode string) string {
	return evalStr(ctx, reactClickDef+`(function(txt,mode){
		var m=`+modalRootJS+`;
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

// clickCertCard — выбирает сертификат в модалке: самый вложенный элемент с текстом
// «Действует до» -> ближайший кликабельный предок -> радио/строка.
func clickCertCard(ctx context.Context) string {
	return evalStr(ctx, reactClickDef+`(function(){
		var m=`+modalRootJS+`;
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

// shot — скриншот всей страницы в каталог скриншотов.
func shot(ctx context.Context, dir, name string) {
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

func jsQuote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

// signJS — клик по «Подписать»: input.dispatchMouseEvent на VPS подвешивает CDP-канал,
// поэтому клик в JS (работает и в headless, и на Xvfb).
const signJS = `(function(mode){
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

// clickSignJS кликает «Подписать» в сайдпейдже и возвращает 'CLICKED…' либо "".
func clickSignJS(ctx context.Context, mode string) string {
	script := signJS + "('" + mode + "')"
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

func waitJS(ctx context.Context, cond string, timeout time.Duration) error {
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

func evalStr(ctx context.Context, js string) string {
	var s string
	if err := chromedp.Run(ctx, chromedp.Evaluate(js, &s)); err != nil {
		return "EVAL_ERR: " + err.Error()
	}
	return s
}

func main() {
	number := "000011649"
	watchSec := 60
	if len(os.Args) > 1 {
		number = os.Args[1]
	}
	if len(os.Args) > 2 {
		fmt.Sscanf(os.Args[2], "%d", &watchSec)
	}
	certUser := os.Getenv("CERT_USER")
	if certUser == "" {
		certUser = "Сичкарук Евгений Александрович"
	}
	chromePath := os.Getenv("CHROME_PATH")
	userDataDir := os.Getenv("USER_DATA_DIR")
	if chromePath == "" {
		log.Fatal("CHROME_PATH required")
	}
	if userDataDir == "" {
		userDataDir = "/home/visa/.config/chromium-gost-scrp"
	}

	opts := []chromedp.ExecAllocatorOption{
		chromedp.ExecPath(chromePath), chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck,
		signstepHeadless(), chromedp.Flag("disable-gpu", true), chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-dev-shm-usage", true), chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disable-sync", true), chromedp.Flag("enable-automation", true),
		chromedp.Flag("password-store", "basic"), chromedp.Flag("use-mock-keychain", true),
		chromedp.Flag("window-size", "1920,1080"), chromedp.Flag("user-data-dir", userDataDir),
		chromedp.Flag("disk-cache-size", "0"),
		chromedp.Flag("enable-extensions", true),
	}
	// EXT_PATH — распакованное расширение Контур.Плагина из профиля: на хосте VPS
	// браузер не поднимает расширение из user-data-dir, и виджет крипто не видит
	// плагин (модалка «Установите Контур.Плагин»). id расширения совпадает,
	// потому что в его manifest.json есть поле key.
	if ext := os.Getenv("EXT_PATH"); ext != "" {
		opts = append(opts, chromedp.Flag("load-extension", ext))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()

	chromedp.ListenTarget(ctx, func(ev interface{}) {
		switch e := ev.(type) {
		case *runtime.EventConsoleAPICalled:
			parts := make([]string, 0, len(e.Args))
			for _, a := range e.Args {
				s := a.Description
				if s == "" && len(a.Value) > 0 {
					s = string(a.Value)
				}
				if s != "" {
					parts = append(parts, s)
				}
			}
			line := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
			if line == "" {
				return
			}
			low := strings.ToLower(line)
			if e.Type == "error" || e.Type == "warning" || strings.Contains(low, "fault") ||
				strings.Contains(low, "не удалось") || strings.Contains(low, "подпис") {
				if len(line) > 500 {
					line = line[:500]
				}
				log.Printf("CONSOLE[%s] %s", e.Type, line)
			}
		case *network.EventResponseReceived:
			lu := strings.ToLower(e.Response.URL)
			if strings.Contains(lu, "sign") || strings.Contains(lu, "crypt") ||
				strings.Contains(lu, "poa") || strings.Contains(lu, "deed") || strings.Contains(lu, "trust") {
				log.Printf("NET %d %s", e.Response.Status, e.Response.URL)
			}
		}
	})

	chromedp.Run(ctx, chromedp.Navigate("about:blank"))
	chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		return network.SetCacheDisabled(true).Do(ctx)
	}))

	// перехват ошибок страницы и ответов плагина (cdproto в go.mod без домена console)
	const hookJS = `(function(){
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
		var of = window.fetch;
		window.fetch = function(){
			var u = (arguments[0] && arguments[0].url) ? arguments[0].url : String(arguments[0]);
			var low = u.toLowerCase();
			return of.apply(window, arguments).then(function(resp){
				if(low.indexOf('sign')!==-1||low.indexOf('crypt')!==-1||low.indexOf('poa')!==-1||low.indexOf('deed')!==-1){
					var cl = resp.clone();
					cl.text().then(function(b){ push(window.__plugin, 'HTTP '+resp.status+' '+u.slice(0,140)+' :: '+String(b).slice(0,500)); }).catch(function(){});
				}
				return resp;
			}, function(err){
				push(window.__plugin, 'FETCH_FAIL '+u.slice(0,140)+' :: '+(err&&err.message||err));
				throw err;
			});
		};
		// XHR (Контур ходит через XMLHttpRequest, не через fetch)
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
		// страница <-> content script <-> нативный хост: канал postMessage.
		// Здесь видно и реальную схему запроса к хосту, и сырой ответ/ошибку плагина.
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
		// нативные сообщения плагина (long-lived port) видны только как ошибки — ловим их текстом ниже
		return 'hooked';
	})()`
	fmt.Println("js hook:", evalStr(ctx, hookJS))
	// хук живёт только в текущем документе, а переход на logist его стирает —
	// регистрируем тот же код до загрузки каждого следующего документа
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(hookJS).Do(ctx)
		return err
	})); err != nil {
		log.Fatalf("add script on new document: %v", err)
	}
	log.Println("хук зарегистрирован на новые документы")

	// --- путь до модалки сертификата ---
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
		fmt.Println("page:", evalStr(ctx, `(document.title||'')+' | '+(location.href||'')`))
		fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,900) : 'NO BODY')`))
		fmt.Println("inputs:", evalStr(ctx, `(function(){var a=[];document.querySelectorAll('input,button').forEach(function(e){if(e.getBoundingClientRect().width>0)a.push((e.tagName+':'+((e.getAttribute('data-tid')||'')+':'+(e.innerText||e.value||'')).trim().slice(0,40)));});return a.slice(0,40).join('\n');})()`))
		log.Fatal("не выбран носитель «Перевозчик» — дальше нет смысла")
	}
	if err := waitJS(ctx, `document.querySelectorAll('[data-tid="TableRow"]').length > 0`, 60*time.Second); err != nil {
		fmt.Println("page:", evalStr(ctx, `(document.title||'')+' | '+(location.href||'')`))
		fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,900) : 'NO BODY')`))
		log.Fatalf("table: %v", err)
	}
	if err := waitJS(ctx, fmt.Sprintf(`(function(){var n=document.querySelectorAll('[data-tid="WaybillNumber"]');for(var i=0;i<n.length;i++){if(n[i].textContent.trim()===%s)return true;}return false;})()`, jsQuote(number)), 30*time.Second); err != nil {
		log.Fatalf("note %s not in table: %v", number, err)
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
	})(%s)`, jsQuote(number)), &menuRes))
	if menuRes != "ok" {
		log.Fatalf("row menu: %s", menuRes)
	}
	log.Println("=== 1. меню строки открыто")
	chromedp.Run(ctx, chromedp.Sleep(1200*time.Millisecond))
	fmt.Println("пункты меню:", evalStr(ctx, `(function(){
		var r=document.querySelector('[data-tid="Popup__root"]');
		if(!r) return 'NO_POPUP';
		var out=[];
		r.querySelectorAll('[data-tid]').forEach(function(e){
			var t=(e.innerText||'').replace(/\s+/g,' ').trim().slice(0,60);
			if(t) out.push((e.getAttribute('data-tid')||'-')+' = '+t);
		});
		return out.join('\n');
	})()`))

	if err := waitJS(ctx, `document.querySelector('[data-tid="Popup__root"] [data-tid="SignWithoutDriverSignature"]') !== null`, 10*time.Second); err != nil {
		log.Fatalf("menu item: %v", err)
	}
	chromedp.Run(ctx, chromedp.Evaluate(reactClickDef+`(function(){reactClick(document.querySelector('[data-tid="Popup__root"] [data-tid="SignWithoutDriverSignature"]'));return 1;})()`, nil))
	log.Println("=== 2. «Подписать без подписи водителя»")

	if err := waitJS(ctx, `document.querySelector('[data-tid="SidePageFooter__root"] [data-tid="Sign"]') !== null`, 20*time.Second); err != nil {
		log.Fatalf("sidepage: %v", err)
	}
	// Клик в JS: на VPS input.dispatchMouseEvent (chromedp.MouseClickXY) подвешивает
	// CDP-канал — процесс висит без единой строки лога.
	certSel := `document.querySelector("[data-testid^=\"certifcateCard_\"]") !== null || /Действует до/.test(document.body.innerText)`
	clicked := clickSignJS(ctx, "synth")
	if clicked == "" {
		fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,600) : 'NO BODY')`))
		log.Fatal("кнопка «Подписать» не найдена")
	}
	log.Println("=== 3. «Подписать» в SidePage:", clicked)
	if err := waitJS(ctx, certSel, 20*time.Second); err != nil {
		// повтор только если окно не открылось и кнопка всё ещё кликабельна
		if again := clickSignJS(ctx, "native"); again != "" {
			log.Println("native-клик:", again)
			if err := waitJS(ctx, certSel, 20*time.Second); err != nil {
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
	if err := waitJS(ctx, `document.querySelector("[data-testid^=\"certifcateCard_\"]") !== null || /Действует до/.test(document.body.innerText)`, 60*time.Second); err != nil {
		fmt.Println("page:", evalStr(ctx, `(document.title||'')+' | '+(location.href||'')`))
		fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,1200) : 'NO BODY')`))
		log.Printf("WARN cert modal: %v", err)
		certOK = false
	}
	// CERTADD=1 — плагин не найден, идём по ссылке «добавьте новый сертификат»
	// (Kontur позволяет сертификат, который можно использовать без плагина) и
	// печатаем, что виджет просит дальше.
	if !certOK && os.Getenv("CERTADD") == "1" {
		fmt.Println("кнопки модалки:", evalStr(ctx, `(function(){
			var out=[],seen={},vis=function(e){var r=e.getBoundingClientRect();return r.width>0&&r.height>0;};
			var els=document.querySelectorAll('[role="dialog"] a,[role="dialog"] button,[data-tid="modal-container"] a,[data-tid="modal-container"] button,[role="dialog"] [role="button"]');
			for(var i=0;i<els.length;i++){var e=els[i];if(!vis(e))continue;
				var t=(e.innerText||'').replace(/\s+/g,' ').trim();if(!t||t.length>120)continue;
				if(seen[t])continue;seen[t]=1;
				out.push('<'+e.tagName.toLowerCase()+'> '+(e.getAttribute('data-tid')||e.getAttribute('data-testid')||'-')+' '+t);}
			return out.join('\n')||'(нет кнопок в модалке)';
		})()`))
		fmt.Println("клик по добавлению сертификата:", evalStr(ctx, reactClickDef+`(function(){
			var vis=function(e){var r=e.getBoundingClientRect();return r.width>0&&r.height>0;};
			var els=document.querySelectorAll('a,button,[role="button"],[role="link"]');
			for(var i=0;i<els.length;i++){var e=els[i];if(!vis(e))continue;
				var t=(e.innerText||'').replace(/\s+/g,' ').trim().toLowerCase();
				if(t.indexOf('добав')===-1||t.indexOf('сертификат')===-1)continue;
				reactClick(e);return 'clicked: '+t;}
			return 'NOT_FOUND';
		})()`))
		chromedp.Run(ctx, chromedp.Sleep(5*time.Second))
		fmt.Println("что открылось:", evalStr(ctx, `(function(){
			var ms=document.querySelectorAll('[role="dialog"],[data-tid="modal-container"],[data-tid="SidePage__root"]');
			var out=[],vis=function(e){var r=e.getBoundingClientRect();return r.width>0&&r.height>0;};
			for(var i=0;i<ms.length;i++){if(!vis(ms[i]))continue;
				out.push((ms[i].getAttribute('data-tid')||'dialog')+' :: '+(ms[i].innerText||'').replace(/\s+/g,' ').trim().slice(0,1200));}
			return out.join('\n---\n')||('BODY: '+(document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,1200));
		})()`))
		fmt.Println("поля и кнопки:", evalStr(ctx, `(function(){
			var out=[],vis=function(e){var r=e.getBoundingClientRect();return r.width>0&&r.height>0;};
			var els=document.querySelectorAll('input,select,button,a[role="button"],[role="dialog"] button');
			for(var i=0;i<els.length;i++){var e=els[i];if(!vis(e))continue;
				out.push('<'+e.tagName.toLowerCase()+' type='+(e.getAttribute('type')||'')+' tid='+(e.getAttribute('data-tid')||'')+'> '+(e.getAttribute('placeholder')||e.innerText||'').replace(/\s+/g,' ').trim().slice(0,60));}
			return out.slice(0,40).join('\n')||'(ничего)';
		})()`))
	}
	if certOK {
		log.Println("=== 4. модалка сертификата")
		fmt.Println("атрибуты в модалке:", evalStr(ctx, `(function(){
		var ms=document.querySelectorAll('[role="dialog"],[data-tid="modal-container"]');
		var out=[];
		for(var i=0;i<ms.length;i++){
			var r=ms[i].getBoundingClientRect(); if(r.width===0) continue;
			var els=ms[i].querySelectorAll('[data-tid],[data-testid]');
			for(var k=0;k<els.length && k<40;k++){
				out.push(els[k].tagName+' '+(els[k].getAttribute('data-tid')||'')+' '+(els[k].getAttribute('data-testid')||'')+
					' aria='+String(els[k].getAttribute('aria-checked'))+' txt='+String(els[k].innerText||'').replace(/\s+/g,' ').trim().slice(0,60));
			}
		}
		return out.join(' | ') || '(ничего)';
	})()`))
		fmt.Println("модалка сертификата текстом:", evalStr(ctx, `(function(){
		var m=document.querySelectorAll('[role="dialog"],[data-tid="modal-container"]');
		var out=[];
		for(var i=0;i<m.length;i++){var r=m[i].getBoundingClientRect(); if(r.width===0) continue;
			out.push((m[i].innerText||'').replace(/\s+/g,' ').trim().slice(0,900));}
		return out.join('\n---\n') || '(нет видимой модалки)';
	})()`))
		shot(ctx, shotsDir, "signstep_cert_modal")
		log.Println("cert card:", clickCertCard(ctx))
		chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))
		log.Println("choose:", jsClickText(ctx, "Выбрать", "both"))
		shot(ctx, shotsDir, "signstep_after_choose")
		dumpModalTids(ctx, "tids модалки (после «Выбрать»)")

		// --- модалка доверенности ---
		if err := waitJS(ctx, `document.querySelector('[data-tid="scoped-poa-list-item"]') !== null`, 45*time.Second); err != nil {
			fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,1200) : 'NO BODY')`))
			log.Printf("WARN poa modal: %v", err)
		}
		log.Println("=== 5. модалка доверенности")
		fmt.Println("poa item:", evalStr(ctx, reactClickDef+`(function(){
			var i=document.querySelector('[data-tid="scoped-poa-list-item"]');
			if(!i) return 'NO_ITEM';
			reactClick(i); if(i.click) i.click();
			return 'clicked: '+(i.innerText||'').replace(/\s+/g,' ').trim().slice(0,80);
		})()`))
		chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))
		saved := jsClickText(ctx, "Сохранить", "both")
		if !strings.HasPrefix(saved, "CLICKED") {
			saved = evalStr(ctx, reactClickDef+`(function(){
				var b=document.querySelector('[data-tid="continue-with-poa-button"]');
				if(!b) return 'NO_BUTTON';
				var btn=b.tagName==='BUTTON'?b:(b.querySelector('button')||b);
				if(btn&&btn.disabled) return 'DISABLED';
				reactClick(btn); if(btn.click) btn.click(); return 'clicked';
			})()`)
		}
		log.Println("=== 6. «Сохранить»:", saved)
		shot(ctx, shotsDir, "signstep_after_save")
		dumpModalTids(ctx, "tids модалки (после «Сохранить»)")

	}

	// --- наблюдение ---
	for t := 1; t*3 <= watchSec; t++ {
		chromedp.Run(ctx, chromedp.Sleep(3*time.Second))
		fmt.Printf("\n----- t+%ds -----\n%s\n", t*3, evalStr(ctx, `(function(){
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
				if(low.indexOf('ошиб')!==-1||low.indexOf('не удалось')!==-1||low.indexOf('плагин')!==-1||
				   low.indexOf('плаги')!==-1||low.indexOf('подпис')!==-1||low.indexOf('крипто')!==-1||
				   low.indexOf('гост')!==-1||low.indexOf('отказ')!==-1){
					seen[ln]=1; out.push('TXT: '+ln);
				}
			}
			return out.join('\n');
		})()`))
		fmt.Println("errs+plugin:", evalStr(ctx, `(function(){
			var a=(window.__errs||[]).concat(window.__plugin||[]);
			return a.length? a.join('\n') : '(пусто)';
		})()`))
		if t == 4 || t*3 == watchSec || t*3 == watchSec-3 {
			var buf []byte
			if err := chromedp.Run(ctx, chromedp.FullScreenshot(&buf, 80)); err == nil {
				shotsDir := os.Getenv("SCREENSHOT_DIR")
				if shotsDir == "" {
					shotsDir = "/tmp"
				}
				os.MkdirAll(shotsDir, 0o755)
				name := fmt.Sprintf("%s/signstep_%02d.png", shotsDir, t)
				os.WriteFile(name, buf, 0644)
				fmt.Println("shot:", name)
			}
		}
	}

	fmt.Println("\n========== СЕТЕВОЕ (перехват fetch) ==========")
	fmt.Println(evalStr(ctx, `(function(){
		var a=window.__plugin||[];
		return a.length? a.slice(-150).join('\n') : '(пусто)';
	})()`))
	fmt.Println("\n========== ОШИБКИ СТРАНИЦЫ ==========")
	fmt.Println(evalStr(ctx, `(function(){
		var a=window.__errs||[];
		return a.length? a.slice(-60).join('\n') : '(пусто)';
	})()`))
	for i := 0; i < 5; i++ {
		chromedp.Run(ctx, chromedp.KeyEvent("\u001b"))
		chromedp.Run(ctx, chromedp.Sleep(300*time.Millisecond))
	}
}
