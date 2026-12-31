package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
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
	w := desktopWindow(a, platformStatus(), true)
	w.ShowAndRun()
}

func desktopWindow(a fyne.App, status Status, live bool) fyne.Window {
	a.SetIcon(fyne.NewStaticResource("icon.svg", iconSVG))
	a.Settings().SetTheme(newPrivetTheme())
	w := a.NewWindow("PrivetZapret")
	w.Resize(fyne.NewSize(1010, 735))
	var operationMu sync.Mutex
	monitorCtx, stopMonitor := context.WithCancel(context.Background())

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
	if live && (status.Installed || status.Active) {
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
	refresh := widget.NewButtonWithIcon("", theme.ViewRefreshIcon(), nil)
	refresh.Importance = widget.LowImportance
	mode := widget.NewSelect([]string{"Совместимый", "Сбалансированный", "Сильный"}, nil)
	modeIDs := map[string]string{"Совместимый": "compatible", "Сбалансированный": "balanced", "Сильный": "strong"}
	modeNames := map[string]string{"compatible": "Совместимый", "balanced": "Сбалансированный", "strong": "Сильный"}
	profile := widget.NewSelect([]string{"Стандарт", "YouTube WS", "YouTube WS 2", "Разделение", "Альтернативный", "Без QUIC"}, nil)
	profileIDs := map[string]string{"Стандарт": "standard", "Разделение": "split", "Альтернативный": "alternative", "Без QUIC": "tcp", "YouTube WS": "ws", "YouTube WS 2": "ws-split"}
	profileNames := map[string]string{"standard": "Стандарт", "split": "Разделение", "alternative": "Альтернативный", "tcp": "Без QUIC", "ws": "YouTube WS", "ws-split": "YouTube WS 2"}
	applyMode := widget.NewButton("Применить режим", nil)
	applyProfile := widget.NewButton("Применить", nil)
	autoYouTube := widget.NewButton("Подобрать", nil)
	videoWarp := widget.NewButton("Открыть YouTube через WARP", nil)
	videoWarp.Importance = widget.HighImportance
	stopVideoWarp := widget.NewButton("Отключить видеомаршрут WARP", nil)
	videoWarpState := widget.NewLabel("")
	videoWarpState.Wrapping = fyne.TextWrapWord
	serviceChecks := make(map[string]*widget.Check)
	siteLabels := map[string]*widget.Label{}
	serviceTune := map[string]*widget.Button{}
	checkAll := widget.NewButtonWithIcon("Проверить все", theme.SearchIcon(), nil)
	catalogueState := caption("Проверка открывает публичные адреса сервисов. Вход, звонки, игры и воспроизведение проверяйте в приложении.")
	catalogueState.Wrapping = fyne.TextWrapWord
	serviceSearch := widget.NewEntry()
	serviceSearch.SetPlaceHolder("Найти по названию, категории или домену")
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
		siteLabels[service.ID] = caption(service.Description)
		if len(serviceProbeURLs(service.ID)) > 0 {
			serviceTune[service.ID] = widget.NewButton("Подобрать", nil)
		}
	}
	renderServiceList := func(query string) {
		query = strings.ToLower(strings.TrimSpace(query))
		objects := make([]fyne.CanvasObject, 0, len(serviceCatalog)+8)
		category := ""
		for _, service := range serviceCatalog {
			if query != "" && !strings.Contains(strings.ToLower(service.Name+" "+service.Category+" "+service.Description+" "+strings.Join(service.Domains, " ")), query) {
				continue
			}
			if service.Category != category {
				category = service.Category
				objects = append(objects, widget.NewLabelWithStyle(category, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
			}
			var tune fyne.CanvasObject
			if b := serviceTune[service.ID]; b != nil {
				tune = b
			}
			objects = append(objects, container.NewBorder(nil, nil, nil, tune, container.NewGridWithColumns(2, serviceChecks[service.ID], siteLabels[service.ID])))
		}
		if len(objects) == 0 {
			objects = append(objects, widget.NewLabel("Сервис не найден"))
		}
		serviceList.Objects = objects
		serviceList.Refresh()
	}
	serviceSearch.OnChanged = renderServiceList
	clearAll := widget.NewButton("Снять выбор", func() {
		for _, check := range serviceChecks {
			check.SetChecked(false)
		}
	})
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
	customDomains.SetMinRowsVisible(5)
	excludeDomains := widget.NewMultiLineEntry()
	excludeDomains.SetPlaceHolder("example.org — один домен в строке")
	excludeDomains.SetMinRowsVisible(4)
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
	autoDiscord := widget.NewButton("Подобрать", nil)
	applyDiscord := widget.NewButton("Применить", nil)
	dnsInput := widget.NewPasswordEntry()
	dnsInput.SetPlaceHolder("https://dns.example/dns-query или tls://dns.example")
	testDNS := widget.NewButtonWithIcon("Проверить", theme.SearchIcon(), nil)
	pasteDNS := widget.NewButtonWithIcon("Вставить", theme.ContentPasteIcon(), nil)
	resetDNS := widget.NewButton("Вернуть системный DNS", nil)
	dnsResult := caption("")
	dnsResult.Hide()
	dnsInput.OnChanged = func(string) { dnsResult.Hide() }
	dnsState := widget.NewLabel("")
	dnsState.Wrapping = fyne.TextWrapWord
	applyDNS := widget.NewButton("Включить DNS", nil)
	applyDNS.Importance = widget.HighImportance
	telegramState := widget.NewLabel("")
	telegramState.Wrapping = fyne.TextWrapWord
	telegramRoute := widget.NewSelect([]string{"Медиа (DC4 + резерв)", "Прямой (DC2 + DC4)", "Только резерв", "WebSocket без HTTP/2"}, nil)
	telegramRouteIDs := map[string]string{"Медиа (DC4 + резерв)": "media", "Прямой (DC2 + DC4)": "direct", "Только резерв": "cloudflare", "WebSocket без HTTP/2": "websocket"}
	telegramRouteNames := map[string]string{"media": "Медиа (DC4 + резерв)", "direct": "Прямой (DC2 + DC4)", "cloudflare": "Только резерв", "websocket": "WebSocket без HTTP/2"}
	applyTelegramRoute := widget.NewButton("Применить маршрут Telegram", nil)
	telegramOpen := widget.NewButton("Подключить в Telegram", nil)
	telegramCopy := widget.NewButton("Скопировать ссылку", nil)
	report := widget.NewLabel("Результат покажет состояние службы, Telegram и доступность сайтов и медиасерверов.")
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
	warpChoice := widget.NewSelect([]string{"Как в WARP", "MASQUE", "WireGuard"}, nil)
	warpChoice.SetSelectedIndex(0)
	warpViewState := warpView{Text: "Проверяем клиент Cloudflare…"}
	prepareWarp := widget.NewButton("Подготовить WARP", nil)
	saveDomains := widget.NewButtonWithIcon("Применить домены", theme.ConfirmIcon(), nil)
	saveDomains.Importance = widget.HighImportance
	domainCounts := caption("")
	domainChanged := func(string) {
		domains, skip, err := parseDomainLists(customDomains.Text, excludeDomains.Text)
		if err != nil {
			domainCounts.Importance = widget.DangerImportance
			domainCounts.SetText(err.Error())
			return
		}
		domainCounts.Importance = widget.LowImportance
		domainCounts.SetText(fmt.Sprintf("Своих доменов  %d / %d     ·     Исключений  %d / %d", len(domains), maxDomains, len(skip), maxDomains))
	}
	customDomains.OnChanged = domainChanged
	excludeDomains.OnChanged = domainChanged
	saveUpdates := widget.NewButton("Сохранить", nil)
	reopenButton := widget.NewButton("Открыть установленную версию", func() { upgrade.OnTapped() })
	reopenButton.Importance = widget.HighImportance
	reopenButton.Hide()
	updateNote := caption("Используются стабильные релизы с GitHub. Перед установкой проверяется SHA-256.")
	feedback := widget.NewLabel("")
	feedback.Importance = widget.SuccessImportance
	activity := widget.NewProgressBarInfinite()
	activity.Stop()
	activity.Hide()
	overview := caption("")
	versionState := caption("")
	busy := false
	firstLoad := true
	installing := false
	handoff := false

	updateView := func(s Status, loadFields bool) {
		prev := status
		status = s
		olderWindow := s.Installed && newerVersion(s.InstalledVersion, appVersion)
		if s.Active {
			state.SetText("Подключено")
			state.Importance = widget.SuccessImportance
			primary.SetIcon(theme.MediaStopIcon())
			primary.SetText("Выключить")
			primary.Importance = widget.MediumImportance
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
		if !s.Active {
			state.Importance = widget.MediumImportance
			primary.SetIcon(theme.MediaPlayIcon())
		}
		state.Refresh()
		primary.Refresh()
		installedVersionText := s.InstalledVersion
		if installedVersionText == "" {
			installedVersionText = "неизвестна"
		}
		versionState.SetText(fmt.Sprintf("Приложение  %s     ·     Служба  %s     ·     %s", appVersion, installedVersionText, s.Platform))
		if !s.Installed {
			versionState.SetText("Версия " + appVersion + "     ·     Служба ещё не установлена")
		}
		reopen := olderWindow || handoff
		upgrade.Hide()
		if reopen {
			reopenButton.Show()
			installUpdate.Hide()
			updateNote.SetText("Установлена версия " + installedVersionText + ". Перейдите в новое окно для управления службой.")
			detail.SetText("Версия службы изменилась. Перейдите в установленное приложение.")
			upgrade.SetText("Открыть установленную версию")
			upgrade.Show()
		} else if s.NeedsUpdate {
			detail.SetText("Установлена версия " + installedVersionText + ". Обновите службу до " + appVersion + ", чтобы применить новые правила.")
			if s.Active {
				upgrade.SetText("Обновить службу")
				upgrade.Show()
			}
		} else if !s.Installed {
			detail.SetText("Установите службу, чтобы применить настройки. Для первого запуска уже выбраны YouTube, Discord и Telegram.")
		} else if s.Active {
			detail.SetText("Закрытие окна остановит службу и вернёт прежний DNS.")
		} else {
			detail.SetText("Нажмите «Включить», чтобы запустить выбранные сервисы.")
		}
		if !busy {
			reopenButton.Enable()
			upgrade.Enable()
		} else {
			upgrade.Disable()
			reopenButton.Disable()
		}
		dnsInfo := "системный"
		if s.DNSActive {
			dnsInfo = "защищённый"
		} else if s.DNSEnabled {
			dnsInfo = "сохранён"
		}
		overview.SetText(fmt.Sprintf("%s    ·    Сервисов %d    ·    Свои домены %d    ·    DNS %s", modeNames[s.Mode], len(s.Services), len(s.CustomDomains), dnsInfo))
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
			if firstLoad || prev.Mode != s.Mode {
				mode.SetSelected(modeNames[s.Mode])
			}
			if firstLoad || prev.YoutubeProfile != s.YoutubeProfile {
				profile.SetSelected(profileNames[s.YoutubeProfile])
			}
			if firstLoad || prev.TelegramRoute != s.TelegramRoute {
				telegramRoute.SetSelected(telegramRouteNames[s.TelegramRoute])
			}
			if firstLoad || !slices.Equal(prev.Services, s.Services) {
				for id, check := range serviceChecks {
					check.SetChecked(hasService(s.Services, id))
				}
				refreshServiceSummary()
			}
			if firstLoad || prev.DNSURL != s.DNSURL {
				dnsInput.SetText(s.DNSURL)
			}
			if firstLoad || !slices.Equal(prev.CustomDomains, s.CustomDomains) {
				customDomains.SetText(strings.Join(s.CustomDomains, "\n"))
			}
			if firstLoad || !slices.Equal(prev.ExcludeDomains, s.ExcludeDomains) {
				excludeDomains.SetText(strings.Join(s.ExcludeDomains, "\n"))
			}
			if firstLoad || prev.AutoHostlist != s.AutoHostlist {
				autoHostlist.SetChecked(s.AutoHostlist)
			}
			if firstLoad || prev.GameMode != s.GameMode {
				gameMode.SetChecked(s.GameMode)
			}
			if firstLoad || prev.AutoUpdate != s.AutoUpdate {
				autoUpdate.SetChecked(s.AutoUpdate)
			}
			if firstLoad || prev.AdaptiveEnabled != s.AdaptiveEnabled {
				adaptiveEnable.SetChecked(s.AdaptiveEnabled)
			}
			for key, sel := range map[string]*widget.Select{"discord": discordProfile, "spotify": spotifyProfile, "generic": genericProfile} {
				if firstLoad || prev.Profiles[key] != s.Profiles[key] {
					name := profileNames[s.Profiles[key]]
					if name == "" {
						name = "Стандарт"
					}
					sel.SetSelected(name)
				}
			}
			firstLoad = false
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
		allowed := s.Installed && !s.NeedsUpdate && !busy && !reopen
		setEnabled := func(b fyne.Disableable, ok bool) {
			if ok {
				b.Enable()
			} else {
				b.Disable()
			}
		}
		warpState.SetText(warpViewState.Text)
		if warpViewState.Installed {
			warpDownload.Hide()
		} else {
			warpDownload.Show()
		}
		setEnabled(warpConnect, warpViewState.Ready && !busy && !reopen)
		setEnabled(warpDisconnect, !busy && fullWarp.owned())
		setEnabled(warpChoice, !busy && !fullWarp.owned())
		if hasService(s.Services, "warp") && s.Active {
			prepareWarp.Hide()
		} else {
			prepareWarp.Show()
		}
		setEnabled(prepareWarp, allowed)
		setEnabled(primary, !busy && !reopen)
		setEnabled(refresh, !busy)
		setEnabled(remove, !busy && s.Installed && !reopen)
		setEnabled(checkUpdates, !busy && !reopen)
		setEnabled(installUpdate, !busy && s.Installed && !reopen)
		setEnabled(checkConnection, !busy)
		setEnabled(checkAll, !busy)
		for id, b := range serviceTune {
			setEnabled(b, allowed && s.Active && hasService(s.Services, id))
		}
		setEnabled(testDNS, !busy)
		setEnabled(pasteDNS, !busy)
		setEnabled(resetDNS, allowed && s.DNSEnabled)
		for _, b := range []*widget.Button{saveDomains, applyMode, applyProfile, applyServices, applyDNS, applyTelegramRoute, repair, saveSettings, applyDiscord, saveUpdates} {
			setEnabled(b, allowed)
		}
		if s.Installed && !s.Active {
			applyDNS.SetText("Сохранить до запуска")
		} else {
			applyDNS.SetText("Применить DNS")
		}
		if s.DNSEnabled && !s.Active {
			dnsState.SetText("DNS сохранён. Он включится при запуске службы.")
		}
		if !s.Installed {
			dnsState.SetText("Проверка доступна сразу. Для применения установите службу в разделе «Подключение».")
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
		if s.RollbackAvailable && !busy && !reopen {
			rollback.Show()
			rollback.Enable()
		} else {
			rollback.Disable()
			if !s.RollbackAvailable || reopen {
				rollback.Hide()
			}
		}
		if !hasService(s.Services, "youtube") {
			applyProfile.Disable()
		}
		if !hasService(s.Services, "telegram") {
			applyTelegramRoute.Disable()
		}
		if !allowed {
			autoYouTube.Disable()
			autoSpotify.Disable()
			autoDiscord.Disable()
		}
		if !hasService(s.Services, "discord") {
			applyDiscord.Disable()
		}
		setEnabled(dnsInput, !busy)
		if !s.DNSSupported && s.Installed {
			applyDNS.Disable()
			dnsState.SetText("Системный DNS недоступен в этой конфигурации")
		}
		if busy {
			activity.Show()
			activity.Start()
		} else {
			activity.Stop()
			activity.Hide()
		}

	}
	act := func(work func() error) {
		if !live || busy || !operationMu.TryLock() {
			return
		}
		busy = true
		feedback.SetText("Выполняется…")
		updateView(status, false)
		go func() {
			err := work()
			latest := platformStatus()
			fyne.Do(func() {
				operationMu.Unlock()
				busy = false
				if installing && err == nil {
					handoff = true
				}
				installing = false
				if err == nil {
					feedback.SetText("Готово  ·  " + time.Now().Format("15:04"))
				} else {
					feedback.SetText("")
				}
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
				return errors.Join(fullWarp.disconnect(), platformStop())
			}
			if err := ensureLease(); err != nil {
				return err
			}
			if !installed || needsUpdate {
				return fullWarp.withPausedTunnel(func() error { return platformInstall(selectedMode) })
			}
			return fullWarp.withPausedTunnel(platformStart)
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
	if live {
		go monitor.run(monitorCtx)
	}
	upgrade.OnTapped = func() {
		if handoff || newerVersion(status.InstalledVersion, appVersion) {
			clearLease()
			if err := openInstalled(); err != nil {
				_ = ensureLease()
				dialog.ShowError(err, w)
				return
			}
			stopMonitor()
			a.Quit()
			return
		}
		selectedMode := modeIDs[mode.Selected]
		act(func() error {
			if err := ensureLease(); err != nil {
				return err
			}
			return fullWarp.withPausedTunnel(func() error { return platformInstall(selectedMode) })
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
	prepare := func() error {
		cfg := loadConfig(platformConfigPath())
		if !hasService(cfg.Services, "warp") {
			cfg.Services = normalizeServices(append(cfg.Services, "warp"))
			if err := platformApplyConfig(cfg); err != nil {
				return err
			}
		}
		if !platformStatus().Active {
			if err := ensureLease(); err != nil {
				return err
			}
			return fullWarp.withPausedTunnel(platformStart)
		}
		return nil
	}
	prepareWarp.OnTapped = func() { act(prepare) }
	warpConnect.OnTapped = func() {
		protocol := warpProtocol(warpChoice.Selected)
		canPrepare := status.Installed && !status.NeedsUpdate
		act(func() error {
			if youtubeWarpOwned() {
				if err := stopYouTubeWarp(); err != nil {
					return err
				}
			}
			if canPrepare {
				if err := prepare(); err != nil {
					return err
				}
			}
			return fullWarp.connectWith(protocol)
		})
	}
	warpDisconnect.OnTapped = func() { act(fullWarp.disconnect) }
	refresh.OnTapped = func() { act(func() error { return nil }) }
	for id, button := range serviceTune {
		button.OnTapped = func() {
			act(func() error {
				ctx, cancel := context.WithTimeout(monitorCtx, 90*time.Second)
				defer cancel()
				env := desktopTuneEnvironment()
				probe := env.Probe
				var http3Only bool
				env.Probe = func(ctx context.Context, cfg Config, service string) serviceHealth {
					result := probe(ctx, cfg, service)
					if service == id {
						http3Only = result.HTTP3Only
					}
					return result
				}
				chosen, err := tuneService(ctx, id, env, 0)
				fyne.Do(func() {
					if err == nil {
						siteLabels[id].Importance = widget.SuccessImportance
						siteLabels[id].SetText("Профиль · " + profileNames[chosen])
						if id == "youtube" {
							msg := "Сайт и видеосервер ответили. Профиль «" + profileNames[chosen] + "»."
							if http3Only {
								msg = "Профиль «" + profileNames[chosen] + "». Видеосервер ответил только по HTTP/3. Если ролики идут, менять профиль не нужно."
							}
							dialog.ShowInformation("Проверка YouTube", msg, w)
						}
					}
				})
				return err
			})
		}
	}
	checkAll.OnTapped = func() {
		youtubeProfile := status.YoutubeProfile
		act(func() error {
			fyne.Do(func() { catalogueState.SetText("Проверяем публичные адреса…") })
			results := checkCatalogue(monitorCtx, serviceCatalog, youtubeProfile, func(r siteResult) {
				fyne.Do(func() {
					l := siteLabels[r.Service.ID]
					l.Importance = widget.WarningImportance
					if r.available() {
						l.Importance = widget.SuccessImportance
					}
					l.SetText(r.summary())
				})
			})
			fyne.Do(func() {
				catalogueState.SetText(catalogueSummary(results) + "\nОтвет сайта не подтверждает работу звонков, игр или видео.")
			})
			return nil
		})
	}
	applyMode.OnTapped = func() { selected := modeIDs[mode.Selected]; act(func() error { return platformSetMode(selected) }) }
	applyProfile.OnTapped = func() {
		selected := profileIDs[profile.Selected]
		act(func() error { return platformSetYoutubeProfile(selected) })
	}
	autoYouTube.OnTapped = serviceTune["youtube"].OnTapped
	videoWarp.OnTapped = func() { act(startYouTubeWarp) }
	stopVideoWarp.OnTapped = func() { act(stopYouTubeWarp) }
	applyServices.OnTapped = func() {
		var selected []string
		for _, service := range serviceCatalog {
			if serviceChecks[service.ID].Checked {
				selected = append(selected, service.ID)
			}
		}
		if len(selected) == 0 && len(status.CustomDomains) == 0 {
			dialog.ShowInformation("Сервисы", "Выберите сервис или сначала сохраните свой домен.", w)
			return
		}
		act(func() error { return platformSetServices(selected) })
	}
	saveDomains.OnTapped = func() {
		custom, excluded, err := parseDomainLists(customDomains.Text, excludeDomains.Text)
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		act(func() error {
			cfg := loadConfig(platformConfigPath())
			cfg.CustomDomains, cfg.ExcludeDomains = custom, excluded
			if err := platformApplyConfig(cfg); err != nil {
				return err
			}
			fyne.Do(func() {
				customDomains.SetText(strings.Join(custom, "\n"))
				excludeDomains.SetText(strings.Join(excluded, "\n"))
			})
			return nil
		})
	}
	saveUpdates.OnTapped = func() {
		auto := autoUpdate.Checked
		act(func() error {
			cfg := loadConfig(platformConfigPath())
			cfg.AutoUpdate = auto
			return saveConfigValue(platformConfigPath(), cfg)
		})
	}
	saveSettings.OnTapped = func() {
		cfg := loadConfig(platformConfigPath())
		cfg.AutoHostlist, cfg.GameMode = autoHostlist.Checked, gameMode.Checked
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
	if runtime.GOOS == "windows" {
		tuneChat := serviceTune["discord"].OnTapped
		autoDiscord.OnTapped = func() {
			direct := loadConfig(platformConfigPath()).DiscordVoiceDirect
			showDiscordOptions(w, direct, tuneChat, func() {
				act(func() error {
					cfg := loadConfig(platformConfigPath())
					cfg.DiscordVoiceDirect = !direct
					return platformApplyConfig(cfg)
				})
			})
		}
		serviceTune["discord"].OnTapped = autoDiscord.OnTapped
	}
	applyDiscord.OnTapped = func() {
		selected := profileIDs[discordProfile.Selected]
		act(func() error {
			cfg := loadConfig(platformConfigPath())
			return platformApplyConfig(withServiceProfile(cfg, "discord", selected))
		})
	}
	pasteDNS.OnTapped = func() { dnsInput.SetText(strings.TrimSpace(w.Clipboard().Content())) }
	testDNS.OnTapped = func() {
		raw := dnsInput.Text
		act(func() error {
			elapsed, err := probeDNS(raw)
			fyne.Do(func() {
				if err != nil {
					dnsResult.Importance = widget.DangerImportance
					dnsResult.SetText(err.Error())
				} else {
					dnsResult.Importance = widget.SuccessImportance
					dnsResult.SetText(fmt.Sprintf("Сервер ответил за %d мс. Системные настройки сохранены без изменений.", elapsed.Milliseconds()))
				}
				dnsResult.Show()
			})
			return err
		})
	}
	applyDNS.OnTapped = func() { raw := dnsInput.Text; act(func() error { return platformSetDNS(raw, true) }) }
	resetDNS.OnTapped = func() { saved := status.DNSURL; act(func() error { return platformSetDNS(saved, false) }) }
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
						return check.Error
					}
					if check.HTTP3Only {
						return "ответил по HTTP/3, проверка TCP не прошла"
					}
					return fmt.Sprintf("отвечает, HTTP %d", check.HTTPCode)
				}
				human := fmt.Sprintf("Служба: %s\nПроцессы движка: %d\nYouTube: %s\nВидеосервер Googlevideo напрямую: %s\nTelegram-прокси: %s\nНедавние ошибки медиа Telegram: %d\nСистемный DNS: %s\nДругие фильтры: %s\nVPN: %s",
					yesNo(result.Active), result.EngineProcesses, endpoint("youtube"), endpoint("video_server"), yesNo(result.TelegramReady), result.TelegramMediaErrors, yesNo(result.DNSActive), strings.Join(result.Conflicts, ", "), strings.Join(result.VPNInterfaces, ", "))
				human += "\nWARP: " + result.Warp + "\nСвои домены: " + fmt.Sprint(result.DomainCount) + " · исключения: " + fmt.Sprint(result.ExcludeCount)
				human += "\nDiscord: " + endpoint("discord_gateway") + "\nМедиа Discord: " + endpoint("discord_media") + "\nSpotify: " + endpoint("spotify_resolver") + "\nАудиосервер Spotify: " + endpoint("spotify_media")
				if runtime.GOOS == "windows" {
					cfg := loadConfig(platformConfigPath())
					if hasService(cfg.Services, "discord") {
						human += "\nГолос Discord: " + discordVoiceLabel(cfg.DiscordVoiceDirect) + ". Звук проверяется в канале."
					}
				}
				if result.YouTubeWarpConnected {
					human += "\nВидеосервер через WARP: " + endpoint("video_server_via_warp")
				}
				if result.Endpoints["youtube"].Reachable && !result.Endpoints["video_server"].Reachable {
					human += "\n\nСайт YouTube отвечает. Проверка видеосервера для этой сети не прошла."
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
	repair.OnTapped = func() {
		act(func() error {
			if err := ensureLease(); err != nil {
				return err
			}
			return fullWarp.withPausedTunnel(platformRepair)
		})
	}
	checkUpdates.OnTapped = func() {
		act(func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
			defer cancel()
			info, err := checkUpdate(ctx)
			fyne.Do(func() {
				installUpdate.Hide()
				if err != nil {
					updateNote.SetText("Нет ответа от GitHub. Проверьте соединение и повторите попытку.")
				} else if info.Available {
					updateNote.SetText("Доступна версия " + info.Version + ". При установке соединение может ненадолго прерваться.")
					installUpdate.Show()
				} else {
					updateNote.SetText("Последний стабильный релиз " + info.Version + ". Для этой версии обновлений нет.")
				}
			})
			return err
		})
	}
	runInstall := func(rollback bool) {
		act(func() error {
			fyne.DoAndWait(func() { installing = true })
			if rollback {
				return fullWarp.withPausedTunnel(rollbackUpdate)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			return installLatest(ctx)
		})
	}
	installUpdate.OnTapped = func() { runInstall(false) }
	rollback.OnTapped = func() {
		dialog.ShowConfirm("Вернуть предыдущую версию?", "Служба перезапустится с сохранёнными настройками.", func(ok bool) {
			if ok {
				runInstall(true)
			}
		}, w)
	}

	primary.SetIcon(theme.MediaPlayIcon())
	remove.Importance = widget.DangerImportance
	saveSettings.Importance = widget.HighImportance
	checkConnection.Importance = widget.HighImportance
	installUpdate.Importance = widget.HighImportance
	updateButtons := container.NewHBox(checkUpdates, installUpdate)
	intro := surface(container.NewVBox(
		container.NewBorder(nil, nil, container.NewHBox(state, refresh), primary),
		overview, widget.NewSeparator(), detail, upgrade))
	connectionTab := container.NewVScroll(container.NewVBox(
		intro,
		container.NewGridWithColumns(2,
			desktopSection("YouTube", profile, container.NewGridWithColumns(2, applyProfile, autoYouTube)),
			desktopSection("Discord", discordProfile, container.NewGridWithColumns(2, applyDiscord, autoDiscord))),
		desktopSection("Telegram", telegramState, container.NewGridWithColumns(2, telegramOpen, telegramCopy),
			widget.NewAccordion(widget.NewAccordionItem("Маршрут Telegram", container.NewVBox(telegramRoute, applyTelegramRoute)))),
		desktopSection("Автоподбор профилей", adaptiveState),
	))
	servicesTab := surface(container.NewBorder(container.NewVBox(container.NewBorder(nil, nil, nil, checkAll, serviceSearch),
		container.NewBorder(nil, nil, container.NewHBox(selectDefault, selectAll, clearAll), serviceSummary), widget.NewSeparator()),
		container.NewVBox(widget.NewSeparator(), applyServices), nil, nil, container.NewVScroll(container.NewVBox(catalogueState, serviceList))))
	domainsTab := container.NewVScroll(container.NewVBox(
		desktopSection("Свои домены", caption("Вставьте адреса сайтов или ссылки. Путь и повторы уберутся автоматически. Поддомены входят в правило."), customDomains),
		desktopSection("Исключения", caption("Эти сайты будут открываться напрямую. Можно исключить отдельный поддомен."), excludeDomains),
		surface(container.NewBorder(nil, nil, nil, saveDomains, domainCounts))))
	settingsTab := container.NewVScroll(container.NewVBox(
		desktopSection("Режим работы", caption("Начните со сбалансированного. Если другие сайты работают нестабильно, попробуйте совместимый."), container.NewBorder(nil, nil, nil, applyMode, mode)),
		desktopSection("Профили сервисов", widget.NewLabel("Spotify"), container.NewBorder(nil, nil, nil, autoSpotify, spotifyProfile), widget.NewLabel("Другие сервисы и свои домены"), genericProfile),
		desktopSection("Автоматизация", adaptiveEnable, caption("Во время подбора связь может ненадолго прерваться."), autoHostlist, gameMode, saveSettings),
		desktopSection("Удаление", caption("Служба остановится, прежний DNS восстановится, настройки программы будут удалены."), container.NewHBox(remove))))
	dnsTab := container.NewVScroll(container.NewVBox(
		desktopSection("Системный DNS", dnsState, widget.NewSeparator(),
			caption("Скопируйте персональную ссылку DoH или имя DoT из кабинета PrivetDNS. Можно использовать свой сервер."),
			container.NewBorder(nil, nil, nil, pasteDNS, dnsInput), dnsResult,
			container.NewBorder(nil, nil, container.NewHBox(testDNS, applyDNS), resetDNS)),
		desktopSection("Как работают запросы", caption("С личным адресом PrivetDNS через защищённый DNS идут поддерживаемые сайты и ваши домены. Для остальных используется DNS сети. Исключения имеют приоритет."),
			caption("Перед применением программа проверит сервер. Если туннель WARP запущен здесь, он ненадолго отключится и подключится снова.")),
	))
	warpTab := container.NewVBox(
		desktopSection("Cloudflare WARP", warpState, widget.NewSeparator(),
			caption("Туннель направляет трафик устройства через Cloudflare. DNS остаётся системным, включая выбранный здесь PrivetDNS."),
			container.NewBorder(nil, nil, widget.NewLabel("Протокол"), nil, warpChoice),
			container.NewGridWithColumns(2, warpConnect, warpDisconnect)),
		desktopSection("Первый запуск", caption("Подготовка добавит служебные домены Cloudflare и запустит PrivetZapret. Затем установите WARP и завершите регистрацию в официальном клиенте."),
			container.NewHBox(prepareWarp, warpDownload),
			caption("При подключении подготовка выполняется автоматически, если служба установлена. Если сеть не пропускает один протокол, попробуйте другой.")))
	if runtime.GOOS == "linux" {
		warpTab.Add(desktopSection("Только YouTube", videoWarpState, container.NewHBox(videoWarp, stopVideoWarp)))
	}
	checkTab := container.NewVScroll(container.NewVBox(
		desktopSection("Проверка соединения", container.NewHBox(checkConnection, copyReport), report),
		desktopSection("Восстановление", caption("Перезапускает службу и применяет сохранённые настройки."), container.NewHBox(repair))))
	updatesTab := container.NewVScroll(container.NewVBox(
		desktopSection("Версия программы", versionState, updateNote, updateButtons, reopenButton),
		desktopSection("Автообновление", autoUpdate, caption("При открытом окне программа проверяет стабильные релизы и устанавливает новые версии. Во время установки связь может прерваться."), container.NewHBox(saveUpdates)),
		rollback))
	w.SetContent(desktopShell(w, feedback, activity,
		desktopPage{"Подключение", theme.HomeIcon(), connectionTab},
		desktopPage{"Сервисы", theme.ListIcon(), servicesTab},
		desktopPage{"Домены", theme.DocumentIcon(), domainsTab},
		desktopPage{"DNS", theme.StorageIcon(), dnsTab},
		desktopPage{"WARP", theme.RadioButtonCheckedIcon(), container.NewVScroll(warpTab)},
		desktopPage{"Диагностика", theme.SearchIcon(), checkTab},
		desktopPage{"Обновления", theme.DownloadIcon(), updatesTab},
		desktopPage{"Настройки", theme.SettingsIcon(), settingsTab},
	))
	renderServiceList("")
	domainChanged("")
	updateView(status, true)
	if !live {
		stopMonitor()
		return w
	}
	refreshDone := make(chan struct{})
	var once sync.Once
	shutdown := func() { once.Do(func() { close(refreshDone); stopMonitor(); clearLease() }) }
	w.SetOnClosed(shutdown)
	closing := false
	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		auto := time.NewTimer(2 * time.Minute)
		defer auto.Stop()
		for {
			select {
			case <-refreshDone:
				return
			default:
			}
			warp := currentWarpView()
			latest := platformStatus()
			fyne.Do(func() {
				if !busy && !closing {
					warpViewState = warp
					updateView(latest, false)
				}
			})
			select {
			case <-refreshDone:
				return
			case <-ticker.C:
			case <-auto.C:
				auto.Reset(12 * time.Hour)
				if !loadConfig(platformConfigPath()).AutoUpdate {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
				info, err := checkUpdate(ctx)
				cancel()
				fyne.Do(func() {
					if err != nil {
						updateNote.SetText("Не удалось проверить обновления автоматически. Доступна ручная проверка.")
						return
					}
					if info.Available && status.AutoUpdate && status.Installed && !status.NeedsUpdate && !busy && !closing && !handoff {
						runInstall(false)
					}
				})
			}
		}
	}()
	w.SetCloseIntercept(func() {
		if closing || busy {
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
			if needsStop {
				err = errors.Join(err, platformStop())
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
	return w
}

func discordVoiceLabel(direct bool) string {
	if direct {
		return "напрямую"
	}
	return "через PrivetZapret"
}

func showDiscordOptions(w fyne.Window, direct bool, tuneChat, switchVoice func()) {
	var options dialog.Dialog
	action := "Подключить голос напрямую"
	hint := "Если в канале нет звука, попробуйте прямое соединение и зайдите в канал снова."
	if direct {
		action = "Вернуть голос через PrivetZapret"
		hint = "Если звук не появился, верните стандартный режим и зайдите в канал снова."
	}
	voice := widget.NewButton(action, func() { options.Hide(); switchVoice() })
	voice.Importance = widget.HighImportance
	chat := widget.NewButton("Подобрать профиль чата", func() { options.Hide(); tuneChat() })
	content := container.NewVBox(
		inset(2, 6, typeLine("Голосовой канал", 17, ink, true)),
		caption("Сейчас "+discordVoiceLabel(direct)+". "+hint),
		voice,
		inset(8, 0, widget.NewSeparator()),
		inset(2, 6, typeLine("Чат и файлы", 17, ink, true)),
		caption("Автоподбор проверит доступ к чату и вложениям. Настройка голоса сохранится."),
		chat,
	)
	options = dialog.NewCustom("Discord", "Закрыть", content, w)
	options.Resize(fyne.NewSize(440, 380))
	options.Show()
}
