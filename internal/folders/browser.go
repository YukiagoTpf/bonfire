// Package folders serves the add-project folder picker on one environment's filesystem.
package folders

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
)

// Browser keeps checkout lookups and the shallow scan local to this environment.
type Browser struct {
	repos repogit.Cache

	scanMu   sync.Mutex
	lastScan *checkoutScan
}

type Session struct {
	Dir, Agent string
	UsedAt     int64 // Unix milliseconds
	Running    bool
}

// MachineID uses the machine named in DaemonWelcome, including when the
// uplink is a WSL child's connection to its parent.
func MachineID(uplink any) string {
	if u, ok := uplink.(interface{ MachineID() string }); ok {
		return u.MachineID()
	}
	return ""
}

// Browse reads the environment snapshot only for suggestions. Completing a
// typed path needs no session data, repository lookup or home scan.
func (b *Browser) Browse(ctx context.Context, q *pb.BrowseFolders, allowed []string, sources func() ([]Session, []string)) (*pb.FolderList, error) {
	ctx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	home, _ := os.UserHomeDir()
	scope := newScope(allowed)
	limit := int(min(q.GetLimit(), 200))
	if limit == 0 {
		limit = 50
	}
	if q.GetPath() != "" {
		return children(ctx, home, q.Path, scope, limit)
	}
	list := &pb.FolderList{Home: home}
	seen := make(map[string]bool)
	query := strings.ToLower(q.GetQuery())
	add := func(dir, source, agent string, usedAt int64) {
		if list.More || ctx.Err() != nil || !filepath.IsAbs(dir) || !utf8.ValidString(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if source == "running" {
			if !scope.directory(dir) {
				return
			}
			if repo, _ := b.repos.Lookup(ctx, dir); repo.Root != "" {
				dir = repo.Root
			}
		}
		key := pathKey(dir)
		if seen[key] || !strings.Contains(strings.ToLower(dir), query) || !scope.directory(dir) {
			return
		}
		if source == "scan" {
			if repo, _ := b.repos.Lookup(ctx, dir); repo.Root == "" {
				return
			}
		}
		seen[key] = true
		if len(list.Folders) == limit {
			list.More = true
			return
		}
		list.Folders = append(list.Folders, &pb.FolderEntry{Path: dir, Name: filepath.Base(dir), Source: source, Agent: agent, UsedAtMs: usedAt})
	}

	sessions, workspaces := sources()
	slices.SortFunc(sessions, func(a, b Session) int {
		return cmp.Or(cmp.Compare(b.UsedAt, a.UsedAt), strings.Compare(a.Dir, b.Dir), strings.Compare(a.Agent, b.Agent))
	})
	for _, s := range sessions {
		if s.Running {
			add(s.Dir, "running", s.Agent, s.UsedAt)
		}
	}
	slices.Sort(workspaces)
	for _, dir := range workspaces {
		add(dir, "workspace", "", 0)
	}
	for _, s := range sessions {
		add(s.Dir, "recent", "", s.UsedAt)
	}
	if !list.More && ctx.Err() == nil {
		for _, dir := range b.scan(ctx, home, scope) {
			add(dir, "scan", "", 0)
		}
	}
	// Only resolve metadata for the page being returned. Branches can change
	// between two keystrokes, even while the scan and remote remain cached.
	for _, entry := range list.Folders {
		repo, _ := b.repos.Lookup(ctx, entry.Path)
		entry.Git = repo.Root != ""
		entry.Branch = repogit.CurrentBranch(ctx, repo.Root)
		entry.Remote = repo.Remote
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

// Check returns the cleaned selection and the identity of its enclosing checkout.
func (b *Browser) Check(ctx context.Context, path string, allowed []string, machine string) (*pb.FolderCheck, error) {
	home, _ := os.UserHomeDir()
	dir, err := absolute(path, home)
	if err != nil {
		return nil, err
	}
	dir = filepath.Clean(dir)
	f, err := newScope(allowed).open(dir)
	if err != nil {
		return nil, err
	}
	_, err = f.ReadDir(1)
	f.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, folderError(err)
	}
	repo, known := b.repos.Lookup(ctx, dir)
	if !known {
		return nil, protocol.Errorf(protocol.CodeInternal, "checkout lookup timed out")
	}
	return &pb.FolderCheck{Dir: dir, RepoRoot: repo.Root, RepoKey: repo.Key(machine), Branch: repogit.CurrentBranch(ctx, repo.Root)}, nil
}

func children(ctx context.Context, home, path string, scope scope, limit int) (*pb.FolderList, error) {
	expanded, err := absolute(path, home)
	if err != nil {
		return nil, err
	}
	dir, prefix := filepath.Split(expanded)
	if path == "~" {
		dir, prefix = home, ""
	}
	dir = filepath.Clean(dir)
	f, err := scope.open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	list := &pb.FolderList{Home: home, Dir: dir}
	for !list.More {
		entries, err := f.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, folderError(err)
		}
		for _, child := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			name := child.Name()
			if !utf8.ValidString(name) || strings.HasPrefix(name, ".") && !strings.HasPrefix(prefix, ".") ||
				!matchesPrefix(name, prefix, runtime.GOOS) || (!child.IsDir() && child.Type()&os.ModeSymlink == 0) {
				continue
			}
			p := filepath.Join(dir, name)
			if scope.check(p) != nil {
				continue
			}
			if !child.IsDir() {
				if st, err := os.Stat(p); err != nil || !st.IsDir() {
					continue
				}
			}
			if len(list.Folders) == limit {
				list.More = true
				break
			}
			_, gitErr := os.Lstat(filepath.Join(p, ".git"))
			list.Folders = append(list.Folders, &pb.FolderEntry{Path: p, Name: name, Git: gitErr == nil, Source: "child"})
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	slices.SortFunc(list.Folders, func(a, b *pb.FolderEntry) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

func matchesPrefix(name, prefix, goos string) bool {
	if goos == "windows" || goos == "darwin" {
		name, prefix = strings.ToLower(name), strings.ToLower(prefix)
	}
	return strings.HasPrefix(name, prefix)
}

func absolute(path, home string) (string, error) {
	if path == "~" || len(path) >= 2 && path[0] == '~' && os.IsPathSeparator(path[1]) {
		if !filepath.IsAbs(home) {
			return "", protocol.Errorf(protocol.CodeInvalid, "home directory is unavailable")
		}
		path = home + path[1:] // preserve a trailing separator for completion
	}
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return "", protocol.Errorf(protocol.CodeInvalid, "an absolute folder path is required")
	}
	return path, nil
}

func pathKey(dir string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(dir)
	}
	return dir
}

func folderError(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return protocol.Errorf(protocol.CodeNotFound, "folder not found")
	}
	return protocol.Errorf(protocol.CodeInvalid, "not a readable folder")
}
