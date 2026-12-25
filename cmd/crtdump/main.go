package main

// crtdump: воспроизводит путь подписания до клика «Подписать» в SidePage,
// затем выгружает DOM (data-tid, модалки, кнопки, текст) — для диагностики
// сломанного селектора модалки выбора сертификата [data-tid^="certificate_"].
// НИЧЕГО не подписывает.
//
// Запуск:
//   CHROME_PATH=/usr/bin/chromium-gost-stable \
//   USER_DATA_DIR=/home/visa/.config/chromium-gost-scrp \
//   ./crtdump [номер]

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

func jsonUnmarshal(s string, v any) error {
	return json.Unmarshal([]byte(s), v)
}

func reactClickEl(ctx context.Context, selector string) error {
	js := "(function(){function reactClick(el){var r=el.getBoundingClientRect();" +
		"var x=r.x+r.width/2,y=r.y+r.height/2;" +
		"var opts={bubbles:true,cancelable:true,view:window,clientX:x,clientY:y,button:0};el.dispatchEvent(new PointerEvent('pointerover',opts));el.dispatchEvent(new MouseEvent('mouseover',opts));el.dispatchEvent(new PointerEvent('pointerdown',opts));el.dispatchEvent(new MouseEvent('mousedown',opts));el.dispatchEvent(new PointerEvent('pointerup',opts));el.dispatchEvent(new MouseEvent('mouseup',opts));el.dispatchEvent(new MouseEvent('click',opts));}var el=" + selector + ";if(!el)return 'NOT_FOUND';reactClick(el);return 'OK';})()"
	var res string
	if err := chromedp.Run(ctx, chromedp.Evaluate(js, &res)); err != nil {
		return err
	}
	if res != "OK" {
		return fmt.Errorf("element not found: %s", selector)
	}
	return nil
}

func clickAtCenter(ctx context.Context, findJS string) error {
	const pollTimeout = 10 * time.Second
	deadline := time.Now().Add(pollTimeout)
	for {
		var posJSON string
		if err := chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(`(function(){
			var el = %s;
			if(!el) return JSON.stringify({ok:false});
			var r = el.getBoundingClientRect();
			if(r.width === 0 || r.height === 0) return JSON.stringify({ok:false});
			return JSON.stringify({ok:true, cx:r.left+r.width/2, cy:r.top+r.height/2});
		})()`, findJS), &posJSON)); err != nil {
			if ctx.Err() != nil {
				return err
			}
		} else {
			var pos struct {
				Ok bool    `json:"ok"`
				CX float64 `json:"cx"`
				CY float64 `json:"cy"`
			}
			if err := jsonUnmarshal(posJSON, &pos); err == nil && pos.Ok {
				return chromedp.Run(ctx, chromedp.MouseClickXY(pos.CX, pos.CY))
			}
		}
		if time.Now().After(deadline) {
			break
		}
		chromedp.Run(ctx, chromedp.Sleep(300*time.Millisecond))
	}
	return fmt.Errorf("element not found or invisible (polled %s)", pollTimeout)
}

func waitForJS(ctx context.Context, js string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var ok bool
		if err := chromedp.Run(ctx, chromedp.Evaluate(js, &ok)); err != nil {
			return err
		}
		if ok {
			return nil
		}
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	return fmt.Errorf("timeout %s waiting for: %s", timeout, js)
}

