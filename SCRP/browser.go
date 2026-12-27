package SCRP

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/chromedp"
)

func cleanStaleLock(dir string) {
	for _, name := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie"} {
		os.Remove(filepath.Join(dir, name))
	}
}

func buildChromeOpts(cfg Config) []chromedp.ExecAllocatorOption {

	// Набор флагов сведён к эталону ручного подписания (cmd/pluginsetup/main.go,
	// probeOnce/signFlow) один в один: 26.12.2026 pluginsetup подписал 000035226
	// («Накладная успешно подписана», шаги crypto-signing/operations +
	// recipient-primary-signatures в сети) тем же chromium-gost, из того же
	// профиля и с тем же --load-extension, а сервис на тех же документах вис
	// на «Готовим документ». Отличались мы ровно четырьмя флагами — здесь их нет.
	// Всё остальное (disable-background-*, enable-automation, use-mock-keychain,
	// password-store, disable-sync, disable-features=site-per-process,Translate,
	// BlinkGenPropertyTrees) comes из DefaultExecAllocatorOptions и есть в обоих.
	opts := []chromedp.ExecAllocatorOption{
		chromedp.ExecPath(cfg.ChromePath),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("password-store", "basic"),
		chromedp.Flag("window-size", "1400,1000"),
		chromedp.Flag("user-data-dir", cfg.UserDataDir),
	}

	// Контур.Плагин (native messaging + модальный выбор сертификата) в headless=new
	// не поднимается: без --load-extension и с Headless расширение не грузится,
	// хост kontur.plugin не запускается, и модалка сертификатов не появляется —
	// подписание висит до таймаута «certificate modal». Поэтому при EXT_LOAD_PATH
	// браузер идёт с X (Xvfb в образе, DISPLAY=:99) и с расширением, точь-в-точь
	// как рабочий прогон pluginsetup. details: fixdocker.md
	if cfg.ExtLoadPath != "" {
		if _, err := os.Stat(cfg.ExtLoadPath); err != nil {
			log.Printf("chrome: EXT_LOAD_PATH=%s недоступен: %v — переключаемся в headless без расширения", cfg.ExtLoadPath, err)
			opts = append(opts, chromedp.Headless)
			return opts
		}
		log.Printf("chrome: расширение Контур.Плагина грузится из %s (X: DISPLAY=%s)", cfg.ExtLoadPath, os.Getenv("DISPLAY"))
		return append(opts,
			chromedp.Flag("enable-extensions", true),
			chromedp.Flag("load-extension", cfg.ExtLoadPath),
		)
	}
	return append(opts, chromedp.Headless)
}

type Browser struct {
	cfg Config

	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
}

// CheckChromeBinary — предпроверка бинарника chromium: существует,
// исполняемый, запускается и отвечает на --version.
//
// Зачем: если запущенный процесс хрома завершается немедленно (битый путь,
// упавшая библиотека, OOM), chromedp v0.16.0 паникует «close of closed
// channel» в горутине своего аллокатора (allocate.go:233). recover() в
// MonitorAPI такую панику не перехватывает (другая горутина) — процесс
// умирает целиком, и подписание возвращалось только внешним restart
// контейнера. Предпроверка не даёт дойти до Allocate с нерабочим бинарником.
func CheckChromeBinary(path string) error {
	if path == "" {
		return fmt.Errorf("CHROME_PATH пустой")
	}
	fi, err := os.Stat(path)
	switch {
	case err != nil:
		return fmt.Errorf("chromium по CHROME_PATH=%s не найден: %w", path, err)
	case fi.IsDir():
		return fmt.Errorf("CHROME_PATH=%s — каталог, а не бинарь", path)
	case fi.Mode().Perm()&0111 == 0:
		return fmt.Errorf("CHROME_PATH=%s не исполняемый (права %v)", path, fi.Mode().Perm())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return fmt.Errorf("chromium %s не отвечает на --version: %w", path, err)
	}
	log.Printf("Browser: chromium готов: %s", strings.TrimSpace(string(out)))
	return nil
}

