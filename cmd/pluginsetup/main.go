package main

// pluginsetup — шаг 1 на голом хосте: установить и зарегистрировать Контур.Плагин
// для chromium-gost, а затем показать, где именно браузер ищет манифест нативного
// хоста (строчки из собственного лога Chrome).
//
// Запуск от root:
//
//	pluginsetup [-browser /opt/chromium-gost/chromium-gost] [-probe=true]

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const (
	hostName = "kontur.plugin"
	checkURL = "https://logist.kontur.ru/"
	konturID = "momffihklfhkoakghidmkdocdkbfmoac"
)

// пути по умолчанию — VPS; локальная машина перебивается флагами
var (
	hostBin     = "/opt/kontur.plugin/kontur.plugin.host"
	userDataDir = "/root/chromium-profile"
	extSrc      = "/root/SCR/ext/kontur-plugin"
	extDst      = ""
	extLoad     = "/root/SCR/ext/kontur-plugin"
)

type nmManifest struct {
	Name           string   `json:"name"`
	Path           string   `json:"path"`
	Type           string   `json:"type"`
	AllowedOrigins []string `json:"allowed_origins"`
}

func main() {
	browser := flag.String("browser", "/opt/chromium-gost/chromium-gost", "путь к chromium-gost")
	probe := flag.Bool("probe", true, "спросить у страницы список криптопровайдеров")
	vlog := flag.Bool("vlog", false, "писать chrome_debug.log (браузер без DevTools-сокета, только для разбора)")
	loadext := flag.Bool("loadext", true, "грузить расширение через --load-extension")
	all := flag.Bool("all", false, "один прогон со всеми каталогами сразу (быстрая проверка)")
	keep := flag.Bool("keep", false, "не трогать манифесты, только зонд")
	flag.StringVar(&hostBin, "hostbin", hostBin, "путь к kontur.plugin.host")
	flag.StringVar(&userDataDir, "userdata", userDataDir, "профиль браузера")
	flag.StringVar(&extSrc, "extsrc", extSrc, "откуда брать распакованное расширение")
	flag.StringVar(&extDst, "extdst", extDst, "каталог расширения в профиле (пусто = не устанавливать)")
	flag.StringVar(&extLoad, "extload", extLoad, "что传给 --load-extension (пусто = не грузить)")
	sign := flag.String("sign", "", "номер накладной: задан — после зонда подписать в том же браузере")
	watch := flag.Int("watch", 120, "секунд наблюдения после «Сохранить»")
	flag.Parse()

	if extDst == "" {
		extDst = filepath.Join(userDataDir, "Default", "Extensions", konturID, "3.2.13_0")
	}
	if extDst != "" && fileExists(extSrc) {
		if err := installExtension(); err != nil {
			fmt.Println("FAIL установка расширения:", err)
		}
	}

	if err := run(*browser, *probe, *vlog, *loadext, *all, *keep, *sign, *watch); err != nil {
		fmt.Println("FAIL:", err)
		os.Exit(1)
	}
}

