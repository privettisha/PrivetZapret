package main

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestMediaProbeDistinguishesSiteFromPlaybackHost(t *testing.T) {
	if usableProbe("youtube", youtubeMediaProbeURL, EndpointCheck{Reachable: true, HTTPCode: 403}) {
		t.Fatal("blocked Google video response must not select a profile")
	}
	if !usableProbe("youtube", youtubeMediaProbeURL, EndpointCheck{Reachable: true, HTTPCode: 200}) {
		t.Fatal("healthy Google video response must count")
	}
	if !usableProbe("youtube", youtubeMediaProbeURL, EndpointCheck{Reachable: true, HTTPCode: 404}) {
		t.Fatal("CDN root without a video token should still prove connectivity")
	}
	if !usableProbe("soundcloud", soundcloudMediaProbeURL, EndpointCheck{Reachable: true, HTTPCode: 403}) {
		t.Fatal("expected CDN root response must count as reachable")
	}
	if usableProbe("soundcloud", soundcloudMediaProbeURL, EndpointCheck{Reachable: false, HTTPCode: 403}) {
		t.Fatal("a failed connection must not count as reachable")
	}
	if usableProbe("youtube", "https://www.youtube.com/generate_204", EndpointCheck{Reachable: true, HTTPCode: 500}) {
		t.Fatal("server errors must not count as working")
	}
}

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestWSProbeRetriesOnlyNetworkFailure(t *testing.T) {
	for _, retry := range []bool{false, true} {
		count := 0
		client := &http.Client{Transport: probeTransport(func(r *http.Request) (*http.Response, error) {
			count++
			if count == 1 {
				return nil, errors.New("connection reset")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header), Request: r}, nil
		})}
		result := autoTuneProbe(client, "https://example.com/", retry)
		if result.Reachable != retry {
			t.Fatalf("retry %v: %+v", retry, result)
		}
		want := 1
		if retry {
			want = 2
		}
		if count != want {
			t.Fatalf("unexpected attempts: %d", count)
		}
	}
	count := 0
	client := &http.Client{Transport: probeTransport(func(r *http.Request) (*http.Response, error) {
		count++
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header), Request: r}, nil
	})}
	result := autoTuneProbe(client, "https://example.com/", true)
	if count != 1 || result.HTTPCode != 403 {
		t.Fatal("HTTP denial must not be hidden by retry")
	}
}

func TestServiceAPIsRejectErrorsAsSuccess(t *testing.T) {
	for _, url := range []string{spotifyResolverProbeURL, "https://discord.com/api/v10/gateway"} {
		for _, code := range []int{401, 403, 429, 500} {
			if usableProbe("spotify", url, EndpointCheck{Reachable: true, HTTPCode: code}) {
				t.Fatalf("API error %d counted as success", code)
			}
		}
	}
}

func TestSiteRedirectsDoNotTriggerUnnecessaryProfileChanges(t *testing.T) {
	for _, address := range []string{"https://accounts.spotify.com/", "https://soundcloud.com/"} {
		if !usableProbe("spotify", address, EndpointCheck{Reachable: true, HTTPCode: 302}) {
			t.Fatalf("normal login redirect rejected: %s", address)
		}
		if usableProbe("spotify", address, EndpointCheck{Reachable: true, HTTPCode: 429}) {
			t.Fatal("rate limit reported as working")
		}
	}
	if usableProbe("discord", "https://discord.com/api/v10/gateway", EndpointCheck{Reachable: true, HTTPCode: 302}) {
		t.Fatal("API redirect accepted as valid API response")
	}
}
