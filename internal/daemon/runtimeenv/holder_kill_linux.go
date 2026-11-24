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
// present so both the holder and its agent cgroup exit together.
func stopHolderSystemdScope(holderID string) {
	if holderID == "" || os.Getenv("XDG_RUNTIME_DIR") == "" {
		return
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return
	}
	unit := "bonfire-holder-" + strings.ToLower(holderID) + ".scope"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "stop", unit)
	sysproc.HideWindow(cmd)
	_, _ = cmd.CombinedOutput()
}
