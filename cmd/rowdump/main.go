package main

// rowdump: печатает строки списков Контур.Логистики (номер + статусы/бейджи)
// по разделам «На подпись», «В пути», «Архив» — чтобы увидеть, как выглядит
// реально подписанная накладная («Подписано водителем» и т.п.) и чем
// отличается 000011649.
//
// Запуск:
//
//	CHROME_PATH=... USER_DATA_DIR=... rowdump [-sections "На подпись,В пути,Архив"] [-max 10]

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
		if err := chromedp.Run(ctx, chromedp.Evaluate(cond, &ok)); err == nil && ok {
			return nil
		}
		chromedp.Run(ctx, chromedp.Sleep(time.Second))
	}
	return fmt.Errorf("timeout waiting for %s", cond)
}

func evalStr(ctx context.Context, js string) string {
	var s string
	if err := chromedp.Run(ctx, chromedp.Evaluate(js, &s)); err != nil {
		return "ERR: " + err.Error()
	}
	return s
}

// rowsJS печатает каждую строку таблицы: номер, текст ячеек, все data-tid с
// текстом (бейджи подписей/статусов).
const rowsJS = `(function(max){
	var out=[];
	var trs=document.querySelectorAll('[data-tid="TableRow"]');
	out.push('rows='+trs.length);
	for(var i=0;i<trs.length && i<max;i++){
		var tr=trs[i];
		var tds=tr.querySelectorAll('[data-tid]');
		var parts=[];
		for(var j=0;j<tds.length;j++){
			var t=(tds[j].innerText||'').replace(/\s+/g,' ').trim();
			if(!t) continue;
			parts.push(tds[j].getAttribute('data-tid')+'="'+t.slice(0,80)+'"');
		}
		out.push('#'+i+' '+parts.join(' | '));
	}
	return out.join('\n');
})`

func main() {
	sections := flag.String("sections", "На подпись,В пути,Архив", "разделы для обхода")
	maxRows := flag.Int("max", 10, "максимум строк на раздел")
	flag.Parse()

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
	ctx, cancelRun := context.WithTimeout(ctx, 6*time.Minute)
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
		sw := evalStr(ctx, `(function(name){
			var els=document.querySelectorAll('a,button,[role="tab"],[data-tid]');
			for(var i=0;i<els.length;i++){
				var t=(els[i].innerText||'').replace(/\s+/g,' ').trim();
				if(t===name||t.indexOf(name+' ')===0){ els[i].click(); return 'clicked: '+els[i].tagName+' '+t; }
			}
			return 'NOT_FOUND';
		})(`+jsQuote(sec)+`)`)
		fmt.Printf("\n===== раздел «%s»: %s\n", sec, sw)
		chromedp.Run(ctx, chromedp.Sleep(6*time.Second))
		fmt.Println("url:", evalStr(ctx, `location.href`))
		fmt.Println(evalStr(ctx, fmt.Sprintf("%s(%d)", rowsJS, *maxRows)))
	}
}
