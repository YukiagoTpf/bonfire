//go:build windows

package herdr

import (
	"os/exec"
	"syscall"
)

// createNoWindow keeps child processes from opening a console window.
const createNoWindow = 0x08000000

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
}
