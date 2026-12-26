package SCRP

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

type MonitorCmd struct {
	Interval time.Duration // <=0 = не менять
	AutoSign *bool         // nil = не менять
}

var skipNumbers = map[string]bool{

	"000011651": true,
	//"000011650": true,
	"000011647": true,
	"000011646": true,

	//"000010269": true,
	"000000420": true, //<--- dont remove//

	// подписана 26.12.2026 (ООО «ИНК-СЕРВИС», уведомление Контюра «Документ создан»);
	// в списке «На подпись» осталась — видимо ждёт следующей подписи, поэтому без
	// явного исключения сервис переподписывает её после каждого рестарта.
	"0000256294": true,

	// 000035227: погрузка подписана 26.12, далее этап разгрузки
	// (carrier-sign-delivery) — форма выгрузки нашим флоу не проходится,
	// сервис висит на ней циклом попыток.
	"000035227": true,

	// 000035224: висит на серверном «Готовим документ» без единого запроса к
	// серверу и без вызова плагина (попытка 26.12 22:47), тогда как 000035223
	// тем же кодом подписана за 22–32 с. Возвращена в игнор на время контроля
	// со свежим 000035226.
	"000035224": true,

	// тестовые ТРН от 26.12.2026 (ООО "Автотест ГО" → ООО "Автотест ГП")
	// 000035226 выведена из игнора — контрольная подпись свежего документа.
	"000035220": true,
	"000035221": true,
	"000035222": true,
	"000035225": true,
}

func Monitor(browser *Browser, cfg Config, tel *TelegramClient, cmdCh <-chan MonitorCmd) {
	session := browser.NewSession()
	defer session.Close()

	ctx := session.Ctx()

	if err := initSession(ctx, cfg); err != nil {
		log.Printf("Monitor: init session: %v", err)
		return
	}

	interval := 360 * time.Minute
	autoSign := true

	log.Println("Monitor запущен. Тикер:", interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	resetCh := make(chan struct{}, 1)
	stopAnnouncer := startAnnouncer(ctx, interval, resetCh)
	announce(resetCh)

	for {
		select {
		case cmd, ok := <-cmdCh:
			if !ok {
				log.Println("Monitor: канал управления закрыт, завершаюсь")
				return
			}
			if cmd.Interval > 0 {
				interval = cmd.Interval
				ticker.Reset(interval)
				stopAnnouncer()
				stopAnnouncer = startAnnouncer(ctx, interval, resetCh)
				announce(resetCh)
			}
			if cmd.AutoSign != nil {
				autoSign = *cmd.AutoSign
			}
			log.Printf("Monitor: параметры обновлены (interval=%s, autosign=%v)", interval, autoSign)
		case <-ticker.C:
			announce(resetCh)

			notes, err := fetchNotes(ctx)
			if err != nil {
				log.Printf("Monitor: ошибка получения накладных: %v", err)
				continue
			}

			log.Printf("Monitor: накладные (%d):", len(notes))
			for _, n := range notes {
				log.Printf("  %s  от %s  %s → %s  %s", n.Number, n.Date, n.Consignor, n.Consignee, n.Carrier)
			}

			todo := signableNotes(notes)
			if len(todo) > 0 {
				if tel != nil {
					nums := make([]string, 0, len(todo))
					for _, n := range todo {
						nums = append(nums, n.Number)
					}
					tel.Sendf("ВНИМАНИЕ: накладные на подпись (%d): %v", len(todo), nums)
				}
			}

			if autoSign && len(todo) > 0 {
				if err := signAll(ctx, cfg.CertUser, todo, tel); err != nil {
					log.Printf("Monitor: SignAll ошибка: %v", err)
				} else {
					log.Println("Monitor: SignAll завершено")
					if tel != nil {
						tel.Sendf("Monitor: SignAll завершено")
					}
				}
			}
		}
	}
}

func signableNotes(notes []DeliveryNote) []DeliveryNote {
	var out []DeliveryNote
	for _, n := range notes {
		if n.Number != "" && !skipNumbers[n.Number] {
			out = append(out, n)
		}
	}
	return out
}

func SignSession(browser *Browser, cfg Config, numbers []string) error {
	session := browser.NewSession()
	defer session.Close()

	ctx := session.Ctx()

	if err := initSession(ctx, cfg); err != nil {
		return fmt.Errorf("init session: %w", err)
	}

	var notes []DeliveryNote
	for _, num := range numbers {
		notes = append(notes, DeliveryNote{Number: num})
	}

	return signAll(ctx, cfg.CertUser, notes, nil)
}

func initSession(ctx context.Context, cfg Config) error {
	// Кэш отключаем один раз на всю сессию и больше не включаем.
	chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		return network.SetCacheDisabled(true).Do(ctx)
	}))

	// Блокируем аналитику/поддержку Kontur (136s load /carrier на VPS 2026-11-27):
	// когда sentry.kontur.host / tp.kontur.ru недоступны (маршрут до 46.17.203.0/24),
	// их запросы висят ~135с до TCP-таймаута Chrome и не дают window.load
	// на /carrier уложиться в бюджет Navigate (timeoutSec+90 = 120с).
	// Blocked-запрос отваливается мгновенно и load не задерживает.
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		if err := network.Enable().Do(ctx); err != nil {
			return err
		}
		// Block:true обязателен: без него Chrome 152 матчит паттерн, но не блокирует.
		// URLPattern — абсолютный синтаксис (https://urlpattern.spec.whatwg.org/).
		return network.SetBlockedURLs().WithURLPatterns([]*network.BlockPattern{
			{URLPattern: "*://sentry.kontur.host/*", Block: true},
			{URLPattern: "*://tp.kontur.ru/*", Block: true},
			// ntf.kontur.ru в этом списке быть НЕ должно (в отличие от sentry/tp):
			// из перехвата страницы 26.12.2026 видно `Error: in scenario web fail to
			// get data Failed to fetch (ntf.kontur.ru)` — крипто-виджет PlatformCrypto
			// не получает с него данные подготовки, модалка намертво висит на
			// «Готовим документ», а к kontur.plugin.host запрос не уходит вовсе.
			// Список ниже полностью заменяет предыдущий, поэтому паттерн просто убран.
		}).Do(ctx)
	})); err != nil {
		log.Printf("initSession: SetBlockedURLs: %v", err)
	}

	if err := NavigateToLogin(ctx); err != nil {
		return fmt.Errorf("navigate: %w", err)
	}
	//takeScreenshot(ctx, "start_init_cert")

	DismissCookieBanner(ctx)

	if ElementExists(ctx, "Сертификат") {
		log.Println("initSession: found Сертификат, логинюсь")
		if err := Login(ctx, cfg.CertUser); err != nil {
			return fmt.Errorf("login: %w", err)
		}
		log.Println("initSession: login OK")
	} else {
		log.Println("initSession: already logged in")
	}

	if err := NavigateToCarrier(ctx); err != nil {
		return fmt.Errorf("carrier: %w", err)
	}
	log.Println("initSession: carrier OK")
	return nil
}

