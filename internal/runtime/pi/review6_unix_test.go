//go:build !windows

package pi

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Moved verbatim from review6_test.go: syscall.Umask only exists on Unix.

// R6-E: Fork chmods 0644 regardless of umask (Pi: open(..., "w") = 0666 &^ umask).
func TestR6ForkModeHonoursUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	file := writeSessionWithUsers(t, "a", "b")
	ref := filepath.Join(filepath.Dir(file), "ref")
	f, _ := os.Create(ref) // what Pi's writeFileSync would get
	f.Close()
	want, _ := os.Stat(ref)
	path, _, err := writeForkFile(file, "", true)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != want.Mode().Perm() {
		t.Errorf("fork mode %v, a file Pi creates under umask 077 is %v", st.Mode().Perm(), want.Mode().Perm())
	}
}
