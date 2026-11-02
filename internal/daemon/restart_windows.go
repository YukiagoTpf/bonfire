//go:build windows

package daemon

import (
	"os/exec"
	"syscall"
)

// beforeRestart has the task run again a few seconds after this process
// ends: the task scheduler does not restart a task that exits on its own.
// A second run while this one still runs would be ignored.
func beforeRestart() error {
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       `cmd.exe /c "ping -n 6 127.0.0.1 >nul & schtasks /Run /TN ` + TaskName + `"`,
		CreationFlags: 0x00000008 | syscall.CREATE_NEW_PROCESS_GROUP | 0x08000000, // detached, no window
		HideWindow:    true,
	}
	return cmd.Start()
}
