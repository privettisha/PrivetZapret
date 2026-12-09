//go:build linux

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os/exec"
	"reflect"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
)

type fakeResolved struct {
	mu          sync.Mutex
	state       linuxResolvedState
	failDefault bool
}

func (f *fakeResolved) GetLink(index int32) (dbus.ObjectPath, *dbus.Error) {
	return "/org/freedesktop/resolve1/link/test", nil
}
func (f *fakeResolved) SetLinkDNSEx(_ int32, v []resolvedServer) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.Servers = v
	return nil
}
func (f *fakeResolved) SetLinkDomains(_ int32, v []resolvedDomain) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.Domains = v
	return nil
}
func (f *fakeResolved) SetLinkDefaultRoute(_ int32, v bool) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failDefault {
		f.failDefault = false
		return dbus.MakeFailedError(errors.New("injected failure"))
	}
	f.state.DefaultRoute = v
	return nil
}
func (f *fakeResolved) SetLinkDNSOverTLS(_ int32, v string) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.TLS = v
	return nil
}
func (f *fakeResolved) SetLinkDNSSEC(_ int32, v string) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state.DNSSEC = v
	return nil
}
func (f *fakeResolved) FlushCaches() *dbus.Error { return nil }
func (f *fakeResolved) GetAll(_ string) (map[string]dbus.Variant, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return map[string]dbus.Variant{"DNSEx": dbus.MakeVariant(f.state.Servers), "Domains": dbus.MakeVariant(f.state.Domains), "DefaultRoute": dbus.MakeVariant(f.state.DefaultRoute), "DNSOverTLS": dbus.MakeVariant(f.state.TLS), "DNSSEC": dbus.MakeVariant(f.state.DNSSEC)}, nil
}

func TestResolvedApplyAndRestoreOnIsolatedDBus(t *testing.T) {
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon unavailable")
	}
	cmd := exec.Command(path, "--session", "--nofork", "--print-address=1")
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	scanner := bufio.NewScanner(output)
	if !scanner.Scan() {
		t.Fatal("private bus did not start")
	}
	address := scanner.Text()
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", address)
	bus, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	if _, err := bus.RequestName(resolvedName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	iface, err := net.InterfaceByName("lo")
	if err != nil {
		t.Fatal(err)
	}
	original := linuxResolvedState{Index: int32(iface.Index), Interface: iface.Name, Servers: []resolvedServer{{2, []byte{9, 9, 9, 9}, 853, "dns.quad9.net"}}, Domains: []resolvedDomain{{"corp.example", false}}, TLS: "yes", DNSSEC: "allow-downgrade"}
	fake := &fakeResolved{state: original}
	if err := bus.Export(fake, "/org/freedesktop/resolve1", resolvedManager); err != nil {
		t.Fatal(err)
	}
	if err := bus.Export(fake, "/org/freedesktop/resolve1/link/test", "org.freedesktop.DBus.Properties"); err != nil {
		t.Fatal(err)
	}
	if err := applyResolvedDNS(&original); err != nil {
		t.Fatal(err)
	}
	current, err := readResolvedDNS(original.Index, original.Interface)
	if err != nil || !resolvedDNSOwned(current) || current.TLS != "no" {
		t.Fatalf("system DNS did not apply: %+v %v", current, err)
	}
	if err := restoreResolvedDNS(&original); err != nil {
		t.Fatal(err)
	}
	current, err = readResolvedDNS(original.Index, original.Interface)
	if err != nil || !reflect.DeepEqual(*current, original) {
		t.Fatalf("system DNS not restored: %+v %v", current, err)
	}
	fake.mu.Lock()
	fake.failDefault = true
	fake.mu.Unlock()
	if err := applyResolvedDNS(&original); err == nil {
		t.Fatal("partial apply accepted")
	}
	current, err = readResolvedDNS(original.Index, original.Interface)
	if err != nil || !reflect.DeepEqual(*current, original) {
		t.Fatalf("partial apply did not roll back: %+v %v", current, err)
	}
}

func TestResolvedSnapshotPreservesTLSAddressAndRouting(t *testing.T) {
	value := dbus.MakeVariant([]struct {
		Family  int32
		Address []byte
		Port    uint16
		Name    string
	}{{2, []byte{9, 9, 9, 9}, 853, "dns.quad9.net"}})
	var servers []resolvedServer
	if err := dbus.Store([]any{value.Value()}, &servers); err != nil {
		t.Fatal(err)
	}
	s := linuxResolvedState{Index: 2, Interface: "eth0", Servers: servers, Domains: []resolvedDomain{{"corp.example", false}}, TLS: "yes", DNSSEC: "allow-downgrade"}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored linuxResolvedState
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Servers[0].Name != "dns.quad9.net" || restored.Servers[0].Port != 853 || restored.TLS != "yes" || restored.Domains[0].Routing {
		t.Fatal("original resolved settings lost")
	}
	if resolvedDNSOwned(&restored) {
		t.Fatal("external DNS marked as ours")
	}
	restored.Servers = []resolvedServer{{Family: 2, Address: net.ParseIP("127.0.0.55").To4(), Port: 53}}
	if !resolvedDNSOwned(&restored) {
		t.Fatal("owned loopback DNS not recognized")
	}
}

func TestLinuxOriginalResolverAvoidsResolvedRecursion(t *testing.T) {
	servers := dnsNameservers([]byte("nameserver 127.0.0.53\nnameserver 127.0.0.54\nnameserver 127.0.0.55\nnameserver 192.0.2.1\n"))
	if len(servers) != 1 || servers[0] != "192.0.2.1" {
		t.Fatalf("recursive DNS fallback: %v", servers)
	}
}
