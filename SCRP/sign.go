package SCRP

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// runEvalTimeout выполняет Evaluate с собственным дедлайном: зависший CDP-вызов
// (рендерер висит) не должен вешать весь цикл мониторинга.
func runEvalTimeout(ctx context.Context, js string, dest any) error {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return chromedp.Run(cctx, chromedp.Evaluate(js, dest))
}

func reactClickEl(ctx context.Context, selector string) error {
	js := "(function(){function reactClick(el){var r=el.getBoundingClientRect();" +
		"var x=r.x+r.width/2,y=r.y+r.height/2;" +
		"var opts={bubbles:true,cancelable:true,view:window,clientX:x,clientY:y,button:0};el.dispatchEvent(new PointerEvent('pointerover',opts));el.dispatchEvent(new MouseEvent('mouseover',opts));el.dispatchEvent(new PointerEvent('pointerdown',opts));el.dispatchEvent(new MouseEvent('mousedown',opts));el.dispatchEvent(new PointerEvent('pointerup',opts));el.dispatchEvent(new MouseEvent('mouseup',opts));el.dispatchEvent(new MouseEvent('click',opts));}var el=" + selector + ";if(!el)return 'NOT_FOUND';reactClick(el);return 'OK';})()"
	var res string
	if err := runEvalTimeout(ctx, js, &res); err != nil {
		return err
	}
	if res != "OK" {
		return fmt.Errorf("element not found: %s", selector)
	}
	return nil
}

// === Клики перенесены из cmd/pluginsetup/main.go (2026-12-25: локально там
// подпись проходит целиком). Реальная мышь (input.dispatchMouseEvent /
// MouseClickXY) на VPS подвешивает CDP-канал, поэтому только синтетические
// DOM-события + el.click(). Каждый вызов Evaluate — со своим дедлайном
// (runEvalTimeout), иначе зависший рендерер вешает весь цикл мониторинга.

// reactClickDef — последовательность событий, которую видят React-обработчики.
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

// modalRootJS — корень поиска: видимая модалка, иначе весь документ.
const modalRootJS = `(function(){
	var ms=document.querySelectorAll('[data-tid="modal-container"],[role="dialog"],[role="alertdialog"]');
	for(var i=0;i<ms.length;i++){var r=ms[i].getBoundingClientRect(); if(r.width>0&&r.height>0) return ms[i];}
	return document.body;
})()`

// evalJS — Evaluate строки с дедлайном; ошибкой не роняет шаг, возвращает метку.
func evalJS(ctx context.Context, js string) string {
	var s string
	if err := runEvalTimeout(ctx, js, &s); err != nil {
		return "EVAL_ERR: " + err.Error()
	}
	return s
}

// jsQuote — безопасная подстановка строки в JS.
func jsQuote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

// jsClickText кликает в видимой модалке (иначе в документе) по точному тексту
// кнопки. mode: "synth", "native", "both". У кнопок виджета Контюра нет
// стабильных data-tid («Выбрать», «Сохранить» и т.п.).
func jsClickText(ctx context.Context, text, mode string) string {
	js := reactClickDef + `(function(txt,mode){
		var m=` + modalRootJS + `;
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
	})(` + jsQuote(text) + `,` + jsQuote(mode) + `)`
	return evalJS(ctx, js)
}

// jsClickTextWait ждёт, пока кнопка с текстом text станет доступной, и кликает.
// Виджет Контюра делает «Выбрать»/«Сохранить» enabled не сразу: после выбора
// сертификата он проверяет цепочку и ключ через плагин (на VPS — десятки секунд),
// и всё это время кнопка disabled. Одиночной попытки (как в pluginsetup) хватало
// только потому, что модалка открывалась быстро. reclick (может быть nil) — что
// перекликнуть, если через ~20 с кнопка всё ещё disabled (карточка сертификата).
func jsClickTextWait(ctx context.Context, text, mode string, timeout time.Duration, reclick func()) string {
	deadline := time.Now().Add(timeout)
	res := ""
	for attempt := 1; ; attempt++ {
		res = jsClickText(ctx, text, mode)
		if strings.HasPrefix(res, "CLICKED") || time.Now().After(deadline) {
			return res
		}
		if reclick != nil && attempt%10 == 0 {
			log.Printf("SIGN-DEBUG «%s» всё ещё %s — повторяем выбор сертификата", text, res)
			reclick()
		}
		chromedp.Run(ctx, chromedp.Sleep(2*time.Second))
	}
}

