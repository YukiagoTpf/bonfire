//go:build windows

// Package sysproc sets how child processes start.
package sysproc

import (
	"errors"
	"os/exec"
	"syscall"
)

// createNoWindow keeps child processes from opening a console window.
const createNoWindow = 0x08000000
const createBreakawayFromJob = 0x01000000

// HideWindow keeps a console program started by a GUI-subsystem daemon
// from opening a window.
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
}

// StartDetached asks to leave the daemon's job, where Windows permits it.
// DETACHED_PROCESS would disable CREATE_NO_WINDOW for console programs.
func StartDetached(newCmd func() *exec.Cmd) (*exec.Cmd, error) {
	start := func(flags uint32) (*exec.Cmd, error) {
		cmd := newCmd()
		HideWindow(cmd)
		cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP | flags
		return cmd, cmd.Start()
	}
	cmd, err := start(createBreakawayFromJob)
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return cmd, err
	}
	// exec.Cmd.Start can only be called once, even when it fails.
	return start(0)
}
