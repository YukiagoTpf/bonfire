//go:build !windows

package process

import (
	"os/exec"
	"syscall"
)

func configureDetached(cmd *exec.Cmd, _ bool) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func shouldRetryWithoutBreakaway(error) bool { return false }
