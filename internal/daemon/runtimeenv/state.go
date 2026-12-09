package runtimeenv

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

const (
	sessionStateVersion = 1
	// maxBufferedItems bounds the per-session item log retained on disk for
	// hub reconnect catch-up.
	maxBufferedItems = 2000
	// maxStoredTurnPromptBytes caps the prompt prefix stored per turn in
	// <sessionKey>.turns.jsonl; prompts longer than this store the first 4 KiB
	// along with original trimmed length and SHA-256 hash.
	maxStoredTurnPromptBytes = 4 << 10
)

// testOnSaveSessionRecord is an optional test-only hook invoked on every
// durable SessionRecord save (nil in production).
var testOnSaveSessionRecord func(rec *SessionRecord)

// bufferedItem stores one emitted proto Item alongside its cursor so a
// reconnecting hub can catch up cleanly without resync gaps.
type bufferedItem struct {
	Cursor uint64          `json:"cursor"`
	Item   json.RawMessage `json:"item"`
}

// recordedTurn stores one observed TurnStartedEvent in the session's append-only
// turns.jsonl log so RuntimeEnv can resolve TurnID/Anchor to Prompt + Skip for
// Rewind/Fork across restarts without rewriting the turn table on every checkpoint.
type recordedTurn struct {
	TurnID       string `json:"turn_id,omitempty"`
	Anchor       string `json:"anchor,omitempty"`
	Prompt       string `json:"prompt,omitempty"`
	PromptLen    int    `json:"prompt_len,omitempty"`
	PromptSHA256 string `json:"prompt_sha256,omitempty"`
	// ClientMsgID is the client message that started the turn, so a queued
	// message the daemon was sending when it stopped is known to be taken.
	ClientMsgID string `json:"client_msg_id,omitempty"`
}

func makeRecordedTurn(turnID, anchor, prompt string) recordedTurn {
	trimmed := strings.TrimSpace(prompt)
	if len(trimmed) <= maxStoredTurnPromptBytes {
		return recordedTurn{
			TurnID: turnID,
			Anchor: anchor,
			Prompt: trimmed,
		}
	}
	sum := sha256.Sum256([]byte(trimmed))
	return recordedTurn{
		TurnID:       turnID,
		Anchor:       anchor,
		Prompt:       truncatePrefixUTF8(trimmed, maxStoredTurnPromptBytes),
		PromptLen:    len(trimmed),
		PromptSHA256: hex.EncodeToString(sum[:]),
	}
}

func (t recordedTurn) normalized() recordedTurn {
	if t.PromptSHA256 != "" {
		return t
	}
	n := makeRecordedTurn(t.TurnID, t.Anchor, t.Prompt)
	n.ClientMsgID = t.ClientMsgID
	return n
}

func (t recordedTurn) isTruncated() bool {
	return t.PromptSHA256 != ""
}

func (t recordedTurn) matchesPrompt(other recordedTurn) bool {
	a := t.normalized()
	b := other.normalized()
	if a.Prompt == "" && a.PromptLen == 0 && a.PromptSHA256 == "" {
		return false
	}
	if a.PromptSHA256 != "" || b.PromptSHA256 != "" {
		return a.PromptSHA256 != "" && a.PromptSHA256 == b.PromptSHA256 &&
			a.PromptLen == b.PromptLen && a.Prompt == b.Prompt
	}
	return a.Prompt == b.Prompt
}

func truncatePrefixUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

// turnLogEntry is one line of turns.jsonl: "add" appends a turn, "trim"
// keeps the first Keep turns, and "anchor" binds the native anchor a turn
// reported only when it ended (Turn carries TurnID and Anchor).
type turnLogEntry struct {
	Op   string        `json:"op"`
	Turn *recordedTurn `json:"turn,omitempty"`
	Keep int           `json:"keep,omitempty"`
}

