//go:build linux

package main

import (
	"os"
	"os/exec"
	"reflect"
	"testing"
)

func TestDesktopCredential(t *testing.T) {
	cred, err := desktopCredential("1000", "100", []string{"100", "40"})
	if err != nil || cred.Uid != 1000 || cred.Gid != 100 || !reflect.DeepEqual(cred.Groups, []uint32{100, 40}) {
		t.Fatalf("unexpected identity: %v, %v", cred, err)
	}
	for _, tc := range [][3]string{{"0", "100", "40"}, {"-1", "100", "40"}, {"4294967295", "100", "40"}, {"1000", "", "40"}, {"1000", "100", "bogus"}} {
		if _, err := desktopCredential(tc[0], tc[1], []string{tc[2]}); err == nil {
			t.Errorf("accepted invalid identity %v", tc)
		}
	}
}

// Opt-in check for the installed Linux client. Reads status without modifying
// the connection, printing registration data or accepting terms for the user.
func TestDesktopWarpStatus(t *testing.T) {
	if os.Getenv("PRIVETZAPRET_CHECK_DESKTOP_WARP") != "1" {
		t.Skip("requires a configured Cloudflare WARP desktop")
	}
	account, err := warpDesktopUser()
	if err != nil || account.Uid == "0" {
		t.Fatalf("desktop account unavailable: %v", err)
	}
	cmd := exec.Command("/usr/bin/id", "-u")
	if err := platformPrepareWarpCommand(cmd); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err != nil || string(out) != account.Uid+"\n" {
		t.Fatalf("wrong process identity: %v", err)
	}
	if _, _, err := warpSnapshot(); err != nil {
		t.Fatal(err)
	}
}
