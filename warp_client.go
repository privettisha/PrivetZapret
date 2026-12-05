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
	platformQuietCommand(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("Cloudflare WARP не ответил за 8 секунд")
		}
		// Service output can contain registration/device details. Keep it out of UI.
		return nil, fmt.Errorf("Cloudflare WARP: команда %s не выполнена; проверьте службу и начальную настройку клиента", strings.Join(args, " "))
	}
	return out, nil
}

type warpSnapshotState struct{ Mode, Status string }

func readWarpSnapshot(run func(...string) ([]byte, error)) (warpSnapshotState, error) {
	settings, err := run("-j", "settings")
	if err != nil {
		return warpSnapshotState{}, err
	}
	var s struct {
		Settings struct {
			Mode string `json:"operation_mode"`
		} `json:"settings"`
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
	return warpSnapshotState{s.Settings.Mode, q.Status}, nil
}
func warpSnapshot() (string, string, error) {
	s, e := readWarpSnapshot(runWarpCLI)
	return s.Mode, s.Status, e
}

type warpSavedState struct {
	Mode string `json:"previous_mode"`
}
type warpManager struct {
	mu       sync.Mutex
	run      func(...string) ([]byte, error)
	path     string
	wait     func()
	attempts int
}

func (m *warpManager) owned() bool { _, err := os.Stat(m.path); return err == nil }
func (m *warpManager) connect() (err error) {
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
	if _, err = m.run("connect"); err != nil {
		return err
	}
	for i := 0; i < m.attempts; i++ {
		state, e := readWarpSnapshot(m.run)
		if e == nil && state.Status == "Connected" && state.Mode == "tunnel_only" {
			return nil
		}
		m.wait()
	}
	return errors.New("WARP не подключился; возвращаем прежнее подключение")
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

func fullWarpStatus() string {
	if _, err := warpCLIPath(); err != nil {
		return "Установите официальный клиент Cloudflare WARP."
	}
	snapshot, err := readWarpSnapshot(runWarpCLI)
	if err != nil {
		return "Клиент установлен. Проверьте службу и начальную настройку WARP."
	}
	if snapshot.Status == "Connected" {
		return "WARP подключён"
	}
	if snapshot.Status == "Disconnected" {
		return "WARP выключен"
	}
	return "WARP: подключение…"
}
