package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"reflect"
	"time"
)

var errTuningChanged = errors.New("настройки или подключение изменились; подбор остановлен")

type serviceHealth struct {
	HTTP3Only bool
	Healthy   bool
	Failure   string
}

func serviceProbeURLs(service string) []string {
	switch service {
	case "youtube":
		return []string{youtubeSamplePage}
	case "discord":
		return []string{"https://discord.com/api/v10/gateway", discordMediaProbeURL}
	case "spotify":
		return []string{spotifyResolverProbeURL, "https://accounts.spotify.com/", spotifyMediaProbeURL}
	case "soundcloud":
		return []string{soundcloudMediaProbeURL, "https://soundcloud.com/"}
	}
	if item, ok := serviceByID(service); ok && service != "telegram" && service != "warp" {
		return []string{catalogueURL(item)}
	}
	return nil
}

func newProbeClient() *http.Client {
	return &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{
		Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		TLSHandshakeTimeout: 2 * time.Second, DisableKeepAlives: true,
	}, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
}

// Across all checks, at most three public test connections are in flight.
// No cookies, user URLs, or browsing history are examined.
var probeSlots = make(chan struct{}, 3)

func probeService(ctx context.Context, cfg Config, service string) serviceHealth {
	urls := serviceProbeURLs(service)
	if len(urls) == 0 {
		return serviceHealth{Failure: "unsupported"}
	}
	client := newProbeClient()
	defer client.CloseIdleConnections()
	if service == "youtube" {
		return youtubeHealth(checkYouTubeProfile(ctx, client, cfg.YoutubeProfile))
	}
	results := make(chan EndpointCheck, len(urls))
	for _, address := range urls {
		go func(address string) {
			check := autoTuneProbeContext(ctx, client, address, false)
			if usableProbe(service, address, check) {
				check.Failure = ""
			} else if check.Reachable {
				check.Failure = "http"
			}
			results <- check
		}(address)
	}
	priority := map[string]int{"": 0, "tls": 1, "tcp": 2, "connect": 2, "http": 3, "certificate": 4, "dns": 5, "canceled": 6}
	health := serviceHealth{Healthy: true}
	for range urls {
		check := <-results
		if check.Failure != "" {
			health.Healthy = false
			if priority[check.Failure] > priority[health.Failure] {
				health.Failure = check.Failure
			}
		}
	}
	return health
}

func currentServiceProfile(cfg Config, service string) string {
	if service == "youtube" {
		return normalizeYoutubeProfile(cfg.YoutubeProfile)
	}
	if value := cfg.Profiles[service]; value != "" {
		return value
	}
	if value := cfg.Profiles["generic"]; value != "" {
		return value
	}
	return "standard"
}

func withServiceProfile(cfg Config, service, profile string) Config {
	cfg.Profiles = normalizeProfiles(cfg.Profiles)
	if service == "youtube" {
		cfg.YoutubeProfile = profile
	} else {
		cfg.Profiles[service] = profile
	}
	return cfg
}

type tuneEnvironment struct {
	Load     func() Config
	Ready    func() bool
	Network  func() string
	Apply    func(Config) error
	Validate func(context.Context, Config) error
	Probe    func(context.Context, Config, string) serviceHealth
	History  string
}

func desktopTuneEnvironment() tuneEnvironment {
	return tuneEnvironment{
		Load:    func() Config { return loadConfig(platformConfigPath()) },
		Ready:   func() bool { s := platformStatus(); return s.Active && !s.NeedsUpdate },
		Network: networkFingerprint, Apply: platformApplyConfig, Validate: validateStrategy,
		Probe: probeService, History: profileHistoryPath(),
	}
}

func autoTune(service string) (string, error) {
	return tuneService(context.Background(), service, desktopTuneEnvironment(), 0)
}

