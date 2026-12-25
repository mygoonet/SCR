package main

// noteview: открывает карточку накладной в Контур.Логистике из авторизованного
// профиля и печатает её статус/этапы/подписи текстом — чтобы понять, подписан
// ли документ на самом деле и почему он остаётся в разделе «На подпись».
//
// Запуск:
//
//	CHROME_PATH=... USER_DATA_DIR=... noteview <номер>

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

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

// statusLines — строки страницы, относящиеся к статусу и подписям.
const statusLines = `(function(){
	var out=[];
	var lines=(document.body.innerText||'').split('\n');
	var seen={};
	for(var i=0;i<lines.length;i++){
		var ln=(lines[i]||'').replace(/\s+/g,' ').trim();
		if(!ln||ln.length>200||seen[ln]) continue;
		var low=ln.toLowerCase();
		if(low.indexOf('подпис')!==-1||low.indexOf('подпиш')!==-1||low.indexOf('ожид')!==-1||
		   low.indexOf('статус')!==-1||low.indexOf('этап')!==-1||low.indexOf('подтв')!==-1||
		   low.indexOf('отказ')!==-1||low.indexOf('черновик')!==-1||low.indexOf('в пути')!==-1||
		   low.indexOf('архив')!==-1||low.indexOf('гр')!==-1&&low.indexOf('груз')!==-1){
			seen[ln]=1; out.push(ln);
		}
	}
	return out.slice(0,60).join('\n');
})()`

// cardActions — видимые кнопки/ссылки карточки: чем вообще можно действовать
// по документу (ищет в том числе пункты про водителя и подписи).
const cardActions = `(function(){
	var out=[],seen={};
	var vis=function(e){var r=e.getBoundingClientRect();return r.width>0&&r.height>0;};
	var els=document.querySelectorAll('a,button,[role="button"],[role="menuitem"],[data-tid]');
	for(var i=0;i<els.length;i++){
		var e=els[i];
		if(!vis(e)) continue;
		var t=(e.innerText||'').replace(/\s+/g,' ').trim();
		if(!t||t.length>90) continue;
		var tid=e.getAttribute('data-tid')||'';
		var key=tid+'|'+t;
		if(seen[key]) continue; seen[key]=1;
		var low=t.toLowerCase();
		var interesting=tid!==''||low.indexOf('подпис')!==-1||low.indexOf('водител')!==-1||
			low.indexOf('подтв')!==-1||low.indexOf('архив')!==-1;
		if(!interesting) continue;
		out.push((tid||'-')+' <'+e.tagName.toLowerCase()+'> '+t);
	}
	return out.slice(0,80).join('\n')||'(ничего не найдено)';
})()`

func main() {
	number := flag.String("n", "000011649", "номер накладной")
	sections := flag.String("sections", "На подпись,В пути,Архив", "разделы для поиска")
	flag.Parse()
	certUser := os.Getenv("CERT_USER")
	_ = certUser
	chromePath := os.Getenv("CHROME_PATH")
	userDataDir := os.Getenv("USER_DATA_DIR")
	if chromePath == "" || userDataDir == "" {
		log.Fatal("нужны CHROME_PATH и USER_DATA_DIR")
	}

	opts := []chromedp.ExecAllocatorOption{
		chromedp.ExecPath(chromePath), chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck,
		chromedp.Flag("headless", "new"), chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true), chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-sync", true), chromedp.Flag("password-store", "basic"),
		chromedp.Flag("window-size", "1920,1080"), chromedp.Flag("user-data-dir", userDataDir),
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	ctx, cancelRun := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelRun()

	chromedp.Run(ctx, chromedp.Navigate("https://logist.kontur.ru/box-selection"))
	if err := waitJS(ctx, `(function(){
		var b=document.querySelectorAll('[data-tid="OrgItemRoleButton"] button');
		for(var i=0;i<b.length;i++){if(b[i].textContent.trim()==='Перевозчик'){b[i].click();return true;}}
		return false;})()`, 90*time.Second); err != nil {
		log.Fatalf("не удалось выбрать «Перевозчик»: %v", err)
	}
	if err := waitJS(ctx, `document.querySelectorAll('[data-tid="TableRow"]').length > 0`, 90*time.Second); err != nil {
		log.Fatalf("таблица не появилась: %v", err)
	}
	fmt.Println("раздел по умолчанию:", evalStr(ctx, `location.href`))

	for _, sec := range strings.Split(*sections, ",") {
		sec = strings.TrimSpace(sec)
		if sec == "" {
			continue
		}
		// переход в раздел: ссылка/кнопка с таким текстом
		sw := evalStr(ctx, `(function(name){
			var els=document.querySelectorAll('a,button,[role="tab"],[data-tid]');
			for(var i=0;i<els.length;i++){
				var t=(els[i].innerText||'').replace(/\s+/g,' ').trim();
				if(t===name||t.indexOf(name+' ')===0){ els[i].click(); return 'clicked: '+els[i].tagName+' '+t; }
			}
			return 'NOT_FOUND';
		})(`+jsQuote(sec)+`)`)
		fmt.Printf("\n===== раздел «%s»: %s\n", sec, sw)
		chromedp.Run(ctx, chromedp.Sleep(4*time.Second))
		chromedp.Run(ctx, chromedp.Sleep(3*time.Second))
		found := evalStr(ctx, `(function(num){
			var n=document.querySelectorAll('[data-tid="WaybillNumber"]');
			for(var i=0;i<n.length;i++){ if(n[i].textContent.trim()===num) return 'ЕСТЬ'; }
			return 'нет (строк: '+n.length+')';
		})(`+jsQuote(*number)+`)`)
		fmt.Printf("накладная %s: %s | url=%s\n", *number, found, evalStr(ctx, `location.href`))
		if found != "ЕСТЬ" {
			continue
		}
		// открываем карточку: клик по номеру
		opened := evalStr(ctx, `(function(num){
			var n=document.querySelectorAll('[data-tid="WaybillNumber"]');
			for(var i=0;i<n.length;i++){
				if(n[i].textContent.trim()!==num) continue;
				var a=n[i].closest('a')||n[i].querySelector('a')||n[i];
				a.click(); return 'clicked';
			}
			return 'no';
		})(`+jsQuote(*number)+`)`)
		fmt.Println("открытие карточки:", opened)
		chromedp.Run(ctx, chromedp.Sleep(6*time.Second))
		fmt.Println("url карточки:", evalStr(ctx, `location.href`))
		fmt.Println("--- статус/этапы/подписи ---")
		fmt.Println(evalStr(ctx, statusLines))
		fmt.Println("--- заголовок карточки (первые 1500 симв.) ---")
		fmt.Println(evalStr(ctx, `(document.body.innerText||'').replace(/\s+/g,' ').trim().slice(0,1500)`))
		fmt.Println("--- действия в карточке ---")
		fmt.Println(evalStr(ctx, cardActions))
	}
}
