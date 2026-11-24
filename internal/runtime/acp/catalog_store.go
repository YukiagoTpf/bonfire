package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type sessionCatalog struct {
	Models        []runtime.Model   `json:"models,omitempty"`
	Commands      []runtime.Command `json:"commands,omitempty"`
	ConfigOptions []configOption    `json:"config_options,omitempty"`
}

func catalogFilePath(stateDir, holderID string) string {
	if stateDir == "" || holderID == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(holderID))
	for _, r := range holderID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	name := b.String()
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return filepath.Join(stateDir, "acp-sessions", name+".json")
}

// saveSessionCatalog atomically writes per-session model/command/config catalogs
// under Host.StateDir() (write temp file + rename) so Attach can restore Runner.Models(),
// Runner.Commands(), and full ConfigOptions without bloating AdapterState.
func saveSessionCatalog(stateDir, holderID string, cat sessionCatalog) {
	dst := catalogFilePath(stateDir, holderID)
	if dst == "" {
		return
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	data, err := json.Marshal(cat)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".cat-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
	}
}

func loadSessionCatalog(stateDir, holderID string) (sessionCatalog, bool) {
	dst := catalogFilePath(stateDir, holderID)
	if dst == "" {
		return sessionCatalog{}, false
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		return sessionCatalog{}, false
	}
	var cat sessionCatalog
	if err := json.Unmarshal(data, &cat); err != nil {
		return sessionCatalog{}, false
	}
	return cat, true
}

func removeSessionCatalog(stateDir, holderID string) {
	dst := catalogFilePath(stateDir, holderID)
	if dst == "" {
		return
	}
	_ = os.Remove(dst)
}