func run(browser string, probe, vlog, loadext, all, keep bool, number string, watchSec int) error {
	home := os.Getenv("HOME")
	if home == "" {
		home = "/root"
	}
	if _, err := os.Stat(hostBin); err != nil {
		return fmt.Errorf("нет %s: %w (нужен пакет kontur-plugin)", hostBin, err)
	}
	fmt.Println("OK host:", hostBin)
	if err := os.Chmod(hostBin, 0o755); err != nil {
		fmt.Println("chmod не сделан (нужен root):", err)
	}

	ids, err := extensionIDs(userDataDir)
	if err != nil {
		return fmt.Errorf("профиль: %w", err)
	}
	if len(ids) == 0 {
		return fmt.Errorf("в %s нет ни одного unpacked-расширения", filepath.Join(userDataDir, "Default", "Extensions"))
	}
	fmt.Printf("расширения в профиле: %v\n", ids)

	origins := make([]string, 0, len(ids))
	for _, id := range ids {
		origins = append(origins, "chrome-extension://"+id+"/")
	}

	body, err := json.MarshalIndent(nmManifest{
		Name:           hostName,
		Path:           hostBin,
		Type:           "stdio",
		AllowedOrigins: origins,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal манифеста: %w", err)
	}

	// Кандидаты: порядок = от самых вероятных для chromium-gost к общим.
	// Сначала каталог под id самого Контур.Плагина — NMH-каталог профиля ищется по id
	// вызывающего расширения.
	var order []string
	for _, id := range ids {
		if id == konturID {
			order = append([]string{id}, order...)
		} else {
			order = append(order, id)
		}
	}
	var cands []string
	for _, id := range order {
		cands = append(cands,
			filepath.Join(userDataDir, "NativeMessagingHosts", id),
			filepath.Join(userDataDir, "Default", "NativeMessagingHosts", id))
	}
	cands = append(cands,
		filepath.Join(home, ".config/chromium-gost/NativeMessagingHosts"),
		"/etc/chromium-gost/native-messaging-hosts",
		"/opt/chromium-gost/native-messaging-hosts",
		"/opt/chromium-gost/extensions",
		filepath.Join(userDataDir, "NativeMessagingHosts"),
		filepath.Join(userDataDir, "Default", "NativeMessagingHosts"),
		"/etc/chromium/native-messaging-hosts",
		"/etc/opt/chrome/native-messaging-hosts",
		"/usr/lib/chromium/native-messaging-hosts",
		filepath.Join(home, ".config/chromium/NativeMessagingHosts"),
		filepath.Join(home, ".config/google-chrome/NativeMessagingHosts"),
	)

	if all {
		if !keep {
			clearManifests(cands)
			for _, dir := range cands {
				if err := writeManifest(dir, body); err != nil {
					fmt.Printf("%s: %v\n", dir, err)
					continue
				}
				fmt.Println("manifest:", filepath.Join(dir, hostName+".json"))
			}
		}
		if number != "" {
			return probeAndSign(browser, loadext, vlog, number, watchSec)
		}
		resp, err := probeOnce(browser, loadext, vlog)
		fmt.Println("ответ:", resp)
		if err != nil {
			fmt.Println("прогон:", err)
		}
		return nil
	}

	if !probe {
		clearManifests(cands)
		for _, dir := range cands {
			if err := writeManifest(dir, body); err != nil {
				fmt.Printf("%s: %v\n", dir, err)
				continue
			}
			fmt.Println("manifest:", filepath.Join(dir, hostName+".json"))
		}
		fmt.Println("DONE (без прогона браузера)")
		return nil
	}

	for _, dir := range cands {
		clearManifests(cands)
		if err := writeManifest(dir, body); err != nil {
			fmt.Printf("пропуск %s: %v\n", dir, err)
			continue
		}
		fmt.Println("=== пробуем каталог:", dir, "===")
		resp, err := probeOnce(browser, loadext, vlog)
		fmt.Println("ответ:", resp)
		if err != nil {
			fmt.Println("прогон:", err)
		}
		if resp != "" && !strings.Contains(resp, "not found") && !strings.Contains(resp, "\\\"error\\\"") {
			clearManifests(cands)
			if err := writeManifest(dir, body); err != nil {
				return fmt.Errorf("записать найденный манифест: %w", err)
			}
			fmt.Println("НАЙДЕНО: браузер видит хост из", dir)
			return nil
		}
	}
	clearManifests(cands)
	for _, dir := range cands {
		if err := writeManifest(dir, body); err != nil {
			fmt.Printf("%s: %v\n", dir, err)
		}
	}
	fmt.Println("ни один каталог не подошёл")
	return nil
}

func writeManifest(dir string, body []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, hostName+".json"), body, 0o644)
}