// dumpState выгружает данные о состоянии страницы после шага what.
func dumpState(ctx context.Context, what string) {
	const dumpJS = `(function(){
		var out = [];
		out.push('URL: ' + location.href);
		var tids = {};
		var all = document.querySelectorAll('[data-tid]');
		for(var i=0;i<all.length;i++){
			var t = all[i].getAttribute('data-tid');
			tids[t] = (tids[t]||0)+1;
		}
		out.push('--- unique data-tid (' + all.length + ' elements) ---');
		var keys = Object.keys(tids).sort();
		for(var k=0;k<keys.length;k++) out.push(keys[k] + ' x' + tids[keys[k]]);
		out.push('--- cert-ish elements ---');
		var found = 0;
		for(var j=0;j<all.length;j++){
			var t2 = (all[j].getAttribute('data-tid')||'').toLowerCase();
			if(t2.indexOf('cert')!==-1 || t2.indexOf('crypt')!==-1 || t2.indexOf('signature')!==-1 && t2.indexOf('signwithout')===-1){
				out.push(all[j].tagName + ' tid=' + all[j].getAttribute('data-tid') + ' text=' + (all[j].innerText||'').replace(/\s+/g,' ').trim().slice(0,120));
				found++;
			}
		}
		if(found===0) out.push('(none)');
		out.push('--- dialogs/modals ---');
		var dlgs = document.querySelectorAll('[role="dialog"], [data-tid*="Modal"], [data-tid*="modal"]');
		for(var m=0;m<dlgs.length && m<10;m++){
			var d = dlgs[m];
			out.push('TAG=' + d.tagName + ' tid=' + (d.getAttribute('data-tid')||'-') + ' class=' + (d.className||'').toString().slice(0,120));
			out.push('TEXT: ' + (d.innerText||'').replace(/\s+/g,' ').trim().slice(0,600));
		}
		if(dlgs.length===0) out.push('(none)');
		out.push('--- buttons ---');
		var btns = document.querySelectorAll('button');
		for(var b=0;b<btns.length && b<60;b++){
			var bt = (btns[b].innerText||'').replace(/\s+/g,' ').trim();
			if(bt) out.push('[' + (btns[b].getAttribute('data-tid')||'-') + '] ' + bt.slice(0,80) + (btns[b].disabled ? ' (disabled)' : ''));
		}
		return out.join('\n');
	})()`
	var dump string
	if err := chromedp.Run(ctx, chromedp.Evaluate(dumpJS, &dump)); err != nil {
		log.Printf("dump %s: %v", what, err)
		return
	}
	fmt.Printf("\n========== DUMP AFTER: %s ==========\n%s\n", what, dump)
	var buf []byte
	if err := chromedp.Run(ctx, chromedp.FullScreenshot(&buf, 90)); err == nil {
		name := "/home/visa/SCRP/screenshots/crtdump_" + what + ".png"
		if err := os.WriteFile(name, buf, 0644); err == nil {
			fmt.Println("screenshot saved: " + name)
		}
	}
}

