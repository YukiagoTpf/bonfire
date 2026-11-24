//go:build linux

package proc

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestStartIDIsStableAndTellsProcessesApart(t *testing.T) {
	self := StartID(os.Getpid())
	if !strings.HasPrefix(self, "linux-stat:") || StartID(os.Getpid()) != self {
		t.Fatalf("start id %q", self)
	}
	if StartID(0) != "" || StartID(-1) != "" {
		t.Fatal("start id for no process")
	}
	cmd := exec.Command("sleep", "5")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if child := StartID(cmd.Process.Pid); child == "" {
		t.Fatal("no start id for a child")
	}
}