func clearManifests(dirs []string) {
	for _, dir := range dirs {
		f := filepath.Join(dir, hostName+".json")
		err := os.Remove(f)
		if err == nil || os.IsNotExist(err) {
			continue
		}
		// Манифесты в /etc belong root'у: без sudo локальный прогон не может их
		// удалить, и это не ошибка — браузер берёт хост из профиля.
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EPERM) {
			fmt.Printf("пропуск %s (нужен root)\n", f)
			continue
		}
		fmt.Printf("remove %s: %v\n", f, err)
	}
}

// probeOnce поднимает браузер, шлёт странице запрос плагину и возвращает ответ content-скрипта.
func probeOnce(browser string, loadext, vlog bool) (string, error) {
	opts := []chromedp.ExecAllocatorOption{
		chromedp.ExecPath(browser),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("password-store", "basic"),
		chromedp.Flag("enable-extensions", true),
		chromedp.Flag("window-size", "1400,1000"),
		chromedp.Flag("user-data-dir", userDataDir),
	}
	if vlog {
		opts = append(opts, chromedp.Flag("enable-logging", "stderr"), chromedp.Flag("v", "1"))
	}
	if loadext && extLoad != "" {
		opts = append(opts, chromedp.Flag("load-extension", extLoad))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	ctx, cancelCtx := chromedp.NewContext(allocCtx, chromedp.WithLogf(func(string, ...any) {}))
	defer cancelCtx()
	ctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()

	var out string
	err := chromedp.Run(ctx,
		chromedp.Navigate(checkURL),
		chromedp.Sleep(4*time.Second),
		// печати реального id загруженного расширения: если он не совпал с
		// allowed_origins в манифесте, Chrome говорит «host not found»
		chromedp.ActionFunc(func(c context.Context) error {
			ts, err := chromedp.Targets(c)
			if err != nil {
				return fmt.Errorf("список целей: %w", err)
			}
			for _, t := range ts {
				if strings.HasPrefix(t.URL, "chrome-extension://") {
					fmt.Println("цель расширения:", t.Type, t.URL)
				}
			}
			return nil
		}),
		chromedp.Evaluate(`new Promise((res) => {
			const seen = [];
			window.addEventListener('message', (e) => {
				const s = typeof e.data === 'string' ? e.data : JSON.stringify(e.data);
				if (s && s.indexOf('kontur-plugin-response') >= 0) {
					seen.push(s.slice(0, 400));
				}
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
		})`, &out, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { p.AwaitPromise = true; return p }),
	)
	if out, perr := exec.Command("pgrep", "-a", "kontur.plugin").CombinedOutput(); perr == nil && strings.TrimSpace(string(out)) != "" {
		fmt.Println("--- процессы плагина ---")
		fmt.Println(strings.TrimSpace(string(out)))
	}
	return out, err
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// installExtension кладёт распакованный Контур.Плагин в каталог профиля, где его уже
// ждёт запись в extensions.settings (без файлов Chrome не поднимает расширение, и
// виджет крипто говорит «Установите Контур.Плагин»).
func installExtension() error {
	ents, err := os.ReadDir(extSrc)
	if err != nil {
		return fmt.Errorf("нет %s: %w", extSrc, err)
	}
	if err := os.MkdirAll(extDst, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", extDst, err)
	}
	var files, dirs int
	for _, e := range ents {
		src := filepath.Join(extSrc, e.Name())
		dst := filepath.Join(extDst, e.Name())
		if e.IsDir() {
			if err := copyTree(src, dst); err != nil {
				return err
			}
			dirs++
			continue
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("читать %s: %w", src, err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return fmt.Errorf("писать %s: %w", dst, err)
		}
		files++
	}
	fmt.Printf("extension: %s (файлов %d, каталогов %d)\n", extDst, files, dirs)
	return nil
}

func copyTree(src, dst string) error {
	ents, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("читать %s: %w", src, err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dst, err)
	}
	for _, e := range ents {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := copyTree(s, d); err != nil {
				return err
			}
			continue
		}
		data, err := os.ReadFile(s)
		if err != nil {
			return fmt.Errorf("читать %s: %w", s, err)
		}
		if err := os.WriteFile(d, data, 0o644); err != nil {
			return fmt.Errorf("писать %s: %w", d, err)
		}
	}
	return nil
}

func extensionIDs(profile string) ([]string, error) {
	root := filepath.Join(profile, "Default", "Extensions")
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range ents {
		if !e.IsDir() || len(e.Name()) != 32 {
			continue
		}
		vs, err := os.ReadDir(filepath.Join(root, e.Name()))
		if err != nil || len(vs) == 0 {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, e.Name(), vs[0].Name(), "manifest.json")); err == nil {
			ids = append(ids, e.Name())
		}
	}
	return ids, nil
}

