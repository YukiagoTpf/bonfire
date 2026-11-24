package pi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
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

// ReadHistory converts a stored session transcript into canonical events.
//
// A Pi session file is a tree (every entry carries a parentId): switching back to
// an earlier message leaves the abandoned branch in the file. Reading linearly
// would replay work the user gave up on, so the branch is rebuilt from the last
// entry back to its root and only that chain is emitted. Pi creates fork/clone
// files lazily, so a missing file yields an empty batch.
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
	entries, err := readSessionEntries(path)
	if err != nil {
		if os.IsNotExist(err) {
			return batch, nil
		}
		return nil, fmt.Errorf("pi: read history: %w", err)
	}
	branch := activeBranch(entries)
	if len(branch) == 0 {
		return batch, nil
	}
	if afterCursor != "" {
		idx := -1
		for i, e := range branch {
			if e.ID == afterCursor {
				idx = i
				break
			}
		}
		if idx < 0 {
			// The cursor belongs to a branch that is no longer active.
			batch.Reset = true
			return batch, nil
		}
		branch = branch[idx+1:]
	}
	seq := uint64(0)
	batch.Events = historyEvents(branch, &seq)
	batch.Cursor = lastEntryID(branch)
	return batch, nil
}

// readSessionEntries loads every entry of a session file (header excluded).
func readSessionEntries(path string) ([]sessionEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 32<<20)
	first := true
	var out []sessionEntry
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		var e sessionEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			continue
		}
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// activeBranch walks from the newest entry back to its root and returns the chain
// in append order, dropping abandoned branches.
func activeBranch(entries []sessionEntry) []sessionEntry {
	if len(entries) == 0 {
		return nil
	}
	byID := make(map[string]sessionEntry, len(entries))
	for _, e := range entries {
		if e.ID != "" {
			byID[e.ID] = e
		}
	}
	// Without ids there is nothing to walk; keep the file order.
	if len(byID) == 0 {
		return entries
	}
	leaf := entries[len(entries)-1]
	chain := map[string]bool{}
	for id := leaf.ID; id != ""; {
		if chain[id] {
			break // corrupt cycle
		}
		chain[id] = true
		next, ok := byID[id]
		if !ok {
			break
		}
		id = next.ParentID
	}
	out := make([]sessionEntry, 0, len(chain))
	for _, e := range entries {
		if chain[e.ID] {
			out = append(out, e)
		}
	}
	return out
}

func lastEntryID(entries []sessionEntry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].ID != "" {
			return entries[i].ID
		}
	}
	return ""
}

// historyEvents turns one active branch into canonical events with paired turns.
func historyEvents(branch []sessionEntry, seq *uint64) []runtime.Event {
	next := func(at time.Time, source string) runtime.EventMeta {
		*seq++
		return runtime.EventMeta{Seq: *seq, At: at, Source: source}
	}
	var out []runtime.Event
	var open *turnState
	closeTurn := func(status runtime.TurnStatus, apiErr *runtime.APIError, lastStop string) {
		if open == nil {
			return
		}
		if lastStop == "aborted" {
			status = runtime.TurnInterrupted
		} else if lastStop == "error" {
			status = runtime.TurnFailed
			if apiErr == nil {
				apiErr = classifyAPIError(open.ErrMessage)
			}
		}
		out = append(out, runtime.TurnEndedEvent{
			EventMeta: next(time.Time{}, "pi:history"),
			Status:    status,
			Error:     apiErr,
		})
		open = nil
	}
	lastStop := ""
	for _, e := range branch {
		at := parseTimestamp(e.Timestamp)
		switch e.Type {
		case "session_info":
			if e.Name != "" {
				out = append(out, runtime.SessionMetaEvent{EventMeta: next(at, "pi:"+e.ID), Title: e.Name})
			}
		case "model_change":
			if e.Provider != "" && e.ModelID != "" {
				out = append(out, runtime.SessionMetaEvent{EventMeta: next(at, "pi:"+e.ID), Model: e.Provider + "/" + e.ModelID})
			}
		case "thinking_level_change":
			out = append(out, runtime.SessionMetaEvent{EventMeta: next(at, "pi:"+e.ID), Effort: e.ThinkingLevel})
		case "compaction":
			out = append(out, runtime.NoticeEvent{
				EventMeta:  next(at, "pi:"+e.ID),
				NoticeKind: "compacted",
				Compaction: &runtime.Compaction{TokensBefore: e.TokensBefore},
			})
		case "message":
			var msg piMessage
			if len(e.Message) == 0 || json.Unmarshal(e.Message, &msg) != nil {
				continue
			}
			if msg.Role == "user" {
				closeTurn(runtime.TurnCompleted, nil, lastStop)
				lastStop = ""
				open = &turnState{ID: e.ID, Trigger: runtime.TriggerUser, Prompt: msg.text()}
				out = append(out, runtime.TurnStartedEvent{
					EventMeta:    next(at, "pi:"+e.ID),
					Trigger:      runtime.TriggerUser,
					Prompt:       msg.text(),
					NativeAnchor: e.ID,
				})
			}
			evs, stop := messageHistoryEvents(e.ID, &msg, func() runtime.EventMeta {
				return next(at, "pi:"+e.ID)
			})
			out = append(out, evs...)
			if stop != "" {
				lastStop = stop
				if open != nil {
					open.StopReason = stop
					open.ErrMessage = msg.ErrorMessage
				}
			}
		}
	}
	closeTurn(runtime.TurnCompleted, nil, lastStop)
	return out
}

