package repogit

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

var (
	ErrWorktreeInvalid   = errors.New("invalid worktree request")
	ErrWorktreeForbidden = errors.New("worktree path is not allowed")
)

const worktreeExclude = "/.bonfire/worktrees/"

// Worktree identifies a linked checkout made for a runtime session.
type Worktree struct {
	Dir       string `json:"dir"`
	Branch    string `json:"branch"`
	Base      string `json:"base"`
	RepoRoot  string `json:"repo_root"`
	BaseRef   string `json:"base_ref,omitempty"`
	OwnerFile string `json:"owner_file"`
}

// WorktreeRemoval describes either a refusal or the result of deletion.
type WorktreeRemoval struct {
	Done, BranchKept                  bool
	UncommittedFiles, UnmergedCommits uint32
}

type checkout struct {
	dir, ref string
	bare     bool
}

func readCheckouts(ctx context.Context, dir string) ([]checkout, error) {
	out, err := Run(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var result []checkout
	for entry := range strings.SplitSeq(out, "\x00\x00") {
		var c checkout
		for field := range strings.SplitSeq(entry, "\x00") {
			key, val, _ := strings.Cut(field, " ")
			switch key {
			case "worktree":
				c.dir = filepath.Clean(filepath.FromSlash(val))
			case "branch":
				c.ref = val
			case "bare":
				c.bare = true
			}
		}
		if filepath.IsAbs(c.dir) {
			result = append(result, c)
		}
	}
	if len(result) == 0 {
		return nil, errors.New("git reported no worktrees")
	}
	return result, nil
}

func samePath(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && rel == "."
}

func worktreeParent(root string) string {
	return filepath.Join(root, ".bonfire", "worktrees")
}

// AddWorktree creates a checkout in the main checkout, preserving cwd's
// location relative to the checkout it was selected from. The caller
// serializes mutations and supplies the local directory policy.
func AddWorktree(ctx context.Context, cwd, branch, base string, allowed, reserved func(string) bool) (Worktree, string, error) {
	var w Worktree
	ctx, cancel := context.WithTimeout(ctx, 95*time.Second)
	defer cancel()
	top, err := Run(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		if gitExit(err, 128) {
			return w, "", fmt.Errorf("%w: cwd is outside a git checkout", ErrWorktreeInvalid)
		}
		return w, "", err
	}
	top = filepath.FromSlash(gitPathLine(top))
	realCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return w, "", err
	}
	rel, err := filepath.Rel(top, realCwd)
	if err != nil || !filepath.IsLocal(rel) {
		return w, "", fmt.Errorf("%w: cwd is outside the checkout root", ErrWorktreeInvalid)
	}
	checkouts, err := readCheckouts(ctx, top)
	if err != nil {
		return w, "", err
	}
	main := checkouts[0]
	if main.bare {
		return w, "", fmt.Errorf("%w: repository has no main checkout", ErrWorktreeInvalid)
	}
	w.RepoRoot = main.dir
	if err := checkWorktreeParents(w.RepoRoot); err != nil {
		return w, "", err
	}
	normalized, err := Run(ctx, w.RepoRoot, "check-ref-format", "--branch", branch)
	if branch == "" || err != nil || gitPathLine(normalized) != branch {
		if ctx.Err() != nil {
			return w, "", ctx.Err()
		}
		return w, "", fmt.Errorf("%w: branch name", ErrWorktreeInvalid)
	}
	w.Branch, w.Dir, err = pickWorktreeName(ctx, w.RepoRoot, branch, checkouts, reserved)
	if err != nil {
		return w, "", err
	}
	newCwd := filepath.Join(w.Dir, rel)
	if !allowed(w.Dir) || !allowed(newCwd) {
		return w, "", ErrWorktreeForbidden
	}

	w.Base = base
	if base == "" {
		base = "HEAD"
		w.Base = CurrentBranch(ctx, top)
		if w.Base != "" {
			w.BaseRef = "refs/heads/" + w.Base
		}
	}
	commit, err := resolveWorktreeCommit(ctx, top, base)
	if err != nil {
		return w, "", err
	}
	if w.Base == "" {
		w.Base = commit
	}
	if err := ensureWorktreeExcluded(ctx, w.RepoRoot); err != nil {
		return w, "", err
	}
	if err := writeWorktreeGit(ctx, w.RepoRoot, "worktree", "add", "-b", w.Branch, "--", w.Dir, commit); err != nil {
		cleanupCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer stop()
		return w, "", errors.Join(err, w.rollbackAdd(cleanupCtx, commit))
	}
	valid, statErr := validWorktreeCwd(w.Dir, newCwd)
	if statErr != nil || !valid {
		if err := w.Rollback(ctx); err != nil {
			return w, "", fmt.Errorf("rollback after invalid checkout cwd: %w", err)
		}
		return w, "", fmt.Errorf("%w: cwd is missing from the new checkout", ErrWorktreeInvalid)
	}
	ownerFile, err := addWorktreeOwner(ctx, w.RepoRoot, w.Dir)
	if err != nil {
		return w, "", errors.Join(err, w.Rollback(ctx))
	}
	w.OwnerFile = ownerFile
	return w, newCwd, nil
}

