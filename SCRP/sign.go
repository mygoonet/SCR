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

// reactClickDefJS — последовательность событий, которую видят React-обработчики.
const reactClickDefJS = "function reactClick(el){var r=el.getBoundingClientRect();" +
	"var x=r.x+r.width/2,y=r.y+r.height/2;" +
	"var opts={bubbles:true,cancelable:true,view:window,clientX:x,clientY:y,button:0};" +
	"el.dispatchEvent(new PointerEvent('pointerover',opts));" +
	"el.dispatchEvent(new MouseEvent('mouseover',opts));" +
	"el.dispatchEvent(new PointerEvent('pointerdown',opts));" +
	"el.dispatchEvent(new MouseEvent('mousedown',opts));" +
	"el.dispatchEvent(new PointerEvent('pointerup',opts));" +
	"el.dispatchEvent(new MouseEvent('mouseup',opts));" +
	"el.dispatchEvent(new PointerEvent('pointerenter',opts));" +
	"el.dispatchEvent(new MouseEvent('click',opts));}"

// clickByTextJS кликает кнопку с точным текстом: сначала в видимой модалке, иначе
// по всему документу. Синтетические события + el.click(). Нужен, потому что у
// кнопок виджета нет стабильных data-tid (в 2026-12-25 все шаги дали
// NO_CARD/NOT_FOUND/NO_ITEM/NO_BUTTON), а MouseClickXY (input.dispatchMouseEvent)
// на VPS подвешивал CDP-канал.
func clickByTextJS(ctx context.Context, text string) string {
	js := reactClickDefJS + fmt.Sprintf(`(function(txt){
		var roots=[],ms=document.querySelectorAll('[data-tid="modal-container"],[role="dialog"],[role="alertdialog"]');
		for(var i=0;i<ms.length;i++){var r=ms[i].getBoundingClientRect(); if(r.width>0&&r.height>0) roots.push(ms[i]);}
		roots.push(document.body);
		for(var k=0;k<roots.length;k++){
			var all=roots[k].querySelectorAll('*'),cand=[];
			for(var i=0;i<all.length;i++){var e=all[i];
				if((e.innerText||'').replace(/\s+/g,' ').trim()===txt) cand.push(e);
			}
			if(!cand.length) continue;
			var b=cand[0];
			for(var i=1;i<cand.length;i++){ if(b.contains(cand[i])) b=cand[i]; }
			var target=(b.closest&&b.closest('button,[role="button"],a'))||b;
			if(target.disabled) continue;
			target.scrollIntoView({block:'center'});
			reactClick(target); if(target.click) target.click();
			return 'CLICKED '+target.tagName+' '+(target.getAttribute('data-tid')||'-');
		}
		return 'NOT_FOUND';
	})(%q)`, text)
	var res string
	if err := runEvalTimeout(ctx, js, &res); err != nil {
		return "ERR: " + err.Error()
	}
	return res
}

