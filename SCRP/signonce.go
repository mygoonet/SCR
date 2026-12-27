package SCRP

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// SignOnce — режим «только подпись» (SIGN_ONLY=1): монитор не запускается вовсе,
// чтобы на один документ не претендовали две вкладки одного браузера (замер
// 27.12.2026: при работающем мониторе эталонный путь намертво висел на
// «Готовим документ», а тот же код отдельным процессом подписывал накладную).
//
// Порядок ровно как в cmd/pluginsetup: поднять браузер и сессию, проверить
// Контур.Плагин (crypto.getCryptoProviders), открыть список «На подпись», взять
// ПЕРВУЮ накладную и подписать её перенесённым эталонным кодом (pfSignFlow).
func SignOnce(cfg Config, tel *TelegramClient) error {
	browser := NewBrowser(cfg)
	defer browser.Close()

	session := browser.NewSession()
	defer session.Close()
	ctx := session.Ctx()

	if err := initSession(ctx, cfg); err != nil {
		return fmt.Errorf("init session: %w", err)
	}
	logPluginDiagnosic(ctx, tel, "SignOnce")

	// initSession навешивает на вкладку сетевые оверрайды (SetCacheDisabled(true)
	// и SetBlockedURLs sentry/tp). В эталонном прогоне cmd/pluginsetup на вкладке
	// их нет вовсе — это единственная CDP-разница, оставшаяся после того, как
	// сравняны флаги Chrome, манифесты NMH, окружение процесса и сам путь подписи.
	// Снимаем оба, чтобы вкладка стала как у эталона.
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		if err := network.SetCacheDisabled(false).Do(c); err != nil {
			return err
		}
		return network.SetBlockedURLs().WithURLPatterns([]*network.BlockPattern{}).Do(c)
	})); err != nil {
		log.Printf("SignOnce: не удалось снять сетевые оверрайды: %v", err)
	} else {
		log.Println("SignOnce: сетевые оверрайды вкладки сняты (как в эталоне)")
	}

	// Список «На подпись»: box-selection → «Перевозчик» → <org>/carrier (замер
	// 27.12.2026: <org>/carrier сам открывает /carrier/sign/waybill, где лежат
	// накладные, ожидающие нашей подписи).
	chromedp.Run(ctx, chromedp.Navigate("https://logist.kontur.ru/box-selection"))
	chromedp.Run(ctx, chromedp.Sleep(3*time.Second))
	var carrier string
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		chromedp.Run(ctx, chromedp.Evaluate(`(function(){
			var b=document.querySelectorAll('[data-tid="OrgItemRoleButton"] button');
			for(var i=0;i<b.length;i++){if(b[i].textContent.trim()==='Перевозчик'){b[i].click();return 'ok';}}
			return 'no';})()`, &carrier))
		if carrier == "ok" {
			break
		}
		chromedp.Run(ctx, chromedp.Sleep(time.Second))
	}
	log.Printf("SignOnce: носитель «Перевозчик»: %s", carrier)
	if carrier != "ok" {
		return fmt.Errorf("носитель «Перевозчик» не выбран")
	}
	base := pfEvalStr(ctx, `(function(){var m=location.pathname.match(/^\/([0-9a-f-]{36})\//);return m?('https://'+location.host+'/'+m[1]+'/carrier'):'';})()`)
	if base != "" {
		chromedp.Run(ctx, chromedp.Navigate(base))
		chromedp.Run(ctx, chromedp.Sleep(5*time.Second))
		log.Printf("SignOnce: список: %s", base)
	}

	notes, err := ParseDeliveryNotes(ctx)
	if err != nil {
		return fmt.Errorf("список накладных: %w", err)
	}
	// PLUGIN_SIGN задаёт конкретную накладную (для проверок); пусто — первая из
	// списка, как просил заказчик.
	number := cfg.PluginSign
	if number != "" {
		found := false
		for _, n := range notes {
			if n.Number == number {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("накладной %s нет в списке «На подпись»", number)
		}
	} else {
		for _, n := range notes {
			if n.Number != "" {
				number = n.Number
				break
			}
		}
	}
	if number == "" {
		return fmt.Errorf("в списке «На подпись» нет ни одной накладной")
	}
	log.Printf("SignOnce: беру первую из %d: %s", len(notes), number)

	if err := pfInstallHook(ctx); err != nil {
		log.Printf("SignOnce: хук на новые документы: %v", err)
	}
	if err := pfSignFlow(ctx, number, cfg.PluginSignWatch); err != nil {
		return fmt.Errorf("%s: %w", number, err)
	}
	log.Printf("SignOnce: эталонный путь для %s завершён", number)
	return nil
}
