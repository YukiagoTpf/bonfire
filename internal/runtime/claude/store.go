package claude

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Claude Code keeps each session as one JSONL transcript:
// <config dir>/projects/<encoded cwd>/<session id>.jsonl, where the config dir is
// $CLAUDE_CONFIG_DIR or ~/.claude and the cwd is encoded by replacing every byte that
// is not [A-Za-z0-9] with "-" (cut at 200 chars plus a hash suffix for long paths).

var nonAlnum = regexp.MustCompile(`[^a-zA-Z0-9]`)

func encodeProjectDir(path string) string { return nonAlnum.ReplaceAllString(path, "-") }

var sessionFileRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\.jsonl$`)

// configDir resolves Claude's config dir from the launcher env or the host's base env,
// never from this process's own environment.
func configDir(host runtime.Host, launcher runtime.LauncherConfig) (string, error) {
	if d := launcher.Env["CLAUDE_CONFIG_DIR"]; d != "" {
		return d, nil
	}
	env := host.BaseEnv()
	if d := env["CLAUDE_CONFIG_DIR"]; d != "" {
		return d, nil
	}
	home := firstNonEmpty(env["HOME"], env["USERPROFILE"])
	if home == "" {
		return "", errors.New("claude: cannot locate the config dir (no HOME)")
	}
	return filepath.Join(home, ".claude"), nil
}

// findTranscript locates a session's transcript by id across project dirs.
func findTranscript(host runtime.Host, launcher runtime.LauncherConfig, id string) (string, error) {
	if !sessionFileRe.MatchString(id + ".jsonl") {
		return "", fmt.Errorf("claude: not a session id %q: %w", id, runtime.ErrNotFound)
	}
	dir, err := configDir(host, launcher)
	if err != nil {
		return "", err
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
	if len(matches) == 0 {
		return "", runtime.ErrNotFound
	}
	return matches[0], nil
}

// entry is one transcript line.
type entry struct {
	line                             // task lifecycle fields, when present in native history
	Origin          *messageOrigin   `json:"origin"`
	IsSynthetic     bool             `json:"isSynthetic"`
	Type            string           `json:"type"`
	Subtype         string           `json:"subtype"`
	UUID            string           `json:"uuid"`
	ParentUUID      string           `json:"parentUuid"`
	LogicalParent   string           `json:"logicalParentUuid"` // across a compaction boundary
	SessionID       string           `json:"sessionId"`
	Cwd             string           `json:"cwd"`
	IsSidechain     bool             `json:"isSidechain"`
	IsMeta          bool             `json:"isMeta"`
	IsCompact       bool             `json:"isCompactSummary"`
	TurnOrigin      string           `json:"turnOrigin"`
	TurnPosition    *turnPosition    `json:"turnPosition"`
	Message         *apiMessage      `json:"message"`
	ToolUseResult   json.RawMessage  `json:"toolUseResult"`
	APIBlockIndex   *int             `json:"apiBlockIndex"`
	CustomTitle     string           `json:"customTitle"`
	AITitle         string           `json:"aiTitle"`
	Timestamp       string           `json:"timestamp"`
	CompactMetadata *compactMetadata `json:"compactMetadata"`

	Attachment *historyAttachment `json:"attachment"`
}

type turnPosition struct {
	PromptIndex int `json:"promptIndex"`
	TurnIndex   int `json:"turnIndex"`
}

type historyAttachment struct {
	Type               string          `json:"type"`
	Prompt             json.RawMessage `json:"prompt"`
	CommandMode        string          `json:"commandMode"`
	Origin             *messageOrigin  `json:"origin"`
	Handback           bool            `json:"handback"`
	HandbackReportText string          `json:"handbackReportText"`
}

// isPrompt reports whether a transcript entry is a prompt or a steer.
func (e *entry) isPrompt() bool {
	return e.Type == "user" && !e.IsSidechain && !e.IsMeta && !e.IsCompact &&
		e.TurnPosition != nil && e.Message != nil && e.nativePromptSource() != userInjected && e.nativePromptSource() != userPeer
}

func (e *entry) nativeOrigin() *messageOrigin {
	if e.Origin == nil && !hasHandback(e.Handback) && !e.IsSynthetic &&
		(e.TurnOrigin == "human" || e.TurnOrigin == "sdk") &&
		strings.HasPrefix(strings.TrimSpace(e.promptText()), "<agent-message ") {
		return &messageOrigin{Kind: "human"}
	}
	return e.Origin
}

func (e *entry) nativePromptSource() userSource {
	source, _ := classifyUser(e.promptText(), e.nativeOrigin(), hasHandback(e.Handback), e.IsSynthetic, func(string) bool { return false })
	return source
}

// startsAfter handles both SDK transcripts, where the opening prompt has
// index zero, and terminal transcripts, where prompt indexes span the session.
func (p *turnPosition) startsAfter(previous *turnPosition) bool {
	return previous == nil || p.PromptIndex == 0 || p.TurnIndex != previous.TurnIndex
}

func (e *entry) endsTurn() bool {
	return e.Type == "system" && (e.Subtype == "stop_hook_summary" || e.Subtype == "turn_duration")
}

func (e *entry) promptText() string {
	return historyPromptText(e.Message)
}

func historyPromptText(message *apiMessage) string {
	text, bs := message.blocks()
	if text != "" {
		return text
	}
	for _, b := range bs {
		if b.Type == "text" {
			return b.Text
		}
	}
	return ""
}

// scanEntries calls fn for each complete transcript line starting at offset; it
// returns the offset after the last complete line.
func scanEntries(path string, offset int64, fn func(e *entry, offset int64) bool) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return offset, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return offset, err
	}
	br := bufio.NewReaderSize(f, 1<<20)
	pos := offset
	for {
		ln, err := br.ReadBytes('\n')
		if len(ln) > 0 && ln[len(ln)-1] == '\n' {
			start := pos
			pos += int64(len(ln))
			var e entry
			if json.Unmarshal(bytes.TrimSpace(ln), &e) == nil {
				if !fn(&e, start) {
					return pos, nil
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return pos, nil
			}
			return pos, err
		}
	}
}

// --- import ---

func (ad *Adapter) ListSessions(ctx context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	return ad.listSessions(ctx, host, runtime.LauncherConfig{}, filter)
}

func (ad *Adapter) listSessions(ctx context.Context, host runtime.Host, launcher runtime.LauncherConfig, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	dir, err := configDir(host, launcher)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(dir, "projects")
	var dirs []string
	if filter.Cwd != "" {
		cands := []string{filter.Cwd}
		if real, err := filepath.EvalSymlinks(filter.Cwd); err == nil && real != filter.Cwd {
			cands = append(cands, real)
		}
		for _, c := range cands {
			enc := encodeProjectDir(c)
			if len(enc) > 200 {
				m, _ := filepath.Glob(filepath.Join(root, enc[:200]+"-*"))
				dirs = append(dirs, m...)
			} else {
				dirs = append(dirs, filepath.Join(root, enc))
			}
		}
	} else {
		ents, _ := os.ReadDir(root)
		for _, e := range ents {
			if e.IsDir() {
				dirs = append(dirs, filepath.Join(root, e.Name()))
			}
		}
	}
	type cand struct {
		path string
		mod  time.Time
	}
	var files []cand
	for _, d := range slices.Compact(dirs) {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if e.IsDir() || !sessionFileRe.MatchString(e.Name()) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			files = append(files, cand{filepath.Join(d, e.Name()), info.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	var out []runtime.NativeSession
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		ns, ok := summarize(f.path)
		if !ok {
			continue
		}
		ns.UpdatedAt = f.mod
		out = append(out, ns)
		if filter.Limit > 0 && len(out) >= filter.Limit {
			break
		}
	}
	return out, nil
}

// summarize reads one transcript for the import list; sessions without a prompt are skipped.
func summarize(path string) (runtime.NativeSession, bool) {
	id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	ns := runtime.NativeSession{Ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: id}}
	var firstPrompt, aiTitle, customTitle string
	_, _ = scanEntries(path, 0, func(e *entry, _ int64) bool {
		if ns.Cwd == "" && e.Cwd != "" {
			ns.Cwd = e.Cwd
		}
		switch {
		case e.Type == "custom-title":
			customTitle = e.CustomTitle
		case e.Type == "ai-title":
			aiTitle = e.AITitle
		case firstPrompt == "" && e.isPrompt():
			firstPrompt = e.promptText()
		case e.Type == "assistant" && !e.IsSidechain && e.Message != nil && e.Message.Model != "" && e.Message.Model != "<synthetic>":
			ns.Model = e.Message.Model
		}
		return true
	})
	if firstPrompt == "" {
		return ns, false
	}
	ns.Title = firstNonEmpty(customTitle, aiTitle, clip(firstLine(firstPrompt), 80))
	return ns, true
}

const historyCursorVersion = "v2"

type historyCursor struct {
	offset      int64
	seq         uint64
	turnStart   int64 // byte offset of the opening prompt, or -1 if the turn ended
	inferredEnd bool  // closed at EOF from the last answer, before a native end record
}

func parseHistoryCursor(cursor string) (historyCursor, bool) {
	start := historyCursor{turnStart: -1}
	if cursor == "" {
		return start, true
	}
	cursor, inferred := strings.CutSuffix(cursor, ":inferred")
	fields := strings.SplitN(cursor, ":", 5)
	if len(fields) != 4 || fields[0] != historyCursorVersion {
		return start, false
	}
	offset, offsetErr := strconv.ParseInt(fields[1], 10, 64)
	seq, seqErr := strconv.ParseUint(fields[2], 10, 64)
	turnStart, startErr := strconv.ParseInt(fields[3], 10, 64)
	if offsetErr != nil || seqErr != nil || startErr != nil ||
		offset < 0 || turnStart < -1 || turnStart >= offset || (inferred && turnStart >= 0) {
		return start, false
	}
	return historyCursor{offset: offset, seq: seq, turnStart: turnStart, inferredEnd: inferred}, true
}

func (c historyCursor) String() string {
	cursor := fmt.Sprintf("%s:%d:%d:%d", historyCursorVersion, c.offset, c.seq, c.turnStart)
	if c.inferredEnd {
		cursor += ":inferred"
	}
	return cursor
}

// ReadHistory maps a transcript to canonical events. A cursor within a turn
// lets us recover its prompt and unfinished calls without replaying its events.
func (ad *Adapter) ReadHistory(ctx context.Context, host runtime.Host, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	id := firstNonEmpty(ref.NativeID, historyID)
	path, err := findTranscript(host, runtime.LauncherConfig{}, id)
	if errors.Is(err, runtime.ErrNotFound) {
		if _, _, pending := ad.readFork(host, id); pending {
			// A fork the CLI writes with its first message: nothing to read yet.
			return &runtime.HistoryBatch{HistoryID: id}, nil
		}
	}
	if err != nil {
		return nil, err
	}
	batch := &runtime.HistoryBatch{HistoryID: id}
	cursor, valid := parseHistoryCursor(afterCursor)
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !valid || cursor.offset > info.Size() {
		// Old cursors were produced with different turn boundaries.
		batch.Reset, cursor = true, historyCursor{turnStart: -1}
	} else if afterCursor != "" && cursor.offset == info.Size() {
		batch.Cursor = afterCursor
		return batch, nil
	} else if cursor.inferredEnd {
		// The native end record or more output may have reached disk after
		// our inferred close. Rebuild once there is a complete new record.
		more := false
		_, err := scanEntries(path, cursor.offset, func(_ *entry, _ int64) bool {
			more = true
			return false
		})
		if err != nil {
			return nil, err
		}
		if !more {
			batch.Cursor = afterCursor
			return batch, nil
		}
		batch.Reset, cursor = true, historyCursor{turnStart: -1}
	}

	h := &historyMapper{turnStart: -1}
	scanFrom := cursor.offset
	resumed := cursor.turnStart < 0
	if resumed {
		h.seq = cursor.seq
	} else {
		scanFrom = cursor.turnStart
	}
	if scanFrom > 0 {
		h.loadAgents = func() *historyMapper {
			prior := &historyMapper{turnStart: -1}
			_, _ = scanEntries(path, 0, func(e *entry, start int64) bool {
				if ctx.Err() != nil || start >= scanFrom {
					return false
				}
				prior.add(e, start)
				prior.evs = prior.evs[:0]
				return true
			})
			return prior
		}
	}
	end, err := scanEntries(path, scanFrom, func(e *entry, start int64) bool {
		if !resumed && start >= cursor.offset {
			h.seq, resumed = cursor.seq, true
		}
		h.add(e, start)
		if !resumed {
			h.evs = h.evs[:0]
		}
		return ctx.Err() == nil
	})
	if err != nil {
		return nil, err
	}
	if !resumed {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h.seq = cursor.seq
	}
	inferred := h.finish()
	batch.Events = h.evs
	batch.Cursor = (historyCursor{offset: end, seq: h.seq, turnStart: h.turnStart, inferredEnd: inferred}).String()
	return batch, nil
}

// historyMapper converts transcript entries to the same events a live runner emits.
type historyMapper struct {
	evs        []runtime.Event
	seq        uint64
	position   *turnPosition
	turnID     string
	turnStart  int64
	lastStop   string
	tools      map[string]bool
	agents     map[string]*taskState
	agentOrder []string
	loadAgents func() *historyMapper
}

func (h *historyMapper) meta(e *entry) runtime.EventMeta {
	h.seq++
	m := runtime.EventMeta{Seq: h.seq, TurnID: h.turnID, Source: "claude:" + e.UUID}
	if t, err := time.Parse(time.RFC3339Nano, e.Timestamp); err == nil {
		m.At = t
	}
	return m
}

func (h *historyMapper) endTurn(e *entry) {
	if h.position == nil {
		return
	}
	for _, id := range slices.Sorted(maps.Keys(h.tools)) {
		h.evs = append(h.evs, runtime.ToolCompletedEvent{EventMeta: h.meta(e), ToolUseID: id, IsError: true, Output: "interrupted"})
		if t := h.agents[id]; t != nil && t.Task.Foreground && t.Running {
			t.Task.State, t.Running, t.ResultEmitted = "stopped", false, true
			at, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
			t.Task.EndedAt = &at
			h.agentUpdate(e, t)
		}
	}
	h.tools = nil
	h.evs = append(h.evs, runtime.TurnEndedEvent{EventMeta: h.meta(e), Status: runtime.TurnCompleted})
	h.position, h.turnID, h.turnStart, h.lastStop = nil, "", -1, ""
}

func (h *historyMapper) add(e *entry, offset int64) {
	if e.IsSidechain {
		return
	}
	switch e.Type {
	case "custom-title", "ai-title":
		h.evs = append(h.evs, runtime.SessionMetaEvent{EventMeta: h.meta(e), Title: firstNonEmpty(e.CustomTitle, e.AITitle)})
	case "system":
		switch {
		case e.Subtype == "task_notification":
			report := ""
			if e.HandbackReport != nil {
				report = e.HandbackReport.Text
			}
			h.agentNotification(e, e.TaskID, e.ToolUseID, e.statusText(), e.Summary, report)
		case e.Subtype == "task_started" || e.Subtype == "task_progress" || e.Subtype == "task_updated":
			h.agentLifecycle(e)
		case e.endsTurn():
			h.endTurn(e)
		case e.Subtype == "compact_boundary":
			c := &runtime.Compaction{}
			if md := e.CompactMetadata; md != nil {
				c.Manual, c.TokensBefore, c.TokensAfter = md.Trigger == "manual", md.PreTokens, md.PostTokens
			}
			h.evs = append(h.evs, runtime.NoticeEvent{EventMeta: h.meta(e), NoticeKind: "compacted", Text: "context compacted", Compaction: c})
		}
	case "attachment":
		a := e.Attachment
		if a == nil || a.Type != "queued_command" {
			return
		}
		text := historyPromptText(&apiMessage{Content: a.Prompt})
		source, id := classifyUser(text, a.Origin, a.Handback, e.IsMeta || e.IsSynthetic, func(id string) bool { return h.findAgent(id) != nil })
		switch source {
		case userPeer:
			h.agentPeer(e, id, text, a.HandbackReportText, a.Origin)
		case userTaskNotice:
			h.agentNotification(e, id, xmlTag(text, "tool-use-id"), xmlTag(text, "status"), xmlTag(text, "summary"), "")
		case userHuman:
			if h.position != nil && a.CommandMode == "prompt" && a.Origin != nil && strings.TrimSpace(text) != "" {
				h.addInterjection(e, text)
			}
		}
	case "user":
		prompt := e.promptText()
		source, id := classifyUser(prompt, e.nativeOrigin(), hasHandback(e.Handback), e.IsMeta || e.IsSynthetic || e.IsCompact, func(id string) bool { return h.findAgent(id) != nil })
		var wake *taskState
		switch source {
		case userInjected:
			if text := localCommandOutput(prompt); h.position != nil && text != "" {
				h.evs = append(h.evs, runtime.NoticeEvent{EventMeta: h.meta(e), NoticeKind: "local_command", Text: text})
			}
			return
		case userPeer:
			wake = h.agentPeer(e, id, prompt, "", e.Origin)
		case userTaskNotice:
			h.agentNotification(e, id, xmlTag(prompt, "tool-use-id"), xmlTag(prompt, "status"), xmlTag(prompt, "summary"), "")
			wake = h.findAgent(id)
		}
		if e.isPrompt() || source == userPeer && e.TurnPosition != nil {
			if !e.TurnPosition.startsAfter(h.position) {
				if source == userHuman {
					h.addInterjection(e, prompt)
				}
				return
			}
			h.endTurn(e)
			h.tools = nil
			ev := runtime.TurnStartedEvent{Trigger: runtime.TriggerUser, Prompt: prompt, NativeAnchor: e.UUID}
			if wake != nil {
				ev.Trigger, ev.AgentInitiated = runtime.TriggerBackgroundWake, true
				ev.TriggerTaskID, ev.Prompt = id, wake.Task.Description
			} else if e.TurnOrigin == "task_notification" || source == userTaskNotice {
				ev.Trigger, ev.AgentInitiated = runtime.TriggerBackgroundWake, true
				ev.TriggerTaskID = xmlTag(prompt, "task-id")
				ev.Prompt = firstNonEmpty(xmlTag(prompt, "summary"), prompt)
			}
			h.position, h.turnID, h.turnStart, h.lastStop = e.TurnPosition, e.UUID, offset, ""
			ev.EventMeta = h.meta(e)
			h.evs = append(h.evs, ev)
			return
		}
		if source != userHuman {
			return
		}
		_, bs := e.Message.blocks()
		for _, b := range bs {
			if b.Type != "tool_result" {
				continue
			}
			out, _ := contentText(b.Content)
			ev := runtime.ToolCompletedEvent{ToolUseID: b.ToolUseID, Output: clip(out, maxToolOutput), IsError: b.IsError}
			applyToolResult(&ev, e.ToolUseResult)
			delete(h.tools, b.ToolUseID)
			if t := h.agents[b.ToolUseID]; t != nil {
				if asyncAgentReceipt(ev, true) {
					t.Task.TaskID = firstNonEmpty(ev.StartedBackgroundTaskID, t.Task.TaskID)
					t.Task.Foreground = false
					if t.Task.TaskID != "" {
						h.saveAgent(t.Task.TaskID, t)
					}
					h.agentUpdate(e, t)
					continue
				}
				if t.ResultEmitted {
					continue
				}
				if !t.Task.Foreground && !b.IsError {
					if t.Task.Report == "" {
						t.captureReport(out)
						h.agentUpdate(e, t)
					}
					continue
				}
				t.Task.State, t.Running, t.ResultEmitted = "completed", false, true
				if b.IsError {
					t.Task.State, t.Task.IsError = "failed", true
				}
				at, _ := time.Parse(time.RFC3339Nano, e.Timestamp)
				t.Task.EndedAt = &at
				t.captureReport(out)
				t.ReportText = ""
				ev.SubagentReport = !b.IsError
				h.agentUpdate(e, t)
			}
			ev.EventMeta = h.meta(e)
			h.evs = append(h.evs, ev)
		}
	case "assistant":
		if e.Message == nil || e.Message.Model == "<synthetic>" {
			return
		}
		h.lastStop = e.Message.StopReason
		_, bs := e.Message.blocks()
		for i, b := range bs {
			idx := i
			if e.APIBlockIndex != nil {
				idx = *e.APIBlockIndex + i
			}
			itemID := fmt.Sprintf("%s:%d", e.Message.ID, idx)
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					h.evs = append(h.evs, runtime.MessageEvent{EventMeta: h.meta(e), ItemID: itemID, Role: runtime.RoleAssistant, Text: b.Text})
				}
			case "thinking":
				if strings.TrimSpace(b.Thinking) != "" {
					h.evs = append(h.evs, runtime.ThinkingEvent{EventMeta: h.meta(e), ItemID: itemID, Text: b.Thinking})
				}
			case "tool_use":
				if h.tools == nil {
					h.tools = map[string]bool{}
				}
				h.tools[b.ID] = true
				meta := h.meta(e)
				h.evs = append(h.evs, toolStarted(meta, b, ""))
				if task, ok := agentTask(b, meta.At); ok {
					h.saveAgent(b.ID, &taskState{Task: task, Running: true})
					if !task.Foreground {
						delete(h.tools, b.ID)
					}
					h.evs = append(h.evs, runtime.BackgroundTaskEvent{EventMeta: h.meta(e), Task: task})
				}
			}
		}
	}
}

func (h *historyMapper) addInterjection(e *entry, text string) {
	h.evs = append(h.evs, runtime.MessageEvent{EventMeta: h.meta(e), ItemID: e.UUID, Role: runtime.RoleUser, Text: text, Interjection: true})
}

// finish closes a trailing turn whose last answer was final, so an idle session read
// from disk does not look busy.
func (h *historyMapper) finish() bool {
	if h.position != nil && (h.lastStop == "end_turn" || h.lastStop == "stop_sequence") && len(h.tools) == 0 {
		h.endTurn(&entry{})
		return true
	}
	return false
}

// --- anchors for rewind and fork ---

// chainNode is the part of a transcript entry the conversation path needs.
type chainNode struct {
	uuid, parent string
	assistant    bool
	prompt       bool
	position     *turnPosition
	endsTurn     bool
}

// activeChain returns the conversation the session continues from, oldest first: the
// parentUuid path back from the last entry. Branches left behind by a rewind in the
// terminal are not on it.
func activeChain(path string) ([]chainNode, error) {
	nodes := map[string]chainNode{}
	leaf := ""
	_, err := scanEntries(path, 0, func(e *entry, _ int64) bool {
		if e.IsSidechain {
			return true
		}
		parent := firstNonEmpty(e.ParentUUID, e.LogicalParent)
		if e.endsTurn() {
			// A completion record may be missing from the parent chain:
			// the next prompt can link directly to the last answer.
			parent = firstNonEmpty(parent, leaf)
			if node, ok := nodes[parent]; ok {
				node.endsTurn = true
				nodes[parent] = node
			}
		}
		if e.UUID == "" {
			return true
		}
		n := chainNode{
			uuid: e.UUID, parent: parent,
			assistant: e.Type == "assistant", endsTurn: e.endsTurn(),
		}
		if e.isPrompt() {
			n.position = e.TurnPosition
		}
		nodes[e.UUID] = n
		leaf = e.UUID
		return true
	})
	if err != nil {
		return nil, err
	}
	var chain []chainNode
	for id := leaf; id != "" && len(chain) <= len(nodes); {
		n, ok := nodes[id]
		if !ok {
			break
		}
		chain = append(chain, n)
		id = n.parent
	}
	slices.Reverse(chain)
	var position *turnPosition
	for i := range chain {
		n := &chain[i]
		if n.position != nil && n.position.startsAfter(position) {
			n.prompt, position = true, n.position
		}
		if n.endsTurn {
			position = nil
		}
	}
	return chain, nil
}

// cutPoint returns the assistant uuid the conversation is cut after to drop the turn
// anchored at target, or empty=true when that turn was the first.
func cutPoint(path string, target runtime.TurnRef) (resumeAt string, empty bool, err error) {
	chain, err := activeChain(path)
	if err != nil {
		return "", false, err
	}
	i, err := resolveOn(chain, target)
	if err != nil {
		return "", false, err
	}
	for j := i - 1; j >= 0; j-- {
		if chain[j].assistant {
			return chain[j].uuid, false, nil
		}
	}
	return "", true, nil
}

// turnEnd returns the last assistant uuid of the turn anchored at target.
func turnEnd(path string, target runtime.TurnRef) (string, error) {
	chain, err := activeChain(path)
	if err != nil {
		return "", err
	}
	i, err := resolveOn(chain, target)
	if err != nil {
		return "", err
	}
	last := ""
	for _, n := range chain[i+1:] {
		if n.prompt {
			break
		}
		if n.assistant {
			last = n.uuid
		}
	}
	if last == "" {
		return "", runtime.ErrNotFound
	}
	return last, nil
}

// resolveTurn finds the prompt uuid a TurnRef names on the active conversation.
func resolveTurn(path string, target runtime.TurnRef) (string, error) {
	chain, err := activeChain(path)
	if err != nil {
		return "", err
	}
	i, err := resolveOn(chain, target)
	if err != nil {
		return "", err
	}
	return chain[i].uuid, nil
}

// resolveOn finds the prompt a TurnRef names by native anchor only: Anchor, or TurnID
// (a live or history TurnID is the prompt's uuid; an agent-opened turn without one
// never matches). Anything else is ErrNotFound, never a guess.
func resolveOn(chain []chainNode, target runtime.TurnRef) (int, error) {
	for _, id := range []string{target.Anchor, target.TurnID} {
		if id == "" {
			continue
		}
		for i, n := range chain {
			if n.prompt && n.uuid == id {
				return i, nil
			}
		}
	}
	return 0, runtime.ErrNotFound
}

// --- pending forks ---

// forkRecord describes a fork the CLI will create when the new id is first opened: a
// forked session only reaches disk with its first message, so Fork and Rewind hand out
// the new id now and Open resumes from the record.
type forkRecord struct {
	Source   string `json:"source"`
	ResumeAt string `json:"resume_at,omitempty"`
	Empty    bool   `json:"empty,omitempty"`
}

func stateDir(host runtime.Host, parts ...string) string {
	return filepath.Join(append([]string{host.StateDir(), "claude"}, parts...)...)
}

// forkTTL is how long a fork that was never opened is kept.
const forkTTL = 7 * 24 * time.Hour

func (ad *Adapter) writeFork(host runtime.Host, id string, rec forkRecord) error {
	dir := stateDir(host, "forks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Forks handed out but never opened are forgotten after a while.
	if ents, err := os.ReadDir(dir); err == nil {
		for _, de := range ents {
			if info, err := de.Info(); err == nil && host.Now().Sub(info.ModTime()) > forkTTL {
				removeFile(filepath.Join(dir, de.Name()))
			}
		}
	}
	b, _ := json.Marshal(rec)
	return os.WriteFile(filepath.Join(dir, id+".json"), b, 0o600)
}

func (ad *Adapter) readFork(host runtime.Host, id string) (forkRecord, string, bool) {
	path := stateDir(host, "forks", id+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		return forkRecord{}, "", false
	}
	var rec forkRecord
	if json.Unmarshal(b, &rec) != nil || rec.Source == "" {
		return forkRecord{}, "", false
	}
	return rec, path, true
}

func removeFile(path string) { _ = os.Remove(path) }

// forkPoint resolves where a fork of source at the given turn continues from.
func (ad *Adapter) forkPoint(host runtime.Host, launcher runtime.LauncherConfig, source string, at runtime.TurnRef) (string, bool, error) {
	path, err := findTranscript(host, launcher, source)
	if err != nil {
		return "", false, err
	}
	end, err := turnEnd(path, at)
	return end, false, err
}

// --- passive discovery caches ---

type cacheFile struct {
	Models   []runtime.Model   `json:"models,omitempty"`
	Resolved []string          `json:"resolved,omitempty"`
	Commands []runtime.Command `json:"commands,omitempty"`
}

func shortHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:8])
}

func cwdKey(cwd string) string { return shortHash(cwd) }

// launcherKey separates the machine caches of launchers that see different models and
// commands: another command line (gateway wrapper), config directory, or environment
// (e.g. ANTHROPIC_BASE_URL). Only the hash reaches the file name, never a value.
func launcherKey(host runtime.Host, launcher runtime.LauncherConfig) string {
	dir, _ := configDir(host, launcher)
	parts := append(launcherArgv(launcher), "dir="+dir)
	keys := make([]string, 0, len(launcher.Env))
	for k := range launcher.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, "env="+k+"="+launcher.Env[k])
	}
	return shortHash(parts...)
}

func modelsCachePath(host runtime.Host, launcher runtime.LauncherConfig) string {
	return stateDir(host, "models-"+launcherKey(host, launcher)+".json")
}

func commandsCachePath(host runtime.Host, launcher runtime.LauncherConfig, cwd string) string {
	return stateDir(host, "commands-"+launcherKey(host, launcher)+"-"+cwdKey(cwd)+".json")
}

// writeFileAtomic replaces path in one step, so a reader never sees half a file.
func writeFileAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		removeFile(tmp.Name())
	}
	return werr
}

// saveCache remembers what the last live session of a launcher reported, for passive
// Models/Commands and as a fallback when a session's own file is gone.
func (ad *Adapter) saveCache(host runtime.Host, launcher runtime.LauncherConfig, cwd string, st staticInfo) {
	if os.MkdirAll(stateDir(host), 0o700) != nil {
		return
	}
	if b, err := json.Marshal(cacheFile{Models: st.Models, Resolved: st.Resolved}); err == nil {
		_ = writeFileAtomic(modelsCachePath(host, launcher), b)
	}
	if b, err := json.Marshal(cacheFile{Commands: st.Commands}); err == nil {
		_ = writeFileAtomic(commandsCachePath(host, launcher, cwd), b)
	}
}

// staticTTL is how long a session's static file is kept without being touched. Live
// sessions touch theirs at the handshake, on Attach and at every turn end.
const staticTTL = 90 * 24 * time.Hour

// staticKey names a session's static file after its holder; without a holder id nothing
// is stored. Hashing keeps any id format a plain file name.
func staticKey(holderID string) string {
	if holderID == "" {
		return ""
	}
	return shortHash("holder", holderID)
}

func staticPath(host runtime.Host, key string) string {
	return stateDir(host, "sessions", key+".json")
}

// saveStatic stores a live session's models and commands outside its checkpoints.
func saveStatic(host runtime.Host, key string, st staticInfo) {
	dir := stateDir(host, "sessions")
	if key == "" || os.MkdirAll(dir, 0o700) != nil {
		return
	}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, de := range ents {
			if info, err := de.Info(); err == nil && host.Now().Sub(info.ModTime()) > staticTTL {
				removeFile(filepath.Join(dir, de.Name()))
			}
		}
	}
	if b, err := json.Marshal(st); err == nil && writeFileAtomic(staticPath(host, key), b) == nil {
		touchStatic(host, key)
	}
}

// touchStatic marks a session's static file as in use (on the host clock, which the
// age-out compares against).
func touchStatic(host runtime.Host, key string) {
	if key != "" {
		now := host.Now()
		_ = os.Chtimes(staticPath(host, key), now, now)
	}
}

// loadStatic reads a session's static file. When it is gone, the launcher's machine
// caches stand in and the result is marked Partial: they come from the last handshake of
// any session of this launcher, so they may miss what this session was offered. The mark
// is kept when the file is written again.
func loadStatic(host runtime.Host, key string, launcher runtime.LauncherConfig, cwd string) staticInfo {
	var st staticInfo
	if key != "" {
		if b, err := os.ReadFile(staticPath(host, key)); err == nil && json.Unmarshal(b, &st) == nil {
			touchStatic(host, key)
			return st
		}
	}
	st.Partial = true
	if c, ok := readCache(modelsCachePath(host, launcher)); ok {
		st.Models, st.Resolved = c.Models, c.Resolved
	}
	if c, ok := readCache(commandsCachePath(host, launcher, cwd)); ok {
		st.Commands = c.Commands
		st.CommandDesc = map[string]string{}
		for _, c := range c.Commands {
			st.CommandDesc[c.Name] = c.Description
		}
	}
	return st
}

func readCache(path string) (cacheFile, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return cacheFile{}, false
	}
	var c cacheFile
	return c, json.Unmarshal(b, &c) == nil
}

// Models answers from the last session's list, else the CLI's model aliases.
func (ad *Adapter) Models(_ context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Model, error) {
	if c, ok := readCache(modelsCachePath(host, scope.Launcher)); ok && len(c.Models) > 0 {
		return c.Models, nil
	}
	var out []runtime.Model
	for _, a := range []string{"default", "opus", "sonnet", "haiku"} {
		out = append(out, runtime.Model{ID: a, Label: a, SupportsImage: true})
	}
	return out, nil
}

// Commands answers from the last session in this cwd, else the command and skill files
// on disk (project and user scope).
func (ad *Adapter) Commands(_ context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Command, error) {
	if c, ok := readCache(commandsCachePath(host, scope.Launcher, scope.Cwd)); ok && len(c.Commands) > 0 {
		return c.Commands, nil
	}
	var roots []string
	if scope.Cwd != "" {
		roots = append(roots, filepath.Join(scope.Cwd, ".claude"))
	}
	if dir, err := configDir(host, scope.Launcher); err == nil {
		roots = append(roots, dir)
	}
	seen := map[string]bool{}
	var out []runtime.Command
	for _, root := range roots {
		cmds, _ := filepath.Glob(filepath.Join(root, "commands", "*.md"))
		for _, p := range cmds {
			name := strings.TrimSuffix(filepath.Base(p), ".md")
			if !seen[name] {
				seen[name] = true
				out = append(out, runtime.Command{Name: name, Kind: "custom"})
			}
		}
		skills, _ := filepath.Glob(filepath.Join(root, "skills", "*", "SKILL.md"))
		for _, p := range skills {
			name := filepath.Base(filepath.Dir(p))
			if !seen[name] {
				seen[name] = true
				out = append(out, runtime.Command{Name: name, Kind: "skill"})
			}
		}
	}
	return out, nil
}
