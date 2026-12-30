package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type engineLaunch struct {
	Path, Dir string
	Args      []string
}

// Both Windows engines normally take the live service's filter mutex even
// in dry-run mode. Saving the fully parsed filter exits before that check.
// The output belongs to the temporary validation directory, never the service.
func (launch engineLaunch) validationArgs(dir string) []string {
	args := []string{"--dry-run"}
	switch filepath.Base(launch.Path) {
	case "winws.exe", "winws2.exe":
		args = append(args, "--wf-save="+filepath.Join(dir, "check-filter.txt"))
	}
	return append(args, launch.Args...)
}

func validateStrategy(ctx context.Context, cfg Config) error {
	dir, err := os.MkdirTemp("", "privetzapret-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := extractCommon(dir); err != nil {
		return err
	}
	if err := writeSelectedHostlistsConfig(dir, cfg); err != nil {
		return err
	}
	launch := platformEngineLaunch(dir, cfg)
	checkCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, launch.Path, launch.validationArgs(dir)...)
	cmd.Dir = launch.Dir
	platformQuietCommand(cmd)
	if err := cmd.Run(); err != nil {
		return errors.New("движок не принял профиль; рабочая служба не изменена")
	}
	return nil
}
