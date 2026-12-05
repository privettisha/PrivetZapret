package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeWarp struct {
	mode, status                string
	failConnect, failDisconnect bool
	calls                       []string
}

func (f *fakeWarp) run(args ...string) ([]byte, error) {
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)
	switch {
	case call == "-j settings":
		return json.Marshal(map[string]any{"settings": map[string]string{"operation_mode": f.mode}})
	case call == "-j status":
		return json.Marshal(map[string]string{"status": f.status})
	case len(args) == 2 && args[0] == "mode":
		f.mode = args[1]
	case call == "connect":
		if f.failConnect {
			return nil, errors.New("blocked")
		}
		f.status = "Connected"
	case call == "disconnect":
		if f.failDisconnect {
			return nil, errors.New("daemon failed")
		}
		f.status = "Disconnected"
	default:
		return nil, errors.New("unexpected command")
	}
	return []byte(`{}`), nil
}
func testWarpManager(t *testing.T, f *fakeWarp) *warpManager {
	return &warpManager{run: f.run, path: filepath.Join(t.TempDir(), "warp-state.json"), wait: func() {}, attempts: 2}
}
func TestWarpUsesTunnelOnlyAndRestoresSettings(t *testing.T) {
	f := &fakeWarp{mode: "doh", status: "Disconnected"}
	m := testWarpManager(t, f)
	if err := m.connect(); err != nil {
		t.Fatal(err)
	}
	if f.mode != "tunnel_only" || f.status != "Connected" || !m.owned() {
		t.Fatal("wrong mode or missing recovery state")
	}
	if err := m.disconnect(); err != nil {
		t.Fatal(err)
	}
	if f.mode != "doh" || f.status != "Disconnected" || m.owned() {
		t.Fatal("previous DNS mode not restored")
	}
	if strings.Contains(strings.Join(f.calls, " "), "registration") {
		t.Fatal("existing Cloudflare registration must not change")
	}
}
func TestWarpFailureRestoresPreviousMode(t *testing.T) {
	f := &fakeWarp{mode: "dot", status: "Disconnected", failConnect: true}
	m := testWarpManager(t, f)
	if err := m.connect(); err == nil {
		t.Fatal("failure hidden")
	}
	if f.mode != "dot" || f.status != "Disconnected" || m.owned() {
		t.Fatal("failed connect left network settings changed")
	}
}
func TestWarpNeverTakesOverExternalConnection(t *testing.T) {
	f := &fakeWarp{mode: "warp+doh", status: "Connected"}
	m := testWarpManager(t, f)
	if err := m.connect(); err == nil {
		t.Fatal("external connection taken over")
	}
	if err := m.disconnect(); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || f.mode != "warp+doh" || f.status != "Connected" {
		t.Fatal("external connection changed")
	}
}
func TestWarpFailedDisconnectRetainsRecoveryState(t *testing.T) {
	f := &fakeWarp{mode: "doh", status: "Disconnected"}
	m := testWarpManager(t, f)
	if err := m.connect(); err != nil {
		t.Fatal(err)
	}
	f.failDisconnect = true
	if err := m.disconnect(); err == nil || !m.owned() {
		t.Fatal("failed rollback lost recovery state")
	}
	f.failDisconnect = false
	if err := m.disconnect(); err != nil {
		t.Fatal(err)
	}
}
func TestWarpRejectsMalformedStatusBeforeMutation(t *testing.T) {
	calls := 0
	m := &warpManager{run: func(...string) ([]byte, error) { calls++; return []byte(`{}`), nil }, path: filepath.Join(t.TempDir(), "state"), wait: func() {}, attempts: 1}
	if err := m.connect(); err == nil {
		t.Fatal("unknown status accepted")
	}
	if _, err := os.Stat(m.path); !os.IsNotExist(err) || calls > 2 {
		t.Fatal("state changed on malformed response")
	}
}