func NewBrowser(cfg Config) *Browser {
	b := &Browser{cfg: cfg}
	// Пред-подъём хрома. Ошибка уже залогирована в allocate(); NewSession
	// повторит попытку позже — мониторинг переждёт её по backoff.
	b.allocate()
	return b
}

// allocate поднимает chromium, если текущего аллокатора нет или он мёртв
// (контекст отменён после смерти процесса). Возвращает true, если есть
// живой контекст для новой сессии.
func (b *Browser) allocate() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.ctx != nil && b.ctx.Err() == nil {
		return true // живой аллокатор переиспользуем
	}
	if b.cancel != nil {
		b.cancel() // добиваем старый (уже мёртвый) контекст
		b.ctx, b.cancel = nil, nil
	}

	if err := CheckChromeBinary(b.cfg.ChromePath); err != nil {
		log.Printf("Browser: предпроверка chromium не прошла: %v", err)
		return false
	}

	// После смерти/убийства процесса хрома в профиле остаётся SingletonLock —
	// новая инстанция на нём не поднимется.
	cleanStaleLock(b.cfg.UserDataDir)
	// Манифест нативного хоста Контур.Плагина нужен в профиле, иначе страница
	// получает «Specified native messaging host not found».
	ensureNMHManifest(b.cfg.UserDataDir)

	filteredLogger := func(format string, v ...any) {
		if strings.Contains(format, "unhandled node event") {
			return // Игнорируем unhandled node event
		}
		log.Printf(format, v...)
	}

	opts := buildChromeOpts(b.cfg)
	allocCtx, _ := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancel := chromedp.NewContext(allocCtx, chromedp.WithErrorf(filteredLogger))

	// Форсируем аллокацию браузера на этом контексте, чтобы browserOpts
	// (включая WithErrorf) были переданы в Allocate. Без этого первый Run
	// на дочернем контексте (NewSession) аллоцирует браузер без опций.
	if err := chromedp.Run(ctx, chromedp.Navigate("about:blank")); err != nil {
		cancel()
		log.Printf("Browser: chromium не поднялся: %v", err)
		return false
	}

	b.ctx, b.cancel = ctx, cancel
	log.Println("Browser: chromium поднят")
	return true
}

// NewSession возвращает сессию поверх живого аллокатора. Если chromium умер
// (или не поднимается), вместо сессии на мёртвом контексте отдаётся сессия
// с уже отменённым контекстом: любой Run на ней мгновенно вернёт ошибку,
// и MonitorAPI повторит попытку после backoff, по пути переподнимая хром.
func (b *Browser) NewSession() *Session {
	if !b.allocate() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return &Session{ctx: ctx, cancel: cancel}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	ctx, cancel := chromedp.NewContext(b.ctx)
	return &Session{ctx: ctx, cancel: cancel}
}

// NewSignTab поднимает отдельную вкладку того же браузера (тот же профиль, те же
// куки, логин есть). Эталонному пути подписи (SCRP/pluginflow.go) нужна именно
// она: на вкладке монитора список «На подпись» рендерится пустым — замер
// 27.12.2026: href …/carrier/sign/waybill, [data-tid="WaybillNumber"] = 0, при
// 9 строках в свежей вкладке того же профиля; на вкладку монитора навешаны
// сетевые оверрайды сессии (cache disabled, blocked URLs, fetch interception).
func (b *Browser) NewSignTab() (context.Context, context.CancelFunc, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx == nil {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx, cancel, fmt.Errorf("chromedp: браузер не поднят")
	}
	ctx, cancel := chromedp.NewContext(b.ctx)
	return ctx, cancel, nil
}

func (b *Browser) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancel != nil {
		b.cancel()
		b.ctx, b.cancel = nil, nil
	}
}