// SessionRecord is the durable checkpoint stored per runtime session under
// <stateDir>/sessions/<sessionKey>.json. It is written atomically (write temp,
// fsync, rename, 0600) strictly from CheckpointEvent before Transport.Ack is
// ever invoked (H4).
type SessionRecord struct {
	Version             int                              `json:"version"`
	SessionKey          string                           `json:"session_key"`
	SessionID           string                           `json:"session_id"`
	HistoryID           string                           `json:"history_id,omitempty"`
	State               runtime.RunnerState              `json:"state"`
	Title               string                           `json:"title,omitempty"`
	WorkspaceName       string                           `json:"workspace_name,omitempty"`
	Repo                string                           `json:"repo,omitempty"`
	Worktree            *sessionWorktree                 `json:"worktree,omitempty"`
	Sleeping            bool                             `json:"sleeping,omitempty"`
	Closed              bool                             `json:"closed,omitempty"`
	Faulted             bool                             `json:"faulted,omitempty"`
	FaultErr            string                           `json:"fault_err,omitempty"`
	AttachAttempts      int                              `json:"attach_attempts,omitempty"`
	PendingPrompt       string                           `json:"pending_system_prompt,omitempty"`
	LedgerCursor        string                           `json:"ledger_cursor,omitempty"`
	SessionToken        string                           `json:"session_token,omitempty"`
	ItemCursor          uint64                           `json:"item_cursor,omitempty"`
	HubCursor           uint64                           `json:"hub_cursor,omitempty"`
	CreatedAt           time.Time                        `json:"created_at"`
	UpdatedAt           time.Time                        `json:"updated_at"`
	LastActivityAt      time.Time                        `json:"last_activity_at"`
	BufferedItems       []bufferedItem                   `json:"buffered_items,omitempty"`
	PendingInteractions []runtime.InteractionOpenedEvent `json:"pending_interactions,omitempty"`
	// Turns is retained only for reading legacy SessionRecord files written
	// before per-session turns.jsonl existed; new writes store turns separately.
	Turns           []recordedTurn `json:"turns,omitempty"`
	Role            int32          `json:"role,omitempty"`
	ParentSessionID string         `json:"parent_session_id,omitempty"`
	// NativeCursor is where the agent's own transcript was read up to
	// (Adapter.ReadHistory) when the daemon last stopped writing to it, so a
	// session woken after someone continued it in a terminal catches up from
	// there. NativeCursorStale says the daemon wrote turns after that read.
	NativeHistoryID   string `json:"native_history_id,omitempty"`
	NativeCursor      string `json:"native_cursor,omitempty"`
	NativeCursorStale bool   `json:"native_cursor_stale,omitempty"`
	// SentSteers are the steers the daemon wrote and the agent has not
	// handed back, by ClientMsgID, with when and what they said (bounded,
	// capSentSteersLocked): a steer handed back after a restart, with or
	// without its text, still goes back to the queue.
	SentSteers map[string]sentSteer `json:"steers_sent,omitempty"`
	// SentSteerIDs are those kept without their words (the turn they went
	// into ended; splitSentSteers), by ClientMsgID with when. An earlier
	// build wrote every steer this way.
	SentSteerIDs map[string]time.Time `json:"sent_steers,omitempty"`
}

func sessionsDir(stateDir string) string {
	return filepath.Join(stateDir, "sessions")
}

func sessionRecordPath(stateDir, sessionKey string) string {
	return filepath.Join(sessionsDir(stateDir), safeFileKey(sessionKey)+".json")
}

func sessionTurnsPath(stateDir, sessionKey string) string {
	return filepath.Join(sessionsDir(stateDir), safeFileKey(sessionKey)+".turns.jsonl")
}

