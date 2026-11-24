//go:build linux

package process

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

func launchPlatform(ctx context.Context, config Config) error {
	if !systemdUserAvailable() || len(config.ScopeArgs) == 0 {
		logger(config).Warn("systemd user scope is unavailable; falling back to setsid")
		return startDetached(ctx, config)
	}
	if err := launchScope(ctx, config); err != nil {
		logger(config).Warn("cannot put holder in a systemd user scope; falling back to setsid", "err", err)
		return startDetached(ctx, config)
	}
	return waitReady(ctx, config, make(chan error))
}

func systemdUserAvailable() bool {
	if _, err := exec.LookPath("systemd-run"); err != nil {
		return false
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(runtimeDir, "systemd", "private"))
	return err == nil
}

func launchScope(ctx context.Context, config Config) error {
	unit := "bonfire-holder-" + strings.ToLower(config.HolderID)
	args := []string{"--user", "--scope", "--collect", "--quiet", "--unit", unit, config.Executable}
	args = append(args, config.ScopeArgs...)
	cmd := exec.CommandContext(ctx, "systemd-run", args...)
	sysproc.HideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemd-run: %w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}
