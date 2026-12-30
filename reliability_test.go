package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestDomainInput(t *testing.T) {
	got, skip, err := parseDomainLists("HTTPS://ExAmple.com:443/a?secret=do-not-log, *.example.com.\nпример.рф; b.org:8080 # тест", "private.example.com")
	if err != nil || strings.Join(got, ",") != "example.com,xn--e1afmkfd.xn--p1ai,b.org" || strings.Join(skip, ",") != "private.example.com" {
		t.Fatalf("%v %v %v", got, skip, err)
	}
	for _, bad := range []string{"127.0.0.1", "https://name:do-not-log@example.com", "-a.example", "bad..com", "https://[::1]/", "a.com:65536", "local", "example.org\nx.*.com", "ftp://server.org/"} {
		if _, _, err := parseDomainLists(bad, ""); err == nil || strings.Contains(err.Error(), "do-not-log") {
			t.Errorf("validation error for %s", bad)
		}
	}
	if _, _, err := parseDomainLists("chat.example.com", "example.com"); err == nil {
		t.Error("exclusion not detected")
	}
	if _, _, err := parseDomainLists("myexample.com", "example.com"); err != nil {
		t.Error("unrelated suffix")
	}
	var text strings.Builder
	for i := 0; i <= maxDomains; i++ {
		fmt.Fprintf(&text, "s%d.example ", i)
	}
	if _, err := parseDomainList(text.String(), "list"); err == nil {
		t.Error("limit ignored")
	}
}

func TestDNSAccessAndRouting(t *testing.T) {
	for in, want := range map[string]string{
		"dns.example.com:8853":          "tls://dns.example.com:8853",
		"https://example.org/dns-query": "https://example.org/dns-query",
		"dns.example.com":               "tls://dns.example.com",
		"tls://dns.example.com":         "tls://dns.example.com",
	} {
		if got, err := validateDNSEndpoint(in); err != nil || got != want {
			t.Error(in, got, err)
		}
	}
	p := dnsProxy{personal: true, custom: []string{"example.org"}, excluded: []string{"skip.example.org"}}
	for name, want := range map[string]bool{"a.example.org": true, "example.org": true, "x.skip.example.org": false, "myexample.org": false} {
		if p.useSecureDNS(queryFor(name)) != want {
			t.Error(name)
		}
	}
	q := queryFor("example.com")
	if checkDNSAnswer(q, nil) == nil {
		t.Fatal("empty answer accepted")
	}
	var m dnsmessage.Message
	if err := m.Unpack(q); err != nil {
		t.Fatal(err)
	}
	m.Response = true
	m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Class: dnsmessage.ClassINET, Type: dnsmessage.TypeA}, Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}}}}
	answer, _ := m.Pack()
	if err := checkDNSAnswer(q, answer); err != nil {
		t.Fatal(err)
	}
	for _, code := range []dnsmessage.RCode{dnsmessage.RCodeNameError, dnsmessage.RCodeRefused, dnsmessage.RCodeServerFailure} {
		m.RCode = code
		answer, _ := m.Pack()
		if checkDNSAnswer(q, answer) == nil {
			t.Error("accepted error", code)
		}
	}
}

func TestChangeConfigRollbackAndCustomOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := saveConfig(path, "balanced"); err != nil {
		t.Fatal(err)
	}
	old := loadConfig(path)
	c := old
	c.Services = []string{}
	c.CustomDomains = []string{"example.org"}
	starts := 0
	err := changeConfig(path, c, true, func() error { return nil }, func() error {
		starts++
		if starts == 1 {
			return errors.New("unavailable")
		}
		return nil
	})
	if err == nil || starts != 2 || !reflect.DeepEqual(loadConfig(path), old) {
		t.Fatal("failed to restore config")
	}
	if err = changeConfig(path, c, false, nil, nil); err != nil {
		t.Fatal(err)
	}
	got := loadConfig(path)
	if len(got.Services) != 0 || len(got.CustomDomains) != 1 {
		t.Fatal("custom only not saved")
	}
	c.CustomDomains = nil
	if err := changeConfig(path, c, true, nil, nil); err == nil {
		t.Error("empty config applied")
	}
}

