package main

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

func TestWindowsFullCatalogueCommandLength(t *testing.T) {
	dir := filepath.Join(t.TempDir(), strings.Repeat("длинный путь ", 9))
	cfg := Config{GameMode: true, AutoHostlist: true, YoutubeProfile: "ws-split",
		CustomDomains: []string{"custom.example.org"}, ExcludeDomains: []string{"skip.example.org"}}
	for _, s := range serviceCatalog {
		cfg.Services = append(cfg.Services, s.ID)
	}
	launch := platformEngineLaunch(dir, cfg)
	if launch.Dir != dir {
		t.Fatal("child working directory must contain the lists")
	}
	for _, args := range [][]string{launch.Args, launch.validationArgs(dir)} {
		command := windows.ComposeCommandLine(append([]string{launch.Path}, args...))
		if len(utf16.Encode([]rune(command))) >= 32767 {
			t.Fatal("command line exceeds Windows limit")
		}
	}
}
