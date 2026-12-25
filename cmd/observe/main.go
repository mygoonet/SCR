package main

// observe: подключается к уже запущенному chromium приложения по DevTools
// (файл $USER_DATA_DIR/DevToolsActivePort) и слушает ВСЕ страницы logist.kontur.ru
// (приложение держит свою вкладку, ещё возникают новые): телеметрию виджета
// крипто-подписи (metrika track-event c=sign...), ответы platform-crypto API,
// ошибки консоли и сообщения плагина.
//
// Запуск внутри контейнера scr:
//
//	observe [секунд_наблюдения]

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	cdlog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

type devTarget struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

type finishedResp struct {
	url string
	id  network.RequestID
}

func userDataDir() string {
	if v := os.Getenv("USER_DATA_DIR"); v != "" {
		return v
	}
	return "/home/app/.config/chromium-gost-scrp"
}

// activePort читает USER_DATA_DIR/DevToolsActivePort: первая строка — порт.
func activePort() (string, error) {
	b, err := os.ReadFile(userDataDir() + "/DevToolsActivePort")
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
	if line == "" {
		return "", fmt.Errorf("DevToolsActivePort пуст")
	}
	return line, nil
}

func listTargets(port string) ([]devTarget, error) {
	resp, err := http.Get("http://127.0.0.1:" + port + "/json/list")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var ts []devTarget
	if err := json.Unmarshal(b, &ts); err != nil {
		return nil, err
	}
	return ts, nil
}

// interesting — стоит ли смотреть этот запрос.
func interesting(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	lu := strings.ToLower(raw)
	host := strings.ToLower(u.Host)
	switch {
	case strings.Contains(host, "metrika") && (strings.Contains(lu, "c=sign") ||
		strings.Contains(lu, "c=crypt") || strings.Contains(lu, "plugin")):
		return true
	case strings.Contains(lu, "platform-crypto"),
		strings.Contains(lu, "/sign"),
		strings.Contains(lu, "poa"),
		strings.Contains(lu, "certificate"),
		strings.Contains(host, "kontur.plugin"):
		return true
	}
	return false
}