func main() {
	number := "0000256294"
	choose := false
	loginPage := false
	for _, a := range os.Args[1:] {
		switch a {
		case "--choose":
			choose = true
		case "--login":
			loginPage = true
		default:
			number = a
		}
	}
	chromePath := os.Getenv("CHROME_PATH")
	userDataDir := os.Getenv("USER_DATA_DIR")
	if chromePath == "" {
		log.Fatal("CHROME_PATH env var is required")
	}
	if userDataDir == "" {
		userDataDir = "/home/visa/.config/chromium-gost-scrp"
	}

	opts := []chromedp.ExecAllocatorOption{
		chromedp.ExecPath(chromePath),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.Headless,
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disable-background-timer-throttling", true),
		chromedp.Flag("disable-backgrounding-occluded-windows", true),
		chromedp.Flag("disable-breakpad", true),
		chromedp.Flag("disable-client-side-phishing-detection", true),
		chromedp.Flag("disable-default-apps", true),
		chromedp.Flag("disable-hang-monitor", true),
		chromedp.Flag("disable-popup-blocking", true),
		chromedp.Flag("disable-prompt-on-repost", true),
		chromedp.Flag("disable-renderer-backgrounding", true),
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("enable-automation", true),
		chromedp.Flag("password-store", "basic"),
		chromedp.Flag("use-mock-keychain", true),
		chromedp.Flag("disable-features", "Translate"),
		chromedp.Flag("window-size", "1920,1080"),
		chromedp.Flag("user-data-dir", userDataDir),
		chromedp.Flag("disk-cache-size", "0"),
		chromedp.Flag("disable-application-cache", true),
	}
	allocCtx, _ := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	chromedp.Run(ctx, chromedp.Navigate("about:blank"))

	chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		return network.SetCacheDisabled(true).Do(ctx)
	}))

	// --login: дамп карточек сертификата на странице входа (для Login/auth.go).
	if loginPage {
		chromedp.Run(ctx, chromedp.Navigate("https://logist.kontur.ru/box-selection"))
		chromedp.Run(ctx, chromedp.Sleep(8*time.Second))
		var url string
		chromedp.Run(ctx, chromedp.Location(&url))
		fmt.Println("login page url:", url)
		const cardsJS = `(function(){
			var out = ['URL: ' + location.href];
			var all = document.querySelectorAll('[data-testid], [data-tid]');
			out.push('--- tid/testid containing cert (case-insensitive) ---');
			var n = 0;
			for(var i=0;i<all.length;i++){
				var v = (all[i].getAttribute('data-testid')||'') + '|' + (all[i].getAttribute('data-tid')||'');
				if(v.toLowerCase().indexOf('cert') === -1) continue;
				var r = all[i].getBoundingClientRect();
				out.push(all[i].tagName +
					' testid=' + (all[i].getAttribute('data-testid')||'-') +
					' tid=' + (all[i].getAttribute('data-tid')||'-') +
					' role=' + (all[i].getAttribute('role')||'-') +
					' rect=' + Math.round(r.width) + 'x' + Math.round(r.height) +
					' | ' + (all[i].innerText||'').replace(/\s+/g,' ').trim().slice(0,120));
				n++;
			}
			if(n===0) out.push('(none)');
			out.push('--- body text head ---');
			out.push((document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,600));
			return out.join('\n');
		})()`
		var s string
		if err := chromedp.Run(ctx, chromedp.Evaluate(cardsJS, &s)); err != nil {
			log.Fatalf("login cards dump: %v", err)
		}
		fmt.Printf("\n========== LOGIN PAGE CERT CARDS ==========\n%s\n", s)
		return
	}

	chromedp.Run(ctx, chromedp.Navigate("https://logist.kontur.ru/box-selection"))
	chromedp.Run(ctx, chromedp.Sleep(3*time.Second))
	var carrierClicked string
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		chromedp.Run(ctx, chromedp.Evaluate(`(function(){
			var btns = document.querySelectorAll('[data-tid="OrgItemRoleButton"] button');
			for(var i=0;i<btns.length;i++){
				if(btns[i].textContent.trim() === 'Перевозчик'){
					btns[i].click(); return 'clicked';
				}
			}
			return 'not found';
		})()`, &carrierClicked))
		if carrierClicked == "clicked" {
			break
		}
		chromedp.Run(ctx, chromedp.Sleep(1*time.Second))
	}
	log.Printf("carrier click: %s", carrierClicked)

	if err := waitForJS(ctx, `document.querySelectorAll('[data-tid="TableRow"]').length > 0`, 30*time.Second); err != nil {
		log.Fatalf("table rows: %v", err)
	}
	if err := waitForJS(ctx, fmt.Sprintf(`(function(){var n=document.querySelectorAll('[data-tid="WaybillNumber"]');for(var i=0;i<n.length;i++){if(n[i].textContent.trim()===%q)return true;}return false;})()`, number), 30*time.Second); err != nil {
		log.Fatalf("waybill %s not in table: %v", number, err)
	}
	log.Printf("waybill %s found in table", number)

	// 1. Меню строки.
	var res string
	if err := chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(`(function(num) {
		var nums = document.querySelectorAll('[data-tid="WaybillNumber"]');
		for (var i = 0; i < nums.length; i++) {
			if (nums[i].textContent.trim() === num) {
				var tr = nums[i].closest('[data-tid="TableRow"]');
				if (!tr) return 'no table row';
				var rowActions = tr.querySelector('[data-tid="RowActions"]');
				if (!rowActions) return 'no row actions';
				var btn = rowActions.querySelector('button[aria-controls]');
				if (!btn) return 'no button';
				btn.click();
				return 'ok';
			}
		}
		return 'not found';
	})(%q)`, number), &res)); err != nil {
		log.Fatalf("open row menu: %v", err)
	}
	if res != "ok" {
		log.Fatalf("row menu: %s", res)
	}
	log.Println("=== 1. row menu opened")

	// 2. «Подписать без подписи водителя».
	if err := waitForJS(ctx, `document.querySelector('[data-tid="Popup__root"] [data-tid="SignWithoutDriverSignature"]') !== null`, 10*time.Second); err != nil {
		log.Fatalf("sign menu item: %v", err)
	}
	if err := reactClickEl(ctx, `document.querySelector('[data-tid="Popup__root"] [data-tid="SignWithoutDriverSignature"]')`); err != nil {
		log.Fatalf("click sign item: %v", err)
	}
	log.Println("=== 2. clicked sign item")

	// 3. SidePage -> «Подписать» (реальной мышью).
	if err := waitForJS(ctx, `document.querySelector('[data-tid="SidePageFooter__root"] [data-tid="Sign"]') !== null`, 15*time.Second); err != nil {
		dumpState(ctx, "sidepage_missing")
		log.Fatalf("side page: %v", err)
	}
	signBtnJS := `(function(){
		var f = document.querySelector('[data-tid="SidePageFooter__root"]');
		if(!f) return null;
		var s = f.querySelector('[data-tid="Sign"]');
		return s ? (s.tagName === 'BUTTON' ? s : (s.querySelector('button') || s)) : null;
	})()`
	if err := clickAtCenter(ctx, signBtnJS); err != nil {
		dumpState(ctx, "signbtn_missing")
		log.Fatalf("click Sign: %v", err)
	}
	log.Println("=== 3. clicked Sign button")

	// 4. Ждём модалку сертификата; если не появилась — дампаем всё.
	certModal := `document.querySelector('[data-tid^="certificate_"]') !== null`
	if err := waitForJS(ctx, certModal, 30*time.Second); err != nil {
		log.Printf("certificate modal NOT found: %v", err)
		dumpState(ctx, "no_cert_modal")
		// Дополнительный дамп текста body через 10с — вдруг модалка медленная.
		chromedp.Run(ctx, chromedp.Sleep(10*time.Second))
		var ok bool
		chromedp.Run(ctx, chromedp.Evaluate(certModal, &ok))
		fmt.Println("cert modal present after extra 10s:", ok)
		if !ok {
			dumpState(ctx, "no_cert_modal_late")
		}
	} else {
		log.Println("=== 4. certificate modal visible (селектор жив)")
		dumpState(ctx, "cert_modal_ok")
	}

	// 5. Дампаем HTML модалки «Выбор сертификата» целиком (выбор карточки).
	{
		const htmlJS = `(function(){
			var c = document.querySelector('[data-tid="modal-container"]');
			if(!c) return '(no modal-container)';
			var out = [];
			var all = c.querySelectorAll('*');
			for(var i=0;i<all.length;i++){
				var e = all[i];
				var attrs = [];
				for(var a=0;a<e.attributes.length;a++){
					var n = e.attributes[a].name;
					if(n === 'data-tid' || n === 'role' || n === 'data-testid' || n === 'aria-label' || n === 'tabindex' || n === 'type')
						attrs.push(n + '="' + e.attributes[a].value + '"');
				}
				var txt = (e.innerText||'').replace(/\s+/g,' ').trim();
				var leaf = e.children.length === 0;
				if(attrs.length || (leaf && txt))
					out.push(e.tagName + ' ' + attrs.join(' ') + (txt ? ' | ' + txt.slice(0,100) : ''));
			}
			return out.join('\n');
		})()`
		var html string
		if err := chromedp.Run(ctx, chromedp.Evaluate(htmlJS, &html)); err != nil {
			log.Printf("modal html dump: %v", err)
		} else {
			fmt.Printf("\n========== MODAL INNER HTML (cert selection) ==========\n%s\n", html)
		}
	}

	// 6. --choose: пробуем выбрать сертификат и «Выбрать», смотрим, что дальше.
	if choose {
		// Пробуем несколько кандидатов карточки сертификата.
		for _, cand := range []string{
			`document.querySelector('[data-testid^="certifcateCard_"]')`,
			`document.querySelector('[data-testid^="certificateCard_"]')`,
			`document.querySelector('[data-tid^="certificate_"]')`,
		} {
			var r1 string
			clickJS := "function reactClick(el){var r=el.getBoundingClientRect();var x=r.x+r.width/2,y=r.y+r.height/2;var opts={bubbles:true,cancelable:true,view:window,clientX:x,clientY:y,button:0};el.dispatchEvent(new PointerEvent('pointerover',opts));el.dispatchEvent(new MouseEvent('mouseover',opts));el.dispatchEvent(new PointerEvent('pointerdown',opts));el.dispatchEvent(new MouseEvent('mousedown',opts));el.dispatchEvent(new PointerEvent('pointerup',opts));el.dispatchEvent(new MouseEvent('mouseup',opts));el.dispatchEvent(new MouseEvent('click',opts));}" +
				"(function(){var el=" + cand + ";if(!el)return 'NOT_FOUND';var rect=el.getBoundingClientRect();reactClick(el);return 'OK '+el.tagName+' '+(el.getAttribute('data-tid')||'-')+' '+Math.round(rect.width)+'x'+Math.round(rect.height);})()"
			if err := chromedp.Run(ctx, chromedp.Evaluate(clickJS, &r1)); err != nil {
				log.Printf("cert card click (%s): %v", cand, err)
				continue
			}
			fmt.Println("cert card click attempt:", r1)
			if strings.HasPrefix(r1, "OK") {
				break
			}
		}
		chromedp.Run(ctx, chromedp.Sleep(2*time.Second))

		// Проверка: выбралась ли карточка (role=radio aria-checked / «Выбрать» enabled).
		{
			var st string
			chromedp.Run(ctx, chromedp.Evaluate(`(function(){
				var card = document.querySelector('[data-testid^="certifcateCard_"], [data-testid^="certificateCard_"]');
				var info = card ? ('card aria-checked=' + card.getAttribute('aria-checked') + ' class=' + (card.className||'').toString().slice(0,80)) : 'no card';
				var btns = document.querySelectorAll('[data-tid="ModalFooter__root"] button');
				for(var i=0;i<btns.length;i++){ if((btns[i].innerText||'').trim()==='\u0412\u044b\u0431\u0440\u0430\u0442\u044c') info += ' | \u0412\u044b\u0431\u0440\u0430\u0442\u044c disabled=' + btns[i].disabled; }
				return info;
			})()`, &st))
			fmt.Println("cert selection state:", st)
		}
		dumpState(ctx, "after_cert_card_click")

		// Дамп HTML модалки, которая появилась после «Выбрать» (по доверенности), ищем POA-селекторы.
		dumpPOA := func(tag string) {
			const poaJS = `(function(){
				var cs = document.querySelectorAll('[data-tid="modal-container"]');
				var out = [];
				for(var c=0;c<cs.length;c++){
					var r = cs[c].getBoundingClientRect();
					if(r.width===0||r.height===0) continue;
					out.push('=== modal #' + c + ' tid=' + cs[c].getAttribute('data-tid') + ' ' + Math.round(r.width) + 'x' + Math.round(r.height));
					var all = cs[c].querySelectorAll('*');
					for(var i=0;i<all.length;i++){
						var e = all[i];
						var attrs = [];
						for(var a=0;a<e.attributes.length;a++){
							var n = e.attributes[a].name;
							if(n === 'data-tid' || n === 'role' || n === 'data-testid' || n === 'aria-label' || n === 'type')
								attrs.push(n + '="' + e.attributes[a].value + '"');
						}
						var txt = (e.innerText||'').replace(/\s+/g,' ').trim();
						var leaf = e.children.length === 0;
						if(attrs.length || (leaf && txt))
							out.push(e.tagName + ' ' + attrs.join(' ') + (txt ? ' | ' + txt.slice(0,120) : ''));
					}
				}
				if(!out.length) return '(no visible modals)';
				return out.join('\n');
			})()`
			var s string
			if err := chromedp.Run(ctx, chromedp.Evaluate(poaJS, &s)); err != nil {
				log.Printf("poa html dump %s: %v", tag, err)
				return
			}
			fmt.Printf("\n========== VISIBLE MODALS (%s) ==========\n%s\n", tag, s)
		}

		// Клик «Выбрать».
		var r2 string
		chooseJS := "function reactClick(el){var r=el.getBoundingClientRect();var x=r.x+r.width/2,y=r.y+r.height/2;var opts={bubbles:true,cancelable:true,view:window,clientX:x,clientY:y,button:0};el.dispatchEvent(new PointerEvent('pointerover',opts));el.dispatchEvent(new MouseEvent('mouseover',opts));el.dispatchEvent(new PointerEvent('pointerdown',opts));el.dispatchEvent(new MouseEvent('mousedown',opts));el.dispatchEvent(new PointerEvent('pointerup',opts));el.dispatchEvent(new MouseEvent('mouseup',opts));el.dispatchEvent(new MouseEvent('click',opts));}" +
			"(function(){var els=document.querySelectorAll('[data-tid=\"modal-container\"] button, [data-tid=\"ModalFooter__root\"] button');for(var i=0;i<els.length;i++){if((els[i].innerText||'').trim()==='Выбрать'){if(els[i].disabled)return 'DISABLED';reactClick(els[i]);return 'OK';}}return 'NOT_FOUND';})()"
		if err := chromedp.Run(ctx, chromedp.Evaluate(chooseJS, &r2)); err != nil {
			log.Printf("choose click: %v", err)
		} else {
			fmt.Println("choose click:", r2)
		}
		chromedp.Run(ctx, chromedp.Sleep(8*time.Second))
		dumpPOA("after_choose")
		dumpState(ctx, "after_choose")
		var url2 string
		chromedp.Run(ctx, chromedp.Location(&url2))
		fmt.Println("url after choose:", url2)
	}

	// Закрытие: ESC, ничего не подписываем.
	for i := 0; i < 4; i++ {
		chromedp.Run(ctx, chromedp.KeyEvent("\u001b"))
		chromedp.Run(ctx, chromedp.Sleep(300*time.Millisecond))
	}
	log.Println("=== done (ESC pressed, nothing signed)")
}
