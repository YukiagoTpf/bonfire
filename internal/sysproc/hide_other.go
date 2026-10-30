//go:build !windows

package sysproc

import "os/exec"

// HideWindow does nothing outside Windows.
func HideWindow(cmd *exec.Cmd) {}