func TestUpdateVerificationAndReplacement(t *testing.T) {
	valid := "{\"tag_name\":\"v0.9.9\"}"
	for _, raw := range []string{"{}", strings.Replace(valid, "}", ",\"draft\":true}", 1), strings.Replace(valid, "}", ",\"prerelease\":true}", 1), strings.Replace(valid, "v0.9.9", "v1../", 1)} {
		if _, err := parseRelease(strings.NewReader(raw)); err == nil {
			t.Error(raw)
		}
	}
	if _, err := parseRelease(strings.NewReader(valid)); err != nil {
		t.Fatal(err)
	}
	data := []byte("candidate")
	sum := fmt.Sprintf("%x  app\n", sha256.Sum256(data))
	if err := verifyDownload(data, []byte(sum), "app"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", sum + sum, strings.Replace(sum, "app", "other", 1), strings.Repeat("0", 64) + "  app"} {
		if verifyDownload(data, []byte(bad), "app") == nil {
			t.Error("invalid checksum accepted")
		}
	}
	dst := filepath.Join(t.TempDir(), "app")
	if err := replaceProgram(dst, []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := replaceProgram(dst, data); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "candidate" {
		t.Error("update not installed")
	}
}

func TestManagedWarpProtocolAndDNS(t *testing.T) {
	f := &fakeWarp{mode: "doh", status: "Disconnected"}
	m := testWarpManager(t, f)
	proto := "MASQUE"
	m.run = func(args ...string) ([]byte, error) {
		if strings.Join(args, " ") == "-j settings" {
			return json.Marshal(map[string]any{"settings": map[string]string{"operation_mode": f.mode, "warp_tunnel_protocol": proto}})
		}
		if len(args) == 4 && args[2] == "set" {
			proto = args[3]
			return nil, nil
		}
		return f.run(args...)
	}
	if err := m.connectWith("WireGuard"); err != nil || proto != "WireGuard" {
		t.Fatal(err, proto)
	}
	err := m.withPausedTunnel(func() error {
		if f.status != "Disconnected" || proto != "MASQUE" {
			t.Fatal("changed DNS on tunnel")
		}
		return errors.New("DNS probe failed")
	})
	if err == nil || proto != "WireGuard" || f.status != "Connected" {
		t.Fatal("reconnect failed", err)
	}
	if err = m.disconnect(); err != nil || proto != "MASQUE" || f.mode != "doh" {
		t.Fatal("restore failed", err)
	}
	if v := describeWarp(warpSnapshotState{Mode: "doh", Status: "Connected"}, false); v.Ready || !strings.Contains(v.Text, "только DNS") {
		t.Fatal(v)
	}
}

func TestPreserveDamagedConfigBeforeInstallerOrServiceStop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	malformed := []byte("{\"mode\":\"balanced\",")
	if err := os.WriteFile(path, malformed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(path, "strong"); err == nil {
		t.Fatal("overwrote damaged configuration")
	}
	if err := changeConfig(path, Config{Services: defaultServices()}, true, nil, nil); err == nil {
		t.Fatal("stopped the service")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(malformed) {
		t.Error("original settings lost")
	}
}

func TestValidationDoesNotCompeteWithService(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "check dir")
	for _, bin := range []string{"winws.exe", "winws2.exe", "nfqws", "nfqws2"} {
		live := []string{"--filter-tcp=443", "--hostlist=selected.txt"}
		launch := engineLaunch{Path: filepath.Join("engine", bin), Args: append([]string(nil), live...)}
		got := launch.validationArgs(dir)
		want := []string{"--dry-run"}
		if strings.HasSuffix(bin, ".exe") {
			want = append(want, "--wf-save="+filepath.Join(dir, "check-filter.txt"))
		}
		if !reflect.DeepEqual(got, append(want, live...)) || !reflect.DeepEqual(live, launch.Args) {
			t.Fatalf("%s: check %q runtime %q", bin, got, launch.Args)
		}
	}
}

func TestReapplyingActiveProfileKeepsStreams(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := saveConfig(path, "balanced"); err != nil {
		t.Fatal(err)
	}
	want := loadConfig(path)
	fail := func() error { t.Fatal("unchanged profile interrupted the service"); return nil }
	if err := changeConfig(path, want, true, fail, fail); err != nil {
		t.Fatal(err)
	}
}
