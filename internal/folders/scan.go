package folders

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/repogit"
)

const (
	scanDirs  = 4000
	scanDepth = 3
	scanTime  = 1500 * time.Millisecond
	scanTTL   = 2 * time.Minute
)

type checkoutScan struct {
	ready   context.Context
	expires time.Time
	// Protected by Browser.scanMu; a slow filesystem can outlive the deadline.
	finished bool
	roots    []string
}

// Concurrent searches share one walk. Return the roots found by the deadline
// even if a filesystem operation stalls, without starting more walkers.
func (b *Browser) scan(ctx context.Context, home string, scope scope) []string {
	b.scanMu.Lock()
	job := b.lastScan
	if job == nil || job.finished && time.Now().After(job.expires) {
		deadline, cancel := context.WithTimeout(context.WithoutCancel(ctx), scanTime)
		job = &checkoutScan{ready: deadline, expires: time.Now().Add(scanTTL)}
		b.lastScan = job
		go func() {
			scanCheckouts(deadline, home, scope, scanDirs, func(dir string) {
				b.scanMu.Lock()
				job.roots = append(job.roots, dir)
				b.scanMu.Unlock()
			})
			b.scanMu.Lock()
			job.finished = true
			b.scanMu.Unlock()
			cancel()
		}()
	}
	b.scanMu.Unlock()
	select {
	case <-job.ready.Done():
	case <-ctx.Done():
	}
	b.scanMu.Lock()
	roots := slices.Clone(job.roots)
	b.scanMu.Unlock()
	slices.Sort(roots)
	return roots
}

// Visit common source directories first, with a fresh depth allowance at
// each one. Discover them top-down so a checkout always stops the walk,
// even when a common directory is itself inside it.
func scanCheckouts(ctx context.Context, home string, scope scope, remaining int, found func(string)) {
	if !filepath.IsAbs(home) {
		return
	}
	common := []string{"code", "src", "projects", "Projects", "dev", "Developer", "work", "repos", "git", "workspace", "Documents", "Documents/GitHub"}
	if runtime.GOOS == "windows" {
		common = append(common, "source/repos")
	}
	// Match preferred names using the platform's completion rules, but
	// always return and descend through the actual spelling from ReadDir.
	nameKey := func(path string) string {
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			return strings.ToLower(path)
		}
		return path
	}
	roots, parents := map[string]bool{}, map[string]bool{}
	for _, name := range common {
		path := nameKey(filepath.Join(home, filepath.FromSlash(name)))
		roots[path], parents[filepath.Dir(path)] = true, true
	}
	var walk func(string, int)
	walk = func(dir string, depth int) {
		if remaining <= 0 || ctx.Err() != nil {
			return
		}
		remaining--
		allowed := scope.check(dir) == nil
		if !allowed && !slices.ContainsFunc(scope, func(r root) bool { return contains(dir, r.path) }) {
			return
		}
		if ctx.Err() != nil {
			return
		}
		if repogit.IsCheckout(dir) {
			if allowed && ctx.Err() == nil {
				found(dir)
			}
			return
		}
		if depth == scanDepth || ctx.Err() != nil {
			return
		}
		f, err := os.Open(dir)
		if err != nil {
			return
		}
		defer f.Close()
		prioritize := parents[nameKey(dir)]
		var others []string
		for remaining > 0 && ctx.Err() == nil {
			entries, err := f.ReadDir(64)
			for _, e := range entries {
				name := e.Name()
				if !e.IsDir() || scanSkip(name) {
					continue
				}
				child := filepath.Join(dir, name)
				key := nameKey(child)
				switch {
				case roots[key]:
					walk(child, 0)
				case prioritize && !parents[key]:
					if len(others) < remaining {
						others = append(others, child)
					}
				default:
					walk(child, depth+1)
				}
				if remaining <= 0 || ctx.Err() != nil {
					return
				}
			}
			if err != nil {
				break
			}
		}
		for _, child := range others {
			if remaining <= 0 || ctx.Err() != nil {
				return
			}
			walk(child, depth+1)
		}
	}
	walk(filepath.Clean(home), 0)
}

func scanSkip(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "node_modules", "vendor", "library", "appdata", "cache", "caches", "__pycache__":
		return true
	}
	return false
}
