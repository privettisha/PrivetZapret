package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"
)

// The watch page selects a cache for this connection. Extract only a verified
// Googlevideo hostname. Never follow links or replay a signed media URL.
const youtubeSamplePage = "https://www.youtube.com/watch?v=aqz-KE-bpKQ"

var cachePattern = regexp.MustCompile(`(?:^|[^a-zA-Z0-9._-])(r{1,2}[0-9]{1,3}---sn-[a-z0-9-]{1,48}\.googlevideo\.com)(?:$|[/\\?"' :])`)
var errVideoRoute = errors.New("YouTube открывается, но видеосервер не отвечает на TCP-подключение. Профиль сохранён.")

var errVideoTLS = errors.New("Проверенные профили не восстановили TLS-соединение с видеосервером YouTube. Возвращён прежний профиль.")

func youtubeCacheURL(body io.Reader) string {
	data, err := io.ReadAll(io.LimitReader(body, 2<<20))
	if err != nil {
		return ""
	}
	m := cachePattern.FindSubmatch(data)
	if len(m) != 2 {
		return ""
	}
	return "https://" + string(m[1]) + "/generate_204"
}

func youtubeMediaCheck(ctx context.Context, client *http.Client, retryTLS bool) EndpointCheck {
	// Use the same route for the page and the cache. A redirect to a consent
	// screen must not turn into a successful test or an unrelated cache probe.
	c := *client
	c.Jar = nil
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var target string
	page := checkEndpointBody(ctx, &c, youtubeSamplePage, func(r io.Reader) { target = youtubeCacheURL(r) })
	if !page.Reachable {
		return page
	}
	if page.HTTPCode != http.StatusOK || target == "" {
		return EndpointCheck{Failure: "video-discovery", Phase: "http", Error: "YouTube не указал видеосервер для проверки"}
	}
	media := autoTuneProbeContext(ctx, &c, target, retryTLS)
	if media.Failure == "tcp" || media.Failure == "connect" {
		if !retryTLS && ctx.Err() == nil {
			media = checkEndpointContext(ctx, &c, target)
		}
		if media.Failure == "tcp" || media.Failure == "connect" {
			media.Failure = "video-tcp"
			media.Error = "Сайт открылся, видеосервер не отвечает по TCP"
		}
	}
	if media.Failure == "tls" {
		media.Failure = "video-tls"
		media.Error = "Видеосервер не завершил TLS-соединение"
	}
	if media.Reachable && media.HTTPCode != http.StatusNoContent {
		media.Failure = "video-http"
	}
	return media
}

func youtubeHealth(ctx context.Context, client *http.Client, retryTLS bool) serviceHealth {
	result := youtubeMediaCheck(ctx, client, retryTLS)
	if result.Reachable && result.HTTPCode == http.StatusNoContent {
		return serviceHealth{Healthy: true}
	}
	if result.Failure == "" {
		result.Failure = "video-http"
	}
	return serviceHealth{Failure: result.Failure}
}

func videoRouteTest(client *http.Client) EndpointCheck {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return youtubeMediaCheck(ctx, client, false)
}
