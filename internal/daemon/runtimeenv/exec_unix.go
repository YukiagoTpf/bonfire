//go:build !windows

package runtimeenv

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
)

type unixExecProcess struct {
	mu     sync.Mutex
	pid    int
	closed bool
}

func configureExecProcess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func attachExecProcess(cmd *exec.Cmd) (execProcessController, error) {
	return &unixExecProcess{pid: cmd.Process.Pid}, nil
}

func (p *unixExecProcess) KillGroup() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.pid <= 0 {
		return nil
	}
	err := syscall.Kill(-p.pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (p *unixExecProcess) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	return nil
}
