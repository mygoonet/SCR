package SCRP

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	neturl "net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/chromedp"
)

type apiDriver struct {
	Phone      string `json:"phone"`
	FirstName  string `json:"firstName"`
	LastName   string `json:"lastName"`
	MiddleName string `json:"middleName"`
}

// apiPossibleAction — элемент possibleActions накладной.
type apiPossibleAction struct {
	Name        string `json:"name"`
	IsAvailable bool   `json:"isAvailable"`
}

// apiPerson — подписант (sender/recipient) в метаданных.
type apiPerson struct {
	ActionDate         string `json:"actionDate"`
	IsRejected         bool   `json:"isRejected"`
	IsInvalidSignature bool   `json:"isInvalidSignature"`
	Position           string `json:"position"`
	FirstName          string `json:"firstName"`
	LastName           string `json:"lastName"`
	MiddleName         string `json:"middleName"`
}

// apiPlannedWeight — планируемый вес позиции груза.
type apiPlannedWeight struct {
	GrossWeight float64 `json:"grossWeight"`
}

// apiCargoItem — позиция груза в cargoInfo.
type apiCargoItem struct {
	Name                string            `json:"name"`
	CodeTnved           string            `json:"codeTnved"`
	Condition           string            `json:"condition"`
	PackageMethod       string            `json:"packageMethod"`
	ContainerType       string            `json:"containerType"`
	CargoSpaceQuantity  int               `json:"cargoSpaceQuantity"`
	Marks               []string          `json:"marks"`
	DangerousItems      []json.RawMessage `json:"dangerousItems"`
	TransportContainers []json.RawMessage `json:"transportContainers"`
	PlannedWeight       apiPlannedWeight  `json:"plannedWeight"`
}

// apiCargoInfo — блок cargoInfo в метаданных.
type apiCargoInfo struct {
	Items []apiCargoItem `json:"items"`
}

// apiPowerOfAttorney — доверенность получателя (recipientTitleInfo).
type apiPowerOfAttorney struct {
	StatusVerification struct {
		StatusType string `json:"statusType"`
	} `json:"statusVerification"`
}

// apiRecipientTitleInfo — recipientTitleInfo в метаданных.
type apiRecipientTitleInfo struct {
	PowerOfAttorney apiPowerOfAttorney `json:"powerOfAttorney"`
}

// apiReceptionMetadata — метаданные приёмки/сдачи (receptionMetadata,
// deliveryMetadata и элементы *RevisionsMetadata имеют одинаковую форму).
type apiReceptionMetadata struct {
	ID                       string                `json:"id"`
	TitleVersion             string                `json:"titleVersion"`
	ActualCargoCondition     string                `json:"actualCargoCondition"`
	PlannedShippingDate      string                `json:"plannedShippingDate"`
	ActionStartedAt          string                `json:"actionStartedAt"`
	ActionFinishedAt         string                `json:"actionFinishedAt"`
	ActionStartedAtUtcOffset string                `json:"actionStartedAtUtcOffset"`
	NumberOfCargoSpaces      string                `json:"numberOfCargoSpaces"`
	MassBrutto               string                `json:"massBrutto"`
	MassBruttoUnits          string                `json:"massBruttoUnits"`
	Sender                   apiPerson             `json:"sender"`
	Recipient                apiPerson             `json:"recipient"`
	TruckInfo                string                `json:"truckInfo"`
	ControllerResolutions    []json.RawMessage     `json:"controllerResolutions"`
	CargoInfo                apiCargoInfo          `json:"cargoInfo"`
	SenderTitleInfo          json.RawMessage       `json:"senderTitleInfo"`
	RecipientTitleInfo       apiRecipientTitleInfo `json:"recipientTitleInfo"`
	HasConsigneeNotes        bool                  `json:"hasConsigneeNotes"`
	DeliveryType             string                `json:"deliveryType"`
}

// apiAttachmentDocuments — вложения накладной.
type apiAttachmentDocuments struct {
	Attachments []json.RawMessage `json:"attachments"`
}

type apiTransportation struct {
	ID            string `json:"id"`
	WaybillNumber string `json:"waybillNumber"`
	WaybillDate   string `json:"waybillDate"`
	OrderNumber   string `json:"orderNumber"`
	OrderDate     string `json:"orderDate"`
	CargoName     string `json:"cargoName"`

	ConsignorName    string `json:"consignorName"`
	ConsignorAddress string `json:"consignorAddress"`
	ReceptionAddress string `json:"receptionAddress"`

	ConsigneeName    string `json:"consigneeName"`
	ConsigneeAddress string `json:"consigneeAddress"`
	DeliveryAddress  string `json:"deliveryAddress"`

	CarrierName    string `json:"carrierName"`
	CarrierAddress string `json:"carrierAddress"`

	CurrentDriver apiDriver `json:"currentDriver"`
	TruckInfo     string    `json:"truckInfo"`

	ReceptionMetadata          *apiReceptionMetadata  `json:"receptionMetadata"`
	DeliveryMetadata           *apiReceptionMetadata  `json:"deliveryMetadata"`
	ReceptionRevisionsMetadata []apiReceptionMetadata `json:"receptionRevisionsMetadata"`
	DeliveryRevisionsMetadata  []apiReceptionMetadata `json:"deliveryRevisionsMetadata"`
	RelayMetadata              []json.RawMessage      `json:"relayMetadata"`
	ReaddressMetadata          []json.RawMessage      `json:"readdressMetadata"`

	IsObservable         bool   `json:"isObservable"`
	IsTestTransportation bool   `json:"isTestTransportation"`
	Status               string `json:"status"`
	StatusText           string `json:"statusText"`
	CreatedAt            string `json:"createdAt"`
	ModifiedAt           string `json:"modifiedAt"`

	PossibleActions []apiPossibleAction `json:"possibleActions"`

	IsDraftForOtherOrg          bool `json:"isDraftForOtherOrg"`
	IsReceptionRevisionUnsigned bool `json:"isReceptionRevisionUnsigned"`
	IsDeliveryRevisionUnsigned  bool `json:"isDeliveryRevisionUnsigned"`
	IsDeliveredPartially        bool `json:"isDeliveredPartially"`
	IsDeliveryRejected          bool `json:"isDeliveryRejected"`

	AttachmentDocuments     apiAttachmentDocuments `json:"attachmentDocuments"`
	ConsigneeAdditionalInfo []json.RawMessage      `json:"consigneeAdditionalInfo"`
	ConsignorAdditionalInfo []json.RawMessage      `json:"consignorAdditionalInfo"`
	FormatVersion           string                 `json:"formatVersion"`
}

