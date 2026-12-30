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
		result := youtubeHealth(youtubeMediaCheck(context.Background(), client, false, nil))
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
	result := videoRouteTest(c, youtubeHTTP3)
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

func TestMediaQUICFallback(t *testing.T) {
	const endpoint = "https://rr7---sn-example.googlevideo.com/generate_204"
	for _, tc := range []struct {
		name    string
		tcp, h3 int
		wantH3  bool
		wantOK  bool
	}{
		{"tcp", 204, 0, false, true},
		{"reject", 403, 204, false, false},
		{"quic", 0, 204, true, true},
		{"wrong reply", 0, 302, true, false},
		{"unavailable", 0, 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: probeTransport(func(req *http.Request) (*http.Response, error) {
				response := &http.Response{StatusCode: tc.tcp, Header: make(http.Header), Body: http.NoBody, Request: req}
				if req.URL.String() == youtubeSamplePage {
					response.StatusCode = 200
					response.Body = io.NopCloser(strings.NewReader(endpoint))
				} else if tc.tcp == 0 {
					return nil, errors.New("unavailable")
				}
				return response, nil
			})}
			calls := 0
			result := youtubeMediaCheck(context.Background(), client, false, func(ctx context.Context, address string) EndpointCheck {
				calls++
				if address != endpoint {
					t.Fatalf("unrelated address: %s", address)
				}
				return EndpointCheck{Reachable: tc.h3 > 0, HTTPCode: tc.h3}
			})
			if (calls == 1) != tc.wantH3 || youtubeHealth(result).Healthy != tc.wantOK || result.HTTP3Only != (tc.wantH3 && tc.wantOK) {
				t.Fatalf("h3=%d result=%+v", calls, result)
			}
		})
	}
}

func TestTCPOnlyProfileCanRecoverOnStandardQUIC(t *testing.T) {
	env, cfg, applied := testTuneEnvironment(t)
	cfg.YoutubeProfile = "tcp"
	checks := 0
	env.Probe = func(_ context.Context, c Config, s string) serviceHealth {
		if s != "youtube" {
			return serviceHealth{Healthy: true}
		}
		if c.YoutubeProfile == "tcp" {
			return serviceHealth{Failure: "video-tcp"}
		}
		checks++
		return serviceHealth{Healthy: true, HTTP3Only: true}
	}
	chosen, err := tuneService(context.Background(), "youtube", env, 0)
	if err != nil || chosen != "standard" || cfg.YoutubeProfile != "standard" || checks != 2 || len(*applied) != 1 {
		t.Fatalf("profile=%s changes=%v confirmations=%d error=%v", chosen, *applied, checks, err)
	}
}
