package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
	// maxRecordedSteers bounds each ordinal list kept per session record.
	maxRecordedSteers = 512

	catalogDirName = "acp-sessions"
	turnSeqDirName = "acp-turnseq"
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

// sessionTurnRecord is the per-native-session numbering record kept under
// Host.StateDir()/acp-turnseq. Seq is the highest native user-message ordinal
// written to the agent. It also keeps what an agent's session/load replay cannot
// show, so ReadHistory and load-resume number replayed messages like the live
// runner did:
//   - Steers: ordinals of mid-turn steers/interjections (they take a number but
//     open no turn; Agy replays them as plain user messages, so ReadHistory needs
//     this list to merge them into the running turn);
//   - Hidden: ordinals of messages the replay omits entirely (Agy drops
//     attachment-only prompts from session/load), so later messages keep their
//     numbers.
type sessionTurnRecord struct {
	Seq    uint64   `json:"seq"`
	Steers []uint64 `json:"steers,omitempty"`
	Hidden []uint64 `json:"hidden,omitempty"`
}

func addOrdinal(list []uint64, n uint64) ([]uint64, bool) {
	if slices.Contains(list, n) {
		return list, false
	}
	list = append(list, n)
	slices.Sort(list)
	if len(list) > maxRecordedSteers {
		list = list[len(list)-maxRecordedSteers:]
	}
	return list, true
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

func turnSeqFilePath(stateDir, nativeSessionID string) string {
	if stateDir == "" {
		return ""
	}
	name := safeStoreFileName(nativeSessionID)
	if name == "" {
		return ""
	}
	return filepath.Join(stateDir, turnSeqDirName, name+".json")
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

// pruneAdapterStore removes abandoned store files: catalogs and numbering
// records untouched for 90 days, and leftover temp files from interrupted
// writes. Adapter.Open calls it once per handshake (never on the hot path).
func pruneAdapterStore(stateDir string, now time.Time) {
	if stateDir == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
	for _, sub := range []string{catalogDirName, turnSeqDirName} {
		dir := filepath.Join(stateDir, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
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

func readSessionTurnRecordLocked(dst string) (sessionTurnRecord, bool) {
	data, err := os.ReadFile(dst)
	if err != nil {
		return sessionTurnRecord{}, false
	}
	var rec sessionTurnRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return sessionTurnRecord{}, false
	}
	return rec, true
}

// recordSessionTurn merges ordinal seq into the numbering record of
// nativeSessionID: Seq only grows, and steer/hidden add seq to those lists.
// Callers invoke it after releasing the runner's locks; concurrent or reordered
// calls are safe because the merge is a max/union.
func recordSessionTurn(stateDir, nativeSessionID string, seq uint64, steer, hidden bool) {
	dst := turnSeqFilePath(stateDir, nativeSessionID)
	if dst == "" || seq == 0 {
		return
	}
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
	rec, _ := readSessionTurnRecordLocked(dst)
	changed := false
	if seq > rec.Seq {
		rec.Seq = seq
		changed = true
	}
	var added bool
	if steer {
		rec.Steers, added = addOrdinal(rec.Steers, seq)
		changed = changed || added
	}
	if hidden {
		rec.Hidden, added = addOrdinal(rec.Hidden, seq)
		changed = changed || added
	}
	if changed {
		atomicWriteJSONLocked(dst, rec)
	}
}

// saveSessionTurnSeq persists the highest confirmed native user-message ordinal.
func saveSessionTurnSeq(stateDir, nativeSessionID string, seq uint64) {
	recordSessionTurn(stateDir, nativeSessionID, seq, false, false)
}

func loadSessionTurnRecord(stateDir, nativeSessionID string) (sessionTurnRecord, bool) {
	dst := turnSeqFilePath(stateDir, nativeSessionID)
	if dst == "" {
		return sessionTurnRecord{}, false
	}
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
	return readSessionTurnRecordLocked(dst)
}

func loadSessionTurnSeq(stateDir, nativeSessionID string) (uint64, bool) {
	rec, ok := loadSessionTurnRecord(stateDir, nativeSessionID)
	return rec.Seq, ok
}