func safeFileKey(key string) string {
	var b strings.Builder
	for i := range len(key) {
		c := key[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "session"
	}
	return b.String()
}

func ensurePrivateSessionsDir(stateDir string) (string, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(stateDir, 0o700)
	dir := sessionsDir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	return dir, nil
}

// saveSessionRecord atomically writes rec to disk with fsync + rename (0600).
func saveSessionRecord(stateDir string, rec *SessionRecord) error {
	if stateDir == "" || rec == nil || rec.SessionKey == "" {
		return nil
	}
	if cb := testOnSaveSessionRecord; cb != nil {
		cb(rec)
	}
	rec.Version = sessionStateVersion
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return writeFileAtomic(stateDir, safeFileKey(rec.SessionKey)+".*.tmp", sessionRecordPath(stateDir, rec.SessionKey), data)
}

// writeFileAtomic writes data to dst under the sessions directory: a
// private temporary file (pattern as for os.CreateTemp), fsync, 0600, then
// rename over dst.
func writeFileAtomic(stateDir, pattern, dst string, data []byte) error {
	dir, err := ensurePrivateSessionsDir(stateDir)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// appendSessionTurn appends one observed turn to the session's turns.jsonl file.
// If a prior crash left a torn trailing line without '\n', it prepends '\n' so
// the new entry starts on a clean JSONL line and is not swallowed by the torn line (R4 #7).
func appendSessionTurn(stateDir, sessionKey string, turn recordedTurn) error {
	if stateDir == "" || sessionKey == "" {
		return nil
	}
	if _, err := ensurePrivateSessionsDir(stateDir); err != nil {
		return err
	}
	t := turn.normalized()
	return appendTurnLogEntry(stateDir, sessionKey, turnLogEntry{Op: "add", Turn: &t})
}

// appendSessionTurnAnchor records the native anchor a turn reported when it
// ended (TurnEndedEvent.NativeAnchor). Callers hold the session's turnsMu,
// the lock Rewind rewrites turns.jsonl under.
func appendSessionTurnAnchor(stateDir, sessionKey, turnID, anchor string) error {
	if stateDir == "" || sessionKey == "" || turnID == "" || anchor == "" {
		return nil
	}
	if _, err := ensurePrivateSessionsDir(stateDir); err != nil {
		return err
	}
	return appendTurnLogEntry(stateDir, sessionKey, turnLogEntry{Op: "anchor", Turn: &recordedTurn{TurnID: turnID, Anchor: anchor}})
}

func appendTurnLogEntry(stateDir, sessionKey string, ent turnLogEntry) error {
	line, err := json.Marshal(ent)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	p := sessionTurnsPath(stateDir, sessionKey)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_ = f.Chmod(0o600)
	if info, serr := f.Stat(); serr == nil && info.Size() > 0 {
		var last [1]byte
		if n, rerr := f.ReadAt(last[:], info.Size()-1); rerr == nil && n == 1 && last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	_, werr := f.Write(line)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// migrateLegacyTurns copies legacy embedded SessionRecord.Turns into
// <sessionKey>.turns.jsonl when that file does not yet exist, clearing
// rec.Turns ONLY after migration succeeds (R4 #6). It reports a failed
// write; rec.Turns then stays for the session to keep (R5 #6).
func migrateLegacyTurns(stateDir string, rec *SessionRecord) error {
	if stateDir == "" || rec == nil || rec.SessionKey == "" || len(rec.Turns) == 0 {
		return nil
	}
	_, err := os.Stat(sessionTurnsPath(stateDir, rec.SessionKey))
	if errors.Is(err, fs.ErrNotExist) {
		if werr := rewriteSessionTurns(stateDir, rec.SessionKey, rec.Turns); werr != nil {
			return werr
		}
		rec.Turns = nil
		return nil
	}
	if err != nil {
		return err
	}
	rec.Turns = nil
	return nil
}

// testFailTurnLogWrites makes rewriteSessionTurns fail (tests only).
var testFailTurnLogWrites atomic.Bool

// rewriteSessionTurns atomically replaces the session's turns.jsonl file (used
// on Rewind trim, Fork copy, or FullRewrite reset).
func rewriteSessionTurns(stateDir, sessionKey string, turns []recordedTurn) error {
	if stateDir == "" || sessionKey == "" {
		return nil
	}
	if testFailTurnLogWrites.Load() {
		return errors.New("runtimeenv: turn log writes fail (test)")
	}
	dst := sessionTurnsPath(stateDir, sessionKey)
	if len(turns) == 0 {
		err := os.Remove(dst)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	dir, err := ensurePrivateSessionsDir(stateDir)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, safeFileKey(sessionKey)+".turns.*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	for _, raw := range turns {
		t := raw.normalized()
		line, merr := json.Marshal(turnLogEntry{Op: "add", Turn: &t})
		if merr != nil {
			err = merr
			break
		}
		line = append(line, '\n')
		if _, werr := f.Write(line); werr != nil {
			err = werr
			break
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// loadSessionTurns loads a session's recorded turns from <sessionKey>.turns.jsonl,
// falling back to legacy embedded SessionRecord.Turns if the file does not exist.
func loadSessionTurns(stateDir, sessionKey string, legacy []recordedTurn) []recordedTurn {
	if stateDir != "" && sessionKey != "" {
		f, err := os.Open(sessionTurnsPath(stateDir, sessionKey))
		if err == nil {
			defer f.Close()
			var turns []recordedTurn
			sc := bufio.NewScanner(f)
			// Allow lines well above 4 KiB prompt + JSON framing.
			sc.Buffer(make([]byte, 16<<10), 1<<20)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "" {
					continue
				}
				var ent turnLogEntry
				if err := json.Unmarshal([]byte(line), &ent); err != nil {
					continue
				}
				switch ent.Op {
				case "add":
					if ent.Turn != nil {
						turns = append(turns, ent.Turn.normalized())
					}
				case "trim":
					if ent.Keep >= 0 && ent.Keep <= len(turns) {
						turns = turns[:ent.Keep]
					}
				case "anchor":
					if ent.Turn != nil {
						bindTurnAnchor(turns, ent.Turn.TurnID, ent.Turn.Anchor)
					}
				}
			}
			return turns
		}
	}
	if len(legacy) == 0 {
		return nil
	}
	out := make([]recordedTurn, len(legacy))
	for i, t := range legacy {
		out[i] = t.normalized()
	}
	return out
}

// bindTurnAnchor sets the anchor of the newest turn with turnID that has
// none yet, and reports whether one was set.
func bindTurnAnchor(turns []recordedTurn, turnID, anchor string) bool {
	if turnID == "" || anchor == "" {
		return false
	}
	for i := len(turns) - 1; i >= 0; i-- {
		if turns[i].TurnID != turnID {
			continue
		}
		if turns[i].Anchor != "" {
			return false
		}
		turns[i].Anchor = anchor
		return true
	}
	return false
}

// removeSessionRecord deletes a closed session's persisted record, turn log
// and queue from disk.
func removeSessionRecord(stateDir, sessionKey string) error {
	if stateDir == "" || sessionKey == "" {
		return nil
	}
	removeSessionSidecars(stateDir, sessionKey)
	err := os.Remove(sessionRecordPath(stateDir, sessionKey))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func removeSessionSidecars(stateDir, sessionKey string) {
	if stateDir == "" || sessionKey == "" {
		return
	}
	_ = os.Remove(sessionTurnsPath(stateDir, sessionKey))
	_ = os.Remove(sessionQueuePath(stateDir, sessionKey))
	_ = os.RemoveAll(sessionToolsPath(stateDir, sessionKey))
}

// loadSessionRecords loads all persisted SessionRecord files under stateDir,
// moving turns embedded by older versions into turns.jsonl first so that no
// restore path (attach, import, sleeping, after a reboot) drops them (R5 #6).
func loadSessionRecords(stateDir string, log *slog.Logger) ([]*SessionRecord, error) {
	if stateDir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(sessionsDir(stateDir))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []*SessionRecord
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(sessionsDir(stateDir), entry.Name()))
		if err != nil {
			continue
		}
		var rec SessionRecord
		if err := json.Unmarshal(b, &rec); err != nil {
			continue
		}
		if rec.SessionKey == "" {
			rec.SessionKey = strings.TrimSuffix(entry.Name(), ".json")
		}
		if err := migrateLegacyTurns(stateDir, &rec); err != nil && log != nil {
			log.Warn("cannot move legacy turns into turns.jsonl; keeping them in the session record", "session_key", rec.SessionKey, "err", err)
		}
		out = append(out, &rec)
	}
	return out, nil
}

func encodeBufferedItem(cursor uint64, it *pb.Item) (bufferedItem, error) {
	b, err := protojson.Marshal(it)
	if err != nil {
		return bufferedItem{}, err
	}
	return bufferedItem{Cursor: cursor, Item: b}, nil
}

func decodeBufferedItem(bi bufferedItem) (*pb.Item, error) {
	var it pb.Item
	if err := protojson.Unmarshal(bi.Item, &it); err != nil {
		return nil, err
	}
	return &it, nil
}
