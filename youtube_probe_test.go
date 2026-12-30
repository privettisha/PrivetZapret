package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestYoutubeCacheSelection(t *testing.T) {
	for _, tc := range []struct{ html, want string }{
		{`"https://rr7---sn-example-a.googlevideo.com/videoplayback?sig=private"`, "https://rr7---sn-example-a.googlevideo.com/generate_204"},
		{`https:\/\/rr1---sn-u15hn5-5h.googlevideo.com\/generate_204`, "https://rr1---sn-u15hn5-5h.googlevideo.com/generate_204"},
		{`"https://rr9---sn-test.googlevideo.com.invalid/video"`, ""},
		{`"https://rr9---sn-test.googlevideo.com@evil.example/video"`, ""},
		{`"https://other.invalid/redirect?url=http://localhost"`, ""},
		{strings.Repeat("x", 2<<20) + " https://rr3---sn-test.googlevideo.com/", ""},
	} {
		if got := youtubeCacheURL(strings.NewReader(tc.html)); got != tc.want {
			t.Fatalf("got %q want %q", got, tc.want)
		}
	}
}

func TestYoutubeVerifiesAssignedMediaOnSameTransport(t *testing.T) {
	for _, code := range []int{200, 204, 302, 403, 404, 500, 0} {
		calls := 0
		client := &http.Client{Transport: probeTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Header.Get("Cookie") != "" {
				t.Fatal("unexpected cookie")
			}
			status, html := 200, "https://rr3---sn-example.googlevideo.com/videoplayback?secret=test"
			if calls == 1 {
				if req.URL.String() != youtubeSamplePage {
					t.Fatal("missing watch page")
				}
			} else {
				if req.URL.String() != "https://rr3---sn-example.googlevideo.com/generate_204" {
					t.Fatal("unexpected CDN request")
				}
				if code == 0 {
					return nil, errors.New("connection failed")
				}
				status, html = code, ""
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(html)), Request: req, Header: make(http.Header)}, nil
		})}
		result := youtubeHealth(context.Background(), client, false)
		if result.Healthy != (code == 204) {
			t.Fatalf("status %d yielded %+v", code, result)
		}
		if code == 0 && (calls != 3 || result.Failure != "video-tcp") {
			t.Fatalf("retry %d: %+v", calls, result)
		}
		if code != 0 && calls != 2 {
			t.Fatalf("made %d requests", calls)
		}
	}
}

func TestYoutubeUnavailableRoutePreservesProfile(t *testing.T) {
	env, _, applied := testTuneEnvironment(t)
	env.Probe = func(context.Context, Config, string) serviceHealth { return serviceHealth{Failure: "video-tcp"} }
	_, err := tuneService(context.Background(), "youtube", env, 0)
	if !errors.Is(err, errVideoRoute) || len(*applied) != 0 {
		t.Fatalf("unexpected restart or lost cause: %v %v", err, *applied)
	}
}

func TestYoutubePublicProbe(t *testing.T) {
	if os.Getenv("PRIVETZAPRET_CHECK_YOUTUBE") != "1" {
		t.Skip("explicit public network check required")
	}
	c := newProbeClient()
	defer c.CloseIdleConnections()
	result := videoRouteTest(c)
	t.Logf("direct: %+v", result)
	if youtubeWarpConnected() {
		r := warpMediaProbe()
		t.Logf("local WARP proxy: %+v", r)
		if r.HTTPCode != 204 {
			t.Fatal("expected a 204 from the assigned video server")
		}
	}
}

func TestYoutubeTLSReportsVideoFailureAndRestoresProfile(t *testing.T) {
	env, cfg, applied := testTuneEnvironment(t)
	original := *cfg
	env.Probe = func(context.Context, Config, string) serviceHealth { return serviceHealth{Failure: "video-tls"} }
	_, err := tuneService(context.Background(), "youtube", env, 1)
	if !errors.Is(err, errVideoTLS) || len(*applied) != 2 || cfg.YoutubeProfile != original.YoutubeProfile {
		t.Fatalf("profile not restored or missing video diagnosis: %v %v", err, *applied)
	}
}
