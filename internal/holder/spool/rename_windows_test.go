//go:build windows

package spool

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameSpoolFileReplacesOpenTarget(t *testing.T) {
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "records.log")
	target, err := openSpoolFile(targetPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if _, err := target.WriteString("old"); err != nil {
		t.Fatal(err)
	}

	replacementPath := filepath.Join(dir, "records.log.compact")
	replacement, err := openSpoolFile(replacementPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	if _, err := replacement.WriteString("new"); err != nil {
		t.Fatal(err)
	}
	if err := renameSpoolFile(replacementPath, targetPath); err != nil {
		t.Fatal(err)
	}

	current, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(current) != "new" {
		t.Fatalf("current target = %q, want new", current)
	}
	if _, err := target.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	old, err := io.ReadAll(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(old) != "old" {
		t.Fatalf("open target = %q, want old", old)
	}
}
