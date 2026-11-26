//go:build !windows

package holder

import (
	"errors"
	"fmt"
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
	// The agent leads its own group (Setpgid). A pid of 0 or 1 here would
	// make this kill(0) (the holder's own group) or kill(-1) (every process
	// this user owns): refuse instead.
	if !safeAgentGroup(process.pid) {
		return fmt.Errorf("holder: refusing to signal agent process group %d", process.pid)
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
	process.closed = true
	return nil
}

// safeAgentGroup reports whether pid may be signaled as the agent's process
// group: never 0 or 1, never negative, never the holder's own group.
func safeAgentGroup(pid int) bool {
	return pid > 1 && pid != syscall.Getpgrp()
}
