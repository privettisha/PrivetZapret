package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Matches Connect v3.1.4's authenticated entrances. Tokens are never sent to
// unrelated hosts, redirects, public DNS or a different URL path.
var personalDoTHost = regexp.MustCompile(`^[a-z2-7]{32}\.dot\.privetdns\.ru$`)
var personalDoHPath = regexp.MustCompile(`^/dns-query/device/[A-Za-z0-9_-]{40,64}$`)
var errDNSUnauthorized = errors.New("подключение DNS отключено или срок доступа истёк")

func approvedPersonalDoH(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && personalDoHPath.MatchString(u.EscapedPath()) &&
		(((u.Hostname() == "dns.privetdns.ru" || u.Hostname() == "privetdns.ru") && (u.Port() == "" || u.Port() == "443")) || (u.Hostname() == "reserve.dot.privetdns.ru" && u.Port() == "8443"))
}

type dnsTarget struct {
	endpoint string
	client   *http.Client
}
type dnsFailover struct {
	targets   []dnsTarget
	mu        sync.Mutex
	preferred int
}

func newDNSFailover(original *url.URL) *dnsFailover {
	f := &dnsFailover{}
	add := func(host, ip, port string) {
		authority := host
		if port != "443" {
			authority += ":" + port
		}
		transport := &http.Transport{
			Proxy: nil, TLSClientConfig: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip, port))
			},
			TLSHandshakeTimeout: 2 * time.Second, ResponseHeaderTimeout: 3 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConnsPerHost: 16,
		}
		client := &http.Client{Transport: transport, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		f.targets = append(f.targets, dnsTarget{"https://" + authority + original.EscapedPath(), client})
	}
	add("dns.privetdns.ru", "31.76.244.138", "443")
	add("dns.privetdns.ru", "31.76.30.138", "443")
	add("privetdns.ru", "144.31.238.167", "443")
	add("reserve.dot.privetdns.ru", "31.76.30.138", "8443")
	add("reserve.dot.privetdns.ru", "31.76.244.138", "8443")
	for i, t := range f.targets {
		if strings.HasPrefix(t.endpoint, original.Scheme+"://"+original.Host+"/") {
			f.preferred = i
			break
		}
	}
	return f
}

func raceDNS(ctx context.Context, count int, query func(context.Context, int) ([]byte, error)) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		data []byte
		err  error
	}
	results := make(chan result, count)
	for i := 0; i < count; i++ {
		go func(index int) {
			if index > 0 {
				timer := time.NewTimer(time.Duration(index) * 200 * time.Millisecond)
				defer timer.Stop()
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
			}
			data, err := query(ctx, index)
			results <- result{data, err}
		}(i)
	}
	var temporary []byte
	for remaining := count; remaining > 0; remaining-- {
		select {
		case <-ctx.Done():
			if temporary != nil {
				return temporary, nil
			}
			return nil, ctx.Err()
		case r := <-results:
			if errors.Is(r.err, errDNSUnauthorized) {
				return nil, errDNSUnauthorized
			}
			if r.err != nil || len(r.data) < 12 {
				continue
			}
			if r.data[3]&15 == 2 {
				temporary = r.data
				continue
			}
			return r.data, nil
		}
	}
	if temporary != nil {
		return temporary, nil
	}
	return nil, errors.New("защищённые DNS-серверы недоступны")
}

func (f *dnsFailover) query(ctx context.Context, p *dnsProxy, query []byte) ([]byte, error) {
	f.mu.Lock()
	preferred := f.preferred
	f.mu.Unlock()
	return raceDNS(ctx, len(f.targets), func(ctx context.Context, position int) ([]byte, error) {
		index := (preferred + position) % len(f.targets)
		target := f.targets[index]
		answer, err := p.dohAt(ctx, query, target.client, target.endpoint)
		if err == nil && answer[3]&15 != 2 {
			f.mu.Lock()
			f.preferred = index
			f.mu.Unlock()
		}
		return answer, err
	})
}

var protectedDomains = func() map[string]bool {
	// This policy is bundled from our Connect release, not Nova.
	data, _ := commonPayload.ReadFile("payload/common/privetdns-domains.txt")
	out := make(map[string]bool)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			out[line] = true
		}
	}
	return out
}()

func dnsQuestion(query []byte) (string, int) {
	if len(query) < 12 || query[2]&0x80 != 0 || query[4] != 0 || query[5] != 1 {
		return "", 0
	}
	var labels []string
	i := 12
	for i < len(query) {
		length := int(query[i])
		i++
		if length == 0 {
			if i+4 > len(query) {
				return "", 0
			}
			return strings.ToLower(strings.Join(labels, ".")), i + 4
		}
		if length > 63 || i+length > len(query) || i+length > 267 {
			return "", 0
		}
		labels = append(labels, string(query[i:i+length]))
		i += length
	}
	return "", 0
}
func protectedDNSQuery(query []byte) bool {
	name, end := dnsQuestion(query)
	if end == 0 {
		return true
	}
	for name != "" {
		if protectedDomains[name] {
			return true
		}
		_, rest, ok := strings.Cut(name, ".")
		if !ok {
			break
		}
		name = rest
	}
	return false
}
func dnsFailureReply(query []byte) []byte {
	_, end := dnsQuestion(query)
	if end == 0 {
		return nil
	}
	answer := append([]byte(nil), query[:end]...)
	answer[2] = (query[2] & 0x79) | 0x80
	answer[3] = (query[3] & 0x10) | 0x82
	for i := 6; i < 12; i++ {
		answer[i] = 0
	}
	return answer
}