type apiTransportations struct {
	Items          []apiTransportation `json:"items"`
	HasMoreResults bool                `json:"hasMoreResults"`
	TotalCount     int                 `json:"totalCount"`
	CurrentPage    int                 `json:"currentPage"`
	TotalPages     int                 `json:"totalPages"`
}

// captureState — состояние fetch-перехвата, приватное для одной сессии.
// pending хранит перехваченные (паузнутые в response-stage) запросы к
// /transportations: RequestID -> URL запроса.
// pausedAt хранит время паузы каждого перехваченного запроса — чтобы из
// карты можно было выбрать самый свежий, а не случайный.
type captureState struct {
	mu       sync.Mutex
	pending  map[fetch.RequestID]string
	pausedAt map[fetch.RequestID]time.Time
}

func newCaptureState() *captureState {
	return &captureState{
		pending:  map[fetch.RequestID]string{},
		pausedAt: map[fetch.RequestID]time.Time{},
	}
}

func (cs *captureState) add(id fetch.RequestID, url string) {
	cs.mu.Lock()
	cs.pending[id] = url
	cs.pausedAt[id] = time.Now()
	cs.mu.Unlock()
}

// newestListRequest ищет самый свежий паузнутый запрос /transportations.
func (cs *captureState) newestListRequest() (fetch.RequestID, bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	var (
		listID fetch.RequestID
		newest time.Time
		found  bool
	)
	for id, url := range cs.pending {
		u, err := neturl.Parse(url)
		if err != nil || !strings.HasSuffix(u.Path, "/transportations") {
			continue
		}
		if !found || cs.pausedAt[id].After(newest) {
			listID, newest, found = id, cs.pausedAt[id], true
		}
	}
	return listID, found
}

// drainAll вынимает и очищает все id, которые нужно отпустить.
func (cs *captureState) drainAll() []fetch.RequestID {
	cs.mu.Lock()
	ids := make([]fetch.RequestID, 0, len(cs.pending))
	for id := range cs.pending {
		ids = append(ids, id)
	}
	cs.pending = map[fetch.RequestID]string{}
	cs.pausedAt = map[fetch.RequestID]time.Time{}
	cs.mu.Unlock()
	return ids
}

// snapshotURLs — для логов при таймауте.
func (cs *captureState) snapshotURLs() []string {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	urls := make([]string, 0, len(cs.pending))
	for _, u := range cs.pending {
		urls = append(urls, u)
	}
	return urls
}

// lastFetchMu/lastFetchTime/lastNotes — состояние последнего успешного тикера для веб-интерфейса
var (
	lastFetchMu    sync.Mutex
	lastFetchTime  time.Time
	lastNotes      []DeliveryNote
	lastFetchError string
	// signingFailures — критические ошибки подписания: number → сообщение.
	// Тикер чистит запись, когда накладная уходит из списка (подписана).
	signingFailures = map[string]string{}
)

// startTransportationsCapture включает fetch-домен и перехватывает в
// response-stage запросы, чей URL заканчивается на /transportations.
// Запрос удерживается в паузе до обработки в основном потоке
// (fetch.GetResponseBody + fetch.ContinueResponse) — это самый надёжный
// способ получить тело ответа SPA вместе со свежими токенами.
// Возвращает captureState, привязанный к этой сессии/ctx: весь последующий
// код (FetchNotesAPI/continuePaused) для этой сессии должен использовать
// именно его, а не какое-либо общее состояние.
// enableCapturePattern включает перехват ответов */transportations* (общий код
// для startTransportationsCapture и для возвращения перехвата после подписи).
func enableCapturePattern(c context.Context) error {
	return fetch.Enable().
		WithPatterns([]*fetch.RequestPattern{{
			URLPattern:   "*transportations*",
			RequestStage: fetch.RequestStageResponse,
		}}).Do(c)
}

// pauseTransportationsCapture снимает CDP-перехват запросов и возвращает функцию,
// которая его включает обратно. Нужно на время подписания: паттерн
// "*transportations*" ставит подходящие запросы на паузу на стадии Response, а
// шаги Контюра после «Сохранить» идут именно по этим путям. В эталонном ручном
// прогоне (cmd/pluginsetup, перехвата нет) GET /api/crypto-signing/operations/...
// и POST /documents/recipient-primary-signatures уходят, в сервисе — нет
// (26.12.2026, 000035226 «Накладная успешно подписана» только вручную).
func pauseTransportationsCapture(ctx context.Context) func() {
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		return fetch.Disable().Do(c)
	})); err != nil {
		log.Printf("перехват: снять не удалось: %v", err)
		return func() {}
	}
	return func() {
		if err := chromedp.Run(ctx, chromedp.ActionFunc(enableCapturePattern)); err != nil {
			log.Printf("перехват: включить обратно не удалось: %v", err)
		}
	}
}

func startTransportationsCapture(ctx context.Context) *captureState {
	cs := newCaptureState()

	if err := chromedp.Run(ctx, chromedp.ActionFunc(enableCapturePattern)); err != nil {
		log.Printf("startTransportationsCapture: fetch.Enable: %v", err)
	}

	chromedp.ListenTarget(ctx, func(ev interface{}) {
		e, ok := ev.(*fetch.EventRequestPaused)
		if !ok {
			return
		}
		url := ""
		if e.Request != nil {
			url = e.Request.URL
		}
		// negotiate и прочие /transportations/* кроме точного /transportations - сразу пропускаем,
		// иначе пауза negotiate блокирует SPA и список никогда не придет (дедлок 30s).
		if u, err := neturl.Parse(url); err == nil {
			if strings.Contains(u.Path, "/negotiate") || !strings.HasSuffix(u.Path, "/transportations") {
				// не держим в паузе - отпускаем немедленно (в фоне, не блокируем ListenTarget)
				reqID := e.RequestID
				go func(parent context.Context) {
					bg, cancel := context.WithTimeout(parent, 5*time.Second)
					defer cancel()
					if err := chromedp.Run(bg, chromedp.ActionFunc(func(c context.Context) error {
						return fetch.ContinueResponse(reqID).Do(c)
					})); err != nil {
						log.Printf("fetch-intercept: continue negotiate/etc failed: %v", err)
					}
				}(ctx)
				return
			}
		}
		log.Printf("fetch-intercept: %s", url)

		cs.add(e.RequestID, url)
	})

	return cs
}

