//go:build windows

package process

import (
	"errors"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

const (
	createNewProcessGroup  = 0x00000200
	detachedProcess        = 0x00000008
	createBreakawayFromJob = 0x01000000
	createNoWindow         = 0x08000000
)

func configureDetached(cmd *exec.Cmd, breakaway bool) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= detachedProcess | createNewProcessGroup | createNoWindow
	if breakaway {
		cmd.SysProcAttr.CreationFlags |= createBreakawayFromJob
	}
	cmd.SysProcAttr.HideWindow = true
}

func shouldRetryWithoutBreakaway(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
