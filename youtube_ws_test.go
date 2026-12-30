//go:build linux

package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWSProfilePreservesExclusionsAndCapture(t *testing.T) {
	for _, profile := range []string{"ws", "ws-split"} {
		cfg := Config{Services: []string{"youtube"}, YoutubeProfile: profile, ExcludeDomains: []string{"example.com"}}
		dir := t.TempDir()
		if err := extractCommon(dir); err != nil {
			t.Fatal(err)
		}
		if err := writeSelectedHostlistsConfig(dir, cfg); err != nil {
			t.Fatal(err)
		}
		args := strategyArgsConfig(dir, cfg)
		if out, err := exec.Command("payload/linux/nfqws2", append([]string{"--dry-run", "--qnum=300"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		joined := strings.Join(args, " ")
		wsStart := strings.Index(joined, "--name=GooglevideoWS")
		first := strings.Split(joined[wsStart:], "--new")[0]
		for _, want := range []string{"--name=GooglevideoWS", "--hostlist=" + filepath.Join(dir, "selected-youtube-media.txt"), "--hostlist-exclude=" + filepath.Join(dir, "selected-exclude.txt"), "--ipset-exclude-ip=", "--lua-desync=wssize_compensate", "--in-range=-s1"} {
			if !strings.Contains(first, want) {
				t.Fatalf("%s: missing %s", profile, want)
			}
		}
		if strings.Contains(first, "--filter-l7") || strings.Contains(first, "--out-range=-d10") {
			t.Fatal("WS must process SYN and later ACKs")
		}
		script := nftTableScript(cfg)
		if !strings.Contains(script, "tcp dport 443 queue num 300 bypass") || !strings.Contains(script, "chain input") {
			t.Fatal("WS needs ACK capture and SYN/ACK replies even without autohostlist")
		}
		cfg.Services = []string{"discord"}
		if strings.Contains(strings.Join(strategyArgsConfig(dir, cfg), " "), "wssize") || strings.Contains(nftTableScript(cfg), "tcp dport 443 queue") {
			t.Fatal("WS capture enabled without YouTube")
		}
	}
}

func TestWSWindowCompensationAfterHandshake(t *testing.T) {
	dir := t.TempDir()
	if err := extractCommon(dir); err != nil {
		t.Fatal(err)
	}
	// Execute the bundled Lua with the real nfqws2 globals, without queueing
	// live packets. Stub only the C cutoff callback, which needs a live context.
	script := `instance_cutoff_shim = function() end
local track = {lua_state={}}
local d = {track=track, outgoing=true, dis={payload="",tcp={th_flags=TH_SYN,th_seq=100,options={{kind=TCP_KIND_SCALE,data=string.char(7)}}}}}
wssize_compensate({},d)
assert(track.lua_state.wssize_compensate.multiplier == 64)
d.outgoing=false
d.dis.tcp={th_flags=TH_SYN+TH_ACK,th_ack=101,options={{kind=TCP_KIND_SCALE,data=string.char(7)}}}
wssize_compensate({},d)
assert(track.lua_state.wssize_compensate.scaling)
d.outgoing=true
d.dis.payload="hello"
d.dis.tcp={th_flags=TH_ACK,th_win=1,options={}}
wssize_compensate({},d)
d.dis.payload=""
d.dis.tcp.th_win=100
assert(wssize_compensate({},d)==VERDICT_MODIFY)
assert(d.dis.tcp.th_win==6400)
d.dis.tcp.th_win=2000
wssize_compensate({},d)
assert(d.dis.tcp.th_win==65535)
d.dis.tcp.th_win=0
wssize_compensate({},d)
assert(d.dis.tcp.th_win==0)
`
	args := []string{"--dry-run", "--qnum=300", "--lua-init=@" + filepath.Join(dir, "zapret-lib.lua"), "--lua-init=@" + filepath.Join(dir, "wssize-compensate.lua"), "--lua-init=" + script}
	if out, err := exec.Command("payload/linux/nfqws2", args...).CombinedOutput(); err != nil {
		t.Fatalf("window compensation: %v\n%s", err, out)
	}
}

func TestLateYouTubeInitials(t *testing.T) {
	for _, profile := range []string{"standard", "split", "ws", "tcp"} {
		cfg := Config{YoutubeProfile: profile, Services: []string{"youtube"}}
		script := nftTableScript(cfg)
		for _, header := range []string{"0xc0 @th,72,32 0x00000001", "0xd0 @th,72,32 0x6b3343cf"} {
			rule := "meta mark and 0x40000000 == 0 meta l4proto udp udp dport 443 ct original packets > 12 udp length >= 264 @th,64,8 & 0xf0 == " + header + " queue num 300 bypass"
			if strings.Count(script, rule) != 1 || strings.Index(script, rule) < strings.Index(script, "ip daddr") {
				t.Fatalf("missing or misplaced QUIC retry capture in %s", profile)
			}
		}
		cfg.Services = []string{"discord"}
		if strings.Contains(nftTableScript(cfg), "@th,") {
			t.Fatal("YouTube capture without YouTube")
		}
	}
}