// clickCertCard выбирает сертификат в модалке: самый вложенный элемент с текстом
// «Действует до» -> ближайший кликабельный предок -> радио/строка.
// (Карточки [data-testid^="certifcateCard_"] в новом виджете нет.)
func clickCertCard(ctx context.Context) string {
	js := reactClickDef + `(function(){
		var m=` + modalRootJS + `;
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
	})()`
	return evalJS(ctx, js)
}

// signJS — клик по «Подписать» в футере сайдпейджа. mode: "synth" | "native".
const signJS = `(function(mode){
	var f=document.querySelector('[data-tid="SidePageFooter__root"]');
	if(!f) return 'NO_FOOTER';
	var s=f.querySelector('[data-tid="Sign"]');
	var b=s?(s.tagName==='BUTTON'?s:(s.querySelector('button')||s)):null;
	if(!b){
		var all=f.querySelectorAll('button,a,span');
		for(var i=0;i<all.length;i++){ if((all[i].innerText||'').replace(/\s+/g,' ').trim()==='Подписать'){ b=all[i]; break; } }
	}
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

// clickSignJS жмёт «Подписать», опрашивая до 10 попыток по 500 мс: кнопка
// появляется в DOM раньше, чем отрисуется.
func clickSignJS(ctx context.Context, mode string) string {
	script := signJS + "(" + jsQuote(mode) + ")"
	for i := 0; i < 10; i++ {
		raw := evalJS(ctx, script)
		if strings.HasPrefix(raw, "CLICKED") {
			return raw
		}
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	return ""
}

// dumpModalTids — все data-tid/data-testid/button внутри видимой модалки: по ним
// подбираются селекторы, когда известного data-tid нет.
func dumpModalTids(ctx context.Context) string {
	js := `(function(){
		var m=` + modalRootJS + `;
		if(!m) return 'NO_MODAL';
		var out=[];
		var nodes=m.querySelectorAll('[data-tid],[data-testid],button,[role="button"],input');
		for(var i=0;i<nodes.length&&out.length<70;i++){var e=nodes[i];
			out.push((e.getAttribute('data-tid')||e.getAttribute('data-testid')||'-')+'/'+e.tagName+'/'+
				String(e.disabled===true)+'/'+String(e.getAttribute('role')||'-')+'/'+
				(e.innerText||'').replace(/\s+/g,' ').trim().slice(0,40));
		}
		return out.join(' | ');
	})()`
	return evalJS(ctx, js)
}

// bodyDump — текст страницы для диагностики неудачного шага.
func bodyDump(ctx context.Context, max int) string {
	js := fmt.Sprintf(`(document.body? (document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,%d) : 'NO BODY')`, max)
	return evalJS(ctx, js)
}

// clickAtCenter ищет элемент JS-выражением (должно вернуть элемент или null)
// и кликает по его центру реальной мышью — React-меню Контура не реагирует
// на синтетический el.click().
//
// Опрашивает до 10 секунд: элемент может появиться в DOM раньше, чем
// отрисуется (getBoundingClientRect()=0). Раньше клик падал с
// "element not found or invisible" на первой попытке.
func clickAtCenter(ctx context.Context, findJS string) error {
	const pollTimeout = 10 * time.Second
	deadline := time.Now().Add(pollTimeout)
	lastDebug := "no-eval"
	for {
		var posJSON string
		if err := chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(`(function(){
			var el = %s;
			if(!el) return JSON.stringify({ok:false, dbg:'null'});
			var r = el.getBoundingClientRect();
			var dbg = 'el='+el.tagName+' '+el.getAttribute('data-tid')+' w='+r.width+' h='+r.height+' vis='+getComputedStyle(el).visibility+' disp='+getComputedStyle(el).display+' hidden='+(el.hidden||'')+' off='+el.offsetParent;
			if(r.width === 0 || r.height === 0) return JSON.stringify({ok:false, dbg:dbg});
			return JSON.stringify({ok:true, cx:r.left+r.width/2, cy:r.top+r.height/2, dbg:dbg});
		})()`, findJS), &posJSON)); err != nil {
			if ctx.Err() != nil {
				return err
			}
		} else {
			var pos struct {
				Ok  bool    `json:"ok"`
				CX  float64 `json:"cx"`
				CY  float64 `json:"cy"`
				Dbg string  `json:"dbg"`
			}
			json.Unmarshal([]byte(posJSON), &pos)
			lastDebug = pos.Dbg
			if pos.Ok {
				return chromedp.Run(ctx, chromedp.MouseClickXY(pos.CX, pos.CY))
			}
		}

		if time.Now().After(deadline) {
			break
		}
		chromedp.Run(ctx, chromedp.Sleep(300*time.Millisecond))
	}
	log.Printf("CLICK-DEBUG: failed to find clickable: %s | %s", findJS, lastDebug)
	return fmt.Errorf("element not found or invisible (polled %s): %s [last=%s]", pollTimeout, findJS, lastDebug)
}

// waitForJS ждёт, пока JS-условие станет true.
func waitForJS(ctx context.Context, js string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		var ok bool
		// ВАЖНО (VPS, 2026-12-25): один Evaluate может зависнуть навсегда (рендерер
		// висит, CDP не отвечает) — без своего дедлайна весь цикл мониторинга встаёт.
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := chromedp.Run(cctx, chromedp.Evaluate(js, &ok))
		cancel()
		if err != nil {
			// На загруженном VPS (2 ядра, 4 ГБ, swap) один Evaluate просто не успевает
			// за 8 с. Считывать это как отказ шага нельзя — виджет сертификатов
			// поднимается минутами и шаг валился с «context deadline exceeded».
			// Ждём до общего дедлайна, ошибку сохраняем.
			lastErr = err
			chromedp.Run(ctx, chromedp.Sleep(time.Second))
			continue
		}
		if ok {
			return nil
		}
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	if lastErr != nil {
		return fmt.Errorf("timeout %s waiting for: %s: %w", timeout, js, lastErr)
	}
	return fmt.Errorf("timeout %s waiting for: %s", timeout, js)
}

// openRowMenu открывает меню "три точки" в строке накладной с номером number.
func openRowMenu(ctx context.Context, number string) error {
	// Номер сверяется без пробелов вообще: API отдаёт его с хвостовыми пробелами
	// («000035227   »), а в таблице он может быть разбит переносами.
	number = strings.Join(strings.Fields(number), "")
	var res string
	if err := chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(`(function(num) {
    var nums = document.querySelectorAll('[data-tid="WaybillNumber"]');

    for (var i = 0; i < nums.length; i++) {
        if (nums[i].textContent.replace(/\s+/g, '') === num) {
            // 1. Поднимаемся до TR
            var tr = nums[i].closest('[data-tid="TableRow"]');
            if (!tr) return 'no table row';

            // 2. Ищем RowActions ВНУТРИ этого TR
            var rowActions = tr.querySelector('[data-tid="RowActions"]');
            if (!rowActions) return 'no row actions';

            // 3. Кликаем по кнопке внутри RowActions
            var btn = rowActions.querySelector('button[aria-controls]');
            if (!btn) return 'no button';

            btn.click();
            return 'ok';
        }
    }

    return 'not found';
})(%q)`, number), &res)); err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("waybill %q: %s", number, res)
	}
	return nil
}

var screenshotDir = "screenshots"

func init() {
	os.MkdirAll(screenshotDir, 0755)
}

func takeScreenshot(ctx context.Context, name string) {
	var buf []byte
	if err := chromedp.Run(ctx, chromedp.FullScreenshot(&buf, 90)); err != nil {
		log.Printf("screenshot %s: %v", name, err)
		return
	}

	// Если сейчас подписывается накладная — скриншот идёт в её папку
	// (шаг подписания: 1_before, done, ...).
	if l := getActiveLogger(); l != nil {
		l.saveScreenshot(name, buf)
		return
	}

	// Фоновый шаг сессии (логин/nav/таблица): в общую папку + в буфер,
	// чтобы потом скопировать в папку каждой накладной.
	captureFlowShot(name, buf)
	path := filepath.Join(screenshotDir, name+".png")
	if err := os.WriteFile(path, buf, 0644); err != nil {
		log.Printf("save screenshot %s: %v", path, err)
	}
}

// SignDeliveryNote подписывает накладную с номером number из списка
// "Документы на подпись" сертификатом certUser.
func SignDeliveryNote(ctx context.Context, number, certUser string) error {
	takeScreenshot(ctx, number+"_1_before")
	// Перехват postMessage/XHR/console до начала кликов: текст модалки показывает
	// только «Готовим документ», а нужно знать, слала ли страница запрос плагину
	// после «Сохранить» (26.12.2026: висит на этом шаге, в логе kontur.plugin.host
	// ни одного вызова). Перехват ставится на попытку, потому что перезагрузка
	// страницы его сбрасывает.
	log.Printf("SIGN-DEBUG %s: перехват страницы: %s", number, installSignHook(ctx))
	// На время подписи снимаем CDP-перехват */transportations*: без него в
	// эталонном прогоне шаги crypto-signing/operations и
	// recipient-primary-signatures уходят, а с ним обрываются сразу после
	// POST .../documents/title (26.12.2026).
	restoreCapture := pauseTransportationsCapture(ctx)
	defer restoreCapture()

	if err := waitForTableRows(ctx); err != nil {
		return err
	}
	// 1. Меню "три точки" в строке накладной
	if err := openRowMenu(ctx, number); err != nil {
		return fmt.Errorf("open row menu: %w", err)
	}

	// 2. Пункт "Подписать без подписи водителя"
	// ВНИМАНИЕ: между waitForJS и clickAtCenter НЕ делать takeScreenshot —
	// FullScreenshot перехватывает фокус и React закрывает попап,
	// элемент исчезает из DOM (querySelector → null).
	signItemJS := `document.querySelector('[data-tid="Popup__root"] [data-tid="SignWithoutDriverSignature"]') !== null`
	if err := waitForJS(ctx, signItemJS, 10*time.Second); err != nil {
		log.Printf("SIGN-DEBUG %s: signItem wait failed. %s", number, debugPopupText(ctx))
		return fmt.Errorf("sign menu item: %w", err)
	}
	// Диагностика: дамп всех пунктов popup-меню перед кликом
	log.Printf("SIGN-DEBUG %s: popup menu items: %s", number, debugPopupMenuItems(ctx))

	// 2. «Подписать без подписи водителя» — синтетический reactClick (как в pluginsetup).
	item := evalJS(ctx, reactClickDef+`(function(){
		var el=document.querySelector('[data-tid="Popup__root"] [data-tid="SignWithoutDriverSignature"]');
		if(!el) return 'NOT_FOUND';
		reactClick(el);
		return 'CLICKED';
	})()`)
	if item != "CLICKED" {
		return fmt.Errorf("click sign item: %s", item)
	}
	chromedp.Run(ctx, chromedp.Sleep(2*time.Second))
	log.Printf("SIGN-DEBUG %s: 2s after click: %s", number, debugAfterClickState(ctx))

	// 3. SidePage «Подписание накладной» -> кнопка «Подписать» в футере.
	sidePageJS := `document.querySelector('[data-tid="SidePageFooter__root"]') !== null`
	if err := waitForJS(ctx, sidePageJS, 20*time.Second); err != nil {
		log.Printf("SIGN-DEBUG %s: sidePage timeout. %s", number, debugSidePageState(ctx))
		takeScreenshot(ctx, number+"_sidepage_fail")
		return fmt.Errorf("sign side page: %w", err)
	}
	// Снимок «до» клика «Подписать». Внимание: FullScreenshot перехватывает фокус
	// (см. комментарий к takeScreenshot) — если после этого пропадёт сайдпейдж,
	// снимок «до» надо убирать, а не чинить флоу.
	takeScreenshot(ctx, number+"_before_sign")
	clicked := clickSignJS(ctx, "synth")
	if clicked == "" {
		takeScreenshot(ctx, number+"_signbtn_fail")
		return fmt.Errorf("кнопка «Подписать» не найдена: %s", bodyDump(ctx, 600))
	}
	log.Printf("SIGN-DEBUG %s: «Подписать»: %s", number, clicked)
	// Снимок «после»: через 2 с — уже с модалкой «Выбор сертификата», если она поднялась.
	chromedp.Run(ctx, chromedp.Sleep(2*time.Second))
	takeScreenshot(ctx, number+"_after_sign")

	// 4. Модалка сертификата. Виджет Контюра поднимает список сертификатов медленно
	// (бывало ~2.5 минуты: сначала «не удалось получить список криптопровайдеров»,
	// потом успех) — как в pluginsetup: при таймауте повторяем клик native-клик
	// и ждём суммарно ~90 секунд.
	certSel := `document.querySelector('[data-testid^="certifcateCard_"]') !== null || /Действует до/.test(document.body.innerText)`
	if err := waitForJS(ctx, certSel, 90*time.Second); err != nil {
		if again := clickSignJS(ctx, "native"); again != "" {
			log.Printf("SIGN-DEBUG %s: native-клик «Подписать»: %s", number, again)
			if err := waitForJS(ctx, certSel, 90*time.Second); err != nil {
				log.Printf("SIGN-DEBUG %s: модалка сертификата так и не появилась: %v", number, err)
			}
		}
	}
	if err := waitForJS(ctx, certSel, 120*time.Second); err != nil {
		takeScreenshot(ctx, number+"_certmodal_fail")
		return fmt.Errorf("certificate modal: %w (page: %s)", err, bodyDump(ctx, 600))
	}
	log.Printf("SIGN-DEBUG %s: tids модалки (до выбора): %s", number, dumpModalTids(ctx))
	card := clickCertCard(ctx)
	if !strings.HasPrefix(card, "CLICKED") {
		takeScreenshot(ctx, number+"_certcard_fail")
		return fmt.Errorf("сертификат %q не выбран: %s", certUser, card)
	}
	log.Printf("SIGN-DEBUG %s: сертификат: %s", number, card)
	chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))
	choose := jsClickTextWait(ctx, "Выбрать", "both", 90*time.Second, func() { clickCertCard(ctx) })
	if !strings.HasPrefix(choose, "CLICKED") {
		return fmt.Errorf("кнопка «Выбрать»: %s", choose)
	}
	log.Printf("SIGN-DEBUG %s: «Выбрать»: %s", number, choose)

	// 5. Модалка доверенности -> пункт списка -> «Сохранить»
	// (бывший [data-tid="continue-with-poa-button"] в новом виджете отсутствует).
	if err := waitForJS(ctx, `document.querySelector('[data-tid="scoped-poa-list-item"]') !== null`, 20*time.Second); err != nil {
		log.Printf("SIGN-DEBUG %s: модалка доверенности: %v", number, err)
	}
	poa := evalJS(ctx, reactClickDef+`(function(){
		var i=document.querySelector('[data-tid="scoped-poa-list-item"]');
		if(!i) return 'NO_ITEM';
		reactClick(i); if(i.click) i.click();
		return 'clicked: '+(i.innerText||'').replace(/\s+/g,' ').trim().slice(0,80);
	})()`)
	if !strings.HasPrefix(poa, "clicked") {
		return fmt.Errorf("доверенность: %s", poa)
	}
	log.Printf("SIGN-DEBUG %s: доверенность: %s", number, poa)
	chromedp.Run(ctx, chromedp.Sleep(1500*time.Millisecond))
	saved := jsClickTextWait(ctx, "Сохранить", "both", 60*time.Second, nil)
	if !strings.HasPrefix(saved, "CLICKED") {
		saved = evalJS(ctx, reactClickDef+`(function(){
			var b=document.querySelector('[data-tid="continue-with-poa-button"]');
			if(!b) return 'NO_BUTTON ('+`+jsQuote(saved)+`+')';
			var btn=b.tagName==='BUTTON'?b:(b.querySelector('button')||b);
			if(btn&&btn.disabled) return 'DISABLED';
			reactClick(btn); if(btn.click) btn.click(); return 'CLICKED';
		})()`)
	}
	if !strings.HasPrefix(saved, "CLICKED") {
		takeScreenshot(ctx, number+"_save_fail")
		return fmt.Errorf("кнопка подтверждения: %s", saved)
	}
	log.Printf("SIGN-DEBUG %s: «Сохранить»: %s", number, saved)
	// 6. Ждём результата подписи. Контур закрывает модалку и показывает тост
	// «Не удалось подписать накладную: …» и когда плагин не создал подпись
	// (например «gtk_init_check failed» в контейнере без X-дисплея), поэтому
	// просто закрытия модалки недостаточно — иначе монитор рапортует
	// «накладная подписана» ложно (2026-12-25, fixes/scrp-fix-2026-12-25.md).
	if err := waitSignResult(ctx, number, 10*time.Minute); err != nil {
		// Скриншот здесь не берём: если страница Конттура занята криптооперацией,
		// снимок сам вешается до дедлайна и съедает всё ожидание
		// (2026-12-26: «screenshot …_signfail: context deadline exceeded»).
		log.Printf("Sign %s: результат не получен: %v", number, err)
		return err
	}

	takeScreenshot(ctx, number+"_done")
	chromedp.Run(ctx, chromedp.Sleep(2*time.Second))
	return nil
}

// signResultJS возвращает 'SUCCESS:<текст>' (Контур подтвердил подпись),
// 'ERROR:<текст ошибки>', 'OPEN' (модалка ещё открыта) или 'CLOSED' (модалки нет).
// У у спехе пишет именно Контур: в обоих рабочих прогонах (голый хост и
// контейнер) модалка показывала «Накладная успешно подписана». Закрытия
// модалки без этого текста подтверждением не считается.
const signResultJS = `(function(){
	var t = (document.body && document.body.innerText) || '';
	var low = t.toLowerCase();
	var ok = ['успешно подписан','подписан успешно','документ подписан'];
	for (var o=0;o<ok.length;o++){
		var k = low.indexOf(ok[o]);
		if (k !== -1) return 'SUCCESS:' + t.slice(Math.max(0,k-80), k+120).replace(/\s+/g,' ');
	}
	var marks = ['не удалось подписать', 'не удалось создать подпись',
	             'повторите попытку', 'плагин не установлен',
	             'не удалось подключиться к плагину'];
	for (var i=0;i<marks.length;i++){
		var p = low.indexOf(marks[i]);
		if (p !== -1) return 'ERROR:' + t.slice(Math.max(0,p-60), p+160).replace(/\s+/g,' ');
	}
	var m = document.querySelector('[data-tid="Modal"][data-tid="root"], [role="dialog"]');
	return m ? 'OPEN' : 'CLOSED';
})()`

// waitSignResult ждёт подтверждения Конттура («успешно подписан») либо тоста об
// ошибке. Закрытия модалки без текста успеха недостаточно: именно так сервис
// рапортовал «подписано» на неподписанных накладных.
func waitSignResult(ctx context.Context, number string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	lastErr := ""
	blocked := 0
	lastModalLog := time.Time{}
	lastHookLog := time.Now()
	for time.Now().Before(deadline) {
		// У опроса отдельный короткий дедлайн: во время криптооперации Контур
		// занимает JS-поток страницы, и Evaluate не возвращает управления. Без этого
		// одна зависшая проверка съедала весь таймаут и мы получали
		// «sign result check: context deadline exceeded» вместо настоящего вердикта.
		qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		var res string
		err := chromedp.Run(qctx, chromedp.Evaluate(signResultJS, &res))
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("sign result check: %w", err)
			}
			blocked++
			if blocked == 1 || blocked%10 == 0 {
				log.Printf("Sign: страница не отвечает на опрос (%v), продолжаем ждать", err)
			}
			continue
		}
		if strings.HasPrefix(res, "SUCCESS:") {
			log.Printf("Sign: Контур подтвердил подпись: %s", strings.TrimSpace(strings.TrimPrefix(res, "SUCCESS:")))
			return nil
		}
		if strings.HasPrefix(res, "ERROR:") {
			lastErr = strings.TrimSpace(strings.TrimPrefix(res, "ERROR:"))
			return fmt.Errorf("подпись не создана: %s", lastErr)
		}
		// Пока модалка открыта, пишем её текст: без этого мы видим только «OPEN»
		// и не понимаем, ждёт ли Контур пароль/носитель или завис на криптооперации.
		if res == "OPEN" && time.Since(lastModalLog) >= 20*time.Second {
			lastModalLog = time.Now()
			qctx2, cancel2 := context.WithTimeout(ctx, 10*time.Second)
			var modal string
			chromedp.Run(qctx2, chromedp.Evaluate(visibleModalJS, &modal))
			cancel2()
			log.Printf("Sign: модалка открыта: %s", strings.TrimSpace(modal))
		}
		// Раз в минуту — что страница говорила плагину: единственный способ увидеть,
		// был ли запрос crypto.sign вообще или Контур остановился на подготовке.
		if time.Since(lastHookLog) >= time.Minute {
			lastHookLog = time.Now()
			log.Printf("Sign %s: перехват: %s", number, drainSignHook(ctx))
		}
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	// Перед сдачей — полный дамп перехвата за последние секунды.
	log.Printf("Sign %s: перехват по итогу ожидания: %s", number, drainSignHook(ctx))
	return fmt.Errorf("подпись не подтверждена Контуром за %s (последняя ошибка: %s)", timeout, lastErr)
}

// visibleModalJS — текст видимых модалок (что Контур реально показывает во время
// подписания: «Подождите...», запрос пароля, носителя или скрытую ошибку).
const visibleModalJS = `(function(){
	var vis=function(e){var r=e.getBoundingClientRect();return r.width>0&&r.height>0;};
	var ms=document.querySelectorAll('[role="dialog"],[data-tid="modal-container"],[data-tid="modal-content"]');
	var out=[];
	for(var i=0;i<ms.length;i++){
		if(!vis(ms[i])) continue;
		var t=(ms[i].innerText||'').replace(/\s+/g,' ').trim();
		if(t) out.push(t.slice(0,300));
		if(out.length>=3) break;
	}
	if(!out.length){
		var b=(document.body&&document.body.innerText||'').replace(/\s+/g,' ').trim();
		var k=b.toLowerCase().indexOf('подпис');
		return k===-1?'(нет модалки; body: '+b.slice(0,150)+')':'(нет модалки; около «подпис»: '+b.slice(Math.max(0,k-60),k+150)+')';
	}
	return out.join(' || ');
})()`

// debugPopupText возвращает текст popup-меню (или маркер его отсутствия)
// для диагностики при неудачном ожидании пункта меню.
func debugPopupText(ctx context.Context) string {
	var s string
	chromedp.Run(ctx, chromedp.Evaluate(`(function(){
		var p = document.querySelector('[data-tid="Popup__root"]');
		if(!p) return 'NO Popup__root';
		return 'POPUP: '+p.innerText.replace(/\s+/g,' ').trim().slice(0,200);
	})()`, &s))
	return s
}

// debugPopupMenuItems возвращает дамп всех пунктов popup-меню с их data-tid.
func debugPopupMenuItems(ctx context.Context) string {
	var s string
	chromedp.Run(ctx, chromedp.Evaluate(`(function(){
		var p = document.querySelector('[data-tid="Popup__root"]');
		if(!p) return 'NO Popup__root';
		var items = p.querySelectorAll('[data-tid]');
		var out = [];
		for(var i=0;i<items.length;i++){
			var t = items[i].getAttribute('data-tid');
			if(t && t.indexOf('Popup') === -1)
				out.push(t+'="'+items[i].innerText.replace(/\s+/g,' ').trim().slice(0,60)+'"');
		}
		return out.join(' | ');
	})()`, &s))
	return s
}

// debugAfterClickState возвращает состояние страницы через 2 секунды после
// клика по пункту меню: popup, sidePage, url, первые символы body.
func debugAfterClickState(ctx context.Context) string {
	var s string
	chromedp.Run(ctx, chromedp.Evaluate(`(function(){
		var parts = [];
		parts.push('popup=' + (document.querySelector('[data-tid="Popup__root"]') ? 'YES' : 'NO'));
		parts.push('sidePage=' + (document.querySelector('[data-tid="SidePage__root"]') ? 'YES' : 'NO'));
		parts.push('sidePageFooter=' + (document.querySelector('[data-tid="SidePageFooter__root"]') ? 'YES' : 'NO'));
		var d = document.querySelector('[data-tid="SidePage__root"]');
		if(d) parts.push('sidePageText='+d.innerText.replace(/\s+/g,' ').trim().slice(0,300));
		parts.push('url='+location.href);
		parts.push('bodyHead='+document.body.innerText.replace(/\s+/g,' ').trim().slice(0,300));
		return parts.join('\n');
	})()`, &s))
	return s
}

// debugSidePageState возвращает дамп состояния sidePage/popup/modal/body
// для диагностики при таймауте ожидания кнопки подписания.
func debugSidePageState(ctx context.Context) string {
	var s string
	chromedp.Run(ctx, chromedp.Evaluate(`(function(){
		var parts = [];
		var sp = document.querySelector('[data-tid="SidePage__root"]');
		parts.push('SidePage__root=' + (sp ? 'YES' : 'NO'));
		var spf = document.querySelector('[data-tid="SidePageFooter__root"]');
		parts.push('SidePageFooter__root=' + (spf ? 'YES' : 'NO'));
		var allSide = document.querySelectorAll('[data-tid*="SidePage"]');
		parts.push('SidePage* count=' + allSide.length);
		for(var i=0;i<allSide.length && i<5;i++) parts.push('  '+allSide[i].getAttribute('data-tid'));
		var popups = document.querySelectorAll('[data-tid="Popup__root"]');
		parts.push('Popup__root count=' + popups.length);
		var modals = document.querySelectorAll('[data-tid*="Modal"], [role="dialog"]');
		parts.push('Modal/dialog count=' + modals.length);
		parts.push('bodyText='+document.body.innerText.replace(/\s+/g,' ').trim().slice(0,500));
		return parts.join('\n');
	})()`, &s))
	return s
}