// ---------- подпись в том же браузере (перенесено из cmd/signstep, без MouseClickXY) ----------

// reactClickDef — синтетический клик, который видят React-обработчики.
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

// signJS — клик по «Подписать»: input.dispatchMouseEvent на VPS подвешивает CDP-канал.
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

// hookJS — перехват console/XHR/fetch/postMessage (страница <-> content script <-> хост).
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

// probeJS — 4 запроса криптопровайдерами через content script плагина.
const probeJS = `new Promise((res) => {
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

func jsQuote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

// dumpTargets печатает загруженные расширения: если konturID нет среди целей,
// Chrome не видит Контур.Плагин, и подпись смысла не имеет.
func dumpTargets(ctx context.Context) {
	ts, err := chromedp.Targets(ctx)
	if err != nil {
		fmt.Println("цели: ", err)
		return
	}
	found := false
	for _, t := range ts {
		if strings.HasPrefix(t.URL, "chrome-extension://") || strings.HasPrefix(t.URL, "devtools://") {
			fmt.Println("цель:", t.Type, oneLine(t.URL, 100))
		}
		if strings.Contains(t.URL, konturID) {
			found = true
		}
	}
	fmt.Println("Контур.Плагин ("+konturID+") в целях:", found)
}

func pluginProcs() {
	if out, err := exec.Command("pgrep", "-a", "kontur.plugin").CombinedOutput(); err == nil && strings.TrimSpace(string(out)) != "" {
		fmt.Println("--- процессы плагина ---")
		fmt.Println(strings.TrimSpace(string(out)))
	}
}

// probeAndSign — ОДИН браузер: зонд плагина, затем шаги подписи. Флаги запуска взяты
// из probeOne (без headless — в headless=new расширение не поднимается), поэтому
// для VPS нужен DISPLAY=:99 (Xvfb).
func probeAndSign(browser string, loadext, vlog bool, number string, watchSec int) error {
	opts := []chromedp.ExecAllocatorOption{
		chromedp.ExecPath(browser),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("password-store", "basic"),
		chromedp.Flag("enable-extensions", true),
		chromedp.Flag("window-size", "1400,1000"),
		chromedp.Flag("user-data-dir", userDataDir),
	}
	if vlog {
		opts = append(opts, chromedp.Flag("enable-logging", "stderr"), chromedp.Flag("v", "1"))
	}
	if loadext && extLoad != "" {
		opts = append(opts, chromedp.Flag("load-extension", extLoad))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	ctx, cancelCtx := chromedp.NewContext(allocCtx, chromedp.WithLogf(func(string, ...any) {}))
	defer cancelCtx()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(watchSec+600)*time.Second)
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
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		return network.SetCacheDisabled(true).Do(c)
	})); err != nil {
		return fmt.Errorf("отключить кеш: %w", err)
	}
	// Как в SCRP/scraper.go (initSession): sentry.kontur.host / tp.kontur.ru / ntf.kontur.ru
	// с VPS недоступны, их запросы висят до TCP-таймаута Chrome и тормозят страницу
	// (в виджете крипто это давало «не удалось получить список провайдеров» ~2.5 мин).
	// Blocked-запрос отваливается мгновенно. Block:true обязателен.
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		if err := network.Enable().Do(c); err != nil {
			return err
		}
		return network.SetBlockedURLs().WithURLPatterns([]*network.BlockPattern{
			{URLPattern: "*://sentry.kontur.host/*", Block: true},
			{URLPattern: "*://tp.kontur.ru/*", Block: true},
			{URLPattern: "*://ntf.kontur.ru/*", Block: true},
		}).Do(c)
	})); err != nil {
		log.Printf("SetBlockedURLs: %v", err)
	}
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(hookJS).Do(c)
		return err
	})); err != nil {
		return fmt.Errorf("add script on new document: %w", err)
	}
	log.Println("хук зарегистрирован на новые документы")

	// --- зонд плагина ---
	chromedp.Run(ctx, chromedp.Navigate(checkURL))
	chromedp.Run(ctx, chromedp.Sleep(4*time.Second))
	dumpTargets(ctx)
	var resp string
	err := chromedp.Run(ctx, chromedp.Evaluate(probeJS, &resp, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
		p.AwaitPromise = true
		return p
	}))
	pluginProcs()
	fmt.Println("ответ плагина:", oneLine(resp, 900))
	if err != nil {
		return fmt.Errorf("зонд: %w (ответ: %s)", err, oneLine(resp, 200))
	}
	if !strings.Contains(resp, "kontur-plugin-response") {
		return fmt.Errorf("плагин не ответил ни на один запрос (%s) — подпись не запускаем", oneLine(resp, 200))
	}
	log.Println("=== 0. плагин ответил, подписываем", number)

	return signFlow(ctx, number, watchSec)
}

// signFlow — путь подписи: носитель, строка накладной, меню, «Подписать без подписи
// водителя», «Подписать», сертификат, доверенность, наблюдение.
func signFlow(ctx context.Context, number string, watchSec int) error {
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
		return fmt.Errorf("не выбран носитель «Перевозчик»")
	}
	if err := waitJS(ctx, `document.querySelectorAll('[data-tid="TableRow"]').length > 0`, 60*time.Second); err != nil {
		fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,900) : 'NO BODY')`))
		return fmt.Errorf("таблица: %w", err)
	}
	if err := waitJS(ctx, fmt.Sprintf(`(function(){var n=document.querySelectorAll('[data-tid="WaybillNumber"]');for(var i=0;i<n.length;i++){if(n[i].textContent.trim()===%s)return true;}return false;})()`, jsQuote(number)), 20*time.Second); err != nil {
		// запрошенной накладной уже нет (её подписали) — берём первую из списка
		first := evalStr(ctx, `(function(){var n=document.querySelector('[data-tid="WaybillNumber"]');return n?n.textContent.trim():'';})()`)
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
	})(%s)`, jsQuote(number)), &menuRes))
	if menuRes != "ok" {
		return fmt.Errorf("меню строки: %s", menuRes)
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
		return fmt.Errorf("пункт меню: %w", err)
	}
	chromedp.Run(ctx, chromedp.Evaluate(reactClickDef+`(function(){reactClick(document.querySelector('[data-tid="Popup__root"] [data-tid="SignWithoutDriverSignature"]'));return 1;})()`, nil))
	log.Println("=== 2. «Подписать без подписи водителя»")

	if err := waitJS(ctx, `document.querySelector('[data-tid="SidePageFooter__root"] [data-tid="Sign"]') !== null`, 20*time.Second); err != nil {
		return fmt.Errorf("сайдпейдж: %w", err)
	}
	certSel := `document.querySelector("[data-testid^=\"certifcateCard_\"]") !== null || /Действует до/.test(document.body.innerText)`
	clicked := clickSignJS(ctx, "synth")
	if clicked == "" {
		fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,600) : 'NO BODY')`))
		return fmt.Errorf("кнопка «Подписать» не найдена")
	}
	log.Println("=== 3. «Подписать» в SidePage:", clicked)
	if err := waitJS(ctx, certSel, 30*time.Second); err != nil {
		if again := clickSignJS(ctx, "native"); again != "" {
			log.Println("native-клик:", again)
			if err := waitJS(ctx, certSel, 30*time.Second); err != nil {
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
	if err := waitJS(ctx, certSel, 60*time.Second); err != nil {
		fmt.Println("page:", evalStr(ctx, `(document.title||'')+' | '+(location.href||'')`))
		fmt.Println("body:", evalStr(ctx, `(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,1200) : 'NO BODY')`))
		log.Printf("WARN cert modal: %v", err)
		certOK = false
	}
	if certOK {
		log.Println("=== 4. модалка сертификата")
		dumpModalTids(ctx, "tids модалки (до выбора)")
		log.Println("cert card:", clickCertCard(ctx))
		chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))
		log.Println("choose:", jsClickText(ctx, "Выбрать", "both"))
		shot(ctx, shotsDir, "pluginsign_after_choose")
		dumpModalTids(ctx, "tids модалки (после «Выбрать»)")

		if err := waitJS(ctx, `document.querySelector('[data-tid="scoped-poa-list-item"]') !== null`, 20*time.Second); err != nil {
			log.Printf("WARN poa modal: %v", err)
		}
		log.Println("poa item:", evalStr(ctx, reactClickDef+`(function(){
			var i=document.querySelector('[data-tid="scoped-poa-list-item"]');
			if(!i) return 'NO_ITEM';
			reactClick(i); if(i.click) i.click();
			return 'clicked: '+(i.innerText||'').replace(/\s+/g,' ').trim().slice(0,80);
		})()`))
		log.Println("=== 5. модалка доверенности")
		chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))
		saved := jsClickText(ctx, "Сохранить", "both")
		if !strings.HasPrefix(saved, "CLICKED") {
			saved = evalStr(ctx, reactClickDef+`(function(){
				var b=document.querySelector('[data-tid="continue-with-poa-button"]');
				if(!b) return 'NO_BUTTON ('+saved+')';
				var btn=b.tagName==='BUTTON'?b:(b.querySelector('button')||b);
				if(btn&&btn.disabled) return 'DISABLED';
				reactClick(btn); if(btn.click) btn.click(); return 'clicked';
			})()`)
		}
		log.Println("=== 6. «Сохранить»:", saved)
		shot(ctx, shotsDir, "pluginsign_after_save")
		dumpModalTids(ctx, "tids модалки (после «Сохранить»)")
	}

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
				if(low.indexOf('ошиб')!==-1||low.indexOf('не удалось')!==-1||low.indexOf('лагин')!==-1||
				   low.indexOf('подпис')!==-1||low.indexOf('крипто')!==-1||low.indexOf('гост')!==-1||
				   low.indexOf('отказ')!==-1||low.indexOf('настро')!==-1){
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
				name := fmt.Sprintf("%s/pluginsign_%02d.png", shotsDir, t)
				if err := os.WriteFile(name, buf, 0o644); err == nil {
					fmt.Println("shot:", name)
				}
			}
		}
	}

	fmt.Println("\n========== СЕТЕВОЕ (перехват XHR/postMessage) ==========")
	fmt.Println(oneLine(evalStr(ctx, `(function(){
		var a=window.__plugin||[];
		return a.length? a.slice(-60).join('\n') : '(пусто)';
	})()`), 6000))
	fmt.Println("\n========== ОШИБКИ СТРАНИЦЫ ==========")
	fmt.Println(oneLine(evalStr(ctx, `(function(){
		var a=window.__errs||[];
		return a.length? a.slice(-40).join('\n') : '(пусто)';
	})()`), 4000))
	return nil
}
