package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const releasePage = "https://github.com/privettisha/PrivetZapret/releases/latest"
const releaseTagPrefix = "https://github.com/privettisha/PrivetZapret/releases/tag/"
const releaseDownloadPrefix = "https://github.com/privettisha/PrivetZapret/releases/download/"

var releaseTagPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

type ReleaseInfo struct {
	TagName string
}

type UpdateInfo struct {
	Available bool   `json:"available"`
	Version   string `json:"version"`
}

func rollbackPath() string {
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	return filepath.Join(filepath.Dir(platformInstalledBinary()), "rollback", "PrivetZapret"+ext)
}

func releaseClient() *http.Client { return &http.Client{Timeout: 3 * time.Minute} }

const releaseAPI = "https://api.github.com/repos/privettisha/PrivetZapret/releases/latest"

func parseRelease(r io.Reader) (ReleaseInfo, error) {
	var data struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&data) != nil || data.Draft || data.Prerelease || !releaseTagPattern.MatchString(data.Tag) {
		return ReleaseInfo{}, errors.New("GitHub не вернул стабильный релиз")
	}
	return ReleaseInfo{TagName: data.Tag}, nil
}

func fetchLatestRelease(ctx context.Context) (ReleaseInfo, error) {
	head, cancel := context.WithTimeout(ctx, 6*time.Second)
	release, err := latestRedirect(head)
	cancel()
	if err == nil {
		return release, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseAPI, nil)
	if err != nil {
		return ReleaseInfo{}, err
	}
	req.Header.Set("User-Agent", "PrivetZapret/"+appVersion)
	resp, err := releaseClient().Do(req)
	if err != nil {
		return ReleaseInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ReleaseInfo{}, fmt.Errorf("GitHub: HTTP %d", resp.StatusCode)
	}
	return parseRelease(resp.Body)
}

func latestRedirect(ctx context.Context) (ReleaseInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, releasePage, nil)
	if err != nil {
		return ReleaseInfo{}, err
	}
	req.Header.Set("User-Agent", "PrivetZapret/"+appVersion)
	client := releaseClient()
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return ReleaseInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusMovedPermanently && resp.StatusCode != http.StatusTemporaryRedirect && resp.StatusCode != http.StatusPermanentRedirect {
		return ReleaseInfo{}, fmt.Errorf("GitHub: HTTP %d", resp.StatusCode)
	}
	return releaseFromLocation(resp.Header.Get("Location"))
}

func releaseFromLocation(location string) (ReleaseInfo, error) {
	tag := strings.TrimPrefix(location, releaseTagPrefix)
	if tag == location || !releaseTagPattern.MatchString(tag) {
		return ReleaseInfo{}, errors.New("GitHub: некорректный адрес релиза")
	}
	return ReleaseInfo{TagName: tag}, nil
}

func versionParts(version string) [3]int {
	var parts [3]int
	for i, value := range strings.Split(strings.TrimPrefix(version, "v"), ".") {
		if i >= len(parts) {
			break
		}
		parts[i], _ = strconv.Atoi(value)
	}
	return parts
}

