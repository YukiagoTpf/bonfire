//go:build windows

package process

import (
	"os/exec"
	"testing"
)

func TestConfigureDetachedWindowsFlags(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	configureDetached(cmd)
	want := uint32(detachedProcess | createNewProcessGroup | createBreakawayFromJob | createNoWindow)
	if cmd.SysProcAttr == nil {
		t.Fatal("missing Windows process attributes")
	}
	if cmd.SysProcAttr.CreationFlags&want != want {
		t.Fatalf("creation flags %#x, want all of %#x", cmd.SysProcAttr.CreationFlags, want)
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Fatal("holder child window is not hidden")
	}
}
