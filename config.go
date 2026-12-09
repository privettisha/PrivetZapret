package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	appName     = "PrivetZapret"
	serviceName = "PrivetZapret"
	appVersion  = "0.8.1"
	tgProxyPort = 14430
)

type Config struct {
	Mode            string            `json:"mode"`
	YoutubeProfile  string            `json:"youtube_profile"`
	TelegramRoute   string            `json:"telegram_route,omitempty"`
	TelegramSecret  string            `json:"telegram_secret"`
	Services        []string          `json:"services"`
	CustomDomains   []string          `json:"custom_domains,omitempty"`
	ExcludeDomains  []string          `json:"exclude_domains,omitempty"`
	AutoHostlist    bool              `json:"auto_hostlist"`
	GameMode        bool              `json:"game_mode,omitempty"`
	AutoUpdate      bool              `json:"auto_update,omitempty"`
	AdaptiveEnabled bool              `json:"adaptive_enabled"`
	Profiles        map[string]string `json:"profiles,omitempty"`
	DNSURL          string            `json:"dns_url,omitempty"`
	DNSEnabled      bool              `json:"dns_enabled,omitempty"`
}

type Status struct {
	Installed         bool                `json:"installed"`
	Active            bool                `json:"active"`
	ServiceRunning    bool                `json:"service_running"`
	EngineProcesses   int                 `json:"engine_processes"`
	Mode              string              `json:"mode"`
	YoutubeProfile    string              `json:"youtube_profile"`
	TelegramRoute     string              `json:"telegram_route"`
	Platform          string              `json:"platform"`
	InstalledVersion  string              `json:"installed_version,omitempty"`
	Message           string              `json:"message,omitempty"`
	NeedsUpdate       bool                `json:"needs_update"`
	TelegramReady     bool                `json:"telegram_ready"`
	Services          []string            `json:"services"`
	Catalog           []ServiceDefinition `json:"catalog"`
	CustomDomains     []string            `json:"custom_domains"`
	ExcludeDomains    []string            `json:"exclude_domains"`
	AutoHostlist      bool                `json:"auto_hostlist"`
	GameMode          bool                `json:"game_mode"`
	AutoUpdate        bool                `json:"auto_update"`
	AdaptiveEnabled   bool                `json:"adaptive_enabled"`
	Profiles          map[string]string   `json:"profiles"`
	RollbackAvailable bool                `json:"rollback_available"`
	DNSURL            string              `json:"dns_url"`
	DNSEnabled        bool                `json:"dns_enabled"`
	DNSActive         bool                `json:"dns_active"`
	DNSSupported      bool                `json:"dns_supported"`
}

