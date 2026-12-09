package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

type engineLaunch struct {
	Path, Dir string
	Args      []string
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
	cmd := exec.CommandContext(checkCtx, launch.Path, append([]string{"--dry-run"}, launch.Args...)...)
	cmd.Dir = launch.Dir
	platformQuietCommand(cmd)
	if err := cmd.Run(); err != nil {
		return errors.New("движок не принял профиль; рабочая служба не изменена")
	}
	return nil
}