func signAll(ctx context.Context, certUser string, notes []DeliveryNote, tel *TelegramClient) error {
	var firstErr error
	for _, n := range notes {
		if skipNumbers[n.Number] {
			log.Printf(">>> signAll: пропускаю %s (тестовая)", n.Number)
			continue
		}

		nl := NewNoteLogger(n)
		setActiveLogger(nl)
		nl.Logf(">>> signAll: начинаю подписание %s", n.Number)

		signed := false
		for attempt := 1; attempt <= 3; attempt++ {
			nl.Logf(">>> signAll: подписываю %s (попытка %d)...", n.Number, attempt)
			if tel != nil {
				tel.Sendf(">>> signAll: подписываю %s (попытка %d)...", n.Number, attempt)
			}

			// Жёсткий таймаут на всю попытку подписания — если
			// DevTools-сессия зависнет (нативный диалог криптоплагина),
			// цикл подписания не встанет навсегда. 2026-12-26: Контур держит
			// модалку «Готовим документ» больше трёх минут, и прежний лимит в 3 минуты
			// обрывал реальное подписание на середине.
			signCtx, signCancel := context.WithTimeout(ctx, 12*time.Minute)
			err := SignDeliveryNote(signCtx, n.Number, certUser)
			signCancel()
			if err != nil {
				nl.Logf(">>> Ошибка подписания %s: %v", n.Number, err)
				if firstErr == nil {
					firstErr = err
				}
				closePopups(ctx)
				reloadNoCache(ctx)
				waitForTableRows(ctx)
				continue
			}
			nl.Logf(">>> Накладная %s подписана, жду обновления страницы...", n.Number)
			if tel != nil {
				tel.Sendf(">>> Накладная %s подписана, жду обновления страницы...", n.Number)
			}
			closePopups(ctx)
			// Серверный список обновляется с лагом — опрашиваем до 4 раз
			// (по ~8с каждый), прежде чем решить что накладная ещё в списке.
			signed = true
			for check := 0; check < 4; check++ {
				reloadNoCache(ctx)
				waitForTableRows(ctx)
				refreshed, err := fetchNotes(ctx)
				if err != nil {
					nl.Logf(">>> Ошибка обновления списка: %v", err)
					signed = false
					break
				}
				still := false
				for _, r := range refreshed {
					if r.Number == n.Number {
						still = true
						break
					}
				}
				if !still {
					signed = true
					break
				}
				nl.Logf(">>> Накладная %s ещё в списке (проверка %d/4), жду...", n.Number, check+1)
				chromedp.Run(ctx, chromedp.Sleep(10*time.Second))
				signed = false
			}
			if signed {
				break
			}
			// См. signAllAPI: остаток в списке после успешного UI — это ожидание чужой
			// подписи, а не провал; повторно расписывать накладную нельзя.
			nl.Logf(">>> Накладная %s осталась в списке — видимо ждёт чужой подписи, повторно не подписываем", n.Number)
			signed = true
			break
		}
		if !signed {
			nl.SetStatus("failed", "не подписана после 3 попыток")
			nl.Logf(">>> Накладная %s не подписана после 3 попыток", n.Number)
		} else {
			nl.SetStatus("signed", "")
			firstErr = nil
		}
		nl.Logf(">>> signAll: закончена обработка %s", n.Number)
		nl.Close()
		setActiveLogger(nil)
	}
	return firstErr
}

