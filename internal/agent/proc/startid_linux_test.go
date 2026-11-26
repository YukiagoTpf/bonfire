//go:build linux

package proc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestStartIDIsStableAndTellsProcessesApart(t *testing.T) {
	self := StartID(os.Getpid())
	if !strings.HasPrefix(self, "linux-stat:") || StartID(os.Getpid()) != self {
		t.Fatalf("start id %q", self)
	}
	// It carries this boot's id, so a record from before a reboot differs.
	if boot, _, ok := parseStartID(self); !ok || boot == "" || boot != bootID() {
		t.Fatalf("start id %q has no boot id (boot %q)", self, bootID())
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
	_, x, okX := parseStartID(a)
	_, y, okY := parseStartID(b2)
	if !okX || !okY || y < x || y-x > 50 {
		t.Fatalf("odd %q, plain %q", a, b2)
	}
}

// StartTime is the kernel's start (boot time plus the start ticks), exact
// to the tick, also for a process younger than a tick: ps's elapsed time
// has whole seconds only and wraps for such a process.
func TestStartTimeIsTheKernelStart(t *testing.T) {
	before := time.Now()
	cmd := exec.Command("sleep", "5")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	got := StartTime(cmd.Process.Pid)
	after := time.Now()
	if got.Before(before.Add(-2*time.Second)) || got.After(after.Add(2*time.Second)) {
		t.Fatalf("start of a new process = %v, want between %v and %v", got, before, after)
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/stat")
	if err != nil {
		t.Fatal(err)
	}
	sys, err := os.ReadFile("/proc/stat")
	if err != nil {
		t.Fatal(err)
	}
	want, ok := startTimeFromStat(string(stat), string(sys), userHZ)
	if !ok || !got.Equal(want) {
		t.Fatalf("StartTime = %v, kernel start = %v", got, want)
	}
	if !StartTime(0).IsZero() || !StartTime(-1).IsZero() {
		t.Fatal("start time for no process")
	}
}
