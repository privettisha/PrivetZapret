package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func queryFor(name string) []byte {
	q := append([]byte(nil), testDNSQuery[:12]...)
	for _, label := range strings.Split(name, ".") {
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	return append(q, 0, 0, 1, 0, 1)
}

func TestDNSAcceptsCabinetHostAndReserve8443(t *testing.T) {
	host := strings.Repeat("a", 32) + ".dot.privetdns.ru"
	got, err := validateDNSEndpoint("  " + host + "\n")
	if err != nil || got != "tls://"+host {
		t.Fatalf("cabinet hostname rejected: %s %v", got, err)
	}
	if _, err := validateDNSEndpoint("https://reserve.dot.privetdns.ru:8443/dns-query/device/" + strings.Repeat("a", 48)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"https://dns.example.com:65536/dns-query", "https://dns.example.com:0/dns-query"} {
		if _, err := validateDNSEndpoint(raw); err == nil {
			t.Fatalf("invalid port accepted: %s", raw)
		}
	}
	p, err := newDNSProxy(host, []string{"192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if !p.personal || len(p.dotIPs) != 2 || p.dotHost != host {
		t.Fatal("DoT still depends on ISP bootstrap")
	}
}

func TestPersonalFailoverNeverSendsTokensToUnapprovedHost(t *testing.T) {
	token := strings.Repeat("a", 48)
	for _, raw := range []string{
		"https://dns.privetdns.ru/dns-query/device/" + token,
		"https://privetdns.ru/dns-query/device/" + token,
		"https://reserve.dot.privetdns.ru:8443/dns-query/device/" + token,
	} {
		u, _ := url.Parse(raw)
		if !approvedPersonalDoH(u) {
			t.Fatal(raw)
		}
		f := newDNSFailover(u)
		for _, target := range f.targets {
			v, _ := url.Parse(target.endpoint)
			if !approvedPersonalDoH(v) || v.Path != u.Path {
				t.Fatalf("credential leaked to %s", target.endpoint)
			}
		}
	}
	for _, raw := range []string{"https://dns.privetdns.ru.attacker.test/dns-query/device/" + token, "https://dns.privetdns.ru:8443/dns-query/device/" + token, "https://dns.privetdns.ru/dns-query/device/" + token + "?key=other"} {
		u, _ := url.Parse(raw)
		if approvedPersonalDoH(u) {
			t.Fatal("unapproved endpoint joined private failover")
		}
	}
}

func TestDNSFailoverBypassesStalledPrimaryAndCancelsIt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	stopped := make(chan struct{})
	answer, err := raceDNS(ctx, 2, func(ctx context.Context, index int) ([]byte, error) {
		if index == 0 {
			<-ctx.Done()
			close(stopped)
			return nil, ctx.Err()
		}
		return testDNSAnswer(), nil
	})
	if err != nil || !bytes.Equal(answer, testDNSAnswer()) {
		t.Fatalf("reserve failed: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stalled loser leaked")
	}
}

func TestDNSFailoverTriesPastSERVFAILAndStopsOnUnauthorized(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	answer, err := raceDNS(ctx, 2, func(_ context.Context, i int) ([]byte, error) {
		a := testDNSAnswer()
		if i == 0 {
			a[3] = (a[3] & 0xf0) | 2
		}
		return a, nil
	})
	if err != nil || answer[3]&15 != 0 {
		t.Fatal("SERVFAIL masked working reserve")
	}
	var later atomic.Int32
	_, err = raceDNS(ctx, 2, func(_ context.Context, i int) ([]byte, error) {
		if i == 0 {
			return nil, errDNSUnauthorized
		}
		later.Add(1)
		return testDNSAnswer(), nil
	})
	if !errors.Is(err, errDNSUnauthorized) {
		t.Fatal("access denial ignored")
	}
	time.Sleep(220 * time.Millisecond)
	if later.Load() != 0 {
		t.Fatal("access denial did not cancel reserve")
	}
}

func TestPersonalDNSFailureDoesNotLeakServiceToOrdinaryDNS(t *testing.T) {
	var plain atomic.Int32
	fallback, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer fallback.Close()
	go func() {
		b := make([]byte, 4096)
		for {
			_, address, err := fallback.ReadFrom(b)
			if err != nil {
				return
			}
			plain.Add(1)
			_, _ = fallback.WriteTo(testDNSAnswer(), address)
		}
	}()
	p := &dnsProxy{url: "https://dns.example/dns-query", personal: true, fallback: []string{fallback.LocalAddr().String()}, client: &http.Client{Transport: probeTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })}}
	query := queryFor("gemini.google.com")
	answer := p.resolve(query)
	if !validDNSMessage(query, answer) || answer[3]&15 != 2 || plain.Load() != 0 {
		t.Fatalf("private query leaked: %d %x", plain.Load(), answer)
	}
	// An unrelated domain remains on the original DNS, just like Connect.
	query = testDNSQuery
	answer = p.resolve(query)
	if len(answer) == 0 || plain.Load() != 1 {
		t.Fatal("ordinary Internet resolution failed")
	}
}

func TestDoHRedirectCannotForwardPersonalCredential(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: probeTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://attacker.test/"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}
	p := &dnsProxy{client: client, url: "https://dns.privetdns.ru/dns-query/device/" + strings.Repeat("a", 48)}
	if _, err := p.doh(context.Background(), testDNSQuery); err == nil || calls.Load() != 1 {
		t.Fatal("credential redirect followed")
	}
}

func TestDNSErrorDoesNotExposeURLToken(t *testing.T) {
	p := &dnsProxy{url: "https://dns.privetdns.ru/dns-query/device/secret-token", client: &http.Client{Transport: probeTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("connection failed") })}}
	_, err := p.doh(context.Background(), testDNSQuery)
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatal("secret exposed in error")
	}
}

func TestProtectedDNSPolicyCoversSubdomainsWithoutUnrelatedSuffixes(t *testing.T) {
	for _, name := range []string{"gemini.google.com", "chatgpt.com", "cdn.discordapp.com", "www.spotify.com"} {
		if !protectedDNSQuery(queryFor(name)) {
			t.Fatalf("missing Connect policy for %s", name)
		}
	}
	if protectedDNSQuery(queryFor("notchatgpt.com")) {
		t.Fatal("suffix match captured unrelated domain")
	}
}

func TestCertificateFailureIsNeverReportedAsDPIFailure(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer server.Close()
	check := checkEndpoint(&http.Client{Timeout: time.Second}, server.URL)
	if check.Failure != "certificate" {
		t.Fatalf("certificate error would trigger tuning: %+v", check)
	}
}
