package main

import (
	"path/filepath"
	"testing"
)

func TestHolderLogPathIncludesIdentity(t *testing.T) {
	dir := t.TempDir()
	first := holderLogPath(dir, "first")
	second := holderLogPath(dir, "second")
	if first == second || first != filepath.Join(dir, "holder-first.log") {
		t.Fatalf("holder log paths: %q and %q", first, second)
	}
}
