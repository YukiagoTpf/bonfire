package runtimeenv

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Tests in this package signal processes only through SignalTestProcess
// and SignalTestGroup (testsignal_unix_test.go), which refuse pid 0 and 1,
// this process and its group, and processes the tests did not start.
func TestOnlyTestSignalHelperSignals(t *testing.T) {
	direct := regexp.MustCompile(`\b(syscall|unix)\.Kill\(`)
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("test files: %v %v", files, err)
	}
	for _, f := range files {
		if f == "testsignal_unix_test.go" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if direct.MatchString(line) && !strings.Contains(line, "regexp.MustCompile") {
				t.Errorf("%s:%d sends a signal directly; use SignalTestProcess or SignalTestGroup: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
