package main

// apidump: из авторизованной сессии запрашивает API transportations и печатает
// статусы накладных (почему накладная всё ещё «на подпись»).

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

func main() {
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
		chromedp.Flag("disable-sync", true), chromedp.Flag("password-store", "basic"),
		chromedp.Flag("use-mock-keychain", true), chromedp.Flag("window-size", "1920,1080"),
		chromedp.Flag("user-data-dir", userDataDir), chromedp.Flag("disk-cache-size", "0"),
	}
	allocCtx, _ := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	chromedp.Run(ctx, chromedp.Navigate("about:blank"))
	chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		return network.SetCacheDisabled(true).Do(ctx)
	}))
	chromedp.Run(ctx, chromedp.Navigate("https://logist.kontur.ru/box-selection"))
	chromedp.Run(ctx, chromedp.Sleep(4*time.Second))
	deadline := time.Now().Add(30 * time.Second)
	var clicked string
	for time.Now().Before(deadline) {
		chromedp.Run(ctx, chromedp.Evaluate(`(function(){
			var b=document.querySelectorAll('[data-tid="OrgItemRoleButton"] button');
			for(var i=0;i<b.length;i++){if(b[i].textContent.trim()==='Перевозчик'){b[i].click();return 'ok';}}return 'no';})()`, &clicked))
		if clicked == "ok" {
			break
		}
		chromedp.Run(ctx, chromedp.Sleep(1*time.Second))
	}
	chromedp.Run(ctx, chromedp.Sleep(4*time.Second))
	var loc string
	chromedp.Run(ctx, chromedp.Location(&loc))
	fmt.Println("loc:", loc)

	const kickJS = `(function(){
		window.__res = null;
		function reactClick(el){var r=el.getBoundingClientRect();var x=r.x+r.width/2,y=r.y+r.height/2;var o={bubbles:true,cancelable:true,view:window,clientX:x,clientY:y,button:0};el.dispatchEvent(new PointerEvent('pointerover',o));el.dispatchEvent(new MouseEvent('mouseover',o));el.dispatchEvent(new PointerEvent('pointerdown',o));el.dispatchEvent(new MouseEvent('mousedown',o));el.dispatchEvent(new PointerEvent('pointerup',o));el.dispatchEvent(new MouseEvent('mouseup',o));el.dispatchEvent(new MouseEvent('click',o));}
		function rowFor(num){
			var nums=document.querySelectorAll('[data-tid="WaybillNumber"]');
			for(var i=0;i<nums.length;i++){ if(nums[i].textContent.trim()===num) return nums[i].closest('[data-tid="TableRow"]'); }
			return null;
		}
		(async function(){
			var out=[]; var NUM=%q;
			var row=rowFor(NUM);
			if(!row){ out.push('!!! no row ' + NUM); window.__res=out.join('\n'); return; }
			var link=row.querySelector('[data-tid="WaybillNumber"]');
			out.push('number el tag=' + link.tagName + ' href=' + (link.href||'-'));
			var a = row.querySelector('a[href]') || link;
			reactClick(a);
			// ждём ухода на страницу карточки
			for(var w=0; w<20; w++){
				await new Promise(function(r){setTimeout(r,1000);});
				if(location.href.indexOf('/waybill/') !== -1) break;
			}
			out.push('=== url: ' + location.href);
			await new Promise(function(r){setTimeout(r,4000);});
			// таймлайн и подписи
			var tl=document.querySelector('[data-tid="WaybillTimeLine"]');
			out.push('=== WaybillTimeLine: ' + (tl? (tl.innerText||'').replace(/\s+/g,' ').trim().slice(0,900) : '(none)'));
			var pick=function(tid){
				var els=document.querySelectorAll('[data-tid="' + tid + '"]');
				var arr=[];
				for(var i=0;i<els.length;i++){
					var t=(els[i].innerText||'').replace(/\s+/g,' ').trim();
					if(t && arr.indexOf(t)===-1 && t.length<200) arr.push(t);
				}
				return tid + ': ' + JSON.stringify(arr);
			};
			['StatusText','ProcessRole','SignatureContent','ItemSteps','DetailsItem','Caption','Value','Title','StepDate','TimelineStatusbar'].forEach(function(t){ out.push('=== ' + pick(t)); });
			window.__res=out.join('\n');
		})();
		return 'started';
	})()`
	const getJS = `(function(){ return window.__res === null ? 'PENDING' : window.__res; })()`
	var target string
	if len(os.Args) > 1 {
		target = os.Args[1]
	} else {
		target = "0000256294"
	}
	var kick string
	if err := chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(kickJS, target), &kick)); err != nil {
		log.Fatalf("kick: %v", err)
	}
	var out string
	deadline2 := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline2) {
		chromedp.Run(ctx, chromedp.Sleep(1*time.Second))
		if err := chromedp.Run(ctx, chromedp.Evaluate(getJS, &out)); err != nil {
			log.Fatalf("get: %v", err)
		}
		if out != "PENDING" {
			break
		}
	}
	if out == "PENDING" {
		log.Fatal("probe timeout")
	}
	fmt.Println(out)
	var buf []byte
	if err := chromedp.Run(ctx, chromedp.FullScreenshot(&buf, 90)); err == nil {
		os.WriteFile("/home/visa/SCRP/screenshots/apidump_card.png", buf, 0644)
		fmt.Println("screenshot: screenshots/apidump_card.png")
	}
}