func installedVersion(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func normalizeMode(mode string) string {
	switch mode {
	case "compatible", "balanced", "strong":
		return mode
	default:
		return "balanced"
	}
}

func normalizeYoutubeProfile(profile string) string {
	switch profile {
	case "standard", "split", "alternative", "tcp", "ws", "ws-split":
		return profile
	default:
		return "standard"
	}
}

func normalizeTelegramRoute(route string) string {
	switch route {
	case "media", "direct", "cloudflare", "websocket":
		return route
	default:
		return "media"
	}
}

func platformSetTelegramRoute(route string) error {
	if normalizeTelegramRoute(route) != route {
		return fmt.Errorf("неизвестный маршрут Telegram")
	}
	cfg := loadConfig(platformConfigPath())
	cfg.TelegramRoute = route
	return platformApplyConfig(cfg)
}

func loadConfig(path string) Config {
	cfg := Config{Mode: "balanced", YoutubeProfile: "standard", AutoHostlist: true}
	b, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	cfg.Mode = normalizeMode(cfg.Mode)
	cfg.YoutubeProfile = normalizeYoutubeProfile(cfg.YoutubeProfile)
	cfg.TelegramRoute = normalizeTelegramRoute(cfg.TelegramRoute)
	cfg.TelegramSecret = normalizeTelegramSecret(cfg.TelegramSecret)
	cfg.CustomDomains = normalizeDomains(cfg.CustomDomains)
	cfg.ExcludeDomains = normalizeDomains(cfg.ExcludeDomains)
	cfg.Profiles = normalizeProfiles(cfg.Profiles)
	if cfg.Services == nil {
		cfg.Services = defaultServices()
	} else {
		cfg.Services = normalizeServices(cfg.Services)
	}
	return cfg
}

func saveConfig(path, mode string) error {
	cfg := loadConfig(path)
	cfg.Mode = normalizeMode(mode)
	return saveConfigValue(path, cfg)
}

func saveServices(path string, services []string) error {
	cfg := loadConfig(path)
	cfg.Services = normalizeServices(services)
	if len(cfg.Services) == 0 {
		return fmt.Errorf("выберите хотя бы один сервис")
	}
	return saveConfigValue(path, cfg)
}

func saveYoutubeProfile(path, profile string) error {
	if normalizeYoutubeProfile(profile) != profile {
		return fmt.Errorf("неизвестный профиль YouTube")
	}
	cfg := loadConfig(path)
	cfg.YoutubeProfile = profile
	return saveConfigValue(path, cfg)
}

func saveConfigValue(path string, cfg Config) error {
	cfg.CustomDomains = normalizeDomains(cfg.CustomDomains)
	cfg.ExcludeDomains = normalizeDomains(cfg.ExcludeDomains)
	cfg.Profiles = normalizeProfiles(cfg.Profiles)
	if cfg.TelegramSecret == "" {
		secret := make([]byte, 16)
		if _, err := rand.Read(secret); err != nil {
			return fmt.Errorf("telegram secret: %w", err)
		}
		cfg.TelegramSecret = fmt.Sprintf("%x", secret)
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	if err := platformProtectConfig(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	return nil
}

func normalizeDomains(values []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, raw := range values {
		domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if len(domain) < 4 || len(domain) > 253 || strings.Contains(domain, "..") {
			continue
		}
		valid := true
		for _, label := range strings.Split(domain, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				valid = false
				break
			}
			for _, ch := range label {
				if ch != '-' && (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
					valid = false
				}
			}
		}
		if valid && strings.Contains(domain, ".") && !seen[domain] {
			out = append(out, domain)
			seen[domain] = true
		}
	}
	return out
}

func normalizeProfiles(profiles map[string]string) map[string]string {
	out := make(map[string]string)
	for id, profile := range profiles {
		if id != "custom" && id != "discord" && id != "generic" {
			if _, ok := serviceByID(id); !ok || id == "youtube" || id == "telegram" {
				continue
			}
		}
		switch profile {
		case "standard", "split", "alternative", "tcp":
			out[id] = profile
		}
	}
	return out
}

func statusSettings(status Status, cfg Config) Status {
	status.CustomDomains = cfg.CustomDomains
	status.ExcludeDomains = cfg.ExcludeDomains
	status.AutoHostlist = cfg.AutoHostlist
	status.GameMode = cfg.GameMode
	status.AutoUpdate = cfg.AutoUpdate
	status.AdaptiveEnabled = cfg.AdaptiveEnabled
	status.Profiles = cfg.Profiles
	status.DNSURL = cfg.DNSURL
	status.DNSEnabled = cfg.DNSEnabled
	status.TelegramRoute = cfg.TelegramRoute
	return status
}

func normalizeTelegramSecret(secret string) string {
	secret = strings.ToLower(strings.TrimSpace(secret))
	if len(secret) != 32 {
		return ""
	}
	for _, ch := range secret {
		if !strings.ContainsRune("0123456789abcdef", ch) {
			return ""
		}
	}
	return secret
}

func telegramProxyURL(secret string) string {
	return fmt.Sprintf("tg://proxy?server=127.0.0.1&port=%d&secret=dd%s", tgProxyPort, secret)
}

func telegramProxyArgs(logDir string) []string {
	return telegramProxyArgsConfig(logDir, "media")
}

func telegramProxyArgsConfig(logDir, route string) []string {
	args := []string{
		"--host", "127.0.0.1", "--port", fmt.Sprint(tgProxyPort),
		"--log-file", filepath.Join(logDir, "telegram.log"),
		"--log-max-mb", "3", "--log-backups", "1",
	}
	switch normalizeTelegramRoute(route) {
	case "direct":
		args = append(args, "--dc-ip", "2:149.154.167.220", "--dc-ip", "4:149.154.167.220")
	case "websocket":
		args = append(args, "--dc-ip", "--pool-size", "0", "--no-h2")
	case "cloudflare":
		args = append(args, "--dc-ip", "--pool-size", "0")
	default:
		// Upstream recommends only DC4 direct for non-Premium media.
		args = append(args, "--dc-ip", "4:149.154.167.220")
	}
	return args
}

func telegramProxyReady() bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", tgProxyPort), 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
