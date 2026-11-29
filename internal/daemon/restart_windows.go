//go:build windows

package daemon

import (
	"os/exec"
	"syscall"
)

// createNoWindow gives the child a console without a window; the programs
// it starts (ping, schtasks) share that console and open none either.
const createNoWindow = 0x08000000

// restartFlags must not include DETACHED_PROCESS (0x8): with it Windows
// ignores CREATE_NO_WINDOW, cmd.exe has no console at all, and ping and
// schtasks each open a console window of their own, which flashed on
// the desktop at every update.
const restartFlags = syscall.CREATE_NEW_PROCESS_GROUP | createNoWindow

// beforeRestart has the task run again a few seconds after this process
// ends: the task scheduler does not restart a task that exits on its own.
// A second run while this one still runs would be ignored.
func beforeRestart() error {
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       `cmd.exe /c "ping -n 6 127.0.0.1 >nul & schtasks /Run /TN ` + TaskName + `"`,
		CreationFlags: restartFlags,
		HideWindow:    true,
	}
	return cmd.Start()
}
