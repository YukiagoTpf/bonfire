package dist

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, _ := FileSHA256(filepath.Join(dir, name))
	return sum + "  " + name + "\n"
}

func TestRead(t *testing.T) {
	dir := t.TempDir()
	sums := write(t, dir, "bonfire-darwin-arm64", "mac") +
		write(t, dir, "bonfire-windows-amd64.exe", "win") +
		write(t, dir, "firelink-linux-amd64", "hub") +
		write(t, dir, "dist.json", `{"version": "abc1234", "build": 140, "commit": "abc1234"}`)
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums), 0o644)

	m, builds, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Build != 140 || m.Version != "abc1234" {
		t.Fatalf("manifest %+v", m)
	}
	var got []string
	for _, b := range builds {
		got = append(got, b.Platform)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"bonfire-darwin-arm64", "bonfire-windows-amd64"}) {
		t.Fatalf("builds %v", got)
	}

	// A file changed after the sums were taken.
	os.WriteFile(filepath.Join(dir, "bonfire-darwin-arm64"), []byte("tampered"), 0o644)
	if _, _, err := Read(dir); err == nil {
		t.Fatal("a changed file passed")
	}
	// Only some of the files downloaded.
	os.Remove(filepath.Join(dir, "bonfire-darwin-arm64"))
	if _, _, err := Read(dir); err == nil || !strings.Contains(err.Error(), "bonfire-darwin-arm64 is missing") {
		t.Fatalf("a missing file: %v", err)
	}
}
