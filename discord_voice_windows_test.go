package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Evaluate the actual filter emitted by each bundled engine. This helper
// neither installs a driver nor sends packets.
func TestWindowsDiscordVoiceFilter(t *testing.T) {
	for _, typ := range []struct {
		name, yt string
		direct   bool
	}{
		{"classic", "standard", false}, {"modern", "split", false},
		{"classic-direct", "standard", true}, {"modern-direct", "split", true},
	} {
		t.Run(typ.name, func(t *testing.T) {
			cfg := Config{Services: []string{"youtube", "discord"}, YoutubeProfile: typ.yt, DiscordVoiceDirect: typ.direct}
			dir := t.TempDir()
			if err := extractCommon(dir); err != nil {
				t.Fatal(err)
			}
			if err := writeSelectedHostlistsConfig(dir, cfg); err != nil {
				t.Fatal(err)
			}
			runEngineDry(t, dir, cfg)
			filter, err := os.ReadFile(filepath.Join(dir, "check-filter.txt"))
			if err != nil {
				t.Fatal(err)
			}
			expr, err := windows.BytePtrFromString(string(filter))
			if err != nil {
				t.Fatal(err)
			}
			base := filepath.Join("payload", "windows")
			if useProvenEngine(cfg) {
				base = filepath.Join(base, "classic")
			}
			path, err := filepath.Abs(filepath.Join(base, "WinDivert.dll"))
			if err != nil {
				t.Fatal(err)
			}
			dll, err := windows.LoadDLL(path)
			if err != nil {
				t.Fatal(err)
			}
			defer dll.Release()
			eval, err := dll.FindProc("WinDivertHelperEvalFilter")
			if err != nil {
				t.Fatal(err)
			}
			discovery := make([]byte, 74)
			copy(discovery, []byte{0, 1, 0, 70, 0, 0, 3, 121})
			invalid := append([]byte(nil), discovery...)
			invalid[71] = 1
			stun := make([]byte, 20)
			copy(stun, []byte{0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42})
			for _, ipv6 := range []bool{false, true} {
				for _, test := range []struct {
					name          string
					port          uint16
					payload       []byte
					inbound, want bool
				}{
					{"assigned", 54981, discovery, false, !typ.direct},
					{"legacy", 50003, discovery, false, !typ.direct},
					{"binding", 19300, stun, false, !typ.direct},
					{"unrelated-binding", 54981, stun, false, false},
					{"audio", 50003, make([]byte, 124), false, false},
					{"non-empty-address", 54981, invalid, false, false},
					{"incoming", 54981, discovery, true, false},
					{"short", 50003, discovery[:70], false, false},
				} {
					var addr [10]uint64 // WINDIVERT_ADDRESS, network layer
					if !test.inbound {
						addr[1] |= 1 << 17
					}
					if ipv6 {
						addr[1] |= 1 << 20
					}
					pkt := testVoiceDatagram(ipv6, test.port, test.payload)
					result, _, callErr := eval.Call(uintptr(unsafe.Pointer(expr)), uintptr(unsafe.Pointer(&pkt[0])), uintptr(len(pkt)), uintptr(unsafe.Pointer(&addr[0])))
					if (result != 0) != test.want {
						t.Errorf("%s IPv6=%t: got %d, want %t (%v)", test.name, ipv6, result, test.want, callErr)
					}
				}
			}
		})
	}
}

func testVoiceDatagram(ipv6 bool, port uint16, data []byte) []byte {
	ipLen := 20
	if ipv6 {
		ipLen = 40
	}
	p := make([]byte, ipLen+8+len(data))
	if ipv6 {
		p[0], p[6], p[7] = 0x60, 17, 64
		binary.BigEndian.PutUint16(p[4:], uint16(len(p)-40))
		copy(p[8:], []byte{0x20, 1, 0x0d, 0xb8})
		copy(p[24:], p[8:12])
		p[23], p[39] = 1, 2
	} else {
		p[0], p[8], p[9] = 0x45, 64, 17
		binary.BigEndian.PutUint16(p[2:], uint16(len(p)))
		copy(p[12:], []byte{192, 0, 2, 1, 203, 0, 113, 8})
	}
	udp := p[ipLen:]
	binary.BigEndian.PutUint16(udp, 57000)
	binary.BigEndian.PutUint16(udp[2:], port)
	binary.BigEndian.PutUint16(udp[4:], uint16(len(udp)))
	copy(udp[8:], data)
	return p
}
