package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testTuneEnvironment(t *testing.T) (tuneEnvironment, *Config, *[]string) {
	t.Helper()
	cfg := Config{Mode: "balanced", YoutubeProfile: "standard", Services: []string{"youtube", "discord"}, Profiles: map[string]string{}, TelegramSecret: strings.Repeat("a", 32), AdaptiveEnabled: true}
	var applied []string
	env := tuneEnvironment{Load: func() Config { return cfg }, Ready: func() bool { return true }, Network: func() string { return "test-network" },
		Apply:    func(value Config) error { cfg = value; applied = append(applied, value.YoutubeProfile); return nil },
		Validate: func(context.Context, Config) error { return nil },
		Probe:    func(context.Context, Config, string) serviceHealth { return serviceHealth{Healthy: true} }, History: filepath.Join(t.TempDir(), "history.json")}
	return env, &cfg, &applied
}

func TestHealthyProfileNeverRestarts(t *testing.T) {
	env, _, applied := testTuneEnvironment(t)
	profile, err := tuneService(context.Background(), "youtube", env, 0)
	if err != nil || profile != "standard" || len(*applied) != 0 {
		t.Fatalf("working config changed: %s %v %v", profile, err, *applied)
	}
}

func TestTuningRejectsDNSHTTPAndCertificateErrorsWithoutRestart(t *testing.T) {
	for _, failure := range []string{"dns", "http", "certificate", "canceled"} {
		t.Run(failure, func(t *testing.T) {
			env, _, applied := testTuneEnvironment(t)
			env.Probe = func(context.Context, Config, string) serviceHealth { return serviceHealth{Failure: failure} }
			_, err := tuneService(context.Background(), "youtube", env, 0)
			if err == nil || len(*applied) != 0 {
				t.Fatalf("non-DPI failure caused restart: %v %v", err, *applied)
			}
		})
	}
}

func TestTuningKeepsFirstConfirmedImprovementAndGuardsOtherServices(t *testing.T) {
	env, cfg, applied := testTuneEnvironment(t)
	originalSecret := cfg.TelegramSecret
	env.Probe = func(_ context.Context, c Config, s string) serviceHealth {
		if s == "youtube" && c.YoutubeProfile == "standard" {
			return serviceHealth{Failure: "tls"}
		}
		if s == "discord" && c.YoutubeProfile == "split" {
			return serviceHealth{Failure: "tls"}
		}
		return serviceHealth{Healthy: true}
	}
	profile, err := tuneService(context.Background(), "youtube", env, 0)
	if err != nil || profile != "tcp" || cfg.YoutubeProfile != "tcp" {
		t.Fatalf("regression retained: %s %v %+v", profile, err, *cfg)
	}
	if cfg.TelegramSecret != originalSecret || !reflect.DeepEqual(*applied, []string{"split", "tcp"}) {
		t.Fatalf("unrelated config or extra restarts: %v", *applied)
	}
}

func TestFailedAutomaticCandidatesRestoreExactConfigAndRespectBudget(t *testing.T) {
	env, cfg, applied := testTuneEnvironment(t)
	original := *cfg
	env.Probe = func(context.Context, Config, string) serviceHealth { return serviceHealth{Failure: "tls"} }
	_, err := tuneService(context.Background(), "youtube", env, 2)
	if err == nil || !reflect.DeepEqual(*cfg, original) || len(*applied) != 3 {
		t.Fatalf("rollback/budget failed: %v %v", err, *applied)
	}
}

func TestDryRunFailureDoesNotStopWorkingDaemon(t *testing.T) {
	env, _, applied := testTuneEnvironment(t)
	env.Probe = func(context.Context, Config, string) serviceHealth { return serviceHealth{Failure: "tls"} }
	env.Validate = func(context.Context, Config) error { return errors.New("unsupported option") }
	_, err := tuneService(context.Background(), "youtube", env, 2)
	if err == nil || len(*applied) != 0 {
		t.Fatalf("unvalidated profile applied: %v", *applied)
	}
}

func TestCancellationDuringCandidateRestoresOriginal(t *testing.T) {
	env, cfg, applied := testTuneEnvironment(t)
	original := *cfg
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env.Probe = func(_ context.Context, c Config, s string) serviceHealth {
		if c.YoutubeProfile != "standard" {
			cancel()
		}
		return serviceHealth{Failure: "tls"}
	}
	_, err := tuneService(ctx, "youtube", env, 2)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(original, *cfg) || len(*applied) != 2 {
		t.Fatalf("cancel did not restore: %v %v", err, *applied)
	}
}

func TestNetworkChangeDuringProbeDoesNotApplyCandidate(t *testing.T) {
	env, _, applied := testTuneEnvironment(t)
	network := "first"
	env.Network = func() string { return network }
	env.Probe = func(context.Context, Config, string) serviceHealth {
		network = "second"
		return serviceHealth{Failure: "tls"}
	}
	_, err := tuneService(context.Background(), "youtube", env, 2)
	if !errors.Is(err, errTuningChanged) || len(*applied) != 0 {
		t.Fatalf("changed network applied config: %v", err)
	}
}

