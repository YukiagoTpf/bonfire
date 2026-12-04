package repogit

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// CurrentBranch reads this checkout's HEAD, including an unborn branch or
// a linked worktree's own HEAD. A detached checkout has no current branch.
func CurrentBranch(ctx context.Context, root string) string {
	if root == "" || ctx.Err() != nil {
		return ""
	}
	if dir := checkoutGitDir(root); dir != "" {
		if head, ok := gitLine(filepath.Join(dir, "HEAD")); ok {
			if branch, ok := strings.CutPrefix(head, "ref: refs/heads/"); ok {
				return branch
			}
			return ""
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	ref, err := Run(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if branch, ok := strings.CutPrefix(strings.TrimSpace(ref), "refs/heads/"); err == nil && ok && utf8.ValidString(branch) {
		return branch
	}
	return ""
}

// IsCheckout recognizes a worktree without starting Git. A broken gitfile
// left behind in an ordinary folder must not hide checkouts below it.
func IsCheckout(root string) bool {
	dir := checkoutGitDir(root)
	if dir == "" {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "HEAD"))
	return err == nil && st.Mode().IsRegular()
}

func checkoutGitDir(root string) string {
	marker := filepath.Join(root, ".git")
	st, err := os.Stat(marker)
	if err != nil {
		return ""
	}
	if st.IsDir() {
		return marker
	}
	line, ok := gitLine(marker)
	dir, prefix := strings.CutPrefix(line, "gitdir: ")
	if !ok || !prefix || dir == "" {
		return ""
	}
	dir = filepath.FromSlash(dir)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	return dir
}

// A gitfile or HEAD is one short line. Ignore special files and malformed data.
func gitLine(path string) (string, bool) {
	const maxBytes = 8192
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxBytes {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	line := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	return line, err == nil && len(b) <= maxBytes && line != "" && utf8.ValidString(line) && !strings.ContainsAny(line, "\x00\r\n")
}
