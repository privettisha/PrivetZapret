package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

func warpCLIPath() (string, error) {
	if runtime.GOOS == "windows" {
		for _, root := range []string{os.Getenv("ProgramFiles"), `C:\Program Files`} {
			if root == "" {
				continue
			}
			path := filepath.Join(root, "Cloudflare", "Cloudflare WARP", "warp-cli.exe")
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path, nil
			}
		}
	}
	return exec.LookPath("warp-cli")
}

func runWarpCLI(args ...string) ([]byte, error) {
	path, err := warpCLIPath()
	if err != nil {
		return nil, errors.New("Cloudflare WARP не установлен")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	if err := platformPrepareWarpCommand(cmd); err != nil {
		return nil, err
	}
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("Cloudflare WARP не ответил за 8 секунд")
		}
		// Service output can contain registration/device details. Keep it out of UI.
		return nil, fmt.Errorf("Cloudflare WARP: команда %s не выполнена; проверьте службу и начальную настройку клиента", strings.Join(args, " "))
	}
	return out, nil
}

type warpSnapshotState struct{ Mode, Status, Protocol, Source string }

func readWarpSnapshot(run func(...string) ([]byte, error)) (warpSnapshotState, error) {
	settings, err := run("-j", "settings")
	if err != nil {
		return warpSnapshotState{}, err
	}
	var s struct {
		Settings struct {
			Mode     string `json:"operation_mode"`
			Protocol string `json:"warp_tunnel_protocol"`
		} `json:"settings"`
		Sources struct {
			Protocol string `json:"warp_tunnel_protocol"`
		} `json:"sources"`
	}
	if err = json.Unmarshal(settings, &s); err != nil {
		return warpSnapshotState{}, errors.New("WARP вернул неизвестный формат настроек")
	}
	status, err := run("-j", "status")
	if err != nil {
		return warpSnapshotState{}, err
	}
	var q struct {
		Status string `json:"status"`
	}
	if err = json.Unmarshal(status, &q); err != nil || s.Settings.Mode == "" || q.Status == "" {
		return warpSnapshotState{}, errors.New("Не удалось определить состояние WARP")
	}
	return warpSnapshotState{s.Settings.Mode, q.Status, warpProtocol(s.Settings.Protocol), s.Sources.Protocol}, nil
}
func warpSnapshot() (string, string, error) {
	s, e := readWarpSnapshot(runWarpCLI)
	return s.Mode, s.Status, e
}

type warpSavedState struct {
	Mode     string `json:"previous_mode"`
	Protocol string `json:"previous_protocol,omitempty"`
	Selected string `json:"selected_protocol,omitempty"`
	Reset    bool   `json:"reset_protocol,omitempty"`
}
type warpManager struct {
	mu       sync.Mutex
	run      func(...string) ([]byte, error)
	path     string
	wait     func()
	attempts int
}

func (m *warpManager) owned() bool { _, err := os.Stat(m.path); return err == nil }
func warpProtocol(s string) string {
	switch strings.ToLower(s) {
	case "wireguard":
		return "WireGuard"
	case "masque":
		return "MASQUE"
	}
	return ""
}

