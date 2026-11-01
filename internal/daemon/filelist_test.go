package daemon

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMatchFiles(t *testing.T) {
	paths := []string{"internal/hub/fold.go", "docs/features.md", "cmd/bonfire/main.go", "internal/daemon/files.go", "apps/apple/Bonfire/UI/Files.swift"}
	if got := matchFiles(paths, "fi"); !reflect.DeepEqual(got[:2], []string{"internal/daemon/files.go", "apps/apple/Bonfire/UI/Files.swift"}) {
		t.Fatalf("names first: %v", got)
	}
	if got := matchFiles(paths, "hubfold"); !reflect.DeepEqual(got, []string{"internal/hub/fold.go"}) {
		t.Fatalf("in order: %v", got)
	}
	if got := matchFiles(paths, "zzz"); len(got) != 0 {
		t.Fatalf("no match: %v", got)
	}
}

func TestListFilesWithoutGit(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"a.go", "src/b.go", ".git2/x", "node_modules/m/i.js"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte("x"), 0o644)
	}
	c := &fileListCache{lists: map[string]cachedFiles{}}
	got := c.get(context.Background(), dir, time.Now())
	if !reflect.DeepEqual(got, []string{"a.go", "src/b.go"}) {
		t.Fatalf("walked %v", got)
	}
}
