//go:build windows

package daemon

import "testing"

// DETACHED_PROCESS makes Windows ignore CREATE_NO_WINDOW, and every
// program cmd.exe starts opens its own console window.
func TestRestartOpensNoWindow(t *testing.T) {
	const detachedProcess = 0x00000008
	if restartFlags&detachedProcess != 0 {
		t.Fatalf("restartFlags %#x includes DETACHED_PROCESS", restartFlags)
	}
	if restartFlags&createNoWindow == 0 {
		t.Fatalf("restartFlags %#x lacks CREATE_NO_WINDOW", restartFlags)
	}
}
