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
)

// extensionIDs — id расширений, установленных в профиль:
// Default/Extensions/<id>/<версия>/manifest.json.
func extensionIDs(profile string) []string {
	root := filepath.Join(profile, "Default", "Extensions")
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range ents {
		if !e.IsDir() || len(e.Name()) != 32 {
			continue
		}
		vs, err := os.ReadDir(filepath.Join(root, e.Name()))
		if err != nil || len(vs) == 0 {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, e.Name(), vs[0].Name(), "manifest.json")); err == nil {
			ids = append(ids, e.Name())
		}
	}
	return ids
}

// ensureNMHManifest пишет манифест нативного хоста Контур.Плагина в профиль
// браузера. Chromium ищет манифест в каталоге NativeMessagingHosts с именем id
// вызывающего расширения; манифесты деба в /etc/opt/chrome и /etc/chromium для
// chromium-gost не работают — без этого плагин отвечает
// «Specified native messaging host not found» (проверено зондом в контейнере,
// 2026-12-26). details: setup.md
func ensureNMHManifest(userDataDir string) {
	if userDataDir == "" {
		return
	}
	host := os.Getenv("KONTUR_HOST_BIN")
	if host == "" {
		host = defaultHostBin
	}
	if _, err := os.Stat(host); err != nil {
		log.Printf("NMH: хост %s недоступен: %v (плагин не заработает)", host, err)
	}

	ids := extensionIDs(userDataDir)
	hasKontur := false
	for _, id := range ids {
		if id == konturExtID {
			hasKontur = true
		}
	}
	if !hasKontur {
		ids = append(ids, konturExtID)
	}
	origins := make([]string, 0, len(ids))
	for _, id := range ids {
		origins = append(origins, "chrome-extension://"+id+"/")
	}

	body, err := json.MarshalIndent(nmhManifest{
		Name:           "kontur.plugin",
		Path:           host,
		Type:           "stdio",
		AllowedOrigins: origins,
	}, "", "  ")
	if err != nil {
		log.Printf("NMH: marshal: %v", err)
		return
	}

	wrote := 0
	// ВАЖНО (fixstart.md): Chromium-Gost читает манифест из системных каталогов
	// (файл в корне каталога); подкаталоги по id расширения он не сканирует.
	for _, dir := range []string{
		"/etc/chromium/native-messaging-hosts",
		"/etc/opt/chrome/native-messaging-hosts",
		"/etc/chromium-gost/native-messaging-hosts",
		filepath.Join(userDataDir, "NativeMessagingHosts"),
		filepath.Join(userDataDir, "Default", "NativeMessagingHosts"),
	} {
		p := filepath.Join(dir, "kontur.plugin.json")
		if old, err := os.ReadFile(p); err == nil && string(old) == string(body) {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Printf("NMH: %s: %v", dir, err)
			continue
		}
		if err := os.WriteFile(p, body, 0o644); err != nil {
			log.Printf("NMH: %s: %v", p, err)
			continue
		}
		wrote++
	}
	if wrote > 0 {
		log.Printf("NMH: манифест kontur.plugin записан в профиль (%d каталог(ов)), хост %s", wrote, host)
	}
}

type nmhManifest struct {
	Name           string   `json:"name"`
	Path           string   `json:"path"`
	Type           string   `json:"type"`
	AllowedOrigins []string `json:"allowed_origins"`
}