// The marker lives with Git's per-checkout metadata. Recreating a checkout at
// the same path and branch cannot inherit this session's deletion authority.
func addWorktreeOwner(ctx context.Context, root, dir string) (string, error) {
	common, err := worktreeCommonDir(ctx, root)
	if err != nil {
		return "", err
	}
	out, err := Run(ctx, dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	adminDir := filepath.FromSlash(gitPathLine(out))
	adminDir, err = filepath.EvalSymlinks(adminDir)
	if err != nil {
		return "", err
	}
	if !samePath(filepath.Dir(adminDir), filepath.Join(common, "worktrees")) {
		return "", ErrWorktreeForbidden
	}
	path := filepath.Join(adminDir, "bonfire-owner-"+rand.Text())
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	return path, f.Close()
}

func gitPathLine(out string) string {
	return strings.TrimSuffix(strings.TrimSuffix(out, "\n"), "\r")
}

func validWorktreeCwd(dir, cwd string) (bool, error) {
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(dir, real)
	if err != nil || !filepath.IsLocal(rel) {
		return false, err
	}
	info, err := os.Stat(cwd)
	return err == nil && info.IsDir(), err
}

// Check each component below the main checkout, including symlinks that
// happen to point to another directory inside it.
func checkWorktreeParents(root string) error {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	if !samePath(root, real) {
		return ErrWorktreeForbidden
	}
	for _, path := range []string{filepath.Join(root, ".bonfire"), worktreeParent(root)} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return ErrWorktreeForbidden
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || !samePath(path, real) {
			return ErrWorktreeForbidden
		}
	}
	return nil
}

func ensureWorktreeExcluded(ctx context.Context, root string) error {
	check := func() error {
		_, err := Run(ctx, root, "check-ignore", "-q", "--", ".bonfire/worktrees/")
		return err
	}
	if err := check(); !gitExit(err, 1) {
		return err
	}
	common, err := worktreeCommonDir(ctx, root)
	if err != nil {
		return err
	}
	path := filepath.Join(common, "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if info, err := os.Lstat(filepath.Dir(path)); err != nil || !info.IsDir() {
		return ErrWorktreeForbidden
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return ErrWorktreeForbidden
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	const maxExcludeSize = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, maxExcludeSize+1))
	if err != nil {
		return err
	}
	if len(data) > maxExcludeSize {
		return errors.New("git exclude file exceeds limit")
	}
	for line := range strings.Lines(string(data)) {
		if gitPathLine(line) == worktreeExclude {
			return errors.New("git worktree exclude rule is overridden")
		}
	}
	line := worktreeExclude + "\n"
	if len(data) > 0 && data[len(data)-1] != '\n' {
		line = "\n" + line
	}
	if _, err := f.WriteString(line); err != nil {
		return err
	}
	return check()
}

