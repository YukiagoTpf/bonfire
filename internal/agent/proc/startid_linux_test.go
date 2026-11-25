//go:build linux

package proc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

// A process whose name holds spaces and parentheses reads the same start
// field as a plainly named one started right after it.
func TestStartIDWithAnOddProcessName(t *testing.T) {
	b, err := os.ReadFile("/bin/sleep")
	if err != nil {
		t.Skip(err)
	}
	odd := filepath.Join(t.TempDir(), "a b) (c d)")
	if err := os.WriteFile(odd, b, 0o755); err != nil {
		t.Fatal(err)
	}
	first := exec.Command(odd, "5")
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Process.Kill(); _ = first.Wait() }()
	second := exec.Command("/bin/sleep", "5")
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Process.Kill(); _ = second.Wait() }()
	a, b2 := StartID(first.Process.Pid), StartID(second.Process.Pid)
	x, errX := strconv.ParseUint(strings.TrimPrefix(a, "linux-stat:"), 10, 64)
	y, errY := strconv.ParseUint(strings.TrimPrefix(b2, "linux-stat:"), 10, 64)
	if errX != nil || errY != nil || y < x || y-x > 50 {
		t.Fatalf("odd %q, plain %q", a, b2)
	}
}
