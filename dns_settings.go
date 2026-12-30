package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func checkDNSAnswer(query, answer []byte) error {
	var m dnsmessage.Message
	if !validDNSMessage(query, answer) || m.Unpack(answer) != nil || m.Truncated || len(m.Questions) != 1 ||
		!strings.EqualFold(m.Questions[0].Name.String(), "example.com.") || m.Questions[0].Type != dnsmessage.TypeA || m.Questions[0].Class != dnsmessage.ClassINET {
		return errors.New("DNS вернул некорректный ответ")
	}
	if m.RCode != dnsmessage.RCodeSuccess {
		return fmt.Errorf("DNS отклонил запрос (%s)", m.RCode)
	}
	for _, a := range m.Answers {
		if a.Header.Type == dnsmessage.TypeA && a.Header.Class == dnsmessage.ClassINET {
			return nil
		}
	}
	return errors.New("DNS не вернул адрес для example.com")
}

// Probe the configured resolver directly. A successful answer from the ISP
// fallback would be a false positive, especially for a revoked personal URL.
func probeDNS(endpoint string) (time.Duration, error) {
	endpoint, err := validateDNSEndpoint(endpoint)
	if err != nil {
		return 0, err
	}
	servers, err := platformOriginalDNS()
	if err != nil {
		return 0, err
	}
	proxy, err := newDNSProxy(endpoint, servers)
	if err != nil {
		return 0, err
	}
	defer proxy.Close()
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: 0x1234, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	query, err := m.Pack()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	start := time.Now()
	answer, err := proxy.secure(ctx, query)
	if err != nil {
		return 0, fmt.Errorf("проверка DNS: %w", err)
	}
	return time.Since(start), checkDNSAnswer(query, answer)
}

func platformSetDNS(raw string, enabled bool) error {
	return fullWarp.withPausedTunnel(func() error { return applyDNSSetting(raw, enabled) })
}
func applyDNSSetting(raw string, enabled bool) error {
	cfg := loadConfig(platformConfigPath())
	raw = strings.TrimSpace(raw)
	if enabled && raw == "" {
		return errors.New("вставьте ссылку DoH или имя сервера DoT")
	}
	if raw != "" {
		endpoint, err := validateDNSEndpoint(raw)
		if err != nil {
			return err
		}
		raw = endpoint
	}
	if enabled {
		if _, err := probeDNS(raw); err != nil {
			return err
		}
	} else if !platformStatus().Active {
		if err := platformRestoreDNS(); err != nil {
			return err
		}
	}
	cfg.DNSURL, cfg.DNSEnabled = raw, enabled
	return platformApplyConfig(cfg)
}

func configuredProxy(cfg Config, original []string) (*dnsProxy, error) {
	p, err := newDNSProxy(cfg.DNSURL, original)
	if err != nil {
		return nil, err
	}
	p.custom = cfg.CustomDomains
	p.excluded = cfg.ExcludeDomains
	return p, nil
}

func (p *dnsProxy) useSecureDNS(query []byte) bool {
	if !p.personal {
		return true
	}
	name, end := dnsQuestion(query)
	if end == 0 {
		return true
	}
	matches := func(domains []string) bool {
		for _, host := range domains {
			if name == host || strings.HasSuffix(name, "."+host) {
				return true
			}
		}
		return false
	}
	return !matches(p.excluded) && (matches(p.custom) || protectedDNSQuery(query))
}
