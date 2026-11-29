package pluginstore

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

const maxPackageBytes = 1 << 30
const maxFiles = 100_000

type Source struct {
	Name    string   `toml:"name"`
	Kind    string   `toml:"kind"`
	URL     string   `toml:"url,omitempty"`
	Path    string   `toml:"path,omitempty"`
	Ref     string   `toml:"ref,omitempty"`
	Trust   string   `toml:"trust,omitempty"`
	Commits []string `toml:"commits,omitempty"`
}

var commitID = regexp.MustCompile("^(?:[0-9a-f]{40}|[0-9a-f]{64})$")
var scpURL = regexp.MustCompile("^(?:[A-Za-z0-9_][A-Za-z0-9_.-]*@)?[A-Za-z0-9][A-Za-z0-9.-]*:[^:[:space:]].*$")

func (s Source) Validated() (Source, error) {
	if !ValidID(s.Name) {
		return s, errors.New("invalid source name")
	}
	if s.Trust == "" {
		s.Trust = "ask"
	}
	if (s.Trust != "ask" && s.Trust != "pinned") || (s.Trust == "ask" && len(s.Commits) != 0) {
		return s, errors.New("invalid source trust or commit list")
	}
	switch s.Kind {
	case "dir":
		if !filepath.IsAbs(s.Path) || s.URL != "" || s.Ref != "" || s.Trust != "ask" {
			return s, errors.New("directory sources require an absolute path and ask trust")
		}
	case "git":
		if s.Path != "" || !validGitURL(s.URL) {
			return s, errors.New("invalid Git source URL or path")
		}
		if s.Ref == "" {
			s.Ref = "main"
		}
		if !validRef(s.Ref) {
			return s, errors.New("invalid Git source ref")
		}
		if s.Trust == "pinned" && len(s.Commits) == 0 {
			return s, errors.New("pinned sources require full commit IDs")
		}
		for _, commit := range s.Commits {
			if !commitID.MatchString(commit) {
				return s, errors.New("invalid pinned commit ID")
			}
		}
	default:
		return s, errors.New("source kind must be git or dir")
	}
	return s, nil
}

func validGitURL(s string) bool {
	if strings.ContainsAny(s, "\r\n\x00") {
		return false
	}
	if filepath.IsAbs(s) {
		return true
	}
	if !strings.Contains(s, "://") {
		return scpURL.MatchString(s)
	}
	u, err := url.Parse(s)
	if err != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	switch u.Scheme {
	case "https", "http":
		return u.Host != "" && u.User == nil
	case "ssh":
		if u.User != nil {
			if _, ok := u.User.Password(); ok {
				return false
			}
		}
		return u.Host != ""
	case "file":
		return u.User == nil && strings.HasPrefix(u.Path, "/")
	}
	return false
}

func validRef(ref string) bool {
	if ref == "@" || strings.Contains(ref, "..") || strings.Contains(ref, "@{") ||
		strings.ContainsAny(ref, " ~^:?*[\\") || len(ref) > 255 {
		return false
	}
	for component := range strings.SplitSeq(ref, "/") {
		if component == "" || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".") ||
			strings.HasSuffix(component, ".lock") || strings.HasPrefix(component, "-") ||
			strings.ContainsFunc(component, func(r rune) bool { return r < 32 || r == 127 }) {
			return false
		}
	}
	return true
}

type Candidate struct {
	Source      string
	Commit      string
	Manifest    *Manifest
	Description string
	dir         string
}

type indexEntry struct {
	Path        string
	Description string
}

func (s *Store) scan(ctx context.Context, source Source, visit func(Candidate) error) error {
	source, err := source.Validated()
	if err != nil {
		return err
	}
	if s.hubConfig != "" && source.Kind == "dir" {
		dir, dirErr := filepath.EvalSymlinks(source.Path)
		home, homeErr := filepath.EvalSymlinks(s.Home)
		if dirErr != nil || homeErr != nil || containsPath(dir, home) || containsPath(home, dir) {
			return errors.New("a hub directory source must be outside the hub data directory")
		}
		source.Path = dir
	}
	root, commit, clean, err := s.snapshot(ctx, source)
	if err != nil {
		return fmt.Errorf("source %s: %w", source.Name, err)
	}
	defer clean()
	entries, err := sourceEntries(root)
	if err != nil {
		return fmt.Errorf("source %s: %w", source.Name, err)
	}
	seen := make(map[string]bool)
	var candidates []Candidate
	for _, entry := range entries {
		if !localPath(entry.Path) || strings.Contains(entry.Path, "/") {
			return fmt.Errorf("source %s: invalid plugin directory %q", source.Name, entry.Path)
		}
		dir := filepath.Join(root, entry.Path)
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return fmt.Errorf("source %s: invalid plugin directory %q", source.Name, entry.Path)
		}
		m, _, err := loadManifest(dir)
		if err != nil {
			return fmt.Errorf("source %s, directory %s: %w", source.Name, entry.Path, err)
		}
		if seen[m.ID] {
			return fmt.Errorf("source %s has duplicate plugin %s", source.Name, m.ID)
		}
		seen[m.ID] = true
		candidates = append(candidates, Candidate{source.Name, commit, m, entry.Description, dir})
	}
	for _, c := range candidates {
		if err := visit(c); err != nil {
			return err
		}
	}
	return nil
}