// reloadNotesAPI перезагружает страницу, заставляя SPA сделать свежий
// запрос /transportations (актуальные токены), и даёт 5с на старт.
// Если текущая страница - waybill (/sign/waybill), Reload бесполезен (лог 10:11:42 location=.../waybill
// -> pending только negotiate) - делаем быстрый возврат на список без waitForTableRows
// (waitForTableRows под паузой fetch дедлочит 30с).
// SetCacheDisabled уже был сделан в initSession (SCRP/scraper.go:143) навсегда - здесь не нужен.
func reloadNotesAPI(ctx context.Context, cs *captureState) error {
	start := time.Now()
	var loc string
	if err := chromedp.Run(ctx, chromedp.Location(&loc)); err != nil {
		log.Printf("reloadNotesAPI: Location error: %v (ctx.Err=%v)", err, ctx.Err())
		return fmt.Errorf("location: %w", err)
	}
	log.Printf("reloadNotesAPI: start loc=%s ctx.Err=%v", loc, ctx.Err())
	if strings.Contains(loc, "/sign/") || strings.Contains(loc, "/waybill") {
		log.Printf("reloadNotesAPI: на waybill %s -> быстрый возврат на список", loc)
		// Продолжаем все паузы чтобы разблокировать SPA перед навигацией
		continuePaused(ctx, cs)
		// Esc закрывает SidePage, если не помогло - прямой Navigate на /carrier
		chromedp.Run(ctx, chromedp.KeyEvent("\x1b"))
		chromedp.Run(ctx, chromedp.Sleep(800*time.Millisecond))
		if ctx.Err() != nil {
			log.Printf("reloadNotesAPI: ctx canceled after Esc, duration=%v", time.Since(start))
			return ctx.Err()
		}
		chromedp.Run(ctx, chromedp.Location(&loc))
		if strings.Contains(loc, "/sign") || strings.Contains(loc, "/waybill") {
			// Вырезаем хвост до /carrier - https://logist.kontur.ru/<box>/carrier
			if idx := strings.Index(loc, "/carrier"); idx != -1 {
				listURL := loc[:idx+len("/carrier")]
				log.Printf("reloadNotesAPI: прямой Navigate %s", listURL)
				if navErr := chromedp.Run(ctx, chromedp.Navigate(listURL)); navErr != nil {
					log.Printf("reloadNotesAPI: Navigate error: %v (ctx.Err=%v)", navErr, ctx.Err())
				}
			} else {
				if navErr := chromedp.Run(ctx, chromedp.NavigateBack()); navErr != nil {
					log.Printf("reloadNotesAPI: NavigateBack error: %v (ctx.Err=%v)", navErr, ctx.Err())
				}
			}
		}
		// Увеличен пауза 4s->7s: SPA медленная, 4s недостаточно, хром остается в рендере
		// и следующий SetCacheDisabled (если будет) виснет 60s.
		chromedp.Run(ctx, chromedp.Sleep(7*time.Second))
		log.Printf("reloadNotesAPI: waybill путь завершен, duration=%v", time.Since(start))
		return nil
	}
	// Обычный путь: Reload. SetCacheDisabled уже был в initSession (навсегда).
	// Перед Reload проверяем ctx - если уже deadline, нет смысла делать Reload.
	if ctx.Err() != nil {
		log.Printf("reloadNotesAPI: ctx canceled before Reload, duration=%v", time.Since(start))
		return ctx.Err()
	}
	if err := chromedp.Run(ctx, chromedp.Reload()); err != nil {
		return fmt.Errorf("reload: %w (ctx.Err=%v, duration=%v)", err, ctx.Err(), time.Since(start))
	}
	if err := chromedp.Run(ctx, chromedp.Sleep(5*time.Second)); err != nil {
		return fmt.Errorf("sleep after reload: %w", err)
	}
	log.Printf("reloadNotesAPI: обычный путь завершен, duration=%v", time.Since(start))
	return nil
}

// FetchNotesAPI получает список накладных, перехватив ответ SPA.
// timeoutSec — сколько секунд ждём появления/тела ответа.
// Общий таймаут = timeoutSec + 90с на каждую попытку (запас на reload+навигацию waybill+GetResponseBody).
// Запас увеличен с 30с до 90с: SPA Контур.Логистики медленный, при 60с бюджете раз в 3-4 дня
// возникал "context cancelled: context deadline exceeded" (медленный SPA, а не мёртвый браузер).
// Ретрай на свежем контексте иначе вторая попытка ловит deadline exceeded как в 10:11:52 и 11:19:37.
func FetchNotesAPI(ctx context.Context, cs *captureState, timeoutSec int) ([]DeliveryNote, error) {
	withTimeout := func(parent context.Context) (context.Context, context.CancelFunc) {
		return context.WithTimeout(parent, time.Duration(timeoutSec+90)*time.Second)
	}

	outerCtx, outerCancel := withTimeout(ctx)
	notes, err := fetchNotesAPICtx(outerCtx, cs, timeoutSec)
	outerCancel()
	if err != nil {
		errStr := err.Error()
		if strings.Contains(errStr, "Invalid InterceptionId") {
			log.Printf("FetchNotesAPI: протухший перехват, повторяю (ретрай на свежем контексте)...")
			continuePaused(ctx, cs)
			// пауза 2s: хром/SPA должны успокоиться после неудачной попытки
			chromedp.Run(ctx, chromedp.Sleep(2*time.Second))
			retryCtx, retryCancel := withTimeout(ctx)
			defer retryCancel()
			notes, err = fetchNotesAPICtx(retryCtx, cs, timeoutSec)
		} else if strings.Contains(errStr, "не перехвачен запрос") || strings.Contains(errStr, "reload") {
			log.Printf("FetchNotesAPI: таймаут/Reload ошибка, повторяю (ретрай на свежем контексте)...")
			continuePaused(ctx, cs)
			// увеличенная пауза 3s: хром мог зависнуть на SetCacheDisabled/Reload
			chromedp.Run(ctx, chromedp.Sleep(3*time.Second))
			retryCtx, retryCancel := withTimeout(ctx)
			defer retryCancel()
			notes, err = fetchNotesAPICtx(retryCtx, cs, timeoutSec)
		} else if ctx.Err() != nil {
			log.Printf("FetchNotesAPI: общий таймаут (browser завис?): %v", err)
		} else if outerCtx.Err() != nil {
			log.Printf("FetchNotesAPI: таймаут попытки: %v", err)
		}
	}
	return notes, err
}

