package proc

import (
	"encoding/binary"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestParseProcArgs2(t *testing.T) {
	b := binary.LittleEndian.AppendUint32(nil, 2)
	b = append(b, "/usr/local/bin/claude\x00\x00\x00\x00claude\x00--resume\x00HOME=/home/me\x00CLAUDE_CODE_EFFORT_LEVEL=high\x00\x00executable_path=/usr/local/bin/claude\x00"...)
	env := parseProcArgs2(b)
	if !slices.Equal(env, []string{"HOME=/home/me", "CLAUDE_CODE_EFFORT_LEVEL=high"}) {
		t.Fatalf("env %q", env)
	}
	if v, ok := lookup(env, "CLAUDE_CODE_EFFORT_LEVEL"); !ok || v != "high" {
		t.Fatalf("lookup %q %v", v, ok)
	}
	if parseProcArgs2([]byte{1, 0}) != nil {
		t.Fatal("short input")
	}
}

func TestSplitNUL(t *testing.T) {
	if got := splitNUL([]byte("A=1\x00B=x=y\x00")); !slices.Equal(got, []string{"A=1", "B=x=y"}) {
		t.Fatalf("got %q", got)
	}
}

// A child's environment, as the system keeps it. The child is this test
// binary: macOS keeps a system binary's environment to itself.
func TestGetenvOfAChild(t *testing.T) {
	if os.Getenv("BONFIRE_TEST_CHILD") != "" {
		time.Sleep(30 * time.Second)
		return
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("not read on " + runtime.GOOS)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestGetenvOfAChild$")
	cmd.Env = append(os.Environ(), "BONFIRE_TEST_CHILD=1", "BONFIRE_TEST_PINNED=xhigh")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()
	if v, ok := Getenv(cmd.Process.Pid, "BONFIRE_TEST_PINNED"); !ok || v != "xhigh" {
		t.Fatalf("got %q %v", v, ok)
	}
	if _, ok := Getenv(cmd.Process.Pid, "BONFIRE_TEST_NOT_SET"); ok {
		t.Fatal("found a variable that is not set")
	}
}
