package main

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

const maxDomains = 100

// Hostlists match a suffix, including its subdomains. Only a hostname ever
// reaches the config or engine, even when the pasted URL contains a token.
func domainName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\\\r\n\t ") {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + strings.TrimPrefix(raw, "//")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.HasSuffix(u.Host, ":") {
		return ""
	}
	if u.Port() != "" {
		n, err := strconv.Atoi(u.Port())
		if err != nil || n < 1 || n > 65535 {
			return ""
		}
	}
	host := strings.TrimPrefix(strings.TrimSuffix(u.Hostname(), "."), "*.")
	host, err = idna.Lookup.ToASCII(host)
	if err != nil || len(host) > 253 || net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return ""
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
	}
	if strings.Trim(host, ".0123456789") == "" {
		return ""
	}
	return strings.ToLower(host)
}

func normalizeDomains(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range values {
		if domain := domainName(raw); domain != "" && !seen[domain] {
			out = append(out, domain)
			seen[domain] = true
		}
	}
	return out
}

func parseDomainList(text, name string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for i, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		for _, raw := range strings.FieldsFunc(line, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' }) {
			host := domainName(raw)
			if host == "" {
				return nil, fmt.Errorf("%s, строка %d. Укажите домен или ссылку на сайт без логина и пароля", name, i+1)
			}
			if !seen[host] {
				out = append(out, host)
				seen[host] = true
			}
			if len(out) > maxDomains {
				return nil, fmt.Errorf("%s. Можно добавить до %d разных доменов", name, maxDomains)
			}
		}
	}
	return out, nil
}

func parseDomainLists(include, exclude string) ([]string, []string, error) {
	hosts, err := parseDomainList(include, "Свои домены")
	if err != nil {
		return nil, nil, err
	}
	skip, err := parseDomainList(exclude, "Исключения")
	if err != nil {
		return nil, nil, err
	}
	for _, host := range hosts {
		for _, parent := range skip {
			if host == parent || strings.HasSuffix(host, "."+parent) {
				return nil, nil, fmt.Errorf("домен %s уже попадает под исключение %s. Уберите его из одного списка", host, parent)
			}
		}
	}
	return hosts, skip, nil
}