// clickCertByText выбирает сертификат по тексту «Действует до»: самый вложенный
// элемент с этим текстом -> ближайший кликабельный предок -> радио/внутренний input.
func clickCertByText(ctx context.Context) string {
	js := reactClickDefJS + `(function(){
		var all=document.querySelectorAll('*'),best=null;
		for(var i=0;i<all.length;i++){var e=all[i];
			if((e.textContent||'').indexOf('Действует до')!==-1){ if(!best||best.contains(e)) best=e; }
		}
		if(!best) return 'NO_TEXT';
		var row=(best.closest&&best.closest('[data-tid],[data-testid],label,li,[role="radio"]'))||best;
		var target=row.querySelector('input,button,[role="radio"]')||row;
		target.scrollIntoView({block:'center'});
		reactClick(target); if(target.click) target.click();
		return 'CLICKED '+(row.getAttribute('data-testid')||row.getAttribute('data-tid')||row.tagName);
	})()`
	var res string
	if err := runEvalTimeout(ctx, js, &res); err != nil {
		return "ERR: " + err.Error()
	}
	return res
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
	for time.Now().Before(deadline) {
		var ok bool
		// ВАЖНО (VPS, 2026-12-25): один Evaluate может зависнуть навсегда (рендерер
		// висит, CDP не отвечает) — без своего дедлайна весь цикл мониторинга встаёт.
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := chromedp.Run(cctx, chromedp.Evaluate(js, &ok))
		cancel()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	return fmt.Errorf("timeout %s waiting for: %s", timeout, js)
}

// openRowMenu открывает меню "три точки" в строке накладной с номером number.
func openRowMenu(ctx context.Context, number string) error {
	var res string
	if err := chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(`(function(num) {
    var nums = document.querySelectorAll('[data-tid="WaybillNumber"]');

    for (var i = 0; i < nums.length; i++) {
        if (nums[i].textContent.trim() === num) {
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

	if err := reactClickEl(ctx, "document.querySelector('[data-tid=\"Popup__root\"] [data-tid=\"SignWithoutDriverSignature\"]')"); err != nil {
		return fmt.Errorf("click sign item: %w", err)
	}
	// Диагностика: что появилось через 2 секунды после клика
	chromedp.Run(ctx, chromedp.Sleep(2*time.Second))
	log.Printf("SIGN-DEBUG %s: 2s after click: %s", number, debugAfterClickState(ctx))

	// 3. SidePage "Подписание накладной" -> кнопка "Подписать" в футере.
	// ВАЖНО (VPS): data-tid="Sign" может отсутствовать — ждём и по тексту.
	sidePageJS := `(function(){
		var f = document.querySelector('[data-tid="SidePageFooter__root"]');
		if(f && f.querySelector('[data-tid="Sign"]')) return true;
		if(f && f.innerText && f.innerText.indexOf('Подписать')!==-1) return true;
		var all = document.querySelectorAll('button,a,span');
		for(var i=0;i<all.length;i++){ if((all[i].innerText||'').trim() === 'Подписать') return true; }
		return false;
	})()`
	if err := waitForJS(ctx, sidePageJS, 15*time.Second); err != nil {
		log.Printf("SIGN-DEBUG %s: sidePage timeout. %s", number, debugSidePageState(ctx))
		takeScreenshot(ctx, number+"_sidepage_fail")
		return fmt.Errorf("sign side page: %w", err)
	}
	signBtnJS := `(function(){
		var f = document.querySelector('[data-tid="SidePageFooter__root"]');
		if(!f) return null;
		var s = f.querySelector('[data-tid="Sign"]');
		return s ? (s.tagName === 'BUTTON' ? s : (s.querySelector('button') || s)) : null;
	})()`
	if err := reactClickEl(ctx, signBtnJS); err != nil {
		// фолбэк: кнопка «Подписать» по тексту, если data-tid в новой разметке пропал
		if res := clickByTextJS(ctx, "Подписать"); !strings.HasPrefix(res, "CLICKED") {
			return fmt.Errorf("click Sign: %w (по тексту: %s)", err, res)
		}
		log.Printf("SIGN-DEBUG %s: «Подписать» нажата по тексту", number)
	}

	// 4. Модалка "Выбор сертификата" -> клик по сертификату пользователя -> "Выбрать"
	// Скриншоты между шагами убраны — FullScreenshot перехватывает фокус и
	// закрывает React-попапы/модалки, элементы исчезают из DOM.
	if err := waitForJS(ctx, `document.querySelector('[data-testid^="certifcateCard_"]') !== null || /Действует до/.test(document.body.innerText)`, 150*time.Second); err != nil {
		return fmt.Errorf("certificate modal: %w", err)
	}
	// ВАЖНО: простой .click() (clickAtCenter) НЕ выбирает сертификат —
	// React-выбор привязан к pointerdown/mousedown, а не к click.
	// После одного .click() "Выбрать" остаётся disabled, и весь цикл
	// дальше падает ("не подписывает"). Нужна полная последовательность событий.
	certClickJS := "function reactClick(el){var r=el.getBoundingClientRect();var x=r.x+r.width/2,y=r.y+r.height/2;var opts={bubbles:true,cancelable:true,view:window,clientX:x,clientY:y,button:0};el.dispatchEvent(new PointerEvent('pointerover',opts));el.dispatchEvent(new MouseEvent('mouseover',opts));el.dispatchEvent(new PointerEvent('pointerdown',opts));el.dispatchEvent(new MouseEvent('mousedown',opts));el.dispatchEvent(new PointerEvent('pointerup',opts));el.dispatchEvent(new MouseEvent('mouseup',opts));el.dispatchEvent(new MouseEvent('click',opts));}" + fmt.Sprintf("(function(user){var certs=document.querySelectorAll('[data-testid^=\"certifcateCard_\"]');for(var i=0;i<certs.length;i++){if(certs[i].textContent.indexOf(user)!==-1){var inner=certs[i].querySelector('div')||certs[i];reactClick(inner);return 'clicked';}}return null;})(%q)", certUser)
	var certRes string
	if err := chromedp.Run(ctx, chromedp.Evaluate(certClickJS, &certRes)); err != nil {
		return fmt.Errorf("click certificate: %w", err)
	}
	if certRes != "clicked" {
		// фолбэк: карточки [data-testid^="certifcateCard_"] в новом виджете нет —
		// выбираем самый вложенный элемент с «Действует до».
		if fb := clickCertByText(ctx); !strings.HasPrefix(fb, "CLICKED") {
			return fmt.Errorf("certificate %q not found (%s)", certUser, fb)
		}
		log.Printf("SIGN-DEBUG %s: сертификат выбран по тексту «Действует до»", number)
	}
	chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))

	// ВАЖНО (2026-12-25): у кнопок футера нет стабильных data-tid — ищем по тексту
	// в видимой модалке, иначе по документу (SCOPE [data-tid="ModalFooter__root"]
	// давал NOT_FOUND).
	if res := clickByTextJS(ctx, "Выбрать"); !strings.HasPrefix(res, "CLICKED") {
		return fmt.Errorf("кнопка «Выбрать»: %s", res)
	}
	log.Printf("SIGN-DEBUG %s: «Выбрать» нажата", number)

	// 5. Модалка "Выбор доверенности" -> доверенность -> "Продолжить"
	if err := waitForJS(ctx, `document.querySelector('[data-tid="scoped-poa-list-item"]') !== null`, 90*time.Second); err != nil {
		return fmt.Errorf("poa modal: %w", err)
	}
	poaClickJS := "function reactClick(el){var r=el.getBoundingClientRect();var x=r.x+r.width/2,y=r.y+r.height/2;var opts={bubbles:true,cancelable:true,view:window,clientX:x,clientY:y,button:0};el.dispatchEvent(new PointerEvent('pointerover',opts));el.dispatchEvent(new MouseEvent('mouseover',opts));el.dispatchEvent(new PointerEvent('pointerdown',opts));el.dispatchEvent(new MouseEvent('mousedown',opts));el.dispatchEvent(new PointerEvent('pointerup',opts));el.dispatchEvent(new MouseEvent('mouseup',opts));el.dispatchEvent(new MouseEvent('click',opts));}" + "(function(){var item=document.querySelector('[data-tid=\"scoped-poa-list-item\"]');if(!item) return null;reactClick(item);return 'clicked';})()"
	var poaRes string
	if err := chromedp.Run(ctx, chromedp.Evaluate(poaClickJS, &poaRes)); err != nil {
		return fmt.Errorf("click poa: %w", err)
	}
	if poaRes != "clicked" {
		return fmt.Errorf("poa item not found")
	}
	chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))

	// Кнопка подтверждения в новом виджете — «Сохранить» (бывший
	// [data-tid="continue-with-poa-button"] → NOT_FOUND).
	contRes := clickByTextJS(ctx, "Сохранить")
	if !strings.HasPrefix(contRes, "CLICKED") {
		contRes = clickByTextJS(ctx, "Продолжить")
	}
	if !strings.HasPrefix(contRes, "CLICKED") {
		if err := reactClickEl(ctx, "document.querySelector('[data-tid=\"continue-with-poa-button\"]')"); err != nil {
			return fmt.Errorf("кнопка подтверждения: %s (data-tid: %w)", contRes, err)
		}
		contRes = "CLICKED via data-tid"
	}
	log.Printf("SIGN-DEBUG %s: подтверждение: %s", number, contRes)

	// 6. Ждём результата подписи. Контур закрывает модалку и показывает тост
	// «Не удалось подписать накладную: …» и когда плагин не создал подпись
	// (например «gtk_init_check failed» в контейнере без X-дисплея), поэтому
	// просто закрытия модалки недостаточно — иначе монитор рапортует
	// «накладная подписана» ложно (2026-12-25, fixes/scrp-fix-2026-12-25.md).
	if err := waitSignResult(ctx, 180*time.Second); err != nil {
		takeScreenshot(ctx, number+"_signfail")
		return err
	}

	takeScreenshot(ctx, number+"_done")
	chromedp.Run(ctx, chromedp.Sleep(2*time.Second))
	return nil
}

// signResultJS возвращает 'ERROR:<текст ошибки>', 'OPEN' (модалка ещё открыта)
// или 'CLOSED' (модалки нет, ошибки не видно).
const signResultJS = `(function(){
	var t = (document.body && document.body.innerText) || '';
	var marks = ['Не удалось подписать', 'Не удалось создать подпись',
	             'Повторите попытку', 'Плагин не установлен',
	             'Не удалось подключиться к плагину'];
	for (var i=0;i<marks.length;i++){
		var p = t.indexOf(marks[i]);
		if (p !== -1) return 'ERROR:' + t.slice(Math.max(0,p-60), p+160).replace(/\s+/g,' ');
	}
	var m = document.querySelector('[data-tid="Modal"][data-tid="root"], [role="dialog"]');
	return m ? 'OPEN' : 'CLOSED';
})()`

// waitSignResult ждёт закрытия модалки подписания и одновременно ловит тост
// об ошибке: если Контур сообщил, что подписать не удалось, возвращает ошибку
// сразу, не дожидаясь таймаута.
func waitSignResult(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var res string
		if err := chromedp.Run(ctx, chromedp.Evaluate(signResultJS, &res)); err != nil {
			return fmt.Errorf("sign result check: %w", err)
		}
		if strings.HasPrefix(res, "ERROR:") {
			return fmt.Errorf("подпись не создана: %s", strings.TrimSpace(strings.TrimPrefix(res, "ERROR:")))
		}
		if res == "CLOSED" {
			// Модалка закрылась; тост может появиться на пару секунд позже.
			for i := 0; i < 6; i++ {
				chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
				var again string
				chromedp.Run(ctx, chromedp.Evaluate(signResultJS, &again))
				if strings.HasPrefix(again, "ERROR:") {
					return fmt.Errorf("подпись не создана: %s", strings.TrimSpace(strings.TrimPrefix(again, "ERROR:")))
				}
			}
			return nil
		}
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	return fmt.Errorf("signing did not finish: timeout %s", timeout)
}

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
