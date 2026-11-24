package discovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanIncludesRunningAndCompletedUnacked(t *testing.T) {
	root := t.TempDir()
	for _, item := range []struct {
		name   string
		id     string
		status Status
	}{
		{name: "running", id: "b", status: StatusRunning},
		{name: "completed", id: "a", status: StatusCompletedUnacked},
	} {
		dir := filepath.Join(root, item.name)
		if err := Write(Path(dir), Metadata{HolderID: item.id, Socket: filepath.Join(dir, "holder.sock"), Status: item.status}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}

	entries, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Metadata.HolderID != "a" || entries[1].Metadata.HolderID != "b" {
		t.Fatalf("entries: %+v", entries)
	}
}

func TestLoadRejectsIncompleteMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), MetadataName)
	if err := os.WriteFile(path, []byte(`{"status":"running"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("incomplete metadata passed")
	}
}
