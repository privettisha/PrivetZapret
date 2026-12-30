package main

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"
)

type EndpointCheck struct {
	HTTP3Only bool   `json:"http3_only,omitempty"`
	Reachable bool   `json:"reachable"`
	HTTPCode  int    `json:"http_code,omitempty"`
	Error     string `json:"error,omitempty"`
	Phase     string `json:"phase,omitempty"`
	Failure   string `json:"failure,omitempty"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
}

const youtubeMappingProbeURL = "https://redirector.googlevideo.com/report_mapping"
const spotifyMediaProbeURL = "https://audio-ak-spotify-com.akamaized.net/"
const spotifyResolverProbeURL = "https://apresolve.spotify.com/?type=accesspoint&type=dealer&type=spclient"
const discordMediaProbeURL = "https://cdn.discordapp.com/"
const soundcloudMediaProbeURL = "https://cf-media.sndcdn.com/"

func connectivityCheck(youtubeProfile string) map[string]EndpointCheck {
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, TLSHandshakeTimeout: 3 * time.Second},
	}
	targets := map[string]string{
		"youtube":                 "https://www.youtube.com/generate_204",
		"preview":                 "https://i.ytimg.com/vi/jfKfPfyJRdk/default.jpg",
		"video_server":            youtubeSamplePage,
		"video_mapping":           youtubeMappingProbeURL,
		"soundcloud_media_server": soundcloudMediaProbeURL,
		"spotify_resolver":        spotifyResolverProbeURL,
		"spotify_media":           spotifyMediaProbeURL,
		"discord_gateway":         "https://discord.com/api/v10/gateway",
		"discord_media":           discordMediaProbeURL,
	}
	checks := make(map[string]EndpointCheck, len(targets))
	results := make(chan struct {
		name  string
		check EndpointCheck
	}, len(targets))
	for name, address := range targets {
		go func(name, address string) {
			var result EndpointCheck
			if name == "video_server" {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				result = checkYouTubeProfile(ctx, client, youtubeProfile)
			} else {
				result = checkEndpoint(client, address)
			}
			results <- struct {
				name  string
				check EndpointCheck
			}{name, result}
		}(name, address)
	}
	for range targets {
		result := <-results
		checks[result.name] = result.check
	}
	return checks
}

func checkEndpoint(client *http.Client, address string) EndpointCheck {
	return checkEndpointContext(context.Background(), client, address)
}

func checkEndpointContext(ctx context.Context, client *http.Client, address string) EndpointCheck {
	return checkEndpointBody(ctx, client, address, nil)
}

func checkEndpointBody(ctx context.Context, client *http.Client, address string, inspect func(io.Reader)) EndpointCheck {
	select {
	case probeSlots <- struct{}{}:
		defer func() { <-probeSlots }()
	case <-ctx.Done():
		return EndpointCheck{Failure: "canceled", Error: "Проверка отменена"}
	}
	started := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return EndpointCheck{Error: "Некорректный адрес"}
	}
	// A timeout before TCP connects calls for a different fix than a timeout
	// during TLS or while waiting for an HTTP response. Keep the report useful
	// without exposing a user's address, DNS answer or request details.
	var stage atomic.Value
	stage.Store("connect")
	trace := &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { stage.Store("dns") },
		ConnectStart:      func(_, _ string) { stage.Store("tcp") },
		TLSHandshakeStart: func() { stage.Store("tls") },
		WroteRequest:      func(httptrace.WroteRequestInfo) { stage.Store("http") },
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	req.Header.Set("User-Agent", "PrivetZapret/"+appVersion)
	resp, err := client.Do(req)
	if err != nil {
		phase := stage.Load().(string)
		label := map[string]string{"connect": "соединение", "dns": "DNS", "tcp": "TCP", "tls": "TLS", "http": "HTTP"}[phase]
		failure, message := phase, label+": ошибка соединения"
		var dnsErr *net.DNSError
		var unknownCA x509.UnknownAuthorityError
		var invalidCert x509.CertificateInvalidError
		var hostname x509.HostnameError
		switch {
		case ctx.Err() != nil:
			failure = "canceled"
		case errors.As(err, &dnsErr):
			phase, failure, message = "dns", "dns", "DNS: ошибка разрешения имени"
		case errors.As(err, &unknownCA), errors.As(err, &invalidCert), errors.As(err, &hostname):
			failure, message = "certificate", "TLS: ошибка сертификата"
		default:
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				message = label + ": тайм-аут"
			}
		}
		return EndpointCheck{Error: message, Phase: phase, Failure: failure, LatencyMS: time.Since(started).Milliseconds()}
	}
	if inspect != nil && resp.StatusCode == http.StatusOK {
		inspect(resp.Body)
	}
	_ = resp.Body.Close()
	return EndpointCheck{Reachable: true, HTTPCode: resp.StatusCode, Phase: "http", LatencyMS: time.Since(started).Milliseconds()}
}
