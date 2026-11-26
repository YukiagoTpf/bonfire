//go:build linux

package runtimeenv

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// stopHolderSystemdScope stops the holder's systemd user scope on Linux when
// present so both the holder and its agent cgroup exit together. The unit
// is named after the holder's random id, so it never reaches anyone else.
func stopHolderSystemdScope(ctx context.Context, holderID string) {
	if holderID == "" || os.Getenv("XDG_RUNTIME_DIR") == "" {
		return
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return
	}
	unit := "bonfire-holder-" + strings.ToLower(holderID) + ".scope"
	if ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "stop", unit)
	sysproc.HideWindow(cmd)
	_, _ = cmd.CombinedOutput()
}