func TestAdaptiveRequiresOptInThreeFailuresAndCooldown(t *testing.T) {
	env, cfg, applied := testTuneEnvironment(t)
	cfg.Services = []string{"youtube"}
	cfg.AdaptiveEnabled = false
	clock := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	env.Probe = func(context.Context, Config, string) serviceHealth { return serviceHealth{Failure: "tls"} }
	var recoveries int
	m := newAdaptiveMonitor(env, func(work func() error) bool { recoveries++; _ = work(); return true })
	m.blocked = func() bool { return false }
	m.now = func() time.Time { return clock }
	step := func() { clock = clock.Add(time.Minute); m.check(context.Background()) }
	for i := 0; i < 5; i++ {
		step()
	}
	if recoveries != 0 || len(*applied) != 0 {
		t.Fatal("default-off automation ran")
	}
	cfg.AdaptiveEnabled = true
	for i := 0; i < 3; i++ {
		step()
	}
	if recoveries != 0 {
		t.Fatal("premature recovery")
	}
	step()
	if recoveries != 1 {
		t.Fatalf("sustained failure did not recover: %d", recoveries)
	}
	for i := 0; i < 10; i++ {
		step()
	}
	if recoveries != 1 {
		t.Fatal("cooldown ignored")
	}
}

func TestAdaptiveDoesNotTuneTCPDNSHTTPErrorsOrActiveTunnel(t *testing.T) {
	for _, failure := range []string{"tcp", "dns", "certificate", "http", "tls"} {
		t.Run(failure, func(t *testing.T) {
			env, cfg, applied := testTuneEnvironment(t)
			cfg.Services = []string{"youtube"}
			env.Probe = func(context.Context, Config, string) serviceHealth { return serviceHealth{Failure: failure} }
			m := newAdaptiveMonitor(env, func(work func() error) bool { t.Fatal("unnecessary recovery"); return false })
			m.blocked = func() bool { return failure == "tls" }
			for i := 0; i < 8; i++ {
				m.check(context.Background())
			}
			if len(*applied) != 0 {
				t.Fatal("unexpected restart")
			}
		})
	}
}

func TestHistoryPrefersWorkingProfileOnlyInSameNetwork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	now := time.Now()
	rememberProfile(path, "first", "youtube", "alternative", serviceHealth{Healthy: true}, now)
	if got := rankedProfiles(path, "first", "youtube", "standard", now); got[0] != "alternative" {
		t.Fatalf("forgot working profile: %v", got)
	}
	if got := rankedProfiles(path, "second", "youtube", "standard", now); got[0] != "split" {
		t.Fatalf("reused another network: %v", got)
	}
	rememberProfile(path, "first", "youtube", "alternative", serviceHealth{Failure: "tls"}, now)
	if got := rankedProfiles(path, "first", "youtube", "standard", now); got[0] == "alternative" {
		t.Fatalf("repeated recent failure: %v", got)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "http") || strings.Contains(string(data), "token") || strings.Contains(string(data), "telegram") {
		t.Fatal("private details in profile history")
	}
}

func TestLegacyConfigDoesNotEnableAutomaticSwitching(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	_ = os.WriteFile(path, []byte(`{"mode":"balanced"}`), 0600)
	if loadConfig(path).AdaptiveEnabled {
		t.Fatal("old users opted in automatically")
	}
	cfg := loadConfig(path)
	cfg.AdaptiveEnabled = true
	if err := saveConfigValue(path, cfg); err != nil {
		t.Fatal(err)
	}
	if !loadConfig(path).AdaptiveEnabled {
		t.Fatal("explicit opt-in not saved")
	}
}

func TestPreserveYouTubeDuringOtherTuning(t *testing.T) {
	for _, initialH3 := range []bool{false, true} {
		env, cfg, applied := testTuneEnvironment(t)
		env.Probe = func(_ context.Context, c Config, s string) serviceHealth {
			changed := currentServiceProfile(c, "discord") != "standard"
			if s == "youtube" {
				return serviceHealth{Healthy: true, HTTP3Only: initialH3 || changed}
			}
			if !changed {
				return serviceHealth{Failure: "tls"}
			}
			return serviceHealth{Healthy: true}
		}
		chosen, err := tuneService(context.Background(), "discord", env, 1)
		if initialH3 {
			if err != nil || chosen != "split" || len(*applied) != 1 {
				t.Fatalf("unchanged QUIC support rejected: %s %v %v", chosen, err, *applied)
			}
		} else if err == nil || chosen != "standard" || currentServiceProfile(*cfg, "discord") != "standard" || len(*applied) != 2 {
			t.Fatalf("lost existing YouTube TCP route: %s %v %v", chosen, err, *applied)
		}
	}
}

func TestYouTubeHistoryAndStableQUIC(t *testing.T) {
	env, cfg, applied := testTuneEnvironment(t)
	now := time.Now()
	rememberProfile(env.History, "test-network", "youtube", "split", serviceHealth{Failure: "video-tls"}, now)
	if rankedProfiles(env.History, "test-network", "youtube", "standard", now)[0] == "split" {
		t.Fatal("recent video TLS failure ignored")
	}
	cfg.Services = []string{"youtube"}
	env.Probe = func(context.Context, Config, string) serviceHealth {
		return serviceHealth{Healthy: true, HTTP3Only: true}
	}
	m := newAdaptiveMonitor(env, func(work func() error) bool { t.Fatal("unnecessary switch"); return false })
	m.blocked = func() bool { return false }
	for i := 0; i < 5; i++ {
		m.check(context.Background())
	}
	if len(*applied) != 0 || !strings.Contains(adaptiveSnapshot().Message, "HTTP/3") {
		t.Fatalf("unexpected adaptive state %+v", adaptiveSnapshot())
	}
}
