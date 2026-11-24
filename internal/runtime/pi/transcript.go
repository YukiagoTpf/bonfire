package pi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Pi stores one session per JSONL file under
// <agent dir>/sessions/<cwd encoded>--/<ISO timestamp>_<session id>.jsonl.
// The first line is a header; every following line is an append-only entry.

type sessionHeader struct {
	Type          string `json:"type"`
	Version       int    `json:"version"`
	ID            string `json:"id"`
	Timestamp     string `json:"timestamp"`
	Cwd           string `json:"cwd"`
	ParentSession string `json:"parentSession"`
}

type sessionEntry struct {
	Type             string          `json:"type"`
	ID               string          `json:"id"`
	ParentID         string          `json:"parentId"`
	Timestamp        string          `json:"timestamp"`
	Message          json.RawMessage `json:"message"`
	Name             string          `json:"name"`
	Provider         string          `json:"provider"`
	ModelID          string          `json:"modelId"`
	ThinkingLevel    string          `json:"thinkingLevel"`
	Summary          string          `json:"summary"`
	FirstKeptEntryID string          `json:"firstKeptEntryId"`
	TokensBefore     uint64          `json:"tokensBefore"`
}

func homeDir(host runtime.Host) (string, error) {
	env := host.BaseEnv()
	if h := env["HOME"]; h != "" {
		return h, nil
	}
	if h := env["USERPROFILE"]; h != "" {
		return h, nil
	}
	return "", ErrNoSessionStore
}

// agentDir is Pi's configuration directory (~/.pi/agent unless overridden).
func (a *Adapter) agentDir(host runtime.Host) (string, error) {
	if d := host.BaseEnv()["PI_CODING_AGENT_DIR"]; d != "" {
		return d, nil
	}
	home, err := homeDir(host)
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".pi", "agent"), nil
}

// sessionRoot is the directory holding one subdirectory per working directory.
func (a *Adapter) sessionRoot(host runtime.Host) (string, error) {
	if d := host.BaseEnv()["PI_CODING_AGENT_SESSION_DIR"]; d != "" {
		return d, nil
	}
	dir, err := a.agentDir(host)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sessions"), nil
}

// sessionFiles lists every session file below the session root.
func (a *Adapter) sessionFiles(host runtime.Host) ([]string, error) {
	root, err := a.sessionRoot(host)
	if err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, d.Name()))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			files = append(files, filepath.Join(root, d.Name(), e.Name()))
		}
	}
	return files, nil
}

// readHeader returns the session header of one file.
func readHeader(path string) (sessionHeader, error) {
	f, err := os.Open(path)
	if err != nil {
		return sessionHeader{}, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return sessionHeader{}, err
		}
		return sessionHeader{}, io.ErrUnexpectedEOF
	}
	var h sessionHeader
	if err := json.Unmarshal(sc.Bytes(), &h); err != nil {
		return sessionHeader{}, err
	}
	if h.Type != "session" || h.ID == "" {
		return sessionHeader{}, fmt.Errorf("pi: %s is not a Pi session file", filepath.Base(path))
	}
	return h, nil
}

// resolveSessionPath finds the session file for a native session id. It returns
// "" (and no error) when the id is unknown, in which case the caller lets Pi
// create the session in the requested working directory.
func (a *Adapter) resolveSessionPath(host runtime.Host, nativeID string) (string, error) {
	if nativeID == "" {
		return "", nil
	}
	if looksLikePath(nativeID) {
		if _, err := os.Stat(nativeID); err == nil {
			return nativeID, nil
		}
	}
	files, err := a.sessionFiles(host)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		h, err := readHeader(f)
		if err != nil {
			continue
		}
		if h.ID == nativeID {
			return f, nil
		}
	}
	return "", nil
}