func worktreeCommonDir(ctx context.Context, root string) (string, error) {
	out, err := Run(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common := filepath.FromSlash(gitPathLine(out))
	if !filepath.IsAbs(common) {
		return "", errors.New("git reported a relative common directory")
	}
	return filepath.EvalSymlinks(common)
}

func pickWorktreeName(ctx context.Context, root, branch string, checkouts []checkout, reserved func(string) bool) (string, string, error) {
	for n := 1; n <= 1000; n++ {
		name := branch
		if n > 1 {
			name += "-" + strconv.Itoa(n)
		}
		leaf := strings.ReplaceAll(name, "/", "-")
		if !filepath.IsLocal(leaf) || len(leaf) > 255 {
			return "", "", fmt.Errorf("%w: branch cannot be used as a directory", ErrWorktreeInvalid)
		}
		dir := filepath.Join(worktreeParent(root), leaf)
		if reserved(dir) {
			continue
		}
		occupied := false
		for _, c := range checkouts {
			if samePath(c.dir, dir) {
				occupied = true
				break
			}
		}
		if occupied {
			continue
		}
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return "", "", err
			}
			continue
		}
		exists, err := worktreeBranchExists(ctx, root, name)
		if err != nil {
			return "", "", err
		}
		if !exists {
			return name, dir, nil
		}
	}
	return "", "", errors.New("no unused worktree name")
}

func worktreeBranchExists(ctx context.Context, root, branch string) (bool, error) {
	_, err := Run(ctx, root, "show-ref", "--verify", "--quiet", "--", "refs/heads/"+branch)
	if gitExit(err, 1) {
		return false, nil
	}
	return err == nil, err
}

func resolveWorktreeCommit(ctx context.Context, root, rev string) (string, error) {
	out, err := Run(ctx, root, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		if gitExit(err, 128) {
			return "", fmt.Errorf("%w: base is not a commit", ErrWorktreeInvalid)
		}
		return "", err
	}
	return gitPathLine(out), nil
}

// Rollback discards a newly made checkout when no agent was started.
func (w Worktree) Rollback(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	_, err := w.remove(ctx, true, false)
	return err
}

func (w Worktree) rollbackAdd(ctx context.Context, commit string) error {
	registered, exists, err := w.checkRegistration(ctx)
	if err != nil {
		return err
	}
	if registered {
		if err := writeWorktreeGit(ctx, w.RepoRoot, "worktree", "remove", "--force", "--", w.Dir); err != nil {
			return err
		}
	}
	// Only roll back the ref if it still points to the commit we created.
	exists, err = worktreeBranchExists(ctx, w.RepoRoot, w.Branch)
	if err != nil || !exists {
		return err
	}
	ref := "refs/heads/" + w.Branch
	checkouts, err := readCheckouts(ctx, w.RepoRoot)
	if err != nil {
		return err
	}
	for _, c := range checkouts {
		if c.ref == ref {
			return ErrWorktreeForbidden
		}
	}
	return writeWorktreeGit(ctx, w.RepoRoot, "update-ref", "-d", ref, commit)
}

