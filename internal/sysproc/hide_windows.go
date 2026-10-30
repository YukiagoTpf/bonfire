//go:build windows

// Package sysproc sets how child processes start.
package sysproc

import (
	"os/exec"
	"syscall"
)

// createNoWindow keeps child processes from opening a console window.
const createNoWindow = 0x08000000

// HideWindow keeps a console program started by a GUI-subsystem daemon
// from opening a window.
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
}