func newerVersion(candidate, current string) bool {
	a, b := versionParts(candidate), versionParts(current)
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func checkUpdate(ctx context.Context) (UpdateInfo, error) {
	release, err := fetchLatestRelease(ctx)
	if err != nil {
		return UpdateInfo{}, err
	}
	return UpdateInfo{Available: newerVersion(release.TagName, appVersion), Version: release.TagName}, nil
}

func assetURL(release ReleaseInfo, name string) string {
	if !releaseTagPattern.MatchString(release.TagName) {
		return ""
	}
	return releaseDownloadPrefix + release.TagName + "/" + name
}

func downloadAsset(ctx context.Context, url string, limit int64) ([]byte, error) {
	if !strings.HasPrefix(url, releaseDownloadPrefix) {
		return nil, errors.New("неизвестный адрес релиза")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "PrivetZapret/"+appVersion)
	resp, err := releaseClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("загрузка: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return nil, errors.New("файл обновления превышает допустимый размер")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("файл обновления превышает допустимый размер")
	}
	return data, err
}

func releaseBinaryName() string {
	if runtime.GOOS == "windows" {
		return "PrivetZapret-Windows-x64.exe"
	}
	return "PrivetZapret-Arch-x64"
}

func stageUpdate(ctx context.Context) (string, error) {
	status := platformStatus()
	if !status.Installed {
		return "", errors.New("сначала установите PrivetZapret")
	}
	release, err := fetchLatestRelease(ctx)
	if err != nil {
		return "", err
	}
	if !newerVersion(release.TagName, appVersion) || !newerVersion(release.TagName, status.InstalledVersion) {
		return "", errors.New("установлена актуальная версия")
	}
	name := releaseBinaryName()
	checksums, err := downloadAsset(ctx, assetURL(release, "SHA256SUMS.txt"), 64<<10)
	if err != nil {
		return "", err
	}
	binary, err := downloadAsset(ctx, assetURL(release, name), 100<<20)
	if err != nil {
		return "", err
	}
	if err := verifyDownload(binary, checksums, name); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(filepath.Dir(platformInstalledBinary()), "update-")
	if err != nil {
		return "", err
	}
	ready := false
	defer func() {
		if !ready {
			_ = os.RemoveAll(dir)
		}
	}()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, binary, 0700); err != nil {
		return "", err
	}
	if err := backupProgram(); err != nil {
		return "", err
	}
	ready = true
	return path, nil
}

func verifyDownload(binary, checksums []byte, name string) error {
	if len(binary) == 0 || len(binary) > 100<<20 {
		return errors.New("некорректный файл обновления")
	}
	var expected string
	for _, line := range strings.Split(string(checksums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			if expected != "" {
				return errors.New("в релизе несколько контрольных сумм одного файла")
			}
			expected = strings.ToLower(fields[0])
		}
	}
	if len(expected) != 64 {
		return errors.New("нет контрольной суммы файла")
	}
	sum := sha256.Sum256(binary)
	if hex.EncodeToString(sum[:]) != expected {
		return errors.New("контрольная сумма не совпала")
	}
	return nil
}

// Write beside the installed executable. Truncating a running ELF fails with
// ETXTBSY and Windows may only permit renaming an in-use executable.
func replaceProgram(dst string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".privetzapret-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(0755)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(tmp, dst); err == nil || runtime.GOOS != "windows" {
		return err
	}
	old := tmp + ".previous"
	if move := os.Rename(dst, old); move != nil {
		return errors.Join(err, move)
	}
	if err = os.Rename(tmp, dst); err != nil {
		return errors.Join(err, os.Rename(old, dst))
	}
	_ = os.Remove(old)
	return nil
}

// Installation runs from the desktop (outside the service's cgroup) while
// the window keeps the lease alive. Wait for the actual installer exit code.
func launchInstaller(path string) error {
	args := []string{"--silent-install"}
	active := platformStatus().Active
	if !active {
		args = append(args, "--stopped")
	}
	cmd := exec.Command(path, args...)
	platformQuietCommand(cmd)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("установщик завершился с ошибкой. Проверьте службу или верните предыдущую версию: %w", err)
	}
	if !active && platformStatus().Active {
		return platformStop()
	}
	return nil
}

func rollbackUpdate() error {
	if _, err := os.Stat(rollbackPath()); err != nil {
		return errors.New("предыдущая версия не найдена")
	}
	return launchInstaller(rollbackPath())
}

func installLatest(ctx context.Context) error {
	path, err := stageUpdate(ctx)
	if err != nil {
		return err
	}
	defer os.RemoveAll(filepath.Dir(path))
	return fullWarp.withPausedTunnel(func() error { return launchInstaller(path) })
}

func openInstalled() error {
	cmd := exec.Command(platformInstalledBinary())
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func backupProgram() error {
	old, err := os.ReadFile(platformInstalledBinary())
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(rollbackPath()), 0700); err != nil {
		return err
	}
	return replaceProgram(rollbackPath(), old)
}

func platformInstall(mode string) error {
	current := platformStatus()
	if current.Installed && newerVersion(current.InstalledVersion, appVersion) {
		return errors.New("установлена более новая версия. Откройте её вместо переустановки")
	}
	if current.NeedsUpdate {
		if err := backupProgram(); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return installRuntime(mode, true)
}
