package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestGitChanges(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	ctx := context.Background()

	if l, _ := gitChanges(ctx, dir); l.Note == "" {
		t.Fatalf("not a repository: %v", l)
	}
	run("init", "-q")
	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n")
	write("old.txt", "gone\n")
	write("my file.txt", "one\n")
	run("add", ".")
	run("commit", "-q", "-m", "first")

	write("main.go", "package main\n\nfunc main() {\n\tprintln(\"你好\")\n}\n")
	os.Remove(filepath.Join(dir, "old.txt"))
	write("my file.txt", "one\ntwo\n")
	write("notes/new.md", "# New\n\nline\n")
	write("blob.bin", "a\x00b")

	l, err := gitChanges(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range l.Files {
		got[f.Path] = f.Status
		switch f.Path {
		case "main.go":
			if f.LinesAdded != 1 || f.LinesRemoved != 1 || f.Diff == "" {
				t.Errorf("main.go: +%d -%d %q", f.LinesAdded, f.LinesRemoved, f.Diff)
			}
		case "notes/new.md":
			if f.Diff != "+# New\n+\n+line" || f.LinesAdded != 3 {
				t.Errorf("new file: %q", f.Diff)
			}
		case "blob.bin":
			if !f.Binary || f.Diff != "" {
				t.Errorf("binary: %v", f)
			}
		case "my file.txt":
			if f.LinesAdded != 1 {
				t.Errorf("a name with a space: %v", f)
			}
		}
	}
	want := map[string]string{"main.go": "modified", "old.txt": "deleted", "my file.txt": "modified", "notes/new.md": "untracked", "blob.bin": "untracked"}
	for p, st := range want {
		if got[p] != st {
			t.Errorf("%s: %q, want %q (all: %v)", p, got[p], st, got)
		}
	}
}
