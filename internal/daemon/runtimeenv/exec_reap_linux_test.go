//go:build linux

package runtimeenv

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// R7 low 16: a child the command left behind in its process group does not
// outlive the stream: the group is ended before the command is reaped.
func TestR7ExecStreamEndsLeftoverChildren(t *testing.T) {
	s, err := startOSExecStream(context.Background(), runtime.LaunchSpec{
		Argv: []string{"/bin/sh", "-c", "sleep 300 >/dev/null 2>&1 & echo $!; exit 0"},
	}, map[string]string{"PATH": "/usr/bin:/bin"})
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = s.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	line, err := s.ReadLine(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bg, err := strconv.Atoi(string(bytes.TrimSpace(line)))
	if err != nil || bg <= 1 {
		t.Fatalf("background pid %q", line)
	}
	t.Cleanup(func() { _ = SignalTestProcess(t, bg, syscall.SIGKILL) })
	select {
	case <-s.cmdDone:
	case <-time.After(5 * time.Second):
		t.Fatal("sh did not exit")
	}
	deadline := time.Now().Add(3 * time.Second)
	for SignalTestProcess(t, bg, 0) == nil {
		// A killed child of sh is reparented and reaped by init (or the
		// container's --init); until then it is a zombie, which counts.
		if b, _ := readProcState(bg); b == 'Z' {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the command's leftover child outlived it")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// readProcState is the state letter of /proc/<pid>/stat.
func readProcState(pid int) (byte, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	i := bytes.LastIndexByte(b, ')')
	if i < 0 || i+2 >= len(b) {
		return 0, syscall.EINVAL
	}
	return b[i+2], nil
}