// A zero budget is a manual request. Automatic recovery has a small budget;
// its caller serializes mutations with all desktop actions.
func tuneService(ctx context.Context, service string, env tuneEnvironment, budget int) (chosen string, err error) {
	if !env.Ready() {
		return "", errors.New("сначала запустите актуальную версию PrivetZapret")
	}
	original := env.Load()
	current := currentServiceProfile(original, service)
	if !hasService(original.Services, service) || len(serviceProbeURLs(service)) == 0 {
		return current, errors.New("сервис не выбран или не поддерживает подбор")
	}
	network := env.Network()
	if network == "" {
		return current, errors.New("нет активного подключения к интернету")
	}
	active := original
	changed, committed := false, false
	applyFailed := false
	defer func() {
		if changed && !committed {
			// An external configuration edit wins. The UI itself serializes
			// all actions, but a second process must not lose its settings.
			if !applyFailed && !reflect.DeepEqual(env.Load(), active) {
				err = errors.Join(err, errTuningChanged)
				return
			}
			if restoreErr := env.Apply(original); restoreErr != nil {
				err = errors.Join(err, errors.New("не удалось вернуть прежние настройки: "+restoreErr.Error()))
			}
		}
	}()
	unchanged := func() bool { return env.Ready() && reflect.DeepEqual(env.Load(), active) && env.Network() == network }
	baseline := env.Probe(ctx, original, service)
	rememberProfile(env.History, network, service, current, baseline, time.Now())
	if ctx.Err() != nil {
		return current, ctx.Err()
	}
	if baseline.Healthy {
		return current, nil
	}
	// A browser stuck in TCP-only mode can recover on a QUIC-capable
	// profile even if the cache never completes a TCP handshake.
	standardOnly := baseline.Failure == "video-tcp" && service == "youtube" && current == "tcp"
	if baseline.Failure == "video-tcp" && !standardOnly {
		return current, errVideoRoute
	}
	if !standardOnly && baseline.Failure != "tls" && baseline.Failure != "video-tls" && baseline.Failure != "tcp" && baseline.Failure != "connect" {
		return current, errors.New(failureExplanation(baseline.Failure))
	}
	type guard struct {
		id         string
		requireTCP bool
	}
	var guards []guard
	for _, other := range original.Services {
		// Keep the four media sentinels. Probing every site on each candidate
		// would multiply the cost of a single change by the whole catalogue.
		if other == service || !isMediaProbe(other) {
			continue
		}
		previous := env.Probe(ctx, original, other)
		if previous.Healthy {
			// A change for another service can switch the entire engine.
			// Preserve a working TCP route for browsers without HTTP/3.
			guards = append(guards, guard{id: other, requireTCP: other == "youtube" && !previous.HTTP3Only})
		}
	}
	attempts := 0
	validated := 0
	lastFailure := baseline.Failure
	choices := rankedProfiles(env.History, network, service, current, time.Now())
	if standardOnly {
		choices = []string{"standard"}
	}
	for _, profile := range choices {
		if budget > 0 && attempts >= budget {
			break
		}
		if ctx.Err() != nil {
			return current, ctx.Err()
		}
		if !unchanged() {
			return current, errTuningChanged
		}
		candidate := withServiceProfile(original, service, profile)
		attempts++
		if err := env.Validate(ctx, candidate); err != nil {
			rememberProfile(env.History, network, service, profile, serviceHealth{Failure: "invalid"}, time.Now())
			continue
		}
		if ctx.Err() != nil || !unchanged() {
			return current, errTuningChanged
		}
		validated++
		changed = true
		applyFailed = true
		if err := env.Apply(candidate); err != nil {
			return current, err
		}
		active = env.Load()
		applyFailed = false
		healthy := true
		for round := 0; round < 2; round++ {
			result := env.Probe(ctx, candidate, service)
			rememberProfile(env.History, network, service, profile, result, time.Now())
			if !result.Healthy {
				lastFailure = result.Failure
				healthy = false
				break
			}
		}
		if healthy {
			for _, other := range guards {
				check := env.Probe(ctx, candidate, other.id)
				if !check.Healthy || (other.requireTCP && check.HTTP3Only) {
					lastFailure = "regression"
					healthy = false
					rememberProfile(env.History, network, service, profile, serviceHealth{Failure: "regression"}, time.Now())
					break
				}
			}
		}
		if ctx.Err() != nil {
			return current, ctx.Err()
		}
		if !unchanged() {
			return current, errTuningChanged
		}
		if healthy {
			committed = true
			return profile, nil
		}
	}
	if validated == 0 {
		return current, errors.New("движок не принял ни один из проверенных профилей. Настройки сохранены.")
	}
	if lastFailure == "video-tls" {
		return current, errVideoTLS
	}
	if lastFailure == "video-tcp" {
		return current, errVideoRoute
	}
	return current, errors.New(failureExplanation(lastFailure))
}

func failureExplanation(failure string) string {
	switch failure {
	case "video-tls":
		return "Видеосервер YouTube не завершил TLS-соединение."
	case "video-tcp":
		return errVideoRoute.Error()
	case "video-discovery":
		return "YouTube не указал видеосервер для тестового ролика. Профиль сохранён."
	case "video-http":
		return "Видеосервер ответил с ошибкой. Профиль сохранён."
	case "regression":
		return "С другим профилем перестаёт отвечать один из выбранных сервисов. Возвращён прежний профиль."
	case "dns":
		return "DNS не разрешает имя; профиль обхода сохранён"
	case "certificate":
		return "ошибка сертификата TLS; профиль обхода сохранён"
	case "tcp", "connect":
		return "TCP-соединение недоступно; проверьте сеть или выберите WARP вручную"
	case "http":
		return "сервис вернул ограничение или ошибку HTTP; профиль обхода сохранён"
	case "tls":
		return "не удалось установить TLS-соединение"
	default:
		return "проверка не завершена; профиль обхода сохранён"
	}
}

func usableProbe(service, url string, check EndpointCheck) bool {
	if !check.Reachable {
		return false
	}
	if url == "https://www.youtube.com/generate_204" {
		return check.HTTPCode == 204
	}
	if url == spotifyResolverProbeURL || url == "https://discord.com/api/v10/gateway" {
		return check.HTTPCode == 200
	}
	if service != "spotify" && service != "soundcloud" && service != "discord" && service != "youtube" {
		return check.HTTPCode >= 200 && check.HTTPCode < 400
	}
	// Login and site roots legitimately redirect (notably Spotify). The
	// client does not follow them, so a 3xx still proves this host answered.
	return check.HTTPCode >= 200 && check.HTTPCode < 400 || check.HTTPCode == 403 || check.HTTPCode == 404
}

func autoTuneProbe(client *http.Client, address string, retryHandshake bool) EndpointCheck {
	return autoTuneProbeContext(context.Background(), client, address, retryHandshake)
}

func autoTuneProbeContext(ctx context.Context, client *http.Client, address string, retryHandshake bool) EndpointCheck {
	result := checkEndpointContext(ctx, client, address)
	if retryHandshake && !result.Reachable && ctx.Err() == nil && (result.Failure == "tcp" || result.Failure == "tls" || result.Failure == "connect") {
		client.CloseIdleConnections()
		return checkEndpointContext(ctx, client, address)
	}
	return result
}

func isMediaProbe(service string) bool {
	switch service {
	case "youtube", "discord", "spotify", "soundcloud":
		return true
	}
	return false
}
