package acp

import (
	"path/filepath"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type editPaths struct {
	cwd     string
	realCwd string
}

func newEditPaths(kind runtime.Kind, cwd string) editPaths {
	if kind != runtime.KindGrok || !filepath.IsAbs(cwd) {
		return editPaths{}
	}
	realCwd, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return editPaths{}
	}
	return editPaths{cwd: cwd, realCwd: realCwd}
}

func (p editPaths) resolve(path string) string {
	if p.realCwd == "" || path == "" {
		return path
	}
	if !filepath.IsAbs(path) {
		if filepath.IsLocal(path) {
			return filepath.Join(p.realCwd, path)
		}
		return path
	}
	if rel, err := filepath.Rel(p.cwd, path); err == nil && filepath.IsLocal(rel) {
		return filepath.Join(p.realCwd, rel)
	}
	if rel, err := filepath.Rel(p.realCwd, path); err == nil && filepath.IsLocal(rel) {
		return filepath.Join(p.realCwd, rel)
	}

	// An absolute edit can use a different alias even when the session started
	// with the real cwd. Resolve the parent so the edited file need not exist.
	dir, file := filepath.Split(path)
	if parent, err := filepath.EvalSymlinks(dir); err == nil {
		if rel, err := filepath.Rel(p.realCwd, parent); err == nil && filepath.IsLocal(rel) {
			return filepath.Join(parent, file)
		}
	}
	return path
}
