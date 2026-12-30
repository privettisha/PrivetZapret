package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Only hashes of local route properties and aggregate profile results are
// persisted. A remembered profile must still pass fresh tests before use.
func networkFingerprint() string {
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(1, 1, 1, 1), Port: 53})
	if err != nil {
		return ""
	}
	local := conn.LocalAddr().(*net.UDPAddr).IP
	_ = conn.Close() // DialUDP selects a route without transmitting a packet.
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		for _, value := range addresses {
			ip, subnet, err := net.ParseCIDR(value.String())
			if err == nil && ip.Equal(local) {
				// The key is deliberately conservative: a DHCP/address change may
				// create a new bucket rather than applying stale network knowledge.
				sum := sha256.Sum256([]byte(iface.HardwareAddr.String() + "|" + local.String() + "|" + subnet.String()))
				return hex.EncodeToString(sum[:16])
			}
		}
	}
	return ""
}

type profileScore struct {
	Success     float64 `json:"success"`
	Failure     float64 `json:"failure"`
	Updated     int64   `json:"updated"`
	LastFailure int64   `json:"last_failure,omitempty"`
}
type profileHistory struct {
	Version  int                                           `json:"version"`
	Networks map[string]map[string]map[string]profileScore `json:"networks"`
}

var profileHistoryMu sync.Mutex

func profileHistoryPath() string {
	return filepath.Join(filepath.Dir(platformConfigPath()), "profile-history.json")
}
func readProfileHistory(path string) profileHistory {
	h := profileHistory{Version: 1, Networks: make(map[string]map[string]map[string]profileScore)}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 1<<20 {
		return h
	}
	var saved profileHistory
	if json.Unmarshal(data, &saved) == nil && saved.Version == 1 && saved.Networks != nil {
		return saved
	}
	return h
}

func rememberProfile(path, network, service, profile string, health serviceHealth, now time.Time) {
	if path == "" || network == "" {
		return
	}
	if !health.Healthy && health.Failure != "tls" && health.Failure != "video-tls" && health.Failure != "invalid" && health.Failure != "regression" {
		return
	}
	profileHistoryMu.Lock()
	defer profileHistoryMu.Unlock()
	h := readProfileHistory(path)
	if h.Networks[network] == nil {
		h.Networks[network] = make(map[string]map[string]profileScore)
	}
	if h.Networks[network][service] == nil {
		h.Networks[network][service] = make(map[string]profileScore)
	}
	score := h.Networks[network][service][profile]
	if now.Unix()-score.Updated > int64((7 * 24 * time.Hour).Seconds()) {
		score.Success *= .5
		score.Failure *= .5
	}
	if health.Healthy {
		score.Success++
	} else {
		score.Failure++
		score.LastFailure = now.Unix()
	}
	if score.Success+score.Failure > 100 {
		score.Success *= .5
		score.Failure *= .5
	}
	score.Updated = now.Unix()
	h.Networks[network][service][profile] = score
	for key, services := range h.Networks {
		latest := int64(0)
		for _, profiles := range services {
			for _, score := range profiles {
				if score.Updated > latest {
					latest = score.Updated
				}
			}
		}
		if now.Unix()-latest > int64((30 * 24 * time.Hour).Seconds()) {
			delete(h.Networks, key)
		}
	}
	// Bounded local state, including on laptops with frequent network changes.
	if len(h.Networks) > 24 {
		for key := range h.Networks {
			if key != network {
				delete(h.Networks, key)
				if len(h.Networks) <= 24 {
					break
				}
			}
		}
	}
	data, err := json.Marshal(h)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".profile-history-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return
	}
	if err = f.Close(); err == nil {
		_ = os.Rename(f.Name(), path)
	}
}

func rankedProfiles(path, network, service, current string, now time.Time) []string {
	choices := []string{"standard", "split", "tcp", "alternative"}
	if service == "youtube" {
		choices = append(choices, "ws", "ws-split")
	}
	profileHistoryMu.Lock()
	h := readProfileHistory(path)
	profileHistoryMu.Unlock()
	scores := h.Networks[network][service]
	value := func(profile string) float64 {
		s := scores[profile]
		if now.Unix()-s.Updated > int64((7 * 24 * time.Hour).Seconds()) {
			return .5
		}
		v := (s.Success + 1) / (s.Success + s.Failure + 2)
		if s.LastFailure > 0 && now.Unix()-s.LastFailure < int64((30*time.Minute).Seconds()) {
			v -= 2
		}
		return v
	}
	sort.SliceStable(choices, func(i, j int) bool { return value(choices[i]) > value(choices[j]) })
	var out []string
	for _, p := range choices {
		if p != current {
			out = append(out, p)
		}
	}
	return out
}

func hasExternalTunnel() bool {
	if fullWarp.owned() || youtubeWarpOwned() {
		return true
	}
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		for _, prefix := range []string{"tun", "tap", "wg", "warp", "clash", "utun", "amnezia", "wintun", "wireguard"} {
			if strings.HasPrefix(name, prefix) {
				return true
			}
		}
	}
	return false
}