func looksLikePath(s string) bool {
	return strings.ContainsAny(s, `/\`) || strings.HasSuffix(s, ".jsonl")
}

// sessionInfo summarizes one session for import.
type sessionInfo struct {
	Header  sessionHeader
	Path    string
	Title   string
	Model   string
	Updated time.Time
	Entries int
}

// readSessionInfo scans one file for title/model/entry count.
func readSessionInfo(path string, h sessionHeader) (sessionInfo, error) {
	info := sessionInfo{Header: h, Path: path}
	f, err := os.Open(path)
	if err != nil {
		return info, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		info.Updated = st.ModTime()
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		var e sessionEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			continue
		}
		info.Entries++
		switch e.Type {
		case "session_info":
			info.Title = e.Name
		case "model_change":
			if e.Provider != "" && e.ModelID != "" {
				info.Model = e.Provider + "/" + e.ModelID
			}
		}
	}
	if t, err := time.Parse(time.RFC3339, h.Timestamp); err == nil && info.Updated.IsZero() {
		info.Updated = t
	}
	return info, nil
}

// ListSessions lists Pi's own session store, optionally filtered by cwd.
func (a *Adapter) ListSessions(ctx context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	files, err := a.sessionFiles(host)
	if err != nil {
		return nil, err
	}
	var out []runtime.NativeSession
	for _, f := range files {
		h, err := readHeader(f)
		if err != nil {
			continue
		}
		if filter.Cwd != "" && !samePath(h.Cwd, filter.Cwd) {
			continue
		}
		info, err := readSessionInfo(f, h)
		if err != nil {
			continue
		}
		out = append(out, runtime.NativeSession{
			Ref:       runtime.SessionRef{Agent: runtime.KindPi, NativeID: h.ID},
			Title:     info.Title,
			Cwd:       h.Cwd,
			UpdatedAt: info.Updated,
			Model:     info.Model,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

func samePath(a, b string) bool {
	ca, err1 := filepath.Abs(a)
	cb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	return ca == cb
}

// ReadHistory converts a stored session transcript into canonical events. Pi
// creates fork/clone files lazily, so a missing file yields an empty batch.
func (a *Adapter) ReadHistory(ctx context.Context, host runtime.Host, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	path := historyID
	if path == "" || !looksLikePath(path) {
		p, err := a.resolveSessionPath(host, ref.NativeID)
		if err != nil {
			return nil, err
		}
		path = p
	}
	batch := &runtime.HistoryBatch{HistoryID: path}
	if path == "" {
		return batch, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return batch, nil
		}
		return nil, fmt.Errorf("pi: read history: %w", err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 32<<20)
	first := true
	skipping := afterCursor != ""
	seq := uint64(0)
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		var e sessionEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			continue
		}
		if skipping {
			if e.ID == afterCursor {
				skipping = false
			}
			continue
		}
		at := parseTimestamp(e.Timestamp)
		for _, ev := range historyEventsFor(e, at, &seq) {
			batch.Events = append(batch.Events, ev)
		}
		if e.ID != "" {
			batch.Cursor = e.ID
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("pi: read history: %w", err)
	}
	if skipping {
		// The cursor was not found: this transcript was rewritten under us.
		batch.Reset = true
	}
	return batch, nil
}

// historyEventsFor converts one stored entry into canonical events.
func historyEventsFor(e sessionEntry, at time.Time, seq *uint64) []runtime.Event {
	next := func() runtime.EventMeta {
		*seq++
		return runtime.EventMeta{Seq: *seq, At: at, Source: "pi:" + e.ID}
	}
	switch e.Type {
	case "session_info":
		if e.Name == "" {
			return nil
		}
		return []runtime.Event{runtime.SessionMetaEvent{EventMeta: next(), Title: e.Name}}
	case "model_change":
		return []runtime.Event{runtime.SessionMetaEvent{EventMeta: next(), Model: e.Provider + "/" + e.ModelID}}
	case "thinking_level_change":
		return []runtime.Event{runtime.SessionMetaEvent{EventMeta: next(), Effort: e.ThinkingLevel}}
	case "compaction":
		// Pi's stored compaction entry does not record whether the threshold or
		// the user triggered it, so the imported card is not marked manual.
		return []runtime.Event{runtime.NoticeEvent{
			EventMeta:  next(),
			NoticeKind: "compacted",
			Compaction: &runtime.Compaction{TokensBefore: e.TokensBefore},
		}}
	case "message":
		var msg piMessage
		if len(e.Message) == 0 || json.Unmarshal(e.Message, &msg) != nil {
			return nil
		}
		return messageHistoryEvents(e.ID, &msg, next)
	default:
		return nil
	}
}

// messageHistoryEvents converts one persisted message into items and tool events.
func messageHistoryEvents(entryID string, msg *piMessage, next func() runtime.EventMeta) []runtime.Event {
	switch msg.Role {
	case "system":
		// Internal system prompt snapshot: never a conversation item.
		return nil
	case "user":
		return []runtime.Event{runtime.MessageEvent{
			EventMeta: next(),
			ItemID:    entryID,
			Role:      runtime.RoleUser,
			Text:      msg.text(),
		}}
	case "assistant":
		var out []runtime.Event
		if think := msg.thinking(); think != "" {
			out = append(out, runtime.ThinkingEvent{EventMeta: next(), ItemID: entryID + "-think", Text: think})
		}
		if text := msg.text(); text != "" {
			out = append(out, runtime.MessageEvent{
				EventMeta: next(),
				ItemID:    entryID,
				Role:      runtime.RoleAssistant,
				Text:      text,
			})
		}
		for _, blk := range msg.blocks() {
			if blk.Type != "toolCall" {
				continue
			}
			tool := toolStarted(blk.Name, blk.Arguments)
			ev := runtime.ToolStartedEvent{
				EventMeta: next(),
				ToolUseID: blk.ID,
				ToolName:  blk.Name,
				ToolKind:  tool.kind,
				Summary:   tool.summary,
				FilePath:  tool.path,
				InputJSON: toolInputJSON(blk.Arguments),
			}
			out = append(out, ev)
		}
		return out
	case "toolResult":
		return []runtime.Event{runtime.ToolCompletedEvent{
			EventMeta: next(),
			ToolUseID: msg.ToolCallID,
			Output:    msg.text(),
			IsError:   msg.IsError,
		}}
	case "bashExecution":
		id := "bash-" + entryID
		tool := runtime.ToolStartedEvent{
			EventMeta: next(),
			ToolUseID: id,
			ToolName:  "bash",
			ToolKind:  runtime.ToolRun,
			Summary:   msg.Command,
			InputJSON: msg.Command,
		}
		done := runtime.ToolCompletedEvent{
			EventMeta: next(),
			ToolUseID: id,
			Output:    msg.Output,
			ExitCode:  msg.ExitCode,
		}
		return []runtime.Event{tool, done}
	default:
		return nil
	}
}

func parseTimestamp(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	return time.Time{}
}
