package main

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestYouTubeBrowserRoute(t *testing.T) {
	const prefix = "data:application/x-ns-proxy-autoconfig;base64,"
	if !strings.HasPrefix(youtubePACURL(), prefix) {
		t.Fatal("PAC must not depend on loading local files")
	}
	content, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(youtubePACURL(), prefix))
	if err != nil || string(content) != youtubeWarpPAC || !strings.Contains(string(content), "SOCKS5 127.0.0.1:"+youtubeWarpPort) {
		t.Fatal("invalid PAC or proxy port")
	}
}
