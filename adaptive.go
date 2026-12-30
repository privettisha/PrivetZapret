package main

import (
	"context"
	"reflect"
	"sync"
	"time"
)

type AdaptiveReport struct {
	Message   string `json:"message"`
	Service   string `json:"service,omitempty"`
	Failure   string `json:"failure,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
}

var adaptiveReportMu sync.Mutex
var adaptiveReport = AdaptiveReport{Message: "Автоподбор выключен"}

func setAdaptiveReport(report AdaptiveReport) {
	adaptiveReportMu.Lock()
	adaptiveReport = report
	adaptiveReportMu.Unlock()
}
func adaptiveSnapshot() AdaptiveReport {
	adaptiveReportMu.Lock()
	defer adaptiveReportMu.Unlock()
	return adaptiveReport
}

type adaptiveMonitor struct {
	env         tuneEnvironment
	now         func() time.Time
	exclusive   func(func() error) bool
	blocked     func() bool
	network     string
	settings    Config
	failures    map[string]int
	nextAttempt map[string]time.Time
	lastAttempt time.Time
	cursor      int
}

func newAdaptiveMonitor(env tuneEnvironment, exclusive func(func() error) bool) *adaptiveMonitor {
	return &adaptiveMonitor{env: env, now: time.Now, exclusive: exclusive, blocked: hasExternalTunnel,
		failures: make(map[string]int), nextAttempt: make(map[string]time.Time)}
}

func (m *adaptiveMonitor) run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.check(ctx)
		}
	}
}

func (m *adaptiveMonitor) check(ctx context.Context) {
	cfg := m.env.Load()
	report := AdaptiveReport{CheckedAt: m.now().Format(time.RFC3339)}
	if !cfg.AdaptiveEnabled || !m.env.Ready() || ctx.Err() != nil {
		m.failures = make(map[string]int)
		report.Message = "Автоподбор выключен"
		setAdaptiveReport(report)
		return
	}
	if youtubeWarpOwned() || m.blocked != nil && m.blocked() {
		m.failures = make(map[string]int)
		report.Message = "Активен туннель; выбранные профили сохранены"
		setAdaptiveReport(report)
		return
	}
	network := m.env.Network()
	if network == "" {
		m.failures = make(map[string]int)
		report.Message = "Нет подключения к сети"
		setAdaptiveReport(report)
		return
	}
	if network != m.network || !reflect.DeepEqual(cfg, m.settings) {
		m.network, m.settings = network, cfg
		m.failures = make(map[string]int)
		// A changed network/config gets a full stable window, not an instant
		// replay of a previously learned profile.
		report.Message = "Автоподбор включён; проверка подключения"
		setAdaptiveReport(report)
		return
	}
	var services []string
	for _, service := range cfg.Services {
		if len(serviceProbeURLs(service)) > 0 {
			services = append(services, service)
		}
	}
	if len(services) == 0 {
		return
	}
	// Check only one service per minute, rotating fairly between enabled ones.
	service := services[m.cursor%len(services)]
	m.cursor++
	result := m.env.Probe(ctx, cfg, service)
	if ctx.Err() != nil || !m.env.Ready() || m.env.Network() != network || !reflect.DeepEqual(m.env.Load(), cfg) {
		return
	}
	report.Service, report.Failure = service, result.Failure
	if result.Healthy {
		m.failures[service] = 0
		rememberProfile(m.env.History, network, service, currentServiceProfile(cfg, service), result, m.now())
		report.Message = "Соединение работает; профиль сохранён"
		if service == "youtube" && result.HTTP3Only {
			report.Message = "YouTube отвечает только по HTTP/3. Профиль сохранён"
		}
		setAdaptiveReport(report)
		return
	}
	if result.Failure != "tls" && result.Failure != "video-tls" {
		m.failures[service] = 0
		report.Message = failureExplanation(result.Failure)
		setAdaptiveReport(report)
		return
	}
	m.failures[service]++
	report.Message = "Проверяем повторяющийся сбой TLS; профиль сохранён"
	setAdaptiveReport(report)
	if m.failures[service] < 3 || m.now().Before(m.nextAttempt[service]) || (!m.lastAttempt.IsZero() && m.now().Sub(m.lastAttempt) < 15*time.Minute) {
		return
	}
	if m.exclusive == nil {
		return
	}
	m.exclusive(func() error {
		if ctx.Err() != nil || !m.env.Ready() || !reflect.DeepEqual(m.env.Load(), cfg) || m.env.Network() != network || (m.blocked != nil && m.blocked()) {
			return nil
		}
		m.lastAttempt = m.now()
		m.nextAttempt[service] = m.now().Add(30 * time.Minute)
		m.failures[service] = 0
		setAdaptiveReport(AdaptiveReport{Message: "Подбираем профиль после подтверждённого сбоя", Service: service, CheckedAt: report.CheckedAt})
		profile, err := tuneService(ctx, service, m.env, 2)
		if err != nil {
			report.Message = err.Error()
		} else {
			report.Message = "Проверен и сохранён профиль: " + profile
			report.Failure = ""
		}
		setAdaptiveReport(report)
		return err
	})
}
