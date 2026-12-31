package main

import (
	"fmt"
	"path/filepath"
)

// This profile follows the nfqws command that restored YouTube playback on
// the user's Arch machine. The binary and fake QUIC payload are bundled so the
// desktop app does not depend on an external zapret installation.
func provenLinuxStrategyArgs(dir string, cfg Config) []string {
	return legacyStrategyArgs(dir, cfg, []string{
		"--filter-udp=19294-19344,50000-50100", "--filter-l7=discord,stun",
		"--dpi-desync=fake", "--dpi-desync-repeats=6",
		"--dpi-desync-fake-discord=" + filepath.Join(dir, "discord_voice.bin"),
		"--dpi-desync-fake-stun=" + filepath.Join(dir, "discord_voice.bin"),
		"--new",
	})
}

func legacyStrategyArgs(dir string, cfg Config, voice []string) []string {
	tcpRepeats, quicRepeats := 4, 6
	switch normalizeMode(cfg.Mode) {
	case "compatible":
		tcpRepeats, quicRepeats = 3, 4
	case "strong":
		tcpRepeats, quicRepeats = 6, 8
	}
	all := filepath.Join(dir, "selected-all.txt")
	fakeQUIC := filepath.Join(dir, "quic_initial_www_google_com.bin")
	exclude := []string{}
	if len(cfg.ExcludeDomains) > 0 {
		exclude = append(exclude, "--hostlist-exclude="+filepath.Join(dir, "selected-exclude.txt"))
	}
	args := []string{"--dpi-desync-fwmark=0x40000000"}
	args = append(args, warpBypassProfile()...)
	// Put per-service overrides before the broad standard YouTube rule.
	// Previously the UI saved these profiles but the legacy engine ignored them.
	for _, id := range normalizeServices(cfg.Services) {
		if id == "youtube" || id == "telegram" {
			continue
		}
		profile := cfg.Profiles[id]
		if profile == "" {
			profile = cfg.Profiles["generic"]
		}
		if profile != "" && profile != "standard" {
			args = appendLegacyServiceProfile(args, dir, id, profile, tcpRepeats, exclude)
		}
	}
	if len(cfg.CustomDomains) > 0 {
		if profile := customProfile(cfg); profile != "" && profile != "standard" {
			args = appendLegacyServiceProfile(args, dir, "custom", profile, tcpRepeats, exclude)
		}
	}
	args = append(args, "--filter-udp=443", "--hostlist="+all)
	args = append(args, exclude...)
	args = append(args,
		"--dpi-desync=fake",
		fmt.Sprintf("--dpi-desync-repeats=%d", quicRepeats),
		"--dpi-desync-fake-quic="+fakeQUIC,
		"--new",
	)
	if hasService(cfg.Services, "discord") {
		args = append(args, voice...)
		args = append(args,
			"--filter-tcp=2053,2083,2087,2096,8443", "--hostlist-domains=discord.media",
			"--dpi-desync=hostfakesplit", fmt.Sprintf("--dpi-desync-repeats=%d", tcpRepeats),
			"--dpi-desync-fooling=ts", "--dpi-desync-hostfakesplit-mod=host=ozon.ru",
			"--new",
		)
	}
	args = append(args,
		"--filter-tcp=443", "--hostlist="+all,
	)
	args = append(args, exclude...)
	args = append(args,
		"--ip-id=zero",
		"--dpi-desync=hostfakesplit",
		fmt.Sprintf("--dpi-desync-repeats=%d", tcpRepeats),
		"--dpi-desync-fooling=ts",
		"--dpi-desync-hostfakesplit-mod=host=www.google.com",
	)
	// Automatic discovery is a fallback. It must not switch the engine or
	// intercept traffic already matched by an explicit service profile.
	if cfg.AutoHostlist {
		learn := "--hostlist-auto=" + filepath.Join(dir, "selected-auto.txt")
		args = append(args, "--new", "--filter-tcp=443", "--filter-l7=tls", learn, "--hostlist-auto-fail-threshold=2")
		args = append(args, exclude...)
		args = append(args, "--ip-id=zero", "--dpi-desync=hostfakesplit",
			fmt.Sprintf("--dpi-desync-repeats=%d", tcpRepeats), "--dpi-desync-fooling=ts",
			"--dpi-desync-hostfakesplit-mod=host=www.google.com",
			"--new", "--filter-udp=443", "--filter-l7=quic", learn, "--hostlist-auto-fail-threshold=2")
		args = append(args, exclude...)
		args = append(args, "--dpi-desync=fake", fmt.Sprintf("--dpi-desync-repeats=%d", quicRepeats), "--dpi-desync-fake-quic="+fakeQUIC)
	}
	return args
}

// winws and nfqws share the zapret1 filtering/desync options. Windows only
// replaces the packet capture setup; the YouTube payload and strategy stay
// aligned with the profile that worked on Arch.
func provenWindowsStrategyArgs(dir string, cfg Config) []string {
	udpPorts := "443"
	if cfg.GameMode && hasGameService(cfg.Services) {
		udpPorts += ",3074,3478-3480,3659"
	}
	args := []string{
		"--wf-tcp=443,2053,2083,2087,2096,8443",
		"--wf-udp=" + udpPorts,
	}
	// The NFQUEUE mark is Linux-specific and must not be sent to winws.
	args = append(args, windowsVoiceFilters(cfg)...)
	return append(args, legacyStrategyArgs(dir, cfg, windowsVoiceRules(dir, cfg, true))[1:]...)
}

func appendLegacyServiceProfile(args []string, dir, id, profile string, repeats int, exclude []string) []string {
	ports := "443"
	if id == "discord" {
		ports = "443,2053,2083,2087,2096,8443"
	}
	list := "--hostlist=" + filepath.Join(dir, "selected-"+id+".txt")
	args = append(args, "--filter-tcp="+ports, list)
	args = append(args, exclude...)
	method, position := "fake,multidisorder", "midsld"
	if profile == "split" {
		method, position = "fake,multisplit", "1,midsld"
	}
	args = append(args, "--dpi-desync="+method, "--dpi-desync-split-pos="+position,
		"--dpi-desync-fooling=md5sig,badseq", fmt.Sprintf("--dpi-desync-repeats=%d", repeats), "--new",
		"--filter-udp=443", list)
	args = append(args, exclude...)
	args = append(args, "--dpi-desync=fake", "--dpi-desync-fake-quic="+filepath.Join(dir, "quic_initial_www_google_com.bin"), fmt.Sprintf("--dpi-desync-repeats=%d", repeats))
	return append(args, "--new")
}

func useProvenEngine(cfg Config) bool {
	// Keep the game-specific UDP handling when it is actually in use.
	if cfg.GameMode && hasGameService(cfg.Services) {
		return false
	}
	if !hasService(cfg.Services, "youtube") || normalizeYoutubeProfile(cfg.YoutubeProfile) != "standard" {
		return false
	}
	// zapret1 has no drop action. A service's explicit TCP-only profile needs
	// zapret2, otherwise the UI would promise a QUIC fallback that never runs.
	if cfg.Profiles["generic"] == "tcp" && (hasGenericServices(cfg.Services) || cfg.AutoHostlist) {
		return false
	}
	if len(cfg.CustomDomains) > 0 && customProfile(cfg) == "tcp" {
		return false
	}
	for _, id := range cfg.Services {
		if cfg.Profiles[id] == "tcp" {
			return false
		}
	}
	return true
}
