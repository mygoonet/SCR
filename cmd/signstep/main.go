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

func jsQuote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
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
		chromedp.Headless, chromedp.Flag("disable-gpu", true), chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-dev-shm-usage", true), chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disable-sync", true), chromedp.Flag("enable-automation", true),
		chromedp.Flag("password-store", "basic"), chromedp.Flag("use-mock-keychain", true),
		chromedp.Flag("window-size", "1920,1080"), chromedp.Flag("user-data-dir", userDataDir),
		chromedp.Flag("disk-cache-size", "0"),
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
	// клик реальной мышью
	var pos struct {
		Ok bool    `json:"ok"`
		X  float64 `json:"x"`
		Y  float64 `json:"y"`
	}
	for i := 0; i < 20; i++ {
		var raw string
		chromedp.Run(ctx, chromedp.Evaluate(`(function(){
			var f=document.querySelector('[data-tid="SidePageFooter__root"]');
			if(!f) return '{"ok":false}';
			var s=f.querySelector('[data-tid="Sign"]');
			var b=s?(s.tagName==='BUTTON'?s:(s.querySelector('button')||s)):null;
			if(!b) return '{"ok":false}';
			var r=b.getBoundingClientRect();
			if(r.width===0||r.height===0) return '{"ok":false}';
			return JSON.stringify({ok:true,x:r.left+r.width/2,y:r.top+r.height/2});
		})()`, &raw))
		if strings.Contains(raw, `"ok":true`) {
			fmt.Sscanf(raw, `{"ok":true,"x":%f,"y":%f}`, &pos.X, &pos.Y)
			pos.Ok = true
			break
		}
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	if !pos.Ok {
		log.Fatal("кнопка «Подписать» не найдена")
	}
	chromedp.Run(ctx, chromedp.MouseClickXY(pos.X, pos.Y))
	log.Println("=== 3. «Подписать» в SidePage")

	certOK := true
	if err := waitJS(ctx, `document.querySelector("[data-testid^=\"certifcateCard_\"]") !== null || /Действует до/.test(document.body.innerText)`, 150*time.Second); err != nil {
		fmt.Println("page:", evalStr(ctx, `(document.title||'')+' | '+(location.href||'')`))
		fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,1200) : 'NO BODY')`))
		log.Printf("WARN cert modal: %v", err)
		certOK = false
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
		fmt.Println("cert card:", evalStr(ctx, reactClickDef+`(function(){
		var c=document.querySelector('[data-testid^="certifcateCard_"]');
		if(!c){
			var all=document.querySelectorAll('[role="dialog"] *,[data-tid="modal-container"] *');
			for(var i=0;i<all.length;i++){
				var t=all[i];
				if(t.childElementCount>0) continue;
				if(String(t.innerText||'').indexOf('Действует до')===-1) continue;
				var p=t;
				for(var j=0;j<6&&p;j++){
					if(p.getAttribute&&(p.getAttribute('data-testid')||p.getAttribute('data-tid')||p.tagName==='LABEL'||p.getAttribute('role')==='radio')){c=p;break;}
					p=p.parentElement;
				}
				if(!c) c=t.parentElement||t;
				break;
			}
		}
		if(!c) return 'NO_CARD';
		var inp=c.querySelector('input[type="radio"],[role="radio"],input');
		var target=inp||c;
		reactClick(target);
		return 'clicked '+(c.getAttribute('data-testid')||c.getAttribute('data-tid')||c.tagName)+
			' aria='+String(c.getAttribute('aria-checked'))+' txt='+String(c.innerText||'').replace(/\s+/g,' ').trim().slice(0,90);
	})()`))
		chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))

		// «Выбрать» по тексту
		fmt.Println("choose:", evalStr(ctx, reactClickDef+`(function(){
		var btns=document.querySelectorAll('[data-tid="ModalFooter__root"] button');
		for(var i=0;i<btns.length;i++){
			if((btns[i].innerText||'').trim()==='Выбрать'){
				if(btns[i].disabled) return 'DISABLED';
				reactClick(btns[i]); return 'clicked';
			}
		}
		return 'NOT_FOUND';
	})()`))

		// --- модалка доверенности ---
		if err := waitJS(ctx, `document.querySelector('[data-tid="scoped-poa-list-item"]') !== null`, 90*time.Second); err != nil {
			fmt.Println("page:", evalStr(ctx, `(document.title||'')+' | '+(location.href||'')`))
			fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,1200) : 'NO BODY')`))
			log.Printf("WARN poa modal: %v", err)
		}
		log.Println("=== 5. модалка доверенности")
		fmt.Println("poa item:", evalStr(ctx, reactClickDef+`(function(){
		var i=document.querySelector('[data-tid="scoped-poa-list-item"]');
		if(!i) return 'NO_ITEM';
		reactClick(i);
		return 'clicked: ' + (i.innerText||'').replace(/\s+/g,' ').trim().slice(0,80);
	})()`))
		chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))
		fmt.Println("сохранить:", evalStr(ctx, reactClickDef+`(function(){
		var b=document.querySelector('[data-tid="continue-with-poa-button"]');
		if(!b) return 'NO_BUTTON';
		var btn=b.tagName==='BUTTON'?b:(b.querySelector('button')||b);
		if(btn&&btn.disabled) return 'DISABLED';
		reactClick(btn); return 'clicked';
	})()`))
		log.Println("=== 6. «Сохранить» нажата — наблюдаем")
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
