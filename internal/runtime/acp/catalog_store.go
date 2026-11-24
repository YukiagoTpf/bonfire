package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

const staleStoreMaxAge = 90 * 24 * time.Hour

var storeFileMu sync.Mutex

type sessionCatalog struct {
	Models        []runtime.Model   `json:"models,omitempty"`
	Commands      []runtime.Command `json:"commands,omitempty"`
	ConfigOptions []configOption    `json:"config_options,omitempty"`
}

type sessionTurnSeqRecord struct {
	Seq uint64 `json:"seq"`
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
	return filepath.Join(stateDir, "acp-sessions", name+".json")
}

func turnSeqFilePath(stateDir, nativeSessionID string) string {
	if stateDir == "" {
		return ""
	}
	name := safeStoreFileName(nativeSessionID)
	if name == "" {
		return ""
	}
	return filepath.Join(stateDir, "acp-turnseq", name+".json")
}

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
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
	}
}

func pruneStaleStoreFilesLocked(dir string, now time.Time, maxAge time.Duration) {
	if dir == "" || maxAge <= 0 {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := now.Add(-maxAge)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// saveSessionCatalog atomically writes per-session model/command/config catalogs
// under Host.StateDir() (serialized write temp file + rename) so Attach can restore
// Runner.Models(), Runner.Commands(), and full ConfigOptions without bloating AdapterState.
// Also prunes abandoned catalog files older than 90 days (rev5 #17).
func saveSessionCatalog(stateDir, holderID string, cat sessionCatalog) {
	saveSessionCatalogAt(stateDir, holderID, cat, time.Now())
}

func saveSessionCatalogAt(stateDir, holderID string, cat sessionCatalog, now time.Time) {
	dst := catalogFilePath(stateDir, holderID)
	if dst == "" {
		return
	}
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
	atomicWriteJSONLocked(dst, cat)
	pruneStaleStoreFilesLocked(filepath.Dir(dst), now, staleStoreMaxAge)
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

// saveSessionTurnSeq atomically persists the highest confirmed native user-turn
// sequence for nativeSessionID under Host.StateDir() so resume-only agents and
// pre-checkpoint Attach crashes never reuse or shift TurnIDs (rev5 #1, #7).
func saveSessionTurnSeq(stateDir, nativeSessionID string, seq uint64) {
	saveSessionTurnSeqAt(stateDir, nativeSessionID, seq, time.Now())
}

func saveSessionTurnSeqAt(stateDir, nativeSessionID string, seq uint64, now time.Time) {
	dst := turnSeqFilePath(stateDir, nativeSessionID)
	if dst == "" || seq == 0 {
		return
	}
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
	if data, err := os.ReadFile(dst); err == nil {
		var prev sessionTurnSeqRecord
		if json.Unmarshal(data, &prev) == nil && prev.Seq >= seq {
			return
		}
	}
	atomicWriteJSONLocked(dst, sessionTurnSeqRecord{Seq: seq})
	pruneStaleStoreFilesLocked(filepath.Dir(dst), now, staleStoreMaxAge)
}

func loadSessionTurnSeq(stateDir, nativeSessionID string) (uint64, bool) {
	dst := turnSeqFilePath(stateDir, nativeSessionID)
	if dst == "" {
		return 0, false
	}
	storeFileMu.Lock()
	defer storeFileMu.Unlock()
	data, err := os.ReadFile(dst)
	if err != nil {
		return 0, false
	}
	var rec sessionTurnSeqRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return 0, false
	}
	return rec.Seq, true
}
