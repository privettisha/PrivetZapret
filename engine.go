package main

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed payload/common/*
var commonPayload embed.FS

var commonFiles = []string{
	"zapret-lib.lua",
	"zapret-antidpi.lua",
	"wssize-compensate.lua",
	"wssize-retry.lua",
	"windivert_part.youtube_ws.txt",
	"quic_initial_www_google_com.bin",
	"youtube.txt",
	"discord.txt",
	"discord_voice.bin",
	"telegram.txt",
	"ZAPRET2-LICENSE.txt",
	"TG-WS-PROXY-LICENSE.txt",
	"ZAPRET1-LICENSE.txt",
	"FLOWSEAL-LICENSE.txt",
	"FLOWSEAL-SOURCE.txt",
	"windivert_part.discord_media.txt",
	"windivert_part.quic_initial_ietf.txt",
	"windivert_part.quic_initial_in.txt",
	"windivert_part.tls_reply_in.txt",
}

func extractCommon(dir string) error {
	for _, name := range commonFiles {
		b, err := commonPayload.ReadFile("payload/common/" + name)
		if err != nil {
			return err
		}
		if err := writeFileIfChanged(filepath.Join(dir, name), b, 0644); err != nil {
			return err
		}
	}
	return nil
}

// writeFileIfChanged deliberately leaves an identical file untouched. This is
// important on Windows: a loaded WinDivert driver can keep its .sys file open
// even when no user-visible process remains.
func writeFileIfChanged(path string, data []byte, mode os.FileMode) error {
	current, err := os.ReadFile(path)
	if err == nil && bytes.Equal(current, data) {
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.WriteFile(path, data, mode)
}

func strategyArgs(dir, mode string, services []string, youtubeProfile ...string) []string {
	cfg := Config{Mode: mode, Services: services}
	if len(youtubeProfile) > 0 {
		cfg.YoutubeProfile = youtubeProfile[0]
	}
	return strategyArgsConfig(dir, cfg)
}

const proxyExcludes = "--ipset-exclude-ip=2.26.225.138,31.76.251.3"

func strategyArgsConfig(dir string, cfg Config) []string {
	return strategyArgsWithVoice(dir, cfg, []string{
		"--filter-udp=19294-19344,50000-50100", "--filter-l7=stun,discord", proxyExcludes,
		"--payload=stun,discord_ip_discovery",
		"--lua-desync=fake:blob=discord_voice:repeats=6",
		"--new",
	})
}

func strategyArgsWithVoice(dir string, cfg Config, voice []string) []string {
	repeats := 11
	split := "multidisorder:pos=1,midsld"
	switch normalizeMode(cfg.Mode) {
	case "compatible":
		repeats = 6
		split = "multisplit:pos=1,midsld"
	case "strong":
		repeats = 15
	}
	p := func(name string) string { return filepath.Join(dir, name) }
	exclude := []string{}
	if len(cfg.ExcludeDomains) > 0 {
		exclude = append(exclude, "--hostlist-exclude="+p("selected-exclude.txt"))
	}
	args := []string{
		"--lua-init=@" + p("zapret-lib.lua"),
		"--lua-init=@" + p("zapret-antidpi.lua"),
		"--lua-init=fake_default_tls = tls_mod(fake_default_tls,'rnd,rndsni')",
		"--blob=quic_google:" + p("quic_initial_www_google_com.bin"),
		"--blob=discord_voice:" + p("discord_voice.bin"),
	}
	args = append(args, warpBypassProfile()...)
	if youtubeWSEnabled(cfg) {
		// Flowseal 2.0.0: run before the media TLS profile. SYN packets have
		// no L7 classification; hostname caching lets retries match this rule.
		args = append(args, "--ipcache-hostname=1",
			"--lua-init=@"+p("wssize-compensate.lua"), "--lua-init=@"+p("wssize-retry.lua"),
			"--name=GooglevideoWS", "--filter-tcp=443", proxyExcludes,
			"--hostlist="+p("selected-youtube-media.txt"))
		args = append(args, exclude...)
		args = append(args, "--payload=all", "--in-range=-s1",
			"--lua-desync=wssize_first_retry", "--lua-desync=wssize_compensate",
			"--in-range=x", "--lua-desync=wssize:wsize=1:scale=1", "--payload=tls_client_hello")
		action := "multidisorder:pos=1,midsld-1:ip_id=zero"
		if cfg.YoutubeProfile == "ws-split" {
			action = "multidisorder:pos=1,sld+2,midsld+2,endhost-3:ip_id=zero"
		}
		args = append(args, "--lua-desync="+action, "--new")
	}
	if hasService(cfg.Services, "youtube") {
		profile := normalizeYoutubeProfile(cfg.YoutubeProfile)
		youtubeFake := fmt.Sprintf("fake:blob=fake_default_tls:tcp_md5:repeats=%d:tls_mod=rnd,dupsid,sni=www.google.com", repeats)
		youtubeSplit := split
		// Flowseal's current Google profile uses hostfakesplit. Keep a separate
		// media rule so the Googlevideo TLS handshake can use that technique
		// without changing the already reachable YouTube page.
		mediaDesync := []string{"--lua-desync=hostfakesplit:host=www.google.com:ip_id=zero"}
		quicDesync := fmt.Sprintf("fake:blob=quic_google:repeats=%d", repeats)
		switch profile {
		case "split":
			youtubeFake = fmt.Sprintf("fake:blob=fake_default_tls:tcp_md5:repeats=%d:tls_mod=rnd,dupsid,sni=www.google.com", repeats)
			youtubeSplit = "multisplit:pos=1,midsld"
			mediaDesync = []string{
				"--lua-desync=" + youtubeFake,
				"--lua-desync=multisplit:pos=1,midsld:seqovl=681:seqovl_pattern=fake_default_tls:ip_id=zero",
			}
		case "alternative", "tcp":
			youtubeFake = fmt.Sprintf("fake:blob=fake_default_tls:tcp_md5:tcp_seq=-10000:repeats=%d", repeats)
			youtubeSplit = "multidisorder:pos=midsld"
			mediaDesync = []string{"--lua-desync=" + youtubeFake, "--lua-desync=multidisorder:pos=midsld:ip_id=zero"}
			if profile == "tcp" {
				// Only YouTube QUIC is dropped; browsers retry the same host over TCP.
				quicDesync = "drop"
			}
		}
		args = append(args, "--filter-tcp=443", "--filter-l7=tls", proxyExcludes, "--hostlist="+p("selected-youtube-media.txt"))
		args = append(args, exclude...)
		args = append(args, "--out-range=-d10", "--payload=tls_client_hello")
		args = append(args, mediaDesync...)
		args = append(args, "--new")
		args = append(args,
			"--filter-tcp=443", "--filter-l7=tls", proxyExcludes, "--hostlist="+p("selected-youtube.txt"))
		args = append(args, exclude...)
		args = append(args, "--out-range=-d10",
			"--payload=tls_client_hello",
			"--lua-desync="+youtubeFake,
			"--lua-desync="+youtubeSplit,
			"--new",

			// Video caches may be reachable only over HTTP/3. Respect the
			// selected profile for the media endpoint as well as the website.
			"--filter-udp=443", "--filter-l7=quic", proxyExcludes, "--hostlist="+p("selected-youtube-media.txt"))
		args = append(args, exclude...)
		args = append(args,
			"--payload=quic_initial", "--lua-desync="+quicDesync, "--new",

			"--filter-udp=443", "--filter-l7=quic", proxyExcludes, "--hostlist="+p("selected-youtube.txt"))
		args = append(args, exclude...)
		args = append(args,
			"--payload=quic_initial",
			"--lua-desync="+quicDesync,
			"--new")
	}
	if hasService(cfg.Services, "discord") {
		fake, splitMode, quic := profileStrategy(cfg.Profiles["discord"], repeats, split)
		if cfg.Profiles["discord"] == "split" {
			splitMode = "multisplit:pos=1:seqovl=681:seqovl_pattern=fake_default_tls"
		}
		args = append(args,
			// Discord falls back to these HTTPS ports for media and gateway
			// connections.  Limiting the profile to 443 leaves the desktop client
			// waiting forever on networks where that fallback is used.
			"--filter-tcp=443,2053,2083,2087,2096,8443", "--filter-l7=tls", proxyExcludes, "--hostlist="+p("selected-discord.txt"))
		args = append(args, exclude...)
		args = append(args, "--out-range=-d10",
			"--payload=tls_client_hello",
			"--lua-desync="+fake,
			"--lua-desync="+splitMode,
			"--new",

			"--filter-udp=443", "--filter-l7=quic", proxyExcludes, "--hostlist="+p("selected-discord-media.txt"))
		args = append(args, exclude...)
		args = append(args,
			"--payload=quic_initial", "--lua-desync=drop", "--new",

			"--filter-udp=443", "--filter-l7=quic", proxyExcludes, "--hostlist="+p("selected-discord.txt"))
		args = append(args, exclude...)
		args = append(args,
			"--payload=quic_initial",
			"--lua-desync="+quic,
			"--new")
		args = append(args, voice...)
	}
	if hasService(cfg.Services, "telegram") {
		args = append(args,
			"--filter-tcp=443", "--filter-l7=tls", proxyExcludes, "--hostlist="+p("selected-telegram.txt"))
		args = append(args, exclude...)
		args = append(args, "--out-range=-d10",
			"--payload=tls_client_hello",
			fmt.Sprintf("--lua-desync=fake:blob=fake_default_tls:tcp_md5:repeats=%d", repeats),
			"--lua-desync="+split,
			"--new")
	}
	for _, id := range normalizeServices(cfg.Services) {
		if id == "youtube" || id == "discord" || id == "telegram" {
			continue
		}
		profile := cfg.Profiles[id]
		if profile == "" {
			profile = cfg.Profiles["generic"]
		}
		args = appendHostProfile(args, p("selected-"+id+".txt"), profile, repeats, split, proxyExcludes, exclude)
	}
	if len(cfg.CustomDomains) > 0 {
		args = appendHostProfile(args, p("selected-custom.txt"), customProfile(cfg), repeats, split, proxyExcludes, exclude)
	}
	if cfg.AutoHostlist {
		fake, splitMode, quic := profileStrategy(cfg.Profiles["generic"], repeats, split)
		args = append(args, "--filter-tcp=443", "--filter-l7=tls", proxyExcludes,
			"--hostlist-auto="+p("selected-auto.txt"), "--hostlist-auto-fail-threshold=2", "--hostlist-auto-incoming-maxseq=1")
		args = append(args, exclude...)
		args = append(args, "--out-range=-d10", "--payload=tls_client_hello",
			"--lua-desync="+fake, "--lua-desync="+splitMode, "--new")
		// An already learned media host must fall back to TCP immediately.
		args = append(args, "--filter-udp=443", "--filter-l7=quic", proxyExcludes,
			"--hostlist="+p("selected-auto.txt"))
		args = append(args, exclude...)
		args = append(args, "--payload=quic_initial", "--lua-desync=drop", "--new")
		// Unknown media CDNs can be blocked over QUIC before any TCP request.
		// Observe failures on UDP as well, then use the rule above on retry.
		args = append(args, "--filter-udp=443", "--filter-l7=quic", proxyExcludes,
			"--hostlist-auto="+p("selected-auto.txt"), "--hostlist-auto-fail-threshold=2")
		args = append(args, exclude...)
		args = append(args, "--payload=quic_initial", "--lua-desync="+quic, "--new")
	}
	if cfg.GameMode && hasGameService(cfg.Services) {
		args = append(args, "--filter-udp=3074,3478-3480,3659", "--filter-l7=stun", proxyExcludes,
			"--payload=stun", "--lua-desync=fake:blob=0x00000000000000000000000000000000:repeats=3", "--new")
	}
	return args
}

func appendHostProfile(args []string, list, profile string, repeats int, split, proxyExcludes string, exclude []string) []string {
	fake, splitMode, quic := profileStrategy(profile, repeats, split)
	args = append(args, "--filter-tcp=443", "--filter-l7=tls", proxyExcludes, "--hostlist="+list)
	args = append(args, exclude...)
	args = append(args, "--out-range=-d10", "--payload=tls_client_hello", "--lua-desync="+fake, "--lua-desync="+splitMode, "--new",
		"--filter-udp=443", "--filter-l7=quic", proxyExcludes, "--hostlist="+list)
	args = append(args, exclude...)
	return append(args, "--payload=quic_initial", "--lua-desync="+quic, "--new")
}

func profileStrategy(profile string, repeats int, split string) (string, string, string) {
	fake := fmt.Sprintf("fake:blob=fake_default_tls:tcp_md5:repeats=%d", repeats)
	quic := fmt.Sprintf("fake:blob=quic_google:repeats=%d", repeats)
	switch profile {
	case "split":
		return fake, "multisplit:pos=1,midsld", quic
	case "alternative":
		return fmt.Sprintf("fake:blob=fake_default_tls:tcp_md5:tcp_seq=-10000:repeats=%d", repeats), "multidisorder:pos=midsld", quic
	case "tcp":
		return fmt.Sprintf("fake:blob=fake_default_tls:tcp_md5:tcp_seq=-10000:repeats=%d", repeats), "multidisorder:pos=midsld", "drop"
	default:
		return fake, split, quic
	}
}

func hasGameService(services []string) bool {
	for _, id := range []string{"steam", "roblox", "cod", "fortnite", "ea", "ubisoft"} {
		if hasService(services, id) {
			return true
		}
	}
	return false
}

func hasGenericServices(services []string) bool {
	for _, id := range normalizeServices(services) {
		if id != "youtube" && id != "discord" && id != "telegram" {
			return true
		}
	}
	return false
}

func youtubeWSEnabled(cfg Config) bool {
	return hasService(cfg.Services, "youtube") && (cfg.YoutubeProfile == "ws" || cfg.YoutubeProfile == "ws-split")
}

// Cloudflare's documented tunnel ingress ranges. Leave the outer encrypted
// connection untouched, including MASQUE over UDP/TCP 443.
const warpIngressIPs = "162.159.192.0/24,162.159.193.0/24,162.159.197.0/24,2606:4700:100::/48,2606:4700:102::/48"

func warpBypassProfile() []string {
	return []string{"--filter-tcp=443", "--filter-udp=443", "--ipset-ip=" + warpIngressIPs, "--new"}
}

func customProfile(cfg Config) string {
	if profile := cfg.Profiles["custom"]; profile != "" {
		return profile
	}
	return cfg.Profiles["generic"]
}
