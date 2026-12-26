package SCRP

import (
	"log"
	"os"
	"strconv"
)

type DeliveryNote struct {
	Number           string `json:"number"`
	Date             string `json:"date"`
	Consignor        string `json:"consignor"`
	ConsignorAddress string `json:"consignorAddress"`
	Consignee        string `json:"consignee"`
	ConsigneeAddress string `json:"consigneeAddress"`
	ReceptionAddress string `json:"receptionAddress,omitempty"` // адрес места приёма груза
	DeliveryAddress  string `json:"deliveryAddress,omitempty"`  // адрес места доставки груза
	Carrier          string `json:"carrier"`
	Driver           string `json:"driver"`
	DriverPhone      string `json:"driverPhone"`
	Truck            string `json:"truck"`
	CreatedAt        string `json:"createdAt,omitempty"` // время создания накладной (локальное)
	Test             string `json:"test,omitempty"`

	// Поля из transportations, по которым решаем что и когда подписывать.
	// Критерии сняты прогоном 2026-12-26 (fixes/scrp-fix-2026-12-26-sign-success.md §5).
	Status      string   `json:"status,omitempty"`      // ReceptionWaitDriverApprove / DeliveryWaitDriverApprove
	StatusText  string   `json:"statusText,omitempty"`  // «Ожидает подписи водителя» и т.п.
	Actions     []string `json:"actions,omitempty"`     // available possibleActions[].name
	ReceptionOK bool     `json:"receptionOk,omitempty"` // receptionMetadata.recipient: actionDate есть, подпись валидна, не отвергнута
	DeliveryOK  bool     `json:"deliveryOk,omitempty"`  // deliveryMetadata.sender: то же для разгрузки
}

type Config struct {
	UserDataDir string
	ChromePath  string
	CertUser    string

	// ExtLoadPath — каталог распакованного Контур.Плагина для --load-extension.
	// Пусто = браузер в headless и без расширения (подпись тогда недоступна:
	// в headless=new расширение не поднимается). details: fixdocker.md
	ExtLoadPath string

	// PluginSign — номер ОДНОЙ накладной, которую после инициализации сессии и
	// проверки Контур.Плагина надо подписать эталонным путём из pluginsetup
	// (SCRP/pluginflow.go). Пусто = обычный монитор. PluginSignWatch — секунды
	// наблюдения после кликов (в pluginsetup --watch).
	PluginSign      string
	PluginSignWatch int

	TelegramToken string
	TelegramChat  string
	SOCKS5        string
	WebAddr       string
}

func ConfigFromEnv() Config {
	cfg := Config{
		UserDataDir:     os.Getenv("USER_DATA_DIR"),
		ChromePath:      os.Getenv("CHROME_PATH"),
		CertUser:        os.Getenv("CERT_USER"),
		ExtLoadPath:     os.Getenv("EXT_LOAD_PATH"),
		PluginSign:      os.Getenv("PLUGIN_SIGN"),
		PluginSignWatch: envInt("PLUGIN_SIGN_WATCH", 90),
		TelegramToken:   os.Getenv("TG_TOKEN"),
		TelegramChat:    os.Getenv("TG_CHAT"),
		SOCKS5:          os.Getenv("SOCKS5"),
		WebAddr:         os.Getenv("WEB_ADDR"),
	}

	if cfg.TelegramToken == "" {
		cfg.TelegramToken = "6982250387:AAGgiIKtjgm0p-ysdo5rDXKxdkvSxlczMfg"
	}
	if cfg.TelegramChat == "" {
		cfg.TelegramChat = "69502589"
	}
	if cfg.WebAddr == "" {
		cfg.WebAddr = ":2000"
	}
	/*if cfg.SOCKS5 == "" {
		cfg.SOCKS5 = "127.0.0.1:2080"
	}*/

	return cfg
}

// envInt читает целочисленную переменную окружения с дефолтом.
func envInt(name string, def int) int {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		log.Printf("env: %s=%q не число, беру %d", name, v, def)
		return def
	}
	return n
}