func closePopups(ctx context.Context) {
	for i := 0; i < 3; i++ {
		chromedp.Run(ctx, chromedp.KeyEvent("\x1b"))
		chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
	}
	chromedp.Run(ctx, chromedp.Sleep(1*time.Second))
}

func reloadNoCache(ctx context.Context) {
	// Кэш уже отключён навсегда в initSession и chrome flags,
	// здесь просто перезагружаем страницу — кэш не включаем обратно.
	chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		return network.SetCacheDisabled(true).Do(ctx)
	}))
	chromedp.Run(ctx, chromedp.Reload())
	chromedp.Run(ctx, chromedp.Sleep(3*time.Second))
}

func startAnnouncer(ctx context.Context, interval time.Duration, resetCh chan struct{}) (stop func()) {
	stopCh := make(chan struct{})
	var once sync.Once
	stop = func() {
		once.Do(func() { close(stopCh) })
	}
	go countdownAnnouncer(ctx, interval, resetCh, stopCh)
	return stop
}

// announce неблокирующе сбрасывает счётчик обратного отсчёта. Неблокирующий
// send обязателен: при интервале < 1 мин announcer считает в секундах и может
// не успевать читать канал, а блокирующий send навсегда застопорил бы монитор.
func announce(resetCh chan struct{}) {
	select {
	case resetCh <- struct{}{}:
	default:
	}
}

func countdownAnnouncer(ctx context.Context, interval time.Duration, resetCh chan struct{}, stopCh chan struct{}) {
	if interval >= time.Minute {
		minutes := int(interval.Minutes())
		for {
			for m := minutes; m > 0; m-- {
				select {
				case <-ctx.Done():
					return
				case <-stopCh:
					return
				case <-resetCh:
					log.Println("⏳ Обратный отсчёт перезапущен")
					m = minutes + 1
				case <-time.After(time.Minute):
					log.Printf("⏳ До следующего обновления: %d мин", m-1)
				}
			}
		}
	}

	seconds := int(interval.Seconds())
	for {
		for s := seconds; s > 0; s-- {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-resetCh:
				log.Println("⏳ Обратный отсчёт перезапущен")
				s = seconds + 1
			case <-time.After(time.Second):
				log.Printf("⏳ До следующего обновления: %d сек", s-1)
			}
		}
	}
}

func fetchNotes(ctx context.Context) ([]DeliveryNote, error) {
	notes, err := ParseDeliveryNotes(ctx)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	var filtered []DeliveryNote
	for _, n := range notes {
		if n.Number != "" {
			filtered = append(filtered, n)
		}
	}
	return filtered, nil
}
