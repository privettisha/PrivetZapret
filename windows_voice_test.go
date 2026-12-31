package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsDiscordModes(t *testing.T) {
	for _, cfg := range []Config{
		{Services: []string{"youtube"}},
		{Services: []string{"youtube", "discord"}, DiscordVoiceDirect: true},
		{Services: []string{"youtube", "discord"}},
	} {
		enabled := hasService(cfg.Services, "discord") && !cfg.DiscordVoiceDirect
		for _, classic := range []bool{false, true} {
			rules := strings.Join(windowsVoiceRules(".", cfg, classic), " ")
			filters := strings.Join(windowsVoiceFilters(cfg), " ")
			if !enabled {
				if filters != "" || rules != "" {
					t.Fatal("disabled voice still intercepted", filters, rules)
				}
				continue
			}
			if !strings.Contains(rules, "--filter-udp=* --filter-l7=discord ") || !strings.Contains(rules, "--filter-udp=19294-19344,50000-50100 --filter-l7=stun ") {
				t.Fatal(rules)
			}
			if !strings.Contains(filters, "udp.PayloadLength=74") || !strings.Contains(filters, "udp.Payload32[17]=0") || !strings.Contains(filters, "0x2112A442") {
				t.Fatal(filters)
			}
		}
	}
}

func TestWindowsDiscordDirectSurvivesChatTuning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Config{Services: []string{"youtube", "discord"}, DiscordVoiceDirect: true, YoutubeProfile: "standard"}
	if err := saveConfigValue(path, cfg); err != nil {
		t.Fatal(err)
	}
	tuned := withServiceProfile(loadConfig(path), "discord", "split")
	if !tuned.DiscordVoiceDirect || tuned.Profiles["discord"] != "split" {
		t.Fatal("voice mode lost on chat profile change")
	}
	args := strings.Join(provenWindowsStrategyArgs(".", tuned), " ")
	if strings.Contains(args, "--filter-l7=discord") || strings.Contains(args, "19294") || !strings.Contains(args, "selected-discord.txt") {
		t.Fatal("direct voice changed the wrong rules")
	}
	// The Windows preference cannot change the Linux service.
	linux := strings.Join(provenLinuxStrategyArgs(".", tuned), " ")
	if !strings.Contains(linux, "--filter-l7=discord,stun") {
		t.Fatal("Linux rules changed")
	}
}
