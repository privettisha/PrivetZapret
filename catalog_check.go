package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// These are public HTTPS endpoints only. No user-provided domains, login
// credentials or personal DNS paths are sent during catalogue checks.
func catalogueURL(s ServiceDefinition) string {
	switch s.ID {
	case "warp":
		return "https://one.one.one.one/"
	case "telegram":
		return "https://telegram.org/"
	case "youtube":
		return "https://www.youtube.com/generate_204"
	case "discord":
		return "https://discord.com/api/v10/gateway"
	case "spotify":
		return spotifyResolverProbeURL
	case "threads":
		return "https://www.threads.com/"
	case "linkedin", "instagram", "facebook", "whatsapp", "dailymotion", "tiktok", "twitch", "roblox", "ea", "ubisoft", "cod", "fortnite", "reddit", "pinterest", "patreon":
		return "https://www." + s.Domains[0] + "/"
	case "steam":
		return "https://steamcommunity.com/"
	}
	return "https://" + s.Domains[0] + "/"
}

type siteResult struct {
	Service ServiceDefinition
	Check   EndpointCheck
}

func (r siteResult) summary() string {
	if !r.Check.Reachable {
		if r.Check.Failure == "canceled" {
			return "Проверка прервана"
		}
		return r.Check.Error
	}
	if r.Check.HTTP3Only {
		return "Видеосервер ответил по HTTP/3"
	}
	if r.Service.ID == "youtube" && r.Check.HTTPCode == 204 {
		return fmt.Sprintf("Видеосервер отвечает  ·  %d мс", r.Check.LatencyMS)
	}
	return fmt.Sprintf("HTTP %d  ·  %d мс", r.Check.HTTPCode, r.Check.LatencyMS)
}
func (r siteResult) available() bool {
	return r.Check.Reachable && r.Check.HTTPCode >= 200 && r.Check.HTTPCode < 400 && usableProbe(r.Service.ID, catalogueURL(r.Service), r.Check)
}

func checkCatalogue(ctx context.Context, services []ServiceDefinition, youtubeProfile string, progress func(siteResult)) []siteResult {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	client := newProbeClient()
	defer client.CloseIdleConnections()
	results := make([]siteResult, len(services))
	var wg sync.WaitGroup
	for i, s := range services {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var check EndpointCheck
			if s.ID == "youtube" {
				check = checkYouTubeProfile(ctx, client, youtubeProfile)
			} else {
				check = checkEndpointContext(ctx, client, catalogueURL(s))
			}
			r := siteResult{s, check}
			results[i] = r
			if progress != nil {
				progress(r)
			}
		}()
	}
	wg.Wait()
	return results
}

func catalogueSummary(results []siteResult) string {
	available := 0
	var failed []string
	for _, r := range results {
		if r.available() {
			available++
			continue
		}
		failed = append(failed, r.Service.Name+" — "+r.summary())
	}
	text := fmt.Sprintf("Ответили без ошибки  %d из %d", available, len(results))
	if len(failed) > 0 {
		text += "\n" + strings.Join(failed, "\n")
	}
	return text
}
