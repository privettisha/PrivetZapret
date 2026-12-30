//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
)

// The desktop runs elevated to maintain the service, but Cloudflare keeps
// initial setup and consent in the desktop user's account. The daemon also
// needs that account when it restores proxy mode after the window disappears.
func warpDesktopUser() (*user.User, error) {
	if os.Geteuid() != 0 {
		return user.Current()
	}
	uid := os.Getenv("PKEXEC_UID")
	if uid == "" {
		uid = os.Getenv("SUDO_UID")
	}
	if uid == "" && os.Getenv("SUDO_USER") != "" {
		return user.Lookup(os.Getenv("SUDO_USER"))
	}
	if uid == "" {
		var state youtubeWarpState
		if b, err := os.ReadFile(youtubeWarpStatePath()); err == nil && json.Unmarshal(b, &state) == nil {
			uid = state.DesktopUID
		}
	}
	if uid == "" {
		return nil, errors.New("запустите PrivetZapret из меню приложений или через sudo от обычного пользователя")
	}
	return user.LookupId(uid)
}

func desktopCredential(uid, gid string, groups []string) (*syscall.Credential, error) {
	u, err := strconv.ParseUint(uid, 10, 32)
	if err != nil || u == 0 || u == 1<<32-1 {
		return nil, errors.New("для WARP требуется обычный пользователь")
	}
	g, err := strconv.ParseUint(gid, 10, 32)
	if err != nil || g == 1<<32-1 {
		return nil, errors.New("некорректная группа пользователя WARP")
	}
	cred := &syscall.Credential{Uid: uint32(u), Gid: uint32(g)}
	for _, id := range groups {
		n, err := strconv.ParseUint(id, 10, 32)
		if err != nil || n == 1<<32-1 {
			return nil, errors.New("не удалось определить группы пользователя WARP")
		}
		cred.Groups = append(cred.Groups, uint32(n))
	}
	return cred, nil
}

func asWarpDesktopUser(cmd *exec.Cmd, account *user.User) error {
	if os.Geteuid() != 0 {
		return nil
	}
	groups, err := account.GroupIds()
	if err != nil {
		return err
	}
	cred, err := desktopCredential(account.Uid, account.Gid, groups)
	if err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	cmd.Dir = account.HomeDir
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + account.HomeDir,
		"USER=" + account.Username, "LOGNAME=" + account.Username, "XDG_RUNTIME_DIR=/run/user/" + account.Uid}
	for _, key := range []string{"DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS", "LANG", "LC_ALL"} {
		if v := os.Getenv(key); v != "" {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	return nil
}

func platformPrepareWarpCommand(cmd *exec.Cmd) error {
	if os.Geteuid() != 0 {
		return nil
	}
	account, err := warpDesktopUser()
	if err != nil {
		return err
	}
	return asWarpDesktopUser(cmd, account)
}