// messageHistoryEvents converts one persisted message into items and tool events.
// The returned stop reason is non-empty for assistant messages.
func messageHistoryEvents(entryID string, msg *piMessage, next func() runtime.EventMeta) ([]runtime.Event, string) {
	switch msg.Role {
	case "system":
		// Internal system prompt snapshot: never a conversation item.
		return nil, ""
	case "user":
		return []runtime.Event{runtime.MessageEvent{
			EventMeta: next(),
			ItemID:    entryID,
			Role:      runtime.RoleUser,
			Text:      msg.text(),
		}}, ""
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
			out = append(out, runtime.ToolStartedEvent{
				EventMeta: next(),
				ToolUseID: blk.ID,
				ToolName:  blk.Name,
				ToolKind:  tool.kind,
				Summary:   tool.summary,
				FilePath:  tool.path,
				InputJSON: toolInputJSON(blk.Arguments),
			})
		}
		return out, msg.StopReason
	case "toolResult":
		return []runtime.Event{runtime.ToolCompletedEvent{
			EventMeta: next(),
			ToolUseID: msg.ToolCallID,
			Output:    msg.text(),
			IsError:   msg.IsError,
		}}, ""
	case "bashExecution":
		id := "bash-" + entryID
		return []runtime.Event{
			runtime.ToolStartedEvent{
				EventMeta: next(),
				ToolUseID: id,
				ToolName:  "bash",
				ToolKind:  runtime.ToolRun,
				Summary:   msg.Command,
				InputJSON: msg.Command,
			},
			runtime.ToolCompletedEvent{
				EventMeta: next(),
				ToolUseID: id,
				Output:    msg.Output,
				ExitCode:  msg.ExitCode,
			},
		}, ""
	default:
		return nil, ""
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

// turnStart is one turn's opening user message on the active branch.
type turnStart struct {
	EntryID   string
	UserIndex int // index among all user messages on the branch
	Text      string
}

// branchTurns lists the user messages that open a turn, in branch order.
//
// Pi stores no turn boundaries: a steer injection is also a user message, and it
// follows a tool result, while a new turn's prompt follows a *final* assistant
// message (or starts the session). That is what distinguishes them here.
func branchTurns(branch []sessionEntry) []turnStart {
	var out []turnStart
	userIndex := 0
	lastRole := ""
	lastStop := ""
	for _, e := range branch {
		if e.Type != "message" {
			continue
		}
		var msg piMessage
		if len(e.Message) == 0 || json.Unmarshal(e.Message, &msg) != nil {
			continue
		}
		if msg.Role == "system" {
			continue
		}
		if msg.Role == "user" {
			// A prompt follows a finished assistant turn, a tool result (the run may
			// have ended inside the tool) or starts the session. Consecutive user
			// messages are a steer and belong to the running turn.
			startsTurn := lastRole == "" ||
				(lastRole == "assistant" && lastStop != "toolUse") ||
				lastRole == "toolResult" || lastRole == "bashExecution"
			if startsTurn {
				out = append(out, turnStart{EntryID: e.ID, UserIndex: userIndex, Text: msg.text()})
			}
			userIndex++
			lastRole = msg.Role
			lastStop = msg.StopReason
			continue
		}
		lastRole = msg.Role
		lastStop = msg.StopReason
	}
	return out
}

// countUserMessages returns how many user messages the branch holds.
func countUserMessages(branch []sessionEntry) int {
	n := 0
	for _, e := range branch {
		if e.Type != "message" {
			continue
		}
		var msg piMessage
		if len(e.Message) == 0 || json.Unmarshal(e.Message, &msg) != nil {
			continue
		}
		if msg.Role == "user" {
			n++
		}
	}
	return n
}

// writeForkFile writes a new session file holding the active branch up to the cut
// and returns its path and id.
//
// Pi's own `fork`/`clone` would run a whole second Pi against the parent file,
// which can append to it (thinking-level changes, extension hooks, a trailing
// newline fix) and corrupt the parent's leaf. Writing the file here keeps the
// parent byte-identical: a fork is just a new header plus the entries Pi already
// stores, with the same ids and parent chain, as Pi's own clone does.
func writeForkFile(parentFile, cutEntryID string, clone bool) (string, string, error) {
	header, err := readHeader(parentFile)
	if err != nil {
		return "", "", fmt.Errorf("pi: read session header: %w", err)
	}
	raw, err := readSessionLines(parentFile)
	if err != nil {
		return "", "", err
	}
	branch := activeBranchMeta(raw.entries)

	keep := branch
	if !clone && cutEntryID != "" {
		idx := -1
		for i, e := range branch {
			if e.ID == cutEntryID {
				idx = i
				break
			}
		}
		if idx < 0 {
			return "", "", fmt.Errorf("pi: entry %q is not on the active branch: %w", cutEntryID, runtime.ErrNotFound)
		}
		keep = branch[:idx]
	}
	if len(keep) == 0 {
		return "", "", fmt.Errorf("pi: the fork would be empty: %w", runtime.ErrNotFound)
	}

	newID, err := newSessionID()
	if err != nil {
		return "", "", err
	}
	now := time.Now().UTC()
	newHeader := sessionHeader{
		Type:          "session",
		Version:       header.Version,
		ID:            newID,
		Timestamp:     now.Format("2006-01-02T15:04:05.000Z"),
		Cwd:           header.Cwd,
		ParentSession: parentFile,
	}
	if newHeader.Version == 0 {
		newHeader.Version = 3
	}
	headerLine, err := json.Marshal(newHeader)
	if err != nil {
		return "", "", err
	}

	body, err := branchedEntries(keep, raw.byID)
	if err != nil {
		return "", "", err
	}

	// Keep Pi's file naming: "<ISO timestamp>_<session id>.jsonl".
	stamp := strings.NewReplacer(":", "-", ".", "-").Replace(now.Format("2006-01-02T15:04:05.000Z"))
	newPath := filepath.Join(filepath.Dir(parentFile), stamp+"_"+newID+".jsonl")

	var buf bytes.Buffer
	buf.Write(headerLine)
	buf.WriteByte('\n')
	for _, line := range body {
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := writeFileAtomic(newPath, buf.Bytes()); err != nil {
		return "", "", fmt.Errorf("pi: write forked session: %w", err)
	}
	return newPath, newID, nil
}

// branchedEntries rewrites the kept branch the way Pi's createBranchedSession
// does: labels are pulled out of the chain (their ids remembered so
// firstKeptEntryId still resolves), every entry's parentId is re-based on the
// previous kept entry, and labels whose target survived are appended at the end.
func branchedEntries(keep []entryMeta, byID map[string][]byte) ([][]byte, error) {
	var out [][]byte
	labelReplacement := map[string]string{}
	var pendingLabels []string
	inPath := map[string]bool{}
	var labelsToWrite [][]byte
	parentID := ""

	for _, meta := range keep {
		line, ok := byID[meta.ID]
		if !ok {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			return nil, fmt.Errorf("pi: decode entry %q: %w", meta.ID, err)
		}
		if typ, _ := entry["type"].(string); typ == "label" {
			pendingLabels = append(pendingLabels, meta.ID)
			if target, _ := entry["targetId"].(string); target != "" {
				labelsToWrite = append(labelsToWrite, line)
			}
			continue
		}
		for _, labelID := range pendingLabels {
			labelReplacement[labelID] = meta.ID
		}
		pendingLabels = nil

		nativeParent, _ := entry["parentId"].(string)
		_ = nativeParent
		entry["parentId"] = nil
		if parentID != "" {
			entry["parentId"] = parentID
		}
		if kept, ok := entry["firstKeptEntryId"].(string); ok && kept != meta.ID {
			if replacement, ok := labelReplacement[kept]; ok {
				entry["firstKeptEntryId"] = replacement
			}
		}
		rebuilt, err := json.Marshal(entry)
		if err != nil {
			return nil, err
		}
		out = append(out, rebuilt)
		inPath[meta.ID] = true
		parentID = meta.ID
	}

	// Re-attach the labels whose target made it into the branch.
	for _, line := range labelsToWrite {
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			continue
		}
		target, _ := entry["targetId"].(string)
		if !inPath[target] {
			continue
		}
		id, err := newSessionID()
		if err != nil {
			return nil, err
		}
		short := strings.ReplaceAll(id, "-", "")[:8]
		labelEntry := map[string]any{
			"type":      "label",
			"id":        short,
			"parentId":  nil,
			"timestamp": entry["timestamp"],
			"targetId":  target,
			"label":     entry["label"],
		}
		if parentID != "" {
			labelEntry["parentId"] = parentID
		}
		if entry["labelTimestamp"] != nil {
			labelEntry["timestamp"] = entry["labelTimestamp"]
		}
		rebuilt, err := json.Marshal(labelEntry)
		if err != nil {
			return nil, err
		}
		out = append(out, rebuilt)
		parentID = short
		inPath[short] = true
	}
	return out, nil
}

// activeBranchMeta is activeBranch over the lenient entry shape.
func activeBranchMeta(entries []entryMeta) []entryMeta {
	if len(entries) == 0 {
		return nil
	}
	byID := make(map[string]entryMeta, len(entries))
	for _, e := range entries {
		if e.ID != "" {
			byID[e.ID] = e
		}
	}
	if len(byID) == 0 {
		return entries
	}
	leaf := entries[len(entries)-1]
	chain := map[string]bool{}
	for id := leaf.ID; id != ""; {
		if chain[id] {
			break
		}
		chain[id] = true
		next, ok := byID[id]
		if !ok {
			break
		}
		id = next.ParentID
	}
	out := make([]entryMeta, 0, len(chain))
	for _, e := range entries {
		if chain[e.ID] {
			out = append(out, e)
		}
	}
	return out
}

// entryMeta is the minimum a fork needs from an entry. Everything else is copied
// verbatim, so an entry with a field Go cannot model (a fractional tokensBefore,
// a new entry type) never breaks the chain.
type entryMeta struct {
	Type     string
	ID       string
	ParentID string
}

// sessionLines holds the raw JSON lines of one session file.
type sessionLines struct {
	entries []entryMeta
	byID    map[string][]byte
}

// readSessionLines parses a session file once, keeping each entry's raw bytes so a
// fork copies them verbatim.
func readSessionLines(path string) (*sessionLines, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 32<<20)
	out := &sessionLines{byID: map[string][]byte{}}
	first := true
	for sc.Scan() {
		line := sc.Bytes()
		if first {
			first = false
			continue
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var probe struct {
			Type     string `json:"type"`
			ID       string `json:"id"`
			ParentID string `json:"parentId"`
		}
		if err := json.Unmarshal(line, &probe); err != nil {
			continue
		}
		out.entries = append(out.entries, entryMeta{Type: probe.Type, ID: probe.ID, ParentID: probe.ParentID})
		if probe.ID != "" {
			out.byID[probe.ID] = append([]byte(nil), line...)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// newSessionID returns a random id shaped like Pi's session ids.
func newSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// writeFileAtomic writes data through a temp file in the same directory, fsyncs it
// and renames it into place; a failure removes the temp file.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".pi-fork-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	tmpName = ""
	return nil
}
