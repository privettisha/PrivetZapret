//go:build linux

package main

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/godbus/dbus/v5"
)

type resolvedServer struct {
	Family  int32
	Address []byte
	Port    uint16
	Name    string
}
type resolvedDomain struct {
	Name    string
	Routing bool
}
type linuxResolvedState struct {
	Index        int32
	Interface    string
	Servers      []resolvedServer
	Domains      []resolvedDomain
	DefaultRoute bool
	TLS          string
	DNSSEC       string
}

const resolvedName = "org.freedesktop.resolve1"
const resolvedManager = resolvedName + ".Manager"
const resolvedLink = resolvedName + ".Link"

func snapshotResolvedDNS() (*linuxResolvedState, error) {
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(1, 1, 1, 1), Port: 53})
	if err != nil {
		return nil, err
	}
	local := conn.LocalAddr().(*net.UDPAddr).IP
	_ = conn.Close()
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, iface := range interfaces {
		addresses, _ := iface.Addrs()
		for _, address := range addresses {
			ip, _, _ := net.ParseCIDR(address.String())
			if ip.Equal(local) {
				return readResolvedDNS(int32(iface.Index), iface.Name)
			}
		}
	}
	return nil, errors.New("не найден системный интерфейс DNS")
}

func readResolvedDNS(index int32, name string) (*linuxResolvedState, error) {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	defer bus.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var running bool
	if err := bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, resolvedName).Store(&running); err != nil {
		return nil, err
	}
	if !running {
		return nil, nil
	} // Do not start a system service as a side effect.
	var path dbus.ObjectPath
	err = bus.Object(resolvedName, "/org/freedesktop/resolve1").CallWithContext(ctx, resolvedManager+".GetLink", 0, index).Store(&path)
	if err != nil {
		var unavailable dbus.Error
		if errors.As(err, &unavailable) && (unavailable.Name == "org.freedesktop.DBus.Error.ServiceUnknown" || unavailable.Name == "org.freedesktop.DBus.Error.NameHasNoOwner") {
			return nil, nil
		}
		return nil, err
	}
	var values map[string]dbus.Variant
	if err := bus.Object(resolvedName, path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", 0, resolvedLink).Store(&values); err != nil {
		return nil, err
	}
	s := &linuxResolvedState{Index: index, Interface: name}
	for property, destination := range map[string]any{"DNSEx": &s.Servers, "Domains": &s.Domains, "DefaultRoute": &s.DefaultRoute, "DNSOverTLS": &s.TLS, "DNSSEC": &s.DNSSEC} {
		value, ok := values[property]
		if !ok {
			return nil, errors.New("systemd-resolved не предоставил настройки DNS")
		}
		if err := dbus.Store([]any{value.Value()}, destination); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func resolvedDNSOwned(s *linuxResolvedState) bool {
	return s != nil && len(s.Servers) == 1 && s.Servers[0].Family == 2 && net.IP(s.Servers[0].Address).Equal(net.ParseIP("127.0.0.55")) && (s.Servers[0].Port == 0 || s.Servers[0].Port == 53)
}

func setResolvedDNS(s *linuxResolvedState) error {
	if s == nil {
		return nil
	}
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer bus.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	manager := bus.Object(resolvedName, "/org/freedesktop/resolve1")
	for _, change := range []struct {
		method string
		value  any
	}{
		{"SetLinkDNSEx", s.Servers}, {"SetLinkDNSOverTLS", s.TLS}, {"SetLinkDNSSEC", s.DNSSEC}, {"SetLinkDomains", s.Domains}, {"SetLinkDefaultRoute", s.DefaultRoute},
	} {
		if err := manager.CallWithContext(ctx, resolvedManager+"."+change.method, 0, s.Index, change.value).Err; err != nil {
			return errors.New("не удалось применить DNS в systemd-resolved")
		}
	}
	_ = manager.CallWithContext(ctx, resolvedManager+".FlushCaches", 0).Err
	return nil
}

func applyResolvedDNS(original *linuxResolvedState) error {
	if original == nil {
		return nil
	}
	ours := *original
	ours.Servers = []resolvedServer{{Family: 2, Address: []byte{127, 0, 0, 55}, Port: 53}}
	ours.Domains = append([]resolvedDomain{}, original.Domains...)
	root := false
	for _, domain := range ours.Domains {
		if domain.Name == "." && domain.Routing {
			root = true
		}
	}
	if !root {
		ours.Domains = append(ours.Domains, resolvedDomain{".", true})
	}
	ours.DefaultRoute, ours.TLS, ours.DNSSEC = true, "no", "no"
	if err := setResolvedDNS(&ours); err != nil {
		_ = setResolvedDNS(original)
		return err
	}
	current, err := readResolvedDNS(original.Index, original.Interface)
	if err != nil || !resolvedDNSOwned(current) {
		_ = setResolvedDNS(original)
		return errors.New("systemd-resolved не подтвердил подключение DNS")
	}
	return nil
}

func restoreResolvedDNS(original *linuxResolvedState) error {
	if original == nil {
		return nil
	}
	iface, err := net.InterfaceByIndex(int(original.Index))
	if err != nil || iface.Name != original.Interface {
		return nil
	}
	current, err := readResolvedDNS(original.Index, original.Interface)
	if err != nil {
		return err
	}
	if !resolvedDNSOwned(current) {
		return nil
	} // Keep changes made by another app.
	return setResolvedDNS(original)
}