// describeMetrika раскрывает телеметрию виджета в читаемый вид.
func describeMetrika(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("ВИДЖЕТ c=%s a=%s l=%s cv=%s", q.Get("c"), q.Get("a"), q.Get("l"), q.Get("cv"))
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

// watchTarget слушает одну страницу; завершается вместе с общим ctx.
func watchTarget(ctx context.Context, port string, t devTarget, wg *sync.WaitGroup) {
	defer wg.Done()
	tctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	allocCtx, cancelAlloc := chromedp.NewRemoteAllocator(tctx,
		fmt.Sprintf("ws://127.0.0.1:%s/devtools/page/%s", port, t.ID))
	defer cancelAlloc()
	c, cancelC := chromedp.NewContext(allocCtx)
	defer cancelC()

	type reqInfo struct{ url string }
	var mu sync.Mutex
	pending := map[string]reqInfo{}
	finished := make(chan finishedResp, 128)

	prefix := "[" + t.ID[:8] + "] "
	log.Printf("%sслежу за вкладкой: %s | %s", prefix, t.Title, oneLine(t.URL, 120))

	chromedp.ListenTarget(c, func(ev interface{}) {
		switch e := ev.(type) {
		case *network.EventRequestWillBeSent:
			if !interesting(e.Request.URL) {
				return
			}
			note := e.Request.URL
			if strings.Contains(strings.ToLower(e.Request.URL), "metrika") {
				note = describeMetrika(e.Request.URL)
			}
			log.Printf("%sREQ  %s %s", prefix, e.Request.Method, note)
			mu.Lock()
			pending[string(e.RequestID)] = reqInfo{e.Request.URL}
			mu.Unlock()
		case *network.EventResponseReceived:
			mu.Lock()
			ri, ok := pending[string(e.RequestID)]
			mu.Unlock()
			if ok && !strings.Contains(strings.ToLower(ri.url), "metrika") {
				log.Printf("%sRESP %d %s", prefix, e.Response.Status, oneLine(ri.url, 170))
			}
		case *network.EventLoadingFinished:
			mu.Lock()
			ri, ok := pending[string(e.RequestID)]
			if ok {
				delete(pending, string(e.RequestID))
			}
			mu.Unlock()
			if !ok {
				return
			}
			lu := strings.ToLower(ri.url)
			if strings.Contains(lu, "metrika") || strings.HasSuffix(lu, ".js") || strings.HasPrefix(ri.url, "data:") {
				return
			}
			select {
			case finished <- finishedResp{url: ri.url, id: e.RequestID}:
			default:
				log.Printf("%sBODY ПРОПУЩЕН (очередь) %s", prefix, oneLine(ri.url, 150))
			}
		case *network.EventLoadingFailed:
			mu.Lock()
			ri, ok := pending[string(e.RequestID)]
			if ok {
				delete(pending, string(e.RequestID))
			}
			mu.Unlock()
			if ok {
				log.Printf("%sLOAD_FAIL %s :: %s", prefix, oneLine(ri.url, 150), e.ErrorText)
			}
		case *runtime.EventConsoleAPICalled:
			var parts []string
			for _, a := range e.Args {
				parts = append(parts, string(a.Value))
			}
			log.Printf("%sCONSOLE[%s] %s", prefix, e.Type, oneLine(strings.Join(parts, " "), 500))
		case *runtime.EventExceptionThrown:
			d := e.ExceptionDetails
			msg := ""
			if d.Exception != nil {
				msg = string(d.Exception.Value) + " " + d.Exception.Description
			}
			log.Printf("%sJS EXC %s :: %s", prefix, d.Text, oneLine(msg, 400))
		case *cdlog.EventEntryAdded:
			en := e.Entry
			if en == nil {
				return
			}
			if en.Level == "error" || en.Level == "warning" || strings.Contains(strings.ToLower(en.Text), "plugin") {
				log.Printf("%sPAGE[%s] %s :: %s", prefix, en.Level, oneLine(en.Text, 300), oneLine(en.URL, 120))
			}
		}
	})

	go func() {
		for f := range finished {
			var body []byte
			err := chromedp.Run(c, chromedp.ActionFunc(func(cc context.Context) error {
				var e error
				body, e = network.GetResponseBody(f.id).Do(cc)
				return e
			}))
			if err != nil {
				log.Printf("%sBODY ERR %s: %v", prefix, oneLine(f.url, 150), err)
				continue
			}
			log.Printf("%sBODY %s :: %s", prefix, oneLine(f.url, 150), oneLine(string(body), 1500))
		}
	}()

	if err := chromedp.Run(c, network.Enable(), cdlog.Enable(), runtime.Enable()); err != nil {
		log.Printf("%sне удалось включить CDP-домены: %v", prefix, err)
		return
	}
	<-tctx.Done()
	log.Printf("%sвкладка закрыта/отключена", prefix)
}

func main() {
	secs := 240
	if len(os.Args) > 1 {
		fmt.Sscanf(os.Args[1], "%d", &secs)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(secs)*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := map[string]bool{}

	// основной цикл: раз в 3 с перечисляем вкладки и подключаемся к новым
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			port, err := activePort()
			if err != nil {
				log.Printf("ждём порт DevTools: %v", err)
				time.Sleep(2 * time.Second)
				continue
			}
			ts, err := listTargets(port)
			if err != nil {
				log.Printf("ждём список таргетов (порт %s): %v", port, err)
				time.Sleep(2 * time.Second)
				continue
			}
			for _, t := range ts {
				if t.Type != "page" || !strings.Contains(t.URL, "logist.kontur.ru") {
					continue
				}
				mu.Lock()
				fresh := !seen[t.ID]
				if fresh {
					seen[t.ID] = true
				}
				mu.Unlock()
				if !fresh {
					continue
				}
				wg.Add(1)
				go watchTarget(ctx, port, t, &wg)
			}
			time.Sleep(3 * time.Second)
		}
	}()

	log.Printf("слушаю %d секунд…", secs)
	<-ctx.Done()
	wg.Wait()
	log.Printf("наблюдение завершено")
}
