package repogit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCurrentBranchFromHead(t *testing.T) {
	root := initRepo(t)
	wt := filepath.Join(t.TempDir(), "worktree")
	gitRun(t, root, "worktree", "add", "-b", "feature/linked", wt)
	gitRun(t, root, "switch", "--detach")
	marker := filepath.Join(wt, ".git")
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	gitdir := filepath.FromSlash(strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir: ")))
	t.Setenv("PATH", t.TempDir()) // ordinary and linked checkouts need no Git executable
	if got := CurrentBranch(t.Context(), root); got != "" {
		t.Errorf("detached = %q", got)
	}
	if got := CurrentBranch(t.Context(), wt); got != "feature/linked" {
		t.Errorf("linked = %q", got)
	}
	rel, err := filepath.Rel(wt, gitdir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("gitdir: "+filepath.ToSlash(rel)+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CurrentBranch(t.Context(), wt); got != "feature/linked" {
		t.Errorf("relative gitdir = %q", got)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/new-branch\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CurrentBranch(t.Context(), root); got != "new-branch" {
		t.Errorf("unborn branch = %q", got)
	}
}