func fetchNotesAPICtx(ctx context.Context, cs *captureState, timeoutSec int) ([]DeliveryNote, error) {
	// Отпускаем зависшие паузы и очищаем stale-кандидатов перед перезагрузкой:
	// навигация отменяет висевшие паузные запросы (их InterceptionId становится
	// невалидным), и они не должны оставаться кандидатами на выборку.
	continuePaused(ctx, cs)

	if err := reloadNotesAPI(ctx, cs); err != nil {
		return nil, fmt.Errorf("reload: %w", err)
	}

	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)

	// Ждём появления паузнутого запроса списка.
	var listID fetch.RequestID
	for listID == "" && time.Now().Before(deadline) {
		if ctx.Err() != nil {
			continuePaused(ctx, cs)
			return nil, fmt.Errorf("context cancelled: %w", ctx.Err())
		}
		// Из карты берём самый свежий запрос: старые могли быть
		// отменены навигацией (Invalid InterceptionId).
		if id, ok := cs.newestListRequest(); ok {
			listID = id
		}
		if listID == "" {
			if err := chromedp.Run(ctx, chromedp.Sleep(400*time.Millisecond)); err != nil {
				if ctx.Err() != nil {
					continuePaused(ctx, cs)
					return nil, fmt.Errorf("context cancelled during wait: %w", ctx.Err())
				}
				log.Printf("FetchNotesAPI: sleep error: %v", err)
				// Защита от быстрого спина при потере CDP-коннекта:
				// chromedp.Sleep упал, но ctx жив — ждём обычным time.Sleep.
				time.Sleep(400 * time.Millisecond)
			}
		}
	}
	if listID == "" {
		urls := cs.snapshotURLs()

		var loc string
		chromedp.Run(ctx, chromedp.Location(&loc))

		log.Printf("FetchNotesAPI: таймаут %ds, pending=%d, urls=%v, location=%s",
			timeoutSec, len(urls), urls, loc)

		continuePaused(ctx, cs)
		return nil, fmt.Errorf("не перехвачен запрос /transportations за %ds (pending=%d, loc=%s)",
			timeoutSec, len(urls), loc)
	}

	// Читаем тело (запрос ещё в паузе — тело гарантированно доступно).
	var raw []byte
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		b, err := fetch.GetResponseBody(listID).Do(c)
		if err != nil {
			return err
		}
		raw = b
		return nil
	})); err != nil {
		continuePaused(ctx, cs)
		return nil, fmt.Errorf("get response body: %w", err)
	}

	// Отпускаем все паузнутые (и сам список, и прочие совпадения).
	continuePaused(ctx, cs)

	var resp apiTransportations
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	log.Printf("FetchNotesAPI: totalCount=%d, items=%d", resp.TotalCount, len(resp.Items))

	notes := make([]DeliveryNote, 0, len(resp.Items))
	for _, it := range resp.Items {
		// API Контюра отдаёт waybillNumber с «хвостовыми» пробелами
		// («000035227   »); без обрезки строка не совпадает ни с skipNumbers,
		// ни с текстом в таблице, и openRowMenu возвращает «not found».
		number := strings.TrimSpace(it.WaybillNumber)
		if number == "" {
			continue
		}
		n := DeliveryNote{
			Number:           number,
			Date:             it.WaybillDate,
			Consignor:        it.ConsignorName,
			ConsignorAddress: it.ConsignorAddress,
			Consignee:        it.ConsigneeName,
			ConsigneeAddress: it.ConsigneeAddress,
			ReceptionAddress: it.ReceptionAddress,
			DeliveryAddress:  it.DeliveryAddress,
			Carrier:          it.CarrierName,
			Driver:           driverFullName(it.CurrentDriver),
			DriverPhone:      it.CurrentDriver.Phone,
			Truck:            it.TruckInfo,
			CreatedAt:        formatCreatedAt(it.CreatedAt),
			Status:           it.Status,
			StatusText:       it.StatusText,
		}
		for _, pa := range it.PossibleActions {
			if pa.IsAvailable {
				n.Actions = append(n.Actions, pa.Name)
			}
		}
		if it.ReceptionMetadata != nil {
			p := it.ReceptionMetadata.Recipient
			n.ReceptionOK = p.ActionDate != "" && !p.IsInvalidSignature && !p.IsRejected
		}
		if it.DeliveryMetadata != nil {
			p := it.DeliveryMetadata.Sender
			n.DeliveryOK = p.ActionDate != "" && !p.IsInvalidSignature && !p.IsRejected
		}
		notes = append(notes, n)
	}
	return notes, nil
}

// continuePaused отпускает все перехваченные запросы, чтобы страница не висела.
// Если ctx уже мёртв (timeout/cancel) — CDP-команды на нём не пройдут и паузы
// останутся висеть; в этом случае используем свежий фоновый контекст с 5s таймаутом.
func continuePaused(ctx context.Context, cs *captureState) {
	if ctx.Err() != nil {
		bg, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ctx = bg
	}
	ids := cs.drainAll()

	for _, id := range ids {
		chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
			err := fetch.ContinueResponse(id).Do(c)
			if err != nil && strings.Contains(err.Error(), "Invalid InterceptionId") {
				// Запрос уже отменён навигацией — не страшно, остальные продолжаем.
				return nil
			}
			return err
		}))
	}
}

// formatCreatedAt переводит createdAt из API в формат timeLayout ("2006-01-02 15:04:05").
// Поддерживает RFC3339 (UTC, конвертируется в локальное время) и человекочитаемый
// формат "24 августа 16:09 (UTC +08:00)" (год — текущий). При ошибке парсинга
// возвращает исходную строку.
func formatCreatedAt(s string) string {
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.Local().Format(timeLayout)
	}
	if t, ok := parseHumanDate(s); ok {
		return t.Format(timeLayout)
	}
	return s
}