func containsPath(root, name string) bool {
	rel, err := filepath.Rel(root, name)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func sourceEntries(root string) ([]indexEntry, error) {
	b, err := readRegular(filepath.Join(root, IndexFile), maxManifest)
	if err == nil {
		var index struct{ Plugins []indexEntry }
		if err := decodeStrict(b, &index); err != nil {
			return nil, err
		}
		return index.Plugins, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	list, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	entries := make([]indexEntry, 0)
	for _, item := range list {
		if !item.IsDir() || strings.HasPrefix(item.Name(), ".") {
			continue
		}
		_, err := os.Lstat(filepath.Join(root, item.Name(), ManifestFile))
		switch {
		case err == nil:
			entries = append(entries, indexEntry{Path: item.Name()})
		case !errors.Is(err, fs.ErrNotExist):
			return nil, err
		}
	}
	return entries, nil
}

func (s *Store) snapshot(ctx context.Context, source Source) (root, commit string, cleanup func(), err error) {
	if source.Kind == "dir" {
		return source.Path, "", func() {}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cacheRoot := filepath.Join(s.Home, "plugin-sources")
	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		return "", "", nil, err
	}
	cache := filepath.Join(cacheRoot, source.Name)
	if st, err := os.Lstat(cache); errors.Is(err, fs.ErrNotExist) {
		tmp, err := os.MkdirTemp(cacheRoot, ".clone-")
		if err != nil {
			return "", "", nil, err
		}
		defer os.RemoveAll(tmp)
		if err := gitCommand(ctx, "", "clone", "--bare", "--", source.URL, tmp).Run(); err != nil {
			return "", "", nil, errors.New("could not clone Git source")
		}
		if err := os.Rename(tmp, cache); err != nil {
			return "", "", nil, err
		}
	} else if err != nil {
		return "", "", nil, err
	} else if !st.IsDir() {
		return "", "", nil, errors.New("invalid Git source cache directory")
	}
	// Use the configured URL every time, including when a source name is
	// removed and later reused for a different repository.
	if err := gitCommand(ctx, cache, "fetch", "--no-tags", "--no-recurse-submodules", "--", source.URL, source.Ref).Run(); err != nil {
		return "", "", nil, errors.New("could not fetch Git source")
	}
	b, err := gitCommand(ctx, cache, "rev-parse", "--verify", "FETCH_HEAD^{commit}").Output()
	commit = strings.TrimSpace(string(b))
	if err != nil || !commitID.MatchString(commit) {
		return "", "", nil, errors.New("could not resolve Git source commit")
	}
	if source.Trust == "pinned" && !slices.Contains(source.Commits, commit) {
		return "", "", nil, errors.New("Git source commit is not pinned")
	}
	root, err = os.MkdirTemp(cacheRoot, ".snapshot-")
	if err != nil {
		return "", "", nil, err
	}
	remove := func() { _ = os.RemoveAll(root) }
	if err := extractGit(ctx, cache, commit, root); err != nil {
		remove()
		return "", "", nil, err
	}
	return root, commit, remove, nil
}

func (s Source) fingerprint() string {
	return hashManifest([]byte(strings.Join([]string{s.Kind, s.URL, filepath.Clean(s.Path), s.Ref}, "\x00")))
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	prefix := []string{"--no-pager", "-c", "core.fsmonitor=false", "-c", "protocol.ext.allow=never",
		"-c", "maintenance.auto=false", "-c", "gc.auto=0"}
	cmd := exec.CommandContext(ctx, "git", append(prefix, args...)...)
	cmd.Dir = dir
	cmd.Env = slices.DeleteFunc(os.Environ(), func(value string) bool {
		key, _, _ := strings.Cut(value, "=")
		switch strings.ToUpper(key) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
			"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS":
			return true
		}
		return false
	})
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat")
	sysproc.HideWindow(cmd)
	return cmd
}

func extractGit(ctx context.Context, cache, commit, root string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := gitCommand(ctx, cache, "archive", "--format=tar", commit)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return errors.New("could not open Git snapshot")
	}
	stop := context.AfterFunc(ctx, func() { _ = out.Close() })
	defer stop()
	err = extractArchive(out, root)
	if err != nil {
		cancel()
	}
	if wait := cmd.Wait(); err == nil && wait != nil {
		err = errors.New("could not read Git snapshot")
	}
	return err
}

func extractArchive(in io.Reader, root string) error {
	tr := tar.NewReader(in)
	var total int64
	for count := 0; count < maxFiles; count++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue // git archive embeds the commit ID in global PAX metadata
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !localPath(name) || slices.Contains(strings.Split(name, "/"), ".git") {
			return errors.New("unsafe path in Git snapshot")
		}
		dest := filepath.Join(root, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if h.Size < 0 || h.Size > maxPackageBytes-total {
				return errors.New("Git snapshot exceeds the size limit")
			}
			total += h.Size
			if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(path.Dir(name))), 0o700); err != nil {
				return err
			}
			if err := copyFile(dest, tr, fs.FileMode(h.Mode)); err != nil {
				return err
			}
		default:
			return errors.New("Git snapshot contains a symlink or special file")
		}
	}
	return errors.New("Git snapshot has too many entries")
}

func readRegular(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBounded(f, limit)
}

func copyFile(path string, in io.Reader, mode fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600|mode&0o100)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, in)
	return errors.Join(err, f.Close())
}
