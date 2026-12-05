package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpotifyHostlistCoversAudioWithoutCatchingWholeCDN(t *testing.T) {
	dir := t.TempDir()
	if err := writeSelectedHostlistsConfig(dir, Config{Services: []string{"spotify"}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "selected-spotify.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, domain := range []string{"spotify.net", "audio-ak-spotify-com.akamaized.net", "spotifycdn.com"} {
		if !strings.Contains(string(data), domain+"\n") {
			t.Fatalf("missing Spotify domain %s", domain)
		}
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "akamaized.net" {
			t.Fatal("unrelated Akamai services included")
		}
	}
}
