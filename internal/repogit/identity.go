// Package repogit reads local Git repositories for the daemon's ledger.
package repogit

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

type Repo struct {
	Root, Remote string
}

func (r Repo) Key(machine string) string {
	if r.Remote != "" {
		return r.Remote
	}
	if r.Root != "" && machine != "" {
		return "local:" + machine + ":" + r.Root
	}
	return ""
}

// PickRemote takes origin first or, without it, the first remote by name.
func PickRemote(lines string) string {
	urls := map[string]string{}
	for line := range strings.Lines(lines) {
		key, addr, ok := strings.Cut(strings.TrimSpace(line), " ")
		name, isURL := strings.CutSuffix(strings.TrimPrefix(key, "remote."), ".url")
		if ok && isURL && name != "" {
			if _, seen := urls[name]; !seen {
				urls[name] = strings.TrimSpace(addr)
			}
		}
	}
	if addr, ok := urls["origin"]; ok {
		return addr
	}
	if len(urls) == 0 {
		return ""
	}
	return urls[slices.Min(slices.Collect(maps.Keys(urls)))]
}

// RemoteKey makes a scheme-independent repository identifier without credentials.
func RemoteKey(addr string) string {
	addr = strings.TrimSpace(addr)
	var hostname, port, repoPath string
	if strings.Contains(addr, "://") {
		u, err := url.Parse(addr)
		if err != nil || !slices.Contains([]string{"http", "https", "ssh", "git", "ssh+git", "git+ssh"}, strings.ToLower(u.Scheme)) {
			return ""
		}
		hostname, port, repoPath = u.Hostname(), u.Port(), u.EscapedPath()
	} else {
		host, path, ok := strings.Cut(addr, ":")
		if !ok || strings.ContainsAny(host, `/\`) {
			return ""
		}
		if i := strings.LastIndexByte(host, '@'); i >= 0 {
			host = host[i+1:]
		}
		if len(host) <= 1 {
			return "" // drive letter or no host
		}
		hostname, repoPath = host, path
	}
	if hostname == "" || strings.ContainsAny(hostname, "/\\@ \r\n\t") || strings.ContainsAny(repoPath, "\\?#\x00\n\r\t ") {
		return ""
	}
	repoPath = strings.TrimSuffix(strings.Trim(repoPath, "/"), ".git")
	for _, part := range strings.Split(repoPath, "/") {
		if part == "" || part == "." || part == ".." {
			return ""
		}
	}
	host := strings.ToLower(hostname)
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + "/" + repoPath
}

type cachedRepo struct {
	repo  Repo
	until time.Time
}

// Cache shares directory lookups between reports and runtime prompt assembly.
type Cache struct {
	mu   sync.Mutex
	dirs map[string]cachedRepo
}

// Lookup returns known=false if the context ended before Git could answer.
func (c *Cache) Lookup(ctx context.Context, dir string) (Repo, bool) {
	if dir == "" || !filepath.IsAbs(dir) {
		return Repo{}, true
	}
	dir = filepath.Clean(dir)
	now := time.Now()
	c.mu.Lock()
	known, ok := c.dirs[dir]
	c.mu.Unlock()
	if ok && now.Before(known.until) {
		return known.repo, true
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var repo Repo
	root, err := Run(ctx, dir, "rev-parse", "--show-toplevel")
	if err == nil {
		root = filepath.Clean(filepath.FromSlash(strings.TrimSuffix(strings.TrimSuffix(root, "\n"), "\r")))
		if filepath.IsAbs(root) && len(root) <= 4096 && utf8.ValidString(root) && !strings.ContainsAny(root, "\n\r\x00") {
			remotes, _ := Run(ctx, root, "config", "--get-regexp", `^remote\..*\.url$`)
			repo = Repo{Root: root, Remote: RemoteKey(PickRemote(remotes))}
			if len(repo.Remote) > 1024 {
				repo.Remote = ""
			}
		}
	}
	if ctx.Err() != nil {
		return Repo{}, false
	}
	ttl := 10 * time.Minute
	if repo.Root == "" {
		ttl = time.Minute
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dirs == nil || len(c.dirs) >= 512 {
		c.dirs = make(map[string]cachedRepo)
	}
	c.dirs[dir] = cachedRepo{repo, now.Add(ttl)}
	return repo, true
}

type gitOutput struct{ buffer bytes.Buffer }

func (b *gitOutput) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > 1<<20 {
		return 0, errors.New("git output exceeds limit")
	}
	return b.buffer.Write(p)
}

// Run executes local, read-only Git commands with a bounded output buffer.
func Run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-c", "core.fsmonitor=false", "-C", dir}, args...)...)
	sysproc.HideWindow(cmd)
	var out gitOutput
	cmd.Stdout = &out
	err := cmd.Run()
	return out.buffer.String(), err
}
