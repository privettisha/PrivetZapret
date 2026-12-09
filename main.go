package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

//go:embed assets/icon.svg
var iconSVG []byte

func main() {
	if platformHandleSpecialMode() {
		return
	}
	if !platformIsAdministrator() {
		platformRelaunchElevated()
		return
	}
	runDesktop()
}

func runDesktop() {
	a := app.NewWithID("ru.privetdns.PrivetZapret")
	a.SetIcon(fyne.NewStaticResource("icon.svg", iconSVG))
	a.Settings().SetTheme(newPrivetTheme())
	w := a.NewWindow("PrivetZapret")
	w.Resize(fyne.NewSize(820, 740))
	status := platformStatus()
	var operationMu sync.Mutex
	monitorCtx, stopMonitor := context.WithCancel(context.Background())
	defer func() { stopMonitor() }()
	var leaseMu sync.Mutex
	var stopLease func()
	ensureLease := func() error {
		leaseMu.Lock()
		defer leaseMu.Unlock()
		if stopLease != nil {
			return nil
		}
		stop, err := startControlLease()
		if err == nil {
			stopLease = stop
		}
		return err
	}
	clearLease := func() {
		leaseMu.Lock()
		defer leaseMu.Unlock()
		if stopLease != nil {
			stopLease()
			stopLease = nil
		}
	}
	if status.Installed || status.Active {
		if err := ensureLease(); err != nil {
			dialog.ShowError(err, w)
		}
	}

	state := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	detail := widget.NewLabel("")
	detail.Wrapping = fyne.TextWrapWord
	primary := widget.NewButton("", nil)
	primary.Importance = widget.HighImportance
	upgrade := widget.NewButton("Обновить и включить", nil)
	upgrade.Importance = widget.HighImportance
	remove := widget.NewButton("Удалить PrivetZapret", nil)
	refresh := widget.NewButton("Обновить", nil)
	mode := widget.NewSelect([]string{"Совместимый", "Сбалансированный", "Сильный"}, nil)
	modeIDs := map[string]string{"Совместимый": "compatible", "Сбалансированный": "balanced", "Сильный": "strong"}
	modeNames := map[string]string{"compatible": "Совместимый", "balanced": "Сбалансированный", "strong": "Сильный"}
	profile := widget.NewSelect([]string{"Стандарт", "YouTube WS", "YouTube WS 2", "Разделение", "Альтернативный", "Без QUIC"}, nil)
	profileIDs := map[string]string{"Стандарт": "standard", "Разделение": "split", "Альтернативный": "alternative", "Без QUIC": "tcp", "YouTube WS": "ws", "YouTube WS 2": "ws-split"}
	profileNames := map[string]string{"standard": "Стандарт", "split": "Разделение", "alternative": "Альтернативный", "tcp": "Без QUIC", "ws": "YouTube WS", "ws-split": "YouTube WS 2"}
	applyMode := widget.NewButton("Применить режим", nil)
	applyProfile := widget.NewButton("Применить профиль", nil)
	autoYouTube := widget.NewButton("Подобрать автоматически", nil)
	videoWarp := widget.NewButton("Открыть YouTube через WARP", nil)
	videoWarp.Importance = widget.HighImportance
	stopVideoWarp := widget.NewButton("Отключить видеомаршрут WARP", nil)
	videoWarpState := widget.NewLabel("")
	videoWarpState.Wrapping = fyne.TextWrapWord
	serviceChecks := make(map[string]*widget.Check)
	serviceSearch := widget.NewEntry()
	serviceSearch.SetPlaceHolder("Найти сервис")
	serviceList := container.NewVBox()
	serviceSummary := widget.NewLabel("")
	refreshServiceSummary := func() {
		count := 0
		for _, check := range serviceChecks {
			if check.Checked {
				count++
			}
		}
		serviceSummary.SetText(fmt.Sprintf("Выбрано сервисов: %d", count))
	}
	for _, service := range serviceCatalog {
		check := widget.NewCheck(service.Name, func(bool) { refreshServiceSummary() })
		serviceChecks[service.ID] = check
	}
	renderServiceList := func(query string) {
		query = strings.ToLower(strings.TrimSpace(query))
		objects := make([]fyne.CanvasObject, 0, len(serviceCatalog)+8)
		category := ""
		for _, service := range serviceCatalog {
			if query != "" && !strings.Contains(strings.ToLower(service.Name+" "+service.Category+" "+service.Description), query) {
				continue
			}
			if service.Category != category {
				category = service.Category
				objects = append(objects, widget.NewLabelWithStyle(category, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
			}
			objects = append(objects, serviceChecks[service.ID])
		}
		if len(objects) == 0 {
			objects = append(objects, widget.NewLabel("Сервис не найден"))
		}
		serviceList.Objects = objects
		serviceList.Refresh()
	}
	serviceSearch.OnChanged = renderServiceList
	selectDefault := widget.NewButton("Основные", func() {
		for _, service := range serviceCatalog {
			serviceChecks[service.ID].SetChecked(service.Default)
		}
	})
	selectAll := widget.NewButton("Выбрать все", func() {
		for _, check := range serviceChecks {
			check.SetChecked(true)
		}
	})
	applyServices := widget.NewButton("Применить выбор", nil)
	applyServices.Importance = widget.HighImportance
	customDomains := widget.NewMultiLineEntry()
	customDomains.SetPlaceHolder("example.com — один домен в строке")
	customDomains.SetMinRowsVisible(3)
	excludeDomains := widget.NewMultiLineEntry()
	excludeDomains.SetPlaceHolder("example.org — один домен в строке")
	excludeDomains.SetMinRowsVisible(3)
	autoHostlist := widget.NewCheck("Автоматически находить заблокированные домены", nil)
	gameMode := widget.NewCheck("Игровые UDP правила", nil)
	autoUpdate := widget.NewCheck("Автоматические обновления", nil)
	adaptiveEnable := widget.NewCheck("Автоматически подбирать профиль при устойчивых сбоях", nil)
	adaptiveState := widget.NewLabel("Автоподбор выключен")
	adaptiveState.Wrapping = fyne.TextWrapWord
	discordProfile := widget.NewSelect([]string{"Стандарт", "Разделение", "Альтернативный", "Без QUIC"}, nil)
	genericProfile := widget.NewSelect([]string{"Стандарт", "Разделение", "Альтернативный", "Без QUIC"}, nil)
	spotifyProfile := widget.NewSelect([]string{"Стандарт", "Разделение", "Альтернативный", "Без QUIC"}, nil)
	autoSpotify := widget.NewButton("Подобрать профиль Spotify", nil)
	saveSettings := widget.NewButton("Сохранить настройки", nil)
	autoDiscord := widget.NewButton("Подобрать профиль Discord", nil)
	applyDiscord := widget.NewButton("Применить профиль Discord", nil)
	dnsInput := widget.NewEntry()
	dnsInput.SetPlaceHolder("https://dns.example/dns-query или tls://dns.example")
	dnsEnable := widget.NewCheck("Использовать как системный DNS", nil)
	dnsState := widget.NewLabel("")
	dnsState.Wrapping = fyne.TextWrapWord
	applyDNS := widget.NewButton("Применить DNS", nil)
	telegramState := widget.NewLabel("")
	telegramState.Wrapping = fyne.TextWrapWord
	telegramRoute := widget.NewSelect([]string{"Медиа (DC4 + резерв)", "Прямой (DC2 + DC4)", "Только резерв", "WebSocket без HTTP/2"}, nil)
	telegramRouteIDs := map[string]string{"Медиа (DC4 + резерв)": "media", "Прямой (DC2 + DC4)": "direct", "Только резерв": "cloudflare", "WebSocket без HTTP/2": "websocket"}
	telegramRouteNames := map[string]string{"media": "Медиа (DC4 + резерв)", "direct": "Прямой (DC2 + DC4)", "cloudflare": "Только резерв", "websocket": "WebSocket без HTTP/2"}
	applyTelegramRoute := widget.NewButton("Применить маршрут Telegram", nil)
	telegramOpen := widget.NewButton("Подключить в Telegram", nil)
	telegramCopy := widget.NewButton("Скопировать ссылку", nil)
	report := widget.NewLabel("Нажмите «Проверить соединение».")
	report.Wrapping = fyne.TextWrapWord
	reportJSON := ""
	copyReport := widget.NewButton("Скопировать отчёт", nil)
	copyReport.Disable()
	checkConnection := widget.NewButton("Проверить соединение", nil)
	repair := widget.NewButton("Восстановить службу", nil)
	checkUpdates := widget.NewButton("Проверить обновления", nil)
	installUpdate := widget.NewButton("Установить обновление", nil)
	rollback := widget.NewButton("Откатить обновление", nil)
	installUpdate.Hide()

	warpState := widget.NewLabel("Проверка WARP…")
	warpState.Wrapping = fyne.TextWrapWord
	warpConnect := widget.NewButton("Включить WARP", nil)
	warpConnect.Importance = widget.HighImportance
	warpDisconnect := widget.NewButton("Выключить WARP", nil)
	warpDownload := widget.NewButton("Скачать Cloudflare WARP", func() {
		if runtime.GOOS == "windows" {
			platformOpenBrowser("https://developers.cloudflare.com/warp-client/get-started/windows/")
		} else {
			platformOpenBrowser("https://developers.cloudflare.com/warp-client/get-started/linux/")
		}
	})
	busy := false
	updateView := func(s Status, loadFields bool) {
		status = s
		if s.Active {
			state.SetText("Включено")
			primary.SetText("Выключить")
			primary.Importance = widget.DangerImportance
		} else if s.Installed {
			state.SetText("Выключено")
			if s.NeedsUpdate {
				primary.SetText("Обновить и включить")
			} else {
				primary.SetText("Включить")
			}
			primary.Importance = widget.HighImportance
		} else {
			state.SetText("Не установлено")
			primary.SetText("Установить и включить")
			primary.Importance = widget.HighImportance
		}
		primary.Refresh()
		installedVersionText := s.InstalledVersion
		if installedVersionText == "" {
			installedVersionText = "неизвестна"
		}
		if s.NeedsUpdate {
			detail.SetText(fmt.Sprintf("%s · установлена версия %s, в окне %s · процессов движка: %d. Обновите службу, чтобы новые правила заработали.", s.Platform, installedVersionText, appVersion, s.EngineProcesses))
			upgrade.Show()
		} else {
			detail.SetText(fmt.Sprintf("%s · %s\nЗакрытие окна выключает подключение.", s.Platform, appVersion))
			upgrade.Hide()
		}
		if s.NeedsUpdate && !busy {
			upgrade.Enable()
		} else {
			upgrade.Disable()
		}
		if s.TelegramReady {
			telegramState.SetText("Прокси запущен. Подключите его в Telegram.")
		} else if s.Active && hasService(s.Services, "telegram") {
			telegramState.SetText("Прокси Telegram не отвечает. Откройте проверку и восстановите службу.")
		} else {
			telegramState.SetText("Прокси выключен.")
		}
		if s.DNSActive {
			dnsState.SetText("Системный DNS подключён")
		} else if s.DNSEnabled {
			dnsState.SetText("DNS сохранён, но сейчас не применяется")
		} else {
			dnsState.SetText("Системный DNS не изменён")
		}
		if loadFields {
			mode.SetSelected(modeNames[s.Mode])
			profile.SetSelected(profileNames[s.YoutubeProfile])
			telegramRoute.SetSelected(telegramRouteNames[s.TelegramRoute])
			for id, check := range serviceChecks {
				check.SetChecked(hasService(s.Services, id))
			}
			refreshServiceSummary()
			dnsInput.SetText(s.DNSURL)
			dnsEnable.SetChecked(s.DNSEnabled)
			customDomains.SetText(strings.Join(s.CustomDomains, "\n"))
			excludeDomains.SetText(strings.Join(s.ExcludeDomains, "\n"))
			autoHostlist.SetChecked(s.AutoHostlist)
			gameMode.SetChecked(s.GameMode)
			autoUpdate.SetChecked(s.AutoUpdate)
			adaptiveEnable.SetChecked(s.AdaptiveEnabled)
			discordProfile.SetSelected(profileNames[s.Profiles["discord"]])
			spotifyProfile.SetSelected(profileNames[s.Profiles["spotify"]])
			if spotifyProfile.Selected == "" {
				spotifyProfile.SetSelected("Стандарт")
			}
			genericProfile.SetSelected(profileNames[s.Profiles["generic"]])
			if discordProfile.Selected == "" {
				discordProfile.SetSelected("Стандарт")
			}
			if genericProfile.Selected == "" {
				genericProfile.SetSelected("Стандарт")
			}
		}
		if !s.AdaptiveEnabled {
			adaptiveState.SetText("Автоподбор выключен")
		} else if !s.Active {
			adaptiveState.SetText("Автоподбор включён; ожидает подключения")
		} else if adaptiveSnapshot().Message == "Автоподбор выключен" {
			adaptiveState.SetText("Автоподбор включён")
		} else {
			adaptiveState.SetText(adaptiveSnapshot().Message)
		}
		if busy {
			warpConnect.Disable()
			warpDisconnect.Disable()
		} else {
			warpConnect.Enable()
			if fullWarp.owned() {
				warpDisconnect.Enable()
			} else {
				warpDisconnect.Disable()
			}
		}
		if busy {
			primary.Disable()
		} else {
			primary.Enable()
		}
		if s.Installed && !busy {
			remove.Enable()
			applyMode.Enable()
			applyProfile.Enable()
			applyServices.Enable()
			applyDNS.Enable()
			applyTelegramRoute.Enable()
			repair.Enable()
			saveSettings.Enable()
			applyDiscord.Enable()
			checkUpdates.Enable()
		} else {
			remove.Disable()
			applyMode.Disable()
			applyProfile.Disable()
			applyServices.Disable()
			applyDNS.Disable()
			applyTelegramRoute.Disable()
			repair.Disable()
			saveSettings.Disable()
			applyDiscord.Disable()
			checkUpdates.Disable()
		}
		if s.TelegramReady && !busy {
			telegramOpen.Enable()
			telegramCopy.Enable()
		} else {
			telegramOpen.Disable()
			telegramCopy.Disable()
		}
		if s.Active && !busy && hasService(s.Services, "youtube") {
			autoYouTube.Enable()
		} else {
			autoYouTube.Disable()
		}
		if s.Active && !busy && hasService(s.Services, "spotify") {
			autoSpotify.Enable()
		} else {
			autoSpotify.Disable()
		}
		if runtime.GOOS == "windows" {
			videoWarpState.SetText("Запасной маршрут WARP пока доступен только в версии для Arch Linux.")
			videoWarp.Disable()
		} else if !youtubeWarpSupported() {
			videoWarpState.SetText("Для видеомаршрута нужен установленный Cloudflare WARP.")
			videoWarp.Disable()
		} else if s.NeedsUpdate {
			videoWarpState.SetText("Сначала обновите установленную службу PrivetZapret.")
			videoWarp.Disable()
		} else if s.Active && !busy && hasService(s.Services, "youtube") {
			videoWarpState.SetText("Откроется отдельный браузер: через WARP пойдут YouTube и видеосерверы, остальные сайты — напрямую.")
			videoWarp.Enable()
		} else {
			videoWarpState.SetText("Включите YouTube в PrivetZapret для запуска видеомаршрута.")
			videoWarp.Disable()
		}
		if youtubeWarpOwned() && !busy {
			stopVideoWarp.Enable()
			stopVideoWarp.Show()
		} else {
			stopVideoWarp.Disable()
			stopVideoWarp.Hide()
		}
		if s.Active && !busy && hasService(s.Services, "discord") {
			autoDiscord.Enable()
		} else {
			autoDiscord.Disable()
		}
		if s.RollbackAvailable && !busy {
			rollback.Show()
			rollback.Enable()
		} else {
			rollback.Disable()
			if !s.RollbackAvailable {
				rollback.Hide()
			}
		}
		if !hasService(s.Services, "youtube") {
			applyProfile.Disable()
		}
		if !hasService(s.Services, "telegram") {
			applyTelegramRoute.Disable()
		}
		if s.NeedsUpdate {
			applyMode.Disable()
			applyProfile.Disable()
			autoYouTube.Disable()
			autoSpotify.Disable()
			autoDiscord.Disable()
			applyServices.Disable()
			applyDNS.Disable()
			applyTelegramRoute.Disable()
			repair.Disable()
			saveSettings.Disable()
			applyDiscord.Disable()
		}
		if !hasService(s.Services, "discord") {
			applyDiscord.Disable()
		}
		if s.DNSSupported {
			dnsInput.Enable()
			dnsEnable.Enable()
		} else {
			dnsInput.Disable()
			dnsEnable.Disable()
			applyDNS.Disable()
			dnsState.SetText("Системный DNS недоступен в этой конфигурации")
		}
	}
	act := func(work func() error) {
		if busy || !operationMu.TryLock() {
			return
		}
		busy = true
		updateView(status, false)
		go func() {
			err := work()
			latest := platformStatus()
			fyne.Do(func() {
				operationMu.Unlock()
				busy = false
				updateView(latest, err == nil)
				if err != nil {
					dialog.ShowError(err, w)
				}
			})
		}()
	}
	primary.OnTapped = func() {
		active, installed, needsUpdate, selectedMode := status.Active, status.Installed, status.NeedsUpdate, modeIDs[mode.Selected]
		act(func() error {
			if active {
				return platformStop()
			}
			if err := ensureLease(); err != nil {
				return err
			}
			if !installed || needsUpdate {
				return platformInstall(selectedMode)
			}
			return platformStart()
		})
	}
	monitor := newAdaptiveMonitor(desktopTuneEnvironment(), func(work func() error) bool {
		if !operationMu.TryLock() {
			return false
		}
		fyne.DoAndWait(func() { busy = true; updateView(platformStatus(), false) })
		_ = work() // Reported inline; background checks do not open dialogs.
		fyne.DoAndWait(func() {
			busy = false
			latest := platformStatus()
			updateView(latest, false)
			if adaptiveSnapshot().Service == "youtube" {
				profile.SetSelected(profileNames[latest.YoutubeProfile])
			}
			if adaptiveSnapshot().Service == "discord" {
				discordProfile.SetSelected(profileNames[latest.Profiles["discord"]])
			}
			operationMu.Unlock()
		})
		return true
	})
	go monitor.run(monitorCtx)
	upgrade.OnTapped = func() {
		selectedMode := modeIDs[mode.Selected]
		act(func() error {
			if err := ensureLease(); err != nil {
				return err
			}
			return platformInstall(selectedMode)
		})
	}
	remove.OnTapped = func() {
		dialog.ShowConfirm("Удаление PrivetZapret", "Остановить службу, вернуть DNS и удалить файлы программы?", func(confirmed bool) {
			if confirmed {
				if busy || !operationMu.TryLock() {
					return
				}
				busy = true
				updateView(status, false)
				go func() {
					clearLease()
					err := fullWarp.disconnect()
					if err == nil {
						err = platformRemove()
					}
					fyne.Do(func() {
						operationMu.Unlock()
						if err == nil {
							a.Quit()
							return
						}
						busy = false
						updateView(platformStatus(), false)
						dialog.ShowError(err, w)
					})
				}()
			}
		}, w)
	}
	warpConnect.OnTapped = func() {
		act(func() error {
			if youtubeWarpOwned() {
				if err := stopYouTubeWarp(); err != nil {
					return err
				}
			}
			return fullWarp.connect()
		})
	}
	warpDisconnect.OnTapped = func() { act(fullWarp.disconnect) }
	refresh.OnTapped = func() { updateView(platformStatus(), false) }
	applyMode.OnTapped = func() { selected := modeIDs[mode.Selected]; act(func() error { return platformSetMode(selected) }) }
	applyProfile.OnTapped = func() {
		selected := profileIDs[profile.Selected]
		act(func() error { return platformSetYoutubeProfile(selected) })
	}
	autoYouTube.OnTapped = func() {
		act(func() error { _, err := tuneService(monitorCtx, "youtube", desktopTuneEnvironment(), 0); return err })
	}
	videoWarp.OnTapped = func() { act(startYouTubeWarp) }
	stopVideoWarp.OnTapped = func() { act(stopYouTubeWarp) }
	applyServices.OnTapped = func() {
		var selected []string
		for _, service := range serviceCatalog {
			if serviceChecks[service.ID].Checked {
				selected = append(selected, service.ID)
			}
		}
		if len(selected) == 0 {
			dialog.ShowInformation("Сервисы", "Выберите хотя бы один сервис", w)
			return
		}
		act(func() error { return platformSetServices(selected) })
	}
	saveSettings.OnTapped = func() {
		custom, excluded := strings.Fields(customDomains.Text), strings.Fields(excludeDomains.Text)
		if len(custom) > 100 || len(excluded) > 100 || len(normalizeDomains(custom)) != len(custom) || len(normalizeDomains(excluded)) != len(excluded) {
			dialog.ShowInformation("Домены", "Укажите до 100 разных доменов без https:// и путей", w)
			return
		}
		cfg := loadConfig(platformConfigPath())
		cfg.CustomDomains, cfg.ExcludeDomains = custom, excluded
		cfg.AutoHostlist, cfg.GameMode, cfg.AutoUpdate = autoHostlist.Checked, gameMode.Checked, autoUpdate.Checked
		cfg.AdaptiveEnabled = adaptiveEnable.Checked
		if cfg.Profiles == nil {
			cfg.Profiles = make(map[string]string)
		}
		cfg.Profiles["spotify"] = profileIDs[spotifyProfile.Selected]
		cfg.Profiles["generic"] = profileIDs[genericProfile.Selected]
		act(func() error { return platformApplyConfig(cfg) })
	}
	autoSpotify.OnTapped = func() {
		act(func() error { _, err := tuneService(monitorCtx, "spotify", desktopTuneEnvironment(), 0); return err })
	}
	autoDiscord.OnTapped = func() {
		act(func() error { _, err := tuneService(monitorCtx, "discord", desktopTuneEnvironment(), 0); return err })
	}
	applyDiscord.OnTapped = func() {
		selected := profileIDs[discordProfile.Selected]
		act(func() error {
			cfg := loadConfig(platformConfigPath())
			return platformApplyConfig(withServiceProfile(cfg, "discord", selected))
		})
	}
	applyDNS.OnTapped = func() {
		endpoint, enabled := strings.TrimSpace(dnsInput.Text), dnsEnable.Checked
		act(func() error { return platformSetDNS(endpoint, enabled) })
	}
	applyTelegramRoute.OnTapped = func() {
		selected := telegramRouteIDs[telegramRoute.Selected]
		act(func() error { return platformSetTelegramRoute(selected) })
	}
	telegramOpen.OnTapped = func() {
		cfg := loadConfig(platformConfigPath())
		platformOpenBrowser(telegramProxyURL(cfg.TelegramSecret))
	}
	telegramCopy.OnTapped = func() {
		cfg := loadConfig(platformConfigPath())
		w.Clipboard().SetContent(telegramProxyURL(cfg.TelegramSecret))
		dialog.ShowInformation("Telegram", "Ссылка подключения скопирована", w)
	}
	checkConnection.OnTapped = func() {
		act(func() error {
			result := systemDiagnostics()
			data, err := json.MarshalIndent(result, "", "  ")
			if err == nil {
				yesNo := func(value bool) string {
					if value {
						return "да"
					}
					return "нет"
				}
				endpoint := func(name string) string {
					check := result.Endpoints[name]
					if !check.Reachable {
						return "нет соединения (" + check.Error + ")"
					}
					return fmt.Sprintf("отвечает, HTTP %d", check.HTTPCode)
				}
				human := fmt.Sprintf("Служба: %s\nПроцессы движка: %d\nYouTube: %s\nВидеосервер Googlevideo напрямую: %s\nTelegram-прокси: %s\nНедавние ошибки медиа Telegram: %d\nСистемный DNS: %s\nДругие фильтры: %s\nVPN: %s",
					yesNo(result.Active), result.EngineProcesses, endpoint("youtube"), endpoint("video_server"), yesNo(result.TelegramReady), result.TelegramMediaErrors, yesNo(result.DNSActive), strings.Join(result.Conflicts, ", "), strings.Join(result.VPNInterfaces, ", "))
				human += "\nDiscord: " + endpoint("discord_gateway") + "\nМедиа Discord: " + endpoint("discord_media") + "\nSpotify: " + endpoint("spotify_resolver") + "\nАудиосервер Spotify: " + endpoint("spotify_media")
				if result.YouTubeWarpConnected {
					human += "\nВидеосервер через WARP: " + endpoint("video_server_via_warp")
				}
				if result.Endpoints["youtube"].Reachable && !result.Endpoints["video_server"].Reachable {
					human += "\n\nСайт YouTube отвечает, но пример видеосервера недоступен. Если соединение блокируется до TLS, переключение режима может не помочь."
				}
				fyne.Do(func() {
					report.SetText(human)
					reportJSON = string(data)
					copyReport.Enable()
				})
			}
			return err
		})
	}
	copyReport.OnTapped = func() {
		w.Clipboard().SetContent(reportJSON)
		dialog.ShowInformation("Проверка", "Отчёт скопирован", w)
	}
	repair.OnTapped = func() { act(platformRepair) }
	checkUpdates.OnTapped = func() {
		act(func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			info, err := checkUpdate(ctx)
			fyne.Do(func() {
				if err == nil && info.Available {
					installUpdate.Show()
					dialog.ShowInformation("Обновление", "Доступна версия "+info.Version, w)
				} else if err == nil {
					installUpdate.Hide()
					dialog.ShowInformation("Обновление", "Установлена актуальная версия", w)
				}
			})
			return err
		})
	}
	installUpdate.OnTapped = func() {
		act(func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			path, err := stageUpdate(ctx)
			if err != nil {
				return err
			}
			return launchInstaller(path)
		})
	}
	rollback.OnTapped = func() { act(rollbackUpdate) }

	connectionTab := container.NewVScroll(container.NewVBox(
		desktopSection("Подключение", state, detail, container.NewBorder(nil, nil, nil, refresh, primary), upgrade, adaptiveState),
		desktopSection("YouTube", profile, container.NewGridWithColumns(2, applyProfile, autoYouTube), widget.NewAccordion(widget.NewAccordionItem("Видеомаршрут", container.NewVBox(videoWarpState, videoWarp, stopVideoWarp)))),
		desktopSection("Discord", discordProfile, container.NewGridWithColumns(2, applyDiscord, autoDiscord)),
		desktopSection("Telegram", telegramState, container.NewGridWithColumns(2, telegramOpen, telegramCopy), telegramRoute, applyTelegramRoute),
	))
	servicesTab := container.NewBorder(container.NewVBox(serviceSearch, container.NewHBox(selectDefault, selectAll), serviceSummary), applyServices, nil, nil, container.NewVScroll(serviceList))
	settingsTab := container.NewVScroll(container.NewVBox(
		desktopSection("Свои домены", customDomains),
		desktopSection("Исключения", excludeDomains),
		desktopSection("Режим", mode, applyMode),
		desktopSection("Профили", widget.NewLabel("Spotify"), spotifyProfile, autoSpotify, widget.NewLabel("Остальные сервисы"), genericProfile),
		adaptiveEnable, widget.NewLabel("Подбор может кратко прервать соединения. WARP включается вручную."), autoHostlist, gameMode, autoUpdate, saveSettings, widget.NewSeparator(), remove,
	))
	dnsTab := container.NewVScroll(container.NewVBox(widget.NewCard("Свой DNS", "DoH или DoT", container.NewVBox(
		widget.NewLabel("Вставьте DoH-ссылку или имя DoT из кабинета PrivetDNS. Резервный DoH на 8443 поддерживается."), dnsInput, dnsEnable, dnsState, applyDNS,
	))))
	checkTab := container.NewBorder(container.NewVBox(checkConnection, copyReport, repair, checkUpdates, installUpdate, rollback), nil, nil, nil, container.NewVScroll(report))
	tabs := container.NewAppTabs(
		container.NewTabItemWithIcon("Подключение", theme.HomeIcon(), connectionTab),
		container.NewTabItemWithIcon("Сервисы", theme.ListIcon(), servicesTab),
		container.NewTabItemWithIcon("Настройки", theme.SettingsIcon(), settingsTab),
		container.NewTabItemWithIcon("DNS", theme.ComputerIcon(), dnsTab),
		container.NewTabItem("WARP", container.NewVScroll(desktopSection("Cloudflare WARP", widget.NewLabel("WARP работает вместе с PrivetZapret и сохраняет системный DNS."), warpState, container.NewGridWithColumns(2, warpConnect, warpDisconnect), warpDownload))),
		container.NewTabItemWithIcon("Проверка", theme.SearchIcon(), checkTab),
	)
	w.SetContent(container.NewBorder(desktopHeader(), nil, nil, nil, container.NewPadded(tabs)))
	renderServiceList("")
	updateView(status, true)
	refreshDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-refreshDone:
				return
			case <-ticker.C:
				latest := platformStatus()
				warpText := fullWarpStatus()
				fyne.Do(func() { updateView(latest, false); warpState.SetText(warpText) })
			}
		}
	}()
	closing := false
	w.SetCloseIntercept(func() {
		if closing {
			return
		}
		closing = true
		needsStop := status.Installed || status.Active
		state.SetText("Выключение…")
		go func() {
			stopMonitor()
			operationMu.Lock()
			defer operationMu.Unlock()
			var err error
			err = fullWarp.disconnect()
			if err == nil && needsStop {
				err = platformStop()
			}
			fyne.Do(func() {
				if err != nil {
					closing = false
					monitorCtx, stopMonitor = context.WithCancel(context.Background())
					go monitor.run(monitorCtx)
					updateView(platformStatus(), false)
					dialog.ShowError(err, w)
					return
				}
				clearLease()
				a.Quit()
			})
		}()
	})
	w.ShowAndRun()
	close(refreshDone)
	clearLease()
}
