package runtimeenv

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

const (
	sessionStateVersion = 1
	// maxBufferedItems bounds the per-session item log retained on disk for
	// hub reconnect catch-up.
	maxBufferedItems = 2000
)

// bufferedItem stores one emitted proto Item alongside its cursor so a
// reconnecting hub can catch up cleanly without resync gaps.
type bufferedItem struct {
	Cursor uint64          `json:"cursor"`
	Item   json.RawMessage `json:"item"`
}

// recordedTurn stores one observed TurnStartedEvent so RuntimeEnv can resolve
// TurnID/Anchor to Prompt + Skip for Rewind/Fork across restarts and wakeups.
type recordedTurn struct {
	TurnID string `json:"turn_id,omitempty"`
	Anchor string `json:"anchor,omitempty"`
	Prompt string `json:"prompt,omitempty"`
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
	Sleeping            bool                             `json:"sleeping,omitempty"`
	Closed              bool                             `json:"closed,omitempty"`
	Faulted             bool                             `json:"faulted,omitempty"`
	FaultErr            string                           `json:"fault_err,omitempty"`
	PendingPrompt       string                           `json:"pending_system_prompt,omitempty"`
	SessionToken        string                           `json:"session_token,omitempty"`
	ItemCursor          uint64                           `json:"item_cursor,omitempty"`
	HubCursor           uint64                           `json:"hub_cursor,omitempty"`
	CreatedAt           time.Time                        `json:"created_at"`
	UpdatedAt           time.Time                        `json:"updated_at"`
	LastActivityAt      time.Time                        `json:"last_activity_at"`
	BufferedItems       []bufferedItem                   `json:"buffered_items,omitempty"`
	PendingInteractions []runtime.InteractionOpenedEvent `json:"pending_interactions,omitempty"`
	Turns               []recordedTurn                   `json:"turns,omitempty"`
	Role                int32                            `json:"role,omitempty"`
	ParentSessionID     string                           `json:"parent_session_id,omitempty"`
}

func sessionsDir(stateDir string) string {
	return filepath.Join(stateDir, "sessions")
}

func sessionRecordPath(stateDir, sessionKey string) string {
	return filepath.Join(sessionsDir(stateDir), safeFileKey(sessionKey)+".json")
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

// saveSessionRecord atomically writes rec to disk with fsync + rename (0600).
func saveSessionRecord(stateDir string, rec *SessionRecord) error {
	if stateDir == "" || rec == nil || rec.SessionKey == "" {
		return nil
	}
	dir := sessionsDir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	rec.Version = sessionStateVersion
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	dst := sessionRecordPath(stateDir, rec.SessionKey)
	f, err := os.CreateTemp(dir, safeFileKey(rec.SessionKey)+".*.tmp")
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

// removeSessionRecord deletes a closed session's persisted record from disk.
func removeSessionRecord(stateDir, sessionKey string) error {
	if stateDir == "" || sessionKey == "" {
		return nil
	}
	err := os.Remove(sessionRecordPath(stateDir, sessionKey))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// loadSessionRecords loads all persisted SessionRecord files under stateDir.
func loadSessionRecords(stateDir string) ([]*SessionRecord, error) {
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
