package daemon

import (
	"context"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// Files of a session's directory for "@" in the message box (docs/ui-polish.md U7).

const (
	maxListedFiles = 20000 // read from a directory
	maxFileMatches = 30
	fileListFresh  = 30 * time.Second // a directory's list is read again after this
)

type fileListCache struct {
	mu    sync.Mutex
	lists map[string]cachedFiles // by directory
}

type cachedFiles struct {
	at    time.Time
	paths []string
}

var dirFiles = &fileListCache{lists: map[string]cachedFiles{}}

// ListFiles finds the files of the session's directory whose path has the
// query.
func (a *Actions) ListFiles(ctx context.Context, m *pb.ListFiles) (*pb.FileList, error) {
	_, _, ident, _ := a.env.lookup(m.GetSession().GetSessionId())
	if ident == nil || ident.Cwd == "" {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no such session")
	}
	return &pb.FileList{Paths: matchFiles(dirFiles.get(ctx, ident.Cwd, time.Now()), m.GetQuery())}, nil
}

func (c *fileListCache) get(ctx context.Context, dir string, now time.Time) []string {
	c.mu.Lock()
	l, ok := c.lists[dir]
	c.mu.Unlock()
	if ok && now.Sub(l.at) < fileListFresh {
		return l.paths
	}
	paths := listFiles(ctx, dir)
	c.mu.Lock()
	c.lists[dir] = cachedFiles{at: now, paths: paths}
	c.mu.Unlock()
	return paths
}

// listFiles lists a directory's files, relative and with forward slashes:
// what git tracks or would (ignored files left out), else a walk that
// skips hidden directories and dependencies.
func listFiles(ctx context.Context, dir string) []string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "-c", "core.quotepath=off",
		"ls-files", "--cached", "--others", "--exclude-standard")
	sysproc.HideWindow(cmd)
	if out, err := cmd.Output(); err == nil {
		paths := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(paths) > maxListedFiles {
			paths = paths[:maxListedFiles]
		}
		if len(paths) == 1 && paths[0] == "" {
			return nil
		}
		return paths
	}
	var paths []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil || len(paths) >= maxListedFiles {
			return filepath.SkipDir
		}
		name := d.Name()
		if d.IsDir() {
			if p != dir && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "build" || name == "dist") {
				return filepath.SkipDir
			}
			return nil
		}
		if rel, err := filepath.Rel(dir, p); err == nil {
			paths = append(paths, filepath.ToSlash(rel))
		}
		return nil
	})
	return paths
}

// matchFiles ranks the paths that have every character of the query in
// order: the name starting with it first, then the name having it, then
// the path having it, then the rest; shorter paths first within each.
func matchFiles(paths []string, query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	type hit struct {
		path string
		rank int
	}
	var hits []hit
	for _, p := range paths {
		lp := strings.ToLower(p)
		name := lp[strings.LastIndex(lp, "/")+1:]
		rank := -1
		switch {
		case q == "":
			rank = 3
		case strings.HasPrefix(name, q):
			rank = 0
		case strings.Contains(name, q):
			rank = 1
		case strings.Contains(lp, q):
			rank = 2
		case subsequence(lp, q):
			rank = 3
		}
		if rank >= 0 {
			hits = append(hits, hit{p, rank})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return len(a.path) - len(b.path)
	})
	out := make([]string, 0, min(len(hits), maxFileMatches))
	for _, h := range hits[:min(len(hits), maxFileMatches)] {
		out = append(out, h.path)
	}
	return out
}

func subsequence(s, q string) bool {
	for _, r := range q {
		i := strings.IndexRune(s, r)
		if i < 0 {
			return false
		}
		s = s[i+len(string(r)):]
	}
	return true
}
