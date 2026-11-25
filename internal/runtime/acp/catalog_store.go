package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

const (
	staleStoreMaxAge = 90 * 24 * time.Hour
	// staleTmpMaxAge is how old a leftover ".acp-*.tmp" file must be before pruning
	// removes it, so a write in flight in another runner is never deleted mid-rename.
	staleTmpMaxAge = 10 * time.Minute
	catalogDirName = "acp-sessions"
	// legacyTurnSeqDirName held per-session turn numbering records written by
	// builds before runtime contract v4 (TurnIDs are random now); pruning removes it.
	legacyTurnSeqDirName = "acp-turnseq"
)

// storeFileMu serializes read-modify-write cycles on adapter store files. It is
// never held together with a runner's emitMu or mu: callers persist after
// releasing their locks.
var storeFileMu sync.Mutex

// storeSync flushes a store file or its directory to stable storage. On macOS
// os.File.Sync is F_FULLFSYNC and costs milliseconds per write; the package
// tests swap in a no-op (durability has its own test).
var storeSync atomic.Pointer[func(*os.File) error]

func init() {
	syncFile := func(f *os.File) error { return f.Sync() }
	storeSync.Store(&syncFile)
}

type sessionCatalog struct {
	Models        []runtime.Model   `json:"models,omitempty"`
	Commands      []runtime.Command `json:"commands,omitempty"`
	ConfigOptions []configOption    `json:"config_options,omitempty"`
}

func safeStoreFileName(id string) string {
	if id == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(id))
	for _, r := range id {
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
	return name
}

func catalogFilePath(stateDir, holderID string) string {
	if stateDir == "" {
		return ""
	}
	name := safeStoreFileName(holderID)
	if name == "" {
		return ""
	}
	return filepath.Join(stateDir, catalogDirName, name+".json")
}

// atomicWriteJSONLocked writes v to dst through a synced temp file and a rename,
// then syncs the directory (best effort; not supported on every platform).
func atomicWriteJSONLocked(dst string, v any) {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".acp-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := (*storeSync.Load())(tmp); err != nil {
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
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = (*storeSync.Load())(d)
		_ = d.Close()
	}
}

// pruneAdapterStore removes abandoned store files: catalogs untouched for 90
// days, leftover temp files from interrupted writes, and the numbering records
// of builds before contract v4. Adapter.Open calls it once per handshake (never
// on the hot path).
func pruneAdapterStore(stateDir string, now time.Time) {
	if stateDir == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
	_ = os.RemoveAll(filepath.Join(stateDir, legacyTurnSeqDirName))
	dir := filepath.Join(stateDir, catalogDirName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		var maxAge time.Duration
		switch {
		case strings.HasPrefix(name, ".acp-") && strings.HasSuffix(name, ".tmp"):
			maxAge = staleTmpMaxAge
		case strings.HasSuffix(name, ".json"):
			maxAge = staleStoreMaxAge
		default:
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(now.Add(-maxAge)) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// saveSessionCatalog atomically writes per-session model/command/config catalogs
// under Host.StateDir() so Attach can restore Runner.Models(), Runner.Commands(),
// and full ConfigOptions without bloating AdapterState.
func saveSessionCatalog(stateDir, holderID string, cat sessionCatalog) {
	dst := catalogFilePath(stateDir, holderID)
	if dst == "" {
		return
	}
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
	atomicWriteJSONLocked(dst, cat)
}

func loadSessionCatalog(stateDir, holderID string) (sessionCatalog, bool) {
	dst := catalogFilePath(stateDir, holderID)
	if dst == "" {
		return sessionCatalog{}, false
	}
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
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
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
	_ = os.Remove(dst)
}
