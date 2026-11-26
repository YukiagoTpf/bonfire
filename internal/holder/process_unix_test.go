//go:build !windows

package holder_test

import (
	"errors"
	"os/exec"
	"syscall"
)

func configureEscapedGrandchild(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func processExists(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
