//go:build !windows

package holder

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
)

type platformAgentProcess struct {
	mu     sync.Mutex
	pid    int
	closed bool
}

func configureAgentProcess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func attachAgentProcess(cmd *exec.Cmd) (agentProcessController, error) {
	return &platformAgentProcess{pid: cmd.Process.Pid}, nil
}

func (process *platformAgentProcess) ForceKill() error {
	process.mu.Lock()
	defer process.mu.Unlock()
	if process.closed {
		return nil
	}
	err := syscall.Kill(-process.pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (process *platformAgentProcess) Close() error {
	process.mu.Lock()
	defer process.mu.Unlock()
	if process.closed {
		return nil
	}
	process.closed = true
	err := syscall.Kill(-process.pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