var ruMonthNames = map[string]int{
	"января": 1, "февраля": 2, "марта": 3, "апреля": 4, "мая": 5, "июня": 6,
	"июля": 7, "августа": 8, "сентября": 9, "октября": 10, "ноября": 11, "декабря": 12,
}

// parseHumanDate разбирает "24 августа 16:09 (UTC +08:00)" — время берётся как
// есть (стеночное время сервера), год подставляется текущий.
func parseHumanDate(s string) (time.Time, bool) {
	fields := strings.Fields(s)
	if len(fields) < 3 {
		return time.Time{}, false
	}
	day, err := strconv.Atoi(fields[0])
	if err != nil || day < 1 || day > 31 {
		return time.Time{}, false
	}
	month, ok := ruMonthNames[fields[1]]
	if !ok {
		return time.Time{}, false
	}
	var h, m int
	if _, err := fmt.Sscanf(fields[2], "%d:%d", &h, &m); err != nil || h > 23 || m > 59 {
		return time.Time{}, false
	}
	now := time.Now()
	return time.Date(now.Year(), time.Month(month), day, h, m, 0, 0, time.Local), true
}

func driverFullName(d apiDriver) string {
	parts := []string{d.LastName, d.FirstName, d.MiddleName}
	name := ""
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || strings.EqualFold(p, "Водитель") {
			continue
		}
		if name != "" {
			name += " "
		}
		name += p
	}
	return name
}

// TestAPI — автономный прогон: логин + запрос списка через перехват fetch.
func TestAPI(browser *Browser, cfg Config) {
	session := browser.NewSession()
	defer session.Close()

	ctx := session.Ctx()

	if err := initSession(ctx, cfg); err != nil {
		log.Printf("TestAPI: init session: %v", err)
		return
	}

	cs := startTransportationsCapture(ctx)

	notes, err := FetchNotesAPI(ctx, cs, 20)
	if err != nil {
		log.Printf("TestAPI: fetch: %v", err)
		return
	}

	log.Printf("TestAPI: накладных %d:", len(notes))
	for _, n := range notes {
		log.Printf("  %s  от %s  создан %s  %s → %s  %s", n.Number, n.Date, n.CreatedAt, n.Consignor, n.Consignee, n.Carrier)
	}
}

// signAllAPI — подписание с проверкой исчезновения через API-перехват
// (FetchNotesAPI), а не через DOM. DOM-проверка (reloadNoCache +
// waitForTableRows + fetchNotes) здесь не работает: fetch-перехват держит
// запросы /transportations в паузе, страница не дорисовывает таблицу, и
// DOM-чтение даёт 0 строк, из-за чего цикл верификации висит.
// giveUp — накладные, которые не подписаны после 3 попыток: они скипаются
// до конца сессии (пока не уйдут из списка), чтобы не крутить цикл вечно.
// signActionOf — доступное сейчас действие подписания: carrier-sign-reception
// (погрузка) или carrier-sign-delivery (разгрузка). Пусто — подписывать нечего.
func signActionOf(n DeliveryNote) string {
	for _, a := range n.Actions {
		if a == "carrier-sign-reception" || a == "carrier-sign-delivery" {
			return a
		}
	}
	return ""
}

func stageOK(n DeliveryNote, action string) bool {
	switch action {
	case "carrier-sign-reception":
		return n.ReceptionOK
	case "carrier-sign-delivery":
		return n.DeliveryOK
	}
	return false
}

func hasAction(n DeliveryNote, action string) bool {
	for _, a := range n.Actions {
		if a == action {
			return true
		}
	}
	return false
}

// confirmSigned — серверное подтверждение подписи через transportations.
// Пропажа строки из «На подпись» успехом не считается: ТРН остаётся там со
// статусом *WaitDriverApprove, пока ждёт подписи водителя.
func confirmSigned(ctx context.Context, cs *captureState, number, action string) (bool, string) {
	for check := 0; check < 4; check++ {
		if check > 0 {
			chromedp.Run(ctx, chromedp.Sleep(10*time.Second))
		}
		refreshed, err := FetchNotesAPI(ctx, cs, 20)
		if err != nil {
			return false, fmt.Sprintf("перечитать список не удалось: %v", err)
		}
		for _, r := range refreshed {
			if r.Number != number {
				continue
			}
			if stageOK(r, action) {
				return true, fmt.Sprintf("этап %s вставлен, статус %s", action, r.Status)
			}
			return false, fmt.Sprintf("этап %s не вставлен; actions=%v, статус %s (%s)", action, r.Actions, r.Status, r.StatusText)
		}
		return true, "накладная ушла из выборки «На подпись»"
	}
	return false, "4 проверки подряд не подтвердили подпись"
}

