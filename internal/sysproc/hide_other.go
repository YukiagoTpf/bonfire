//go:build !windows

package sysproc

import (
	"os/exec"
	"syscall"
)

// HideWindow does nothing outside Windows.
func HideWindow(cmd *exec.Cmd) {}

// StartDetached starts a child in a new session. The caller still reaps it.
func StartDetached(newCmd func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := newCmd()
	HideWindow(cmd)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}