// Remove deletes a recorded checkout, after counting what could be lost.
func (w Worktree) Remove(ctx context.Context, force bool) (WorktreeRemoval, error) {
	if w.OwnerFile == "" {
		return WorktreeRemoval{}, ErrWorktreeForbidden
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	return w.remove(ctx, force, true)
}

func (w Worktree) checkRegistration(ctx context.Context) (registered, exists bool, err error) {
	if !filepath.IsAbs(w.RepoRoot) || !filepath.IsAbs(w.Dir) || w.Branch == "" ||
		!samePath(filepath.Dir(w.Dir), worktreeParent(w.RepoRoot)) ||
		filepath.Base(w.Dir) != strings.ReplaceAll(w.Branch, "/", "-") {
		return false, false, ErrWorktreeForbidden
	}
	if err := checkWorktreeParents(w.RepoRoot); err != nil {
		return false, false, err
	}
	info, err := os.Lstat(w.Dir)
	exists = err == nil
	if exists {
		real, realErr := filepath.EvalSymlinks(w.Dir)
		if !info.IsDir() || realErr != nil || !samePath(w.Dir, real) {
			return false, true, ErrWorktreeForbidden
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, false, err
	}
	checkouts, err := readCheckouts(ctx, w.RepoRoot)
	if err != nil {
		return false, exists, err
	}
	for _, c := range checkouts[1:] {
		if samePath(c.dir, w.Dir) {
			if c.ref != "refs/heads/"+w.Branch || !w.ownsCheckout(ctx, exists) {
				return false, exists, ErrWorktreeForbidden
			}
			return true, exists, nil
		}
	}
	if exists {
		return false, true, ErrWorktreeForbidden
	}
	return false, false, nil
}

func (w Worktree) ownsCheckout(ctx context.Context, exists bool) bool {
	if w.OwnerFile == "" {
		return true // Git add rollback before the marker has been written.
	}
	info, err := os.Lstat(w.OwnerFile)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if !exists {
		return true
	}
	out, err := Run(ctx, w.Dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return false
	}
	adminDir, err := filepath.EvalSymlinks(filepath.FromSlash(gitPathLine(out)))
	return err == nil && samePath(filepath.Dir(w.OwnerFile), adminDir)
}

func (w Worktree) remove(ctx context.Context, force, count bool) (WorktreeRemoval, error) {
	var result WorktreeRemoval
	registered, exists, err := w.checkRegistration(ctx)
	if err != nil {
		return result, err
	}
	branchExists, err := worktreeBranchExists(ctx, w.RepoRoot, w.Branch)
	if err != nil {
		return result, err
	}
	if count {
		if exists {
			out, err := Run(ctx, w.Dir, "-c", "status.showUntrackedFiles=all", "--no-optional-locks", "status", "--porcelain", "--ignore-submodules=none")
			if err != nil {
				return result, err
			}
			result.UncommittedFiles = uint32(strings.Count(out, "\n"))
		}
		if branchExists {
			n, err := w.unmergedCommits(ctx)
			if err != nil {
				return result, err
			}
			result.UnmergedCommits = n
		}
		if !force && (result.UncommittedFiles != 0 || result.UnmergedCommits != 0) {
			return result, nil
		}
	}
	if registered {
		args := []string{"worktree", "remove"}
		if force {
			args = append(args, "--force")
		}
		if err := writeWorktreeGit(ctx, w.RepoRoot, append(args, "--", w.Dir)...); err != nil {
			return result, err
		}
	}
	if !exists {
		if err := writeWorktreeGit(ctx, w.RepoRoot, "worktree", "prune"); err != nil {
			return result, err
		}
	}
	result = WorktreeRemoval{Done: true}
	if branchExists {
		flag := "-d"
		if force {
			flag = "-D"
		}
		if err := writeWorktreeGit(ctx, w.RepoRoot, "branch", flag, "--", w.Branch); err != nil {
			if force {
				return result, err
			}
			result.BranchKept = true
		}
	}
	return result, nil
}

func (w Worktree) unmergedCommits(ctx context.Context) (uint32, error) {
	rev := w.Base
	if w.BaseRef != "" {
		rev = w.BaseRef
	}
	base, err := resolveWorktreeCommit(ctx, w.RepoRoot, rev)
	ref := "refs/heads/" + w.Branch
	args := []string{"rev-list", "--count"}
	switch {
	case err == nil:
		args = append(args, base+".."+ref)
	case errors.Is(err, ErrWorktreeInvalid):
		args = append(args, ref, "--not", "--exclude="+w.Branch, "--branches", "--remotes")
	default:
		return 0, err
	}
	out, err := Run(ctx, w.RepoRoot, append(args, "--")...)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseUint(strings.TrimSpace(out), 10, 32)
	return uint32(n), err
}

func gitExit(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

// writeWorktreeGit is the mutating counterpart of Run, with bounded stderr
// for diagnostics. Callers provide a timed context for the whole operation.
func writeWorktreeGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-c", "core.fsmonitor=false", "-C", dir}, args...)...)
	sysproc.HideWindow(cmd)
	var stderr gitOutput
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.buffer.String()))
	}
	return nil
}
