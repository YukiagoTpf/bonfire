//go:build windows

package holder

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestConfigureAgentProcessStartsSuspended(t *testing.T) {
	command := exec.Command("cmd.exe", "/c", "exit", "0")
	configureAgentProcess(command)
	if command.SysProcAttr == nil || command.SysProcAttr.CreationFlags&windows.CREATE_SUSPENDED == 0 {
		t.Fatal("agent process is not configured to start suspended")
	}
}