func (m *warpManager) connect() error { return m.connectWith("") }
func (m *warpManager) connectWith(protocol string) (err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.owned() {
		return errors.New("Сначала отключите текущий WARP через PrivetZapret")
	}
	snapshot, err := readWarpSnapshot(m.run)
	if err != nil {
		return err
	}
	if snapshot.Status != "Disconnected" {
		return errors.New("WARP уже подключён или подключается вне PrivetZapret")
	}
	switch snapshot.Mode {
	case "warp", "warp+doh", "warp+dot", "doh", "dot", "proxy", "tunnel_only":
	default:
		return errors.New("Неизвестный режим WARP; настройки сохранены без изменений")
	}
	saved := warpSavedState{Mode: snapshot.Mode}
	if protocol != "" && protocol != snapshot.Protocol {
		if warpProtocol(protocol) == "" || snapshot.Protocol == "" {
			return errors.New("клиент не сообщил протокол. Выберите режим «Как в WARP»")
		}
		saved.Protocol, saved.Selected = snapshot.Protocol, warpProtocol(protocol)
		saved.Reset = snapshot.Source == "default" || snapshot.Source == "network_policy"
	}
	data, _ := json.Marshal(saved)
	if err = os.MkdirAll(filepath.Dir(m.path), 0700); err != nil {
		return err
	}
	if err = os.WriteFile(m.path, data, 0600); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, m.restore())
		}
	}()
	if _, err = m.run("mode", "tunnel_only"); err != nil {
		return err
	}
	if saved.Selected != "" {
		if _, err = m.run("tunnel", "protocol", "set", saved.Selected); err != nil {
			return err
		}
	}
	if _, err = m.run("connect"); err != nil {
		return err
	}
	for i := 0; i < m.attempts; i++ {
		state, e := readWarpSnapshot(m.run)
		if e == nil && state.Status == "Connected" && state.Mode == "tunnel_only" && (saved.Selected == "" || state.Protocol == saved.Selected) {
			return nil
		}
		m.wait()
	}
	return errors.New("WARP не подключился за 20 проверок. Попробуйте другой протокол или проверьте регистрацию в Cloudflare")
}
func (m *warpManager) disconnect() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.restore()
}
func (m *warpManager) restore() error {
	data, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved warpSavedState
	if err = json.Unmarshal(data, &saved); err != nil {
		return err
	}
	snapshot, err := readWarpSnapshot(m.run)
	if err != nil {
		return err
	}
	// Do not disconnect a connection that the user changed in Cloudflare's app.
	if snapshot.Mode == "tunnel_only" {
		if _, err = m.run("disconnect"); err != nil {
			return err
		}
		if saved.Selected != "" && saved.Selected == snapshot.Protocol {
			if saved.Reset {
				_, err = m.run("tunnel", "protocol", "reset")
			} else {
				_, err = m.run("tunnel", "protocol", "set", saved.Protocol)
			}
			if err != nil {
				return err
			}
		}
		if _, err = m.run("mode", saved.Mode); err != nil {
			return err
		}
	} else if snapshot.Status != "Disconnected" {
		return errors.New("Режим WARP изменён в другом приложении; отключите его там")
	}
	return os.Remove(m.path)
}

var fullWarp = &warpManager{
	run: runWarpCLI, path: filepath.Join(filepath.Dir(platformConfigPath()), "warp-state.json"),
	wait: func() { time.Sleep(time.Second) }, attempts: 20,
}

type warpView struct {
	Text             string
	Ready, Installed bool
}

func describeWarp(s warpSnapshotState, owned bool) warpView {
	v := warpView{Installed: true}
	switch s.Status {
	case "Connected":
		switch s.Mode {
		case "doh", "dot":
			v.Text = "В Cloudflare включён только DNS. Отключите его перед запуском туннеля."
		case "proxy":
			v.Text = "Включён локальный прокси WARP. Он действует только в настроенных приложениях."
		default:
			v.Text = "Туннель WARP подключён"
			if s.Protocol != "" {
				v.Text += " · " + s.Protocol
			}
			if s.Mode == "tunnel_only" {
				v.Text += " · системный DNS"
			} else {
				v.Text += " · DNS Cloudflare"
			}
			if !owned {
				v.Text += ". Управление в приложении Cloudflare."
			}
		}
	case "Disconnected":
		v.Ready = !owned
		v.Text = "Туннель выключен"
		if owned {
			v.Text += ". Нажмите «Выключить WARP», чтобы вернуть прежний режим."
		}
	default:
		v.Text = "WARP меняет состояние. Дождитесь завершения."
	}
	return v
}

func currentWarpView() warpView {
	if _, err := warpCLIPath(); err != nil {
		return warpView{Text: "Для туннеля установите клиент Cloudflare WARP и завершите первую настройку."}
	}
	s, err := readWarpSnapshot(runWarpCLI)
	if err != nil {
		return warpView{Installed: true, Text: "Клиент не отвечает. Проверьте службу WARP и завершите регистрацию в Cloudflare."}
	}
	return describeWarp(s, fullWarp.owned())
}

// Configure the physical adapter before starting the tunnel. A WARP virtual
// interface is never a suitable target for persisting the user's system DNS.
func (m *warpManager) withPausedTunnel(work func() error) error {
	if !m.owned() {
		return work()
	}
	current, err := readWarpSnapshot(m.run)
	if err != nil {
		return err
	}
	if current.Status != "Connected" || current.Mode != "tunnel_only" {
		return errors.New("сначала отключите WARP и повторите изменение DNS")
	}
	if err = m.disconnect(); err != nil {
		return err
	}
	result := work()
	if err = m.connectWith(current.Protocol); err != nil {
		return errors.Join(result, fmt.Errorf("не удалось снова подключить WARP: %w", err))
	}
	return result
}
