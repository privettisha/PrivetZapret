package main

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Run the actual command line compiled for each OS, in a temporary directory.
// --dry-run only parses the profile and Lua, with no traffic interception.
func TestEngineMatrix(t *testing.T) {
	dir := t.TempDir()
	if err := extractCommon(dir); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var all []string
	for _, s := range serviceCatalog {
		if seen[s.ID] || len(s.Domains) == 0 {
			t.Fatal("invalid catalogue entry", s.ID)
		}
		seen[s.ID] = true
		all = append(all, s.ID)
		u, err := url.Parse(catalogueURL(s))
		if err != nil || u.Scheme != "https" || domainName(u.Hostname()) == "" {
			t.Fatal("invalid probe", s.ID)
		}
		profiles := []string{"standard", "split", "alternative", "tcp"}
		if s.ID == "youtube" {
			profiles = append(profiles, "ws", "ws-split")
		}
		if s.ID == "telegram" {
			profiles = profiles[:1]
		}
		for _, profile := range profiles {
			cfg := withServiceProfile(Config{Services: []string{s.ID}, Mode: "balanced", AutoHostlist: true, GameMode: true, ExcludeDomains: []string{"skip.example.org"}}, s.ID, profile)
			t.Run(s.ID+"/"+profile, func(t *testing.T) {
				if err := writeSelectedHostlistsConfig(dir, cfg); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(filepath.Join(dir, "selected-"+s.ID+".txt"))
				if err != nil {
					t.Fatal(err)
				}
				for _, host := range s.Domains {
					if domainName(host) != host || !strings.Contains("\n"+string(data), "\n"+host+"\n") {
						t.Fatal("missing or invalid domain", host)
					}
				}
				runEngineDry(t, dir, cfg)
			})
		}
	}
	for _, cfg := range []Config{
		{Services: all, AutoHostlist: true, GameMode: true, YoutubeProfile: "ws-split", CustomDomains: []string{"custom.example.org"}, ExcludeDomains: []string{"skip.example.org"}},
		{Services: []string{}, CustomDomains: []string{"only.example.org"}},
		{Services: []string{"youtube", "warp", "discord"}, CustomDomains: []string{"sample.example.org"}, Profiles: map[string]string{"custom": "split", "warp": "alternative"}},
		{Services: []string{"youtube", "cod", "fortnite"}, GameMode: true},
	} {
		if err := writeSelectedHostlistsConfig(dir, cfg); err != nil {
			t.Fatal(err)
		}
		runEngineDry(t, dir, cfg)
	}
}

func runEngineDry(t *testing.T, dir string, cfg Config) {
	t.Helper()
	launch := platformEngineLaunch(dir, cfg)
	engine := filepath.Join("payload", runtime.GOOS)
	if runtime.GOOS == "windows" && useProvenEngine(cfg) {
		engine = filepath.Join(engine, "classic")
	}
	engine, err := filepath.Abs(filepath.Join(engine, filepath.Base(launch.Path)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, engine, launch.validationArgs(dir)...)
	cmd.Dir = dir
	filter := filepath.Join(dir, "check-filter.txt")
	if runtime.GOOS == "windows" {
		if err := os.Remove(filter); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %.600s", err, out)
	}
	if runtime.GOOS == "windows" {
		if info, err := os.Stat(filter); err != nil || info.Size() == 0 {
			t.Fatalf("no validated filter for %s: %v", engine, err)
		}
	}
}

func TestPublicCatalogueOnline(t *testing.T) {
	if os.Getenv("PRIVETZAPRET_CHECK_CATALOG") != "1" {
		t.Skip("requires explicit public network checks")
	}
	results := checkCatalogue(context.Background(), serviceCatalog, "standard", nil)
	if len(results) != len(serviceCatalog) {
		t.Fatal("incomplete")
	}
	for _, r := range results {
		t.Log(r.Service.Name, r.summary())
	}
	t.Log(catalogueSummary(results))
}

func TestYouTubeStandardWithLearning(t *testing.T) {
	dir := t.TempDir()
	if err := extractCommon(dir); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(filepath.Join(dir, "new-install.json"))
	if !cfg.AutoHostlist || !hasService(cfg.Services, "youtube") {
		t.Fatal("expected installation defaults")
	}
	cfg.ExcludeDomains = []string{"skip.example.org"}
	cfg.AutoHostlist = false
	base := platformEngineLaunch(dir, cfg)
	cfg.AutoHostlist = true
	if !useProvenEngine(cfg) {
		t.Fatal("domain learning must not change the standard YouTube engine")
	}
	if err := writeSelectedHostlistsConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	launch := platformEngineLaunch(dir, cfg)
	if launch.Path != base.Path || !strings.HasPrefix(strings.Join(launch.Args, " "), strings.Join(base.Args, " ")+" --new ") {
		t.Fatal("automatic discovery replaced or shadowed the standard rules")
	}
	learn := strings.Join(launch.Args[len(base.Args):], " ")
	if strings.Count(learn, "--hostlist-auto=") != 2 || strings.Count(learn, "--hostlist-exclude=") != 2 || !strings.Contains(learn, "--filter-l7=tls") || !strings.Contains(learn, "--filter-l7=quic") {
		t.Fatalf("incomplete learning fallback: %s", learn)
	}
	runEngineDry(t, dir, cfg)
}

func TestYouTubeEngineIsolation(t *testing.T) {
	cfg := Config{YoutubeProfile: "standard", Mode: "balanced", Services: []string{"youtube", "discord", "telegram", "spotify", "tiktok", "soundcloud", "warp"}, AutoHostlist: true, Profiles: map[string]string{"spotify": "standard", "generic": "standard", "custom": "tcp", "steam": "tcp"}}
	if !useProvenEngine(cfg) {
		t.Fatal("inactive custom or game settings changed the working profile")
	}
	before := platformEngineLaunch(".", cfg)
	cfg.GameMode = true
	after := platformEngineLaunch(".", cfg)
	if before.Path != after.Path || strings.Join(before.Args, " ") != strings.Join(after.Args, " ") {
		t.Fatal("unused game mode changed standard YouTube")
	}
	cfg.Services = append(cfg.Services, "steam")
	if useProvenEngine(cfg) {
		t.Fatal("active game needs zapret2")
	}
	advanced := strings.Join(platformEngineLaunch(".", cfg).Args, " ")
	for _, profile := range strings.Split(advanced, "--new") {
		if strings.Contains(profile, "selected-youtube-media.txt") && strings.Contains(profile, "--filter-udp=443") {
			if !strings.Contains(profile, "--lua-desync=fake:blob=quic_google:") || strings.Contains(profile, "--lua-desync=drop") {
				t.Fatal("another service disabled YouTube QUIC")
			}
			return
		}
	}
	t.Fatal("missing zapret2 media profile")
}
