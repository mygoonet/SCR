package SCRP

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
)

const (
	// id Контур.Плагина: зафиксирован в ключе manifest.json распакованного
	// расширения (ext/kontur-plugin), поэтому одинаков при --load-extension
	// и при установке в профиль.
	konturExtID    = "momffihklfhkoakghidmkdocdkbfmoac"
	defaultHostBin = "/opt/kontur.plugin/kontur.plugin.host"

	// Манифест берётся байт-в-байт из пакета kontur-plugin (тот же файл, что
	// deb кладёт в /etc/opt/edge/native-messaging-hosts/kontur.plugin.json):
	// имя, description, stdio и шесть id Контюра. Набор id НЕ берём из профиля —
	// с «нашим» манифестом (те же поля без description, id расширений профиля)
	// Chromium-Gost хост не регистрирует и плагин отвечает
	// «Specified native messaging host not found». details: fixdocker.md
	nmhDescription = "Kontur.Plugin"
	nmhFileName    = "kontur.plugin.json"
)

var nmhAllowedOrigins = []string{
	"chrome-extension://hnhppcgejeffnbnioloohhmndpmclaga/",
	"chrome-extension://nejicfcnfnecdilmajlppdcgbjilgeec/",
	"chrome-extension://akpjpngckapnibajopggmfhnchfpnkkf/",
	"chrome-extension://" + konturExtID + "/",
	"chrome-extension://kbeplgmhdbgnbpfkcmndbhjfadkhinhn/",
	"chrome-extension://nhbmmgegnhdhkcclaandbaipceebnckc/",
}

type nmhManifest struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Path           string   `json:"path"`
	Type           string   `json:"type"`
	AllowedOrigins []string `json:"allowed_origins"`
}

// NMHManifestPath — единственный каталог, который читает chromium-gost при
// --user-data-dir: <профиль>/NativeMessagingHosts/. Системные
// /etc/chromium/native-messaging-hosts, /etc/opt/chrome/... в живом браузере
// не сканируются ни разу (проверено strace -f -e trace=openat по процессу
// chrome при connectNative). details: fixdocker.md, fixstart.md
func NMHManifestPath(userDataDir string) string {
	return filepath.Join(userDataDir, "NativeMessagingHosts", nmhFileName)
}

// WriteNMHManifest пишет манифест нативного хоста Контур.Плагина в профиль
// браузера (единственный читаемый chromium-gost каталог). Пустая userDataDir —
// молчаливый отказ: без профиля хост не регистрируется.
func WriteNMHManifest(userDataDir, hostBin string) (string, error) {
	if userDataDir == "" {
		return "", nil
	}
	if hostBin == "" {
		hostBin = defaultHostBin
	}
	body, err := json.MarshalIndent(nmhManifest{
		Name:           "kontur.plugin",
		Description:    nmhDescription,
		Path:           hostBin,
		Type:           "stdio",
		AllowedOrigins: nmhAllowedOrigins,
	}, "", "  ")
	if err != nil {
		return "", err
	}
	p := NMHManifestPath(userDataDir)
	if old, err := os.ReadFile(p); err == nil && string(old) == string(body) {
		return p, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, append(body, '\n'), 0o644); err != nil {
		return "", err
	}
	return p, nil
}

// ensureNMHManifest вызывается перед стартом браузера: без манифеста плагин
// отвечает «Specified native messaging host not found», виджет крипто рапортует
// «Установите Контур.Плагин» и модалка выбора сертификата не появляется.
func ensureNMHManifest(userDataDir string) {
	if userDataDir == "" {
		return
	}
	hostBin := os.Getenv("KONTUR_HOST_BIN")
	if hostBin == "" {
		hostBin = defaultHostBin
	}
	if _, err := os.Stat(hostBin); err != nil {
		log.Printf("NMH: хост %s недоступен: %v (плагин не заработает)", hostBin, err)
	}
	p, err := WriteNMHManifest(userDataDir, hostBin)
	if err != nil {
		log.Printf("NMH: %s: %v (плагин может не найти хост)", p, err)
		return
	}
	if p != "" {
		log.Printf("NMH: манифест kontur.plugin: %s (хост %s)", p, hostBin)
	}
}
