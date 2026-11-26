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
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

func launchPlatform(ctx context.Context, config Config) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !systemdUserAvailable() || len(config.ScopeArgs) == 0 {
		logger(config).Warn("systemd user scope is unavailable; falling back to setsid")
		return startDetached(ctx, config)
	}
	recordsPath := filepath.Join(filepath.Dir(config.MetadataPath), "records.log")
	_, recordsErr := os.Stat(recordsPath)
	recordsExisted := recordsErr == nil
	if err := launchScope(ctx, config); err != nil {
		stopScope(config)
		cleanupScopeArtifacts(config, recordsExisted)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		logger(config).Warn("cannot put holder in a systemd user scope; falling back to setsid", "err", err)
		return startDetached(ctx, config)
	}
	if err := waitReady(ctx, config, make(chan error)); err != nil {
		stopScope(config)
		cleanupScopeArtifacts(config, recordsExisted)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		logger(config).Warn("holder in systemd user scope did not become ready; falling back to setsid", "err", err)
		return startDetached(ctx, config)
	}
	return nil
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
	unit := scopeUnit(config)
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

func scopeUnit(config Config) string {
	return "bonfire-holder-" + strings.ToLower(config.HolderID)
}

func stopScope(config Config) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "stop", scopeUnit(config)+".scope")
	sysproc.HideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		logger(config).Warn("cannot stop failed holder systemd scope", "err", err, "output", string(bytes.TrimSpace(out)))
	}
}

func cleanupScopeArtifacts(config Config, recordsExisted bool) {
	sessionDir := filepath.Dir(config.MetadataPath)
	metadata, err := discovery.Load(config.MetadataPath)
	if err == nil && metadata.HolderID == config.HolderID {
		_ = os.Remove(metadata.Socket)
		_ = os.Remove(config.MetadataPath)
	}
	if !recordsExisted {
		_ = os.Remove(filepath.Join(sessionDir, "records.log"))
	}
}
