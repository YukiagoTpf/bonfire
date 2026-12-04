package folders

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
)

// Keep both the configured spelling and the filesystem location it allows.
type root struct{ path, real string }
type scope []root

func newScope(dirs []string) scope {
	var s scope
	for _, dir := range dirs {
		path := filepath.Clean(dir)
		real, _ := filepath.EvalSymlinks(path)
		s = append(s, root{path, real})
	}
	return s
}

func contains(parent, dir string) bool {
	rel, err := filepath.Rel(parent, dir)
	return err == nil && filepath.IsLocal(rel)
}

// PathAllowed is the lexical part of the local directory policy, also used
// at session launch. Rel accounts for volume roots and Windows case rules.
func PathAllowed(dirs []string, dir string) bool {
	return len(dirs) == 0 || slices.ContainsFunc(dirs, func(root string) bool { return contains(root, dir) })
}

func (s scope) check(dir string) error {
	if len(s) == 0 {
		return nil
	}
	if slices.ContainsFunc(s, func(r root) bool { return contains(r.path, dir) }) {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return folderError(err)
		}
		if slices.ContainsFunc(s, func(r root) bool { return r.real != "" && contains(r.real, real) }) {
			return nil
		}
	}
	return protocol.Errorf(protocol.CodeForbidden, "folder is outside the allowed directories")
}

func (s scope) directory(dir string) bool {
	if s.check(dir) != nil {
		return false
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

func (s scope) open(dir string) (*os.File, error) {
	if err := s.check(dir); err != nil {
		return nil, err
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return nil, folderError(err)
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, folderError(err)
	}
	return f, nil
}
