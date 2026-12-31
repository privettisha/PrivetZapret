package main

import (
	"fmt"
	"path/filepath"
)

// Voice servers supply their UDP port during the handshake. Match the outbound
// Discord IP discovery request itself, not the audio packets that follow it.
// https://docs.discord.com/developers/topics/voice-connections#ip-discovery
func windowsVoiceFilters(cfg Config) []string {
	if !hasService(cfg.Services, "discord") || cfg.DiscordVoiceDirect {
		return nil
	}
	discovery := "outbound and udp and udp.PayloadLength=74 and udp.Payload32[0]=0x00010046"
	// Word 1 is the variable SSRC. The next 64 bytes are the empty IP field.
	for i := 2; i <= 17; i++ {
		discovery += fmt.Sprintf(" and udp.Payload32[%d]=0", i)
	}
	// STUN is shared by many apps. Limit it to binding requests on the
	// previously supported ports and leave responses and other traffic alone.
	stun := "outbound and udp and ((udp.DstPort>=19294 and udp.DstPort<=19344) or (udp.DstPort>=50000 and udp.DstPort<=50100)) and udp.PayloadLength>=20 and udp.Payload16[0]=1 and udp.Payload32[1]=0x2112A442"
	return []string{"--wf-raw-part=" + discovery, "--wf-raw-part=" + stun}
}

func windowsVoiceRules(dir string, cfg Config, classic bool) []string {
	if !hasService(cfg.Services, "discord") || cfg.DiscordVoiceDirect {
		return nil
	}
	var args []string
	for _, rule := range []struct{ ports, protocol, payload string }{
		{"*", "discord", "discord_ip_discovery"},
		{"19294-19344,50000-50100", "stun", "stun"},
	} {
		args = append(args, "--filter-udp="+rule.ports, "--filter-l7="+rule.protocol)
		if classic {
			args = append(args, "--dpi-desync=fake", "--dpi-desync-repeats=6", "--dpi-desync-fake-"+rule.protocol+"="+filepath.Join(dir, "discord_voice.bin"))
		} else {
			args = append(args, proxyExcludes, "--payload="+rule.payload, "--lua-desync=fake:blob=discord_voice:repeats=6")
		}
		args = append(args, "--new")
	}
	return args
}
