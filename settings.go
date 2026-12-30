package main

import (
	"errors"
	"fmt"
	"reflect"
)

// Both OS services use the same transaction. An unsuccessful restart must
// never leave the user with a broken profile and the previous service stopped.
func changeConfig(path string, cfg Config, active bool, stop, start func() error) error {
	if len(cfg.Services) == 0 && len(cfg.CustomDomains) == 0 {
		return errors.New("выберите сервис или добавьте свой домен")
	}
	if err := checkSavedConfig(path); err != nil {
		return err
	}
	previous := loadConfig(path)
	// Reapplying an active profile should not interrupt open streams.
	if active && previous.TelegramSecret != "" && reflect.DeepEqual(previous, cfg) {
		return nil
	}
	if active {
		if err := stop(); err != nil {
			return err
		}
	}
	if err := saveConfigValue(path, cfg); err != nil {
		if active {
			return errors.Join(err, start())
		}
		return err
	}
	if !active {
		return nil
	}
	if err := start(); err != nil {
		cleanup := stop()
		if restore := saveConfigValue(path, previous); restore != nil {
			return errors.Join(err, cleanup, fmt.Errorf("не удалось восстановить настройки: %w", restore))
		}
		if restart := start(); restart != nil {
			return errors.Join(err, cleanup, fmt.Errorf("не удалось запустить прежний профиль: %w", restart))
		}
		return errors.Join(fmt.Errorf("возвращены прежние настройки: %w", err), cleanup)
	}
	return nil
}

func platformApplyConfig(cfg Config) error {
	status := platformStatus()
	change := func() error {
		return changeConfig(platformConfigPath(), cfg, status.Active, platformStop, platformStart)
	}
	if status.Active && (cfg.DNSEnabled || status.DNSEnabled) {
		return fullWarp.withPausedTunnel(change)
	}
	return change()
}

func platformSetMode(mode string) error {
	cfg := loadConfig(platformConfigPath())
	cfg.Mode = normalizeMode(mode)
	return platformApplyConfig(cfg)
}

func platformSetServices(services []string) error {
	cfg := loadConfig(platformConfigPath())
	cfg.Services = normalizeServices(services)
	return platformApplyConfig(cfg)
}

func platformSetYoutubeProfile(profile string) error {
	if normalizeYoutubeProfile(profile) != profile {
		return errors.New("неизвестный профиль YouTube")
	}
	cfg := loadConfig(platformConfigPath())
	cfg.YoutubeProfile = profile
	return platformApplyConfig(cfg)
}