func signAllAPI(ctx context.Context, cs *captureState, certUser string, notes []DeliveryNote, tel *TelegramClient, giveUp map[string]bool) error {
	var firstErr error
	for _, n := range notes {
		if skipNumbers[n.Number] {
			log.Printf(">>> signAllAPI: пропускаю %s (тестовая)", n.Number)
			continue
		}
		if giveUp[n.Number] {
			log.Printf(">>> signAllAPI: пропускаю %s (не удалось подписать ранее)", n.Number)
			continue
		}

		action := signActionOf(n)
		if action == "" {
			sk := NewNoteLogger(n)
			setActiveLogger(sk)
			sk.Logf(">>> signAllAPI: %s нечего подписывать (статус %s / %s, actions=%v) — чужой этап не подписываем",
				n.Number, n.Status, n.StatusText, n.Actions)
			sk.SetStatus("skipped", "нет доступного действия подписания")
			sk.Close()
			setActiveLogger(nil)
			continue
		}

		nl := NewNoteLogger(n)
		setActiveLogger(nl)
		nl.Logf(">>> signAllAPI: начинаю подписание %s (действие %s, статус %s)", n.Number, action, n.Status)

		signed := false
		for attempt := 1; attempt <= 3; attempt++ {
			nl.Logf(">>> signAllAPI: подписываю %s (%s, попытка %d)...", n.Number, action, attempt)
			if tel != nil {
				tel.Sendf(">>> signAllAPI: подписываю %s (%s, попытка %d)...", n.Number, action, attempt)
			}

			// 2026-12-26: Контур держит модалку «Готовим документ» дольше 3 минут,
			// прежний лимит обрывал подписание посередине (ошибка «sign result check:
			// context deadline exceeded» ровно на 240-й секунде).
			signCtx, signCancel := context.WithTimeout(ctx, 12*time.Minute)
			err := SignDeliveryNote(signCtx, n.Number, certUser)
			signCancel()
			if err != nil {
				nl.Logf(">>> Ошибка подписания %s: %v", n.Number, err)
				if firstErr == nil {
					firstErr = err
				}
				closePopups(ctx)
				// Перезагружаем страницу между попытками — как signAll.
				// Используем FetchNotesAPI: bare reloadNotesAPI + waitForTableRows
				// не работают, т.к. fetch-перехват держит /transportations в паузе
				// и таблица не рендерится. FetchNotesAPI перехватывает запрос,
				// читает тело и отпускает его — после этого таблица рисуется.
				if _, refreshErr := FetchNotesAPI(ctx, cs, 20); refreshErr != nil {
					nl.Logf(">>> refresh после ошибки подписания: %v", refreshErr)
				}
				waitForTableRows(ctx)
				continue
			}
			nl.Logf(">>> Накладная %s: UI пройден до конца, жду подтверждения от Контура...", n.Number)
			closePopups(ctx)

			// «Подписана» — только после серверного подтверждения по transportations.
			ok, why := confirmSigned(ctx, cs, n.Number, action)
			signed = ok
			if ok {
				nl.Logf(">>> Накладная %s подписана (%s)", n.Number, why)
				if tel != nil {
					tel.Sendf(">>> Накладная %s подписана (%s)", n.Number, why)
				}
			} else {
				nl.Logf(">>> Накладная %s: подпись НЕ подтверждена: %s", n.Number, why)
				if tel != nil {
					tel.Sendf(">>> Накладная %s: подпись НЕ подтверждена (%s)", n.Number, why)
				}
			}
			// Повторно не подписываем: UI прошёл, подтверждения нет — этап чужой
			// или Контур ещё обрабатывает; переподписание давало задвоение.
			break
		}
		if !signed {
			giveUp[n.Number] = true
			nl.SetStatus("failed", "не подписана после 3 попыток")
			nl.Logf(">>> Накладная %s не подписана после 3 попыток — не смогу подписать, пропускаю до конца сессии", n.Number)
			if tel != nil {
				tel.Sendf(">>> Накладная %s не подписана после 3 попыток — не смогу подписать, пропускаю", n.Number)
			}
			lastFetchMu.Lock()
			signingFailures[n.Number] = "не подписана после 3 попыток"
			lastFetchMu.Unlock()
		} else {
			nl.SetStatus("signed", "")
			firstErr = nil
			delete(giveUp, n.Number)
		}
		nl.Logf(">>> signAllAPI: закончена обработка %s", n.Number)
		nl.Close()
		setActiveLogger(nil)
	}
	return firstErr
}
func MonitorAPI(browser *Browser, cfg Config, tel *TelegramClient, cmdCh <-chan MonitorCmd) {

	var session *Session
	var ctx context.Context
	var cs *captureState
	sessionStartedAt := time.Now()
	restartCount := 0
	// Эталонная подпись одной накладные (PLUGIN_SIGN) выполняется один раз за
	// запуск процесса, а не на каждом перезапуске сессии.
	pluginSignDone := false

	// startSession создает новую сессию, инициализирует и включает fetch-перехват.
	// captureState создаётся заново на каждую сессию: RequestID из старой
	// (закрытой) сессии не должны попадать в pending новой.
	startSession := func() error {
		session = browser.NewSession()
		ctx = session.Ctx()
		if err := initSession(ctx, cfg); err != nil {
			session.Close()
			return fmt.Errorf("init session: %w", err)
		}
		cs = startTransportationsCapture(ctx)
		sessionStartedAt = time.Now()
		// Проверка Контур.Плагина до первой попытки подписи (шаг 0 из pluginsetup):
		// если страница не получает ответ на crypto.getCryptoProviders, подпись
		// гарантированно упрётся в «Готовим документ», и дешевле увидеть это на
		// старте сессии, чем через 12 минут таймаута попытки.
		logPluginDiagnosic(ctx, tel, "startSession")

		// «Просто подпись» ровно тем кодом, которым подписывает pluginsetup:
		// SCRP/pluginflow.go перенесён из cmd/pluginsetup/main.go без изменений
		// логики. Один раз за процесс, сразу после проверки плагина.
		if cfg.PluginSign != "" && !pluginSignDone {
			pluginSignDone = true
			log.Printf("PluginFlow: запускаю эталонную подпись %s (наблюдение %ds)", cfg.PluginSign, cfg.PluginSignWatch)
			// Отдельная вкладка: на вкладке монитора список «На подпись» пуст
			// (см. Browser.NewSignTab), а эталон всегда работает со своей.
			// signCtx — только для эталонного пути: ctx сессии монитора не
			// подменяем, иначе после закрытия вкладки монитор остался бы на
			// снятом контексте.
			signCtx, signCancel := ctx, func() {}
			if tabCtx, tabCancel, terr := browser.NewSignTab(); terr != nil {
				log.Printf("PluginFlow: вкладка не поднята, работаю на вкладке монитора: %v", terr)
			} else {
				signCtx, signCancel = tabCtx, tabCancel
			}
			if err := pfInstallHook(signCtx); err != nil {
				log.Printf("PluginFlow: хук на новые документы: %v", err)
			}
			if err := pfSignFlow(signCtx, cfg.PluginSign, cfg.PluginSignWatch); err != nil {
				log.Printf("PluginFlow: %s: %v", cfg.PluginSign, err)
				if tel != nil {
					tel.Sendf("⚠️ PluginFlow %s: %v", cfg.PluginSign, err)
				}
			}
			signCancel()
			log.Printf("PluginFlow: эталонный путь для %s завершён", cfg.PluginSign)
		}
		return nil
	}

	// restartSession закрывает текущую сессию и создает новую (при зависании хрома/CDP)
	restartSession := func(reason string) error {
		log.Printf("MonitorAPI: перезапуск сессии (reason=%s, uptime=%v, restarts=%d)", reason, time.Since(sessionStartedAt), restartCount)
		if tel != nil {
			tel.Sendf("🔄 MonitorAPI: перезапуск сессии (reason=%s, uptime=%v, restarts=%d)", reason, time.Since(sessionStartedAt).Round(time.Minute), restartCount)
		}
		if session != nil {
			session.Close()
		}
		if err := startSession(); err != nil {
			return err
		}
		restartCount++
		return nil
	}

	// healthCheck проверяет, что хром target отвечает на CDP команды (5s timeout)
	// Если не отвечает → target завис, нужен restartSession
	healthCheck := func() bool {
		if ctx == nil {
			return false
		}
		checkCtx, checkCancel := context.WithTimeout(ctx, 5*time.Second)
		defer checkCancel()
		var loc string
		err := chromedp.Run(checkCtx, chromedp.Location(&loc))
		if err != nil {
			log.Printf("MonitorAPI: health check failed: %v (ctx.Err=%v)", err, ctx.Err())
			return false
		}
		return true
	}

	// Первая сессия: при недоступности сети/сайта НЕ выходим из MonitorAPI.
	// Раньше отсюда шёл return: контейнер оставался "Up" с одним лишь
	// веб-сервером, горутина мониторинга умирала навсегда, и подписание
	// не возобновлялось до внешнего docker restart. Теперь повтор с
	// экспоненциальным backoff 1m → 2m → 5m (далее потолочно 5m), пока
	// сессия не поднимется; в main-цикл попадаем только с живой сессией.
	startSessionWithRetry := func() {
		const (
			initRetryStart  = 1 * time.Minute
			initRetryMax    = 5 * time.Minute
			initAlertMinGap = 30 * time.Minute // темп telegram-алертов
		)
		backoff := initRetryStart
		lastAlert := time.Time{}
		for attempt := 1; ; attempt++ {
			err := startSession()
			if err == nil {
				if attempt > 1 {
					log.Printf("MonitorAPI: сессия поднялась с %d попытки", attempt)
					if tel != nil {
						tel.Sendf("✅ MonitorAPI: сессия поднялась с %d попытки", attempt)
					}
				}
				return
			}
			log.Printf("MonitorAPI: init session (попытка %d, повтор через %s): %v", attempt, backoff, err)
			// Telegram — не чаще одного сообщения раз в initAlertMinGap
			// (первая попытка всегда отправляется), иначе при сетевом
			// простое спамит на каждую попытку.
			if tel != nil && (attempt == 1 || time.Since(lastAlert) > initAlertMinGap) {
				tel.Sendf("❌ MonitorAPI: init session (попытка %d): %v", attempt, err)
				lastAlert = time.Now()
			}
			time.Sleep(backoff)
			if backoff < initRetryMax {
				backoff *= 2
				if backoff > initRetryMax {
					backoff = initRetryMax
				}
			}
		}
	}

	startSessionWithRetry()

	defer func() {
		if session != nil {
			session.Close()
		}
	}()

	interval := 360 * time.Second
	autoSign := true
	giveUp := map[string]bool{}
	// failedMissingTicks — счётчик подряд идущих тиков, в которых
	// «failed»-накладная не присутствовала в списке. Требуются 2 тика,
	// чтобы снять ошибку (защита от мигания списка).
	failedMissingTicks := map[string]int{}

	fetchFails := 0
	lastFetchAlert := time.Time{}
	tickCount := 0 // каждых 3 обход очищаем giveUp

	// Профилактический рестарт каждые 24 часа (деградация хрома/CDP со временем)
	const prophylacticRestartInterval = 24 * time.Hour
	lastProphylacticRestart := time.Now()

	log.Println("MonitorAPI запущен. Тикер:", interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	resetCh := make(chan struct{}, 1)

	// Один полный обход сразу при старте.
	checkAndSign := func() {
		tickCount++

		// Профилактический рестарт каждые 24 часа
		if time.Since(lastProphylacticRestart) > prophylacticRestartInterval {
			log.Printf("MonitorAPI: профилактический рестарт (24h)")
			if err := restartSession("prophylactic 24h"); err != nil {
				log.Printf("MonitorAPI: prophylactic restart failed: %v", err)
				return
			}
			lastProphylacticRestart = time.Now()
			// После рестарта пропускаем этот тик, следующий будет через interval
			return
		}

		// Health-check перед каждым тиком: если хром завис → рестарт сессии
		if !healthCheck() {
			if err := restartSession("health check failed"); err != nil {
				log.Printf("MonitorAPI: restart after health check failed: %v", err)
				return
			}
			// После рестарта пробуем еще раз в этом тике
		}

		if tickCount%3 == 0 {
			giveUp = map[string]bool{}
			log.Println("MonitorAPI: очистка giveUp каждые 3 тика")
			tickCount = 0

		}
		notes, err := FetchNotesAPI(ctx, cs, 30)
		if err != nil {
			log.Printf("MonitorAPI: ошибка получения накладных: %v", err)

			lastFetchMu.Lock()
			lastFetchError = err.Error()
			lastFetchTime = time.Now()
			lastFetchMu.Unlock()

			fetchFails++
			errStr := err.Error()

			// Немедленный алерт на критические ошибки:
			// reload не выполнился, context отменён.
			isCritical := strings.Contains(errStr, "reload:") ||
				strings.Contains(errStr, "context cancelled")

			if tel != nil && isCritical {
				tel.Sendf("🔴 MonitorAPI: критическая ошибка: %v", err)
			}

			// Эскалация при повторяющихся таймаутах перехвата.
			if tel != nil &&
				!isCritical &&
				fetchFails >= 3 &&
				time.Since(lastFetchAlert) >= 10*time.Minute {

				lastFetchAlert = time.Now()

				tel.Sendf(
					"⚠️ Мониторинг: не получаю накладные %d раз подряд: %v",
					fetchFails,
					err,
				)
			}

			// Три ошибки подряд — перезапуск сессии (тот же механизм, что
			// профилактический 24h): зависшую навигацию/рендер переживает
			// только новая сессия с новым captureState.
			if fetchFails >= 3 {
				if err := restartSession(fmt.Sprintf("%d consecutive fetch fails", fetchFails)); err != nil {
					log.Printf("MonitorAPI: restart after fetch fails failed: %v", err)
				}
				fetchFails = 0
			}

			return
		}

		fetchFails = 0

		lastFetchMu.Lock()
		lastFetchTime = time.Now()
		lastNotes = append([]DeliveryNote(nil), notes...)
		lastFetchError = ""
		lastFetchMu.Unlock()

		log.Printf("MonitorAPI: накладные (%d):", len(notes))

		for _, n := range notes {
			log.Printf(
				"  %s  от %s  создан %s  %s → %s  %s",
				n.Number,
				n.Date,
				n.CreatedAt,
				n.Consignor,
				n.Consignee,
				n.Carrier,
			)
		}

		// Накладные, которых больше нет в списке,
		// разблокируем.
		//
		// Если они снова появятся позже —
		// можно будет попробовать подписать их ещё раз.
		for num := range giveUp {
			found := false

			for _, n := range notes {
				if n.Number == num {
					found = true
					break
				}
			}

			if !found {
				delete(giveUp, num)
			}
		}

		// Накладные, которым ранее поставили failed, но которых больше нет
		// в списке — подписаны (серверный список обновился с лагом).
		// Для надёжности требуем отсутствия 2 успешных тика подряд;
		// если накладная снова появилась в списке, счётчик обнуляется.
		// (ошибки fetch сюда не попадают — выше уже вернулись с return)
		for _, num := range StaleFailedNotes(notes) {
			failedMissingTicks[num]++
			if failedMissingTicks[num] < 2 {
				log.Printf("MonitorAPI: %s (failed) нет в списке — отсутствие тик %d/2, жду подтверждения", num, failedMissingTicks[num])
				continue
			}
			delete(failedMissingTicks, num)
			ResolveNoteAsSigned(num)

			lastFetchMu.Lock()
			_, had := signingFailures[num]
			delete(signingFailures, num)
			lastFetchMu.Unlock()

			log.Printf("MonitorAPI: %s 2 тика подряд нет в списке — снимаю ошибку (была в критических: %v)", num, had)
			if tel != nil {
				tel.Sendf("✅ Накладная %s ушла из списка — ошибка снята", num)
			}
		}
		inList := make(map[string]bool, len(notes))
		for _, n := range notes {
			inList[n.Number] = true
		}
		for num := range failedMissingTicks {
			if inList[num] {
				delete(failedMissingTicks, num)
			}
		}

		// Получаем накладные, доступные для подписания.
		todo := signableNotes(notes)

		// Убираем накладные, которые ранее окончательно
		// не удалось подписать.
		filtered := make([]DeliveryNote, 0, len(todo))

		for _, n := range todo {
			if !giveUp[n.Number] {
				filtered = append(filtered, n)
			}
		}

		todo = filtered

		if len(todo) > 0 && tel != nil {
			nums := make([]string, 0, len(todo))

			for _, n := range todo {
				nums = append(nums, n.Number)
			}

			tel.Sendf(
				"ВНИМАНИЕ: накладные на подпись (%d): %v",
				len(todo),
				nums,
			)
		}

		// ВАЖНО:
		//
		// autoSign берётся из текущего состояния.
		// Если AutoSign изменился через cmdCh во время
		// предыдущего обхода, новое значение будет применено
		// именно здесь, на следующем обходе.
		// Тестовый режим PLUGIN_SIGN: обычный монитор подпись НЕ запускает. Замер
		// 27.12.2026: пока эталонный путь ждал результат, signAllAPI в другой
		// вкладке того же браузера лез подписывать тот же документ, и эталонный
		// путь намертво оставался на «Готовим документ» (0 запросов к
		// crypto-signing); тот же код, запущенный отдельным процессом эксклюзивно,
		// подписывает обе накладные. Снимается пустым PLUGIN_SIGN.
		if cfg.PluginSign != "" && len(todo) > 0 {
			log.Printf("MonitorAPI: обычную подпись приостановлена (PLUGIN_SIGN=%s — подписывает только эталонный путь)", cfg.PluginSign)
		}
		if autoSign && len(todo) > 0 && cfg.PluginSign == "" {
			if err := signAllAPI(
				ctx,
				cs,
				cfg.CertUser,
				todo,
				tel,
				giveUp,
			); err != nil {

				log.Printf(
					"MonitorAPI: SignAll ошибка: %v",
					err,
				)

				if tel != nil {
					tel.Sendf(
						"❌ MonitorAPI: SignAll ошибка: %v",
						err,
					)
				}
			} else {
				log.Println("MonitorAPI: SignAll завершено")

				if tel != nil {
					tel.Sendf("MonitorAPI: SignAll завершено")
				}
			}
		}
	}

	// =========================================================
	// ПЕРВЫЙ ОБХОД СРАЗУ ПРИ СТАРТЕ
	// =========================================================

	checkAndSign()

	stopAnnouncer := startAnnouncer(ctx, interval, resetCh)
	defer stopAnnouncer()

	announce(resetCh)
	// =========================================================
	// ОСНОВНОЙ ЦИКЛ
	// =========================================================

	for {
		select {

		// -----------------------------------------------------
		// Команды управления
		// -----------------------------------------------------

		case cmd, ok := <-cmdCh:
			if !ok {
				log.Println(
					"MonitorAPI: канал управления закрыт, завершаюсь",
				)
				return
			}

			// Меняем интервал.
			//
			// Новый интервал будет использоваться
			// начиная со следующего тика.
			if cmd.Interval > 0 {
				interval = cmd.Interval

				ticker.Reset(interval)

				stopAnnouncer()

				stopAnnouncer = startAnnouncer(
					ctx,
					interval,
					resetCh,
				)

				announce(resetCh)
			}

			// Меняем AutoSign.
			//
			// Если сейчас signAllAPI уже выполняется,
			// оно НЕ будет прервано.
			//
			// Новое значение будет использовано
			// при следующем checkAndSign().
			if cmd.AutoSign != nil {
				autoSign = *cmd.AutoSign
			}

			log.Printf(
				"MonitorAPI: параметры обновлены (interval=%s, autosign=%v)",
				interval,
				autoSign,
			)

		// -----------------------------------------------------
		// Очередной обход
		// -----------------------------------------------------

		case <-ticker.C:

			checkAndSign()
			announce(resetCh)
		}
	}
}
