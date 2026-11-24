//go:build windows

package process

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestConfigureDetachedWindowsFlags(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	configureDetached(cmd, true)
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

func TestConfigureDetachedCanRetryWithoutBreakaway(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	configureDetached(cmd, false)
	want := uint32(detachedProcess | createNewProcessGroup | createNoWindow)
	if cmd.SysProcAttr == nil {
		t.Fatal("missing Windows process attributes")
	}
	if cmd.SysProcAttr.CreationFlags&want != want {
		t.Fatalf("creation flags %#x, want all of %#x", cmd.SysProcAttr.CreationFlags, want)
	}
	if cmd.SysProcAttr.CreationFlags&createBreakawayFromJob != 0 {
		t.Fatal("retry still requests breakaway from job")
	}
	if !shouldRetryWithoutBreakaway(windows.ERROR_ACCESS_DENIED) {
		t.Fatal("access denied does not trigger breakaway retry")
	}
}
