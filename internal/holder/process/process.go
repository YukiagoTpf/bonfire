// Package process starts holder workers outside the daemon's process group or
// service cgroup.
package process

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/security"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

type Config struct {
	Executable     string
	WorkerArgs     []string
	ScopeArgs      []string
	HolderID       string
	MetadataPath   string
	LogPath        string
	StartupTimeout time.Duration
	Logger         *slog.Logger
}

func Launch(ctx context.Context, config Config) error {
	if err := validate(config); err != nil {
		return err
	}
	return launchPlatform(ctx, config)
}

// LaunchDetached starts WorkerArgs directly. The Linux scope launcher uses it
// after systemd-run has moved that short-lived launcher into the new scope.
func LaunchDetached(ctx context.Context, config Config) error {
	if err := validate(config); err != nil {
		return err
	}
	return startDetached(ctx, config)
}

func validate(config Config) error {
	switch {
	case config.Executable == "":
		return errors.New("holder executable is required")
	case len(config.WorkerArgs) == 0:
		return errors.New("holder worker arguments are required")
	case config.HolderID == "":
		return errors.New("holder ID is required")
	case config.MetadataPath == "":
		return errors.New("holder metadata path is required")
	case config.LogPath == "":
		return errors.New("holder log path is required")
	}
	return nil
}

func startDetached(ctx context.Context, config Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := security.MkdirAll(filepath.Dir(config.LogPath)); err != nil {
		return err
	}
	logFile, err := os.OpenFile(config.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	if err := security.RestrictFile(config.LogPath); err != nil {
		return err
	}

	newCommand := func(breakaway bool) *exec.Cmd {
		cmd := exec.Command(config.Executable, config.WorkerArgs...)
		sysproc.HideWindow(cmd)
		configureDetached(cmd, breakaway)
		cmd.Stdin = nil
		cmd.Stdout = logFile
		cmd.Stderr = logFile
		return cmd
	}
	cmd := newCommand(true)
	if err := ctx.Err(); err != nil {
		return err
	}
	err = cmd.Start()
	if shouldRetryWithoutBreakaway(err) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		logger(config).Warn("holder breakaway from the parent job was denied; retrying without breakaway", "err", err)
		cmd = newCommand(false)
		err = cmd.Start()
	}
	if err != nil {
		return err
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	if err := waitReady(ctx, config, waitCh); err != nil {
		_ = cmd.Process.Kill()
		return err
	}
	return nil
}

func waitReady(ctx context.Context, config Config, waitCh <-chan error) error {
	timeout := config.StartupTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		metadata, err := discovery.Load(config.MetadataPath)
		if err == nil && metadata.HolderID == config.HolderID && metadata.Status == discovery.StatusRunning {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-waitCh:
			return fmt.Errorf("holder exited during startup (%v); see %s", err, config.LogPath)
		case <-timer.C:
			return fmt.Errorf("holder did not become ready; see %s", config.LogPath)
		case <-ticker.C:
		}
	}
}

func logger(config Config) *slog.Logger {
	if config.Logger != nil {
		return config.Logger
	}
	return slog.Default()
}
