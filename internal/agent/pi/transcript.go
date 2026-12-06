// Package pi adapts Pi to Bonfire: transcript reading, session
// identification and screen parsing. Pi has no permission prompts or
// question tool of its own; dialogs come from extensions and are answered
// from the screen (docs/architecture.md §5.3).
package pi

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/jsonl"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Transcript reads a Pi session file. Its entries form a tree (id and
// parentId); branching in place appends a new branch to the same file. Only
// the active branch, from the last entry up to the root, is reported. When
// the user moves to another branch, reading starts over (Batch.Reset).
type Transcript struct {
	Path    string
	history string
	offset  int64
	last    string // last entry on the active branch read so far
	// Every entry of the last full scan, true for the active branch;
	// entries appended since are added as they continue it.
	path   map[string]bool
	titled bool
	// The settings of a session resumed midway were looked up.
	backfilled bool
}

// OpenTranscript prepares to read path. If history matches the file,
// reading resumes at cursor ("<offset>:<entry id>").
func OpenTranscript(path, history, cursor string) *Transcript {
	t := &Transcript{Path: path, history: history}
	if off, last, ok := strings.Cut(cursor, ":"); ok && history != "" {
		if n, err := strconv.ParseInt(off, 10, 64); err == nil {
			t.offset, t.last = n, last
		}
	}
	return t
}

func (t *Transcript) History() string { return t.history }

func (t *Transcript) Cursor() string { return fmt.Sprintf("%d:%s", t.offset, t.last) }

// PromptLog restricts a delivery check to entries on the active branch
// of the suffix being searched.
func (t *Transcript) PromptLog() jsonl.PromptLog {
	return jsonl.PromptLog{Path: t.Path, Parse: parseLine, Active: func(data []byte) func([]byte) bool {
		path := activePath(data)
		return func(line []byte) bool {
			var e entry
			return json.Unmarshal(line, &e) == nil && e.ID != "" && path[e.ID]
		}
	}}
}

// entry is the part of a session entry that places it in the tree.
type entry struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	ParentID string `json:"parentId"`
}

func (t *Transcript) Read(budget int64) (*agent.Batch, error) {
	data, err := os.ReadFile(t.Path)
	if err != nil {
		return nil, err
	}
	batch := &agent.Batch{}
	nl := bytes.IndexByte(data, '\n')
	if nl < 0 {
		return batch, nil // no complete header yet
	}
	hist := fmt.Sprintf("p1-%08x", crc32.ChecksumIEEE(data[:nl+1]))
	if hist != t.history || int64(len(data)) < t.offset {
		batch.Reset = t.history != "" || t.offset != 0
		t.history, t.offset, t.last, t.path = hist, 0, "", nil
	}
	if t.path == nil {
		t.path = activePath(data)
		// The branch we were following was left while we were away.
		if t.last != "" && !t.path[t.last] {
			batch.Reset = true
			t.offset, t.last = 0, ""
		}
	}
	if !t.titled {
		if title := sessionTitle(data, t.path); title != "" {
			batch.Title, t.titled = title, true
		}
	}

	meta := &pb.SessionMeta{}
	if !t.backfilled {
		t.backfilled = true
		t.backfill(data, meta)
	}
	var read int64
	for read < budget && t.offset < int64(len(data)) {
		rest := data[t.offset:]
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break // partial line: wait for the rest
		}
		off := t.offset
		line := bytes.TrimSpace(rest[:i])
		t.offset += int64(i + 1)
		read += int64(i + 1)
		var e entry
		if json.Unmarshal(line, &e) != nil || e.ID == "" {
			continue // the header, or garbage
		}
		onPath, scanned := t.path[e.ID]
		switch {
		case scanned && onPath:
		case scanned:
			continue // on an abandoned branch
		case e.ParentID == t.last || t.last == "":
			// Appended after the scan, continuing the branch.
			t.path[e.ID] = true
		default:
			// A new branch: start over along it.
			t.offset, t.last, t.path = 0, "", nil
			b, err := t.Read(budget)
			if err != nil {
				return nil, err
			}
			b.Reset = true
			return b, nil
		}
		t.last = e.ID
		items, _ := parseLine(line, off, meta)
		batch.Items = append(batch.Items, items...)
		if slices.ContainsFunc(items, func(it *pb.Item) bool { return it.Kind == pb.ItemKind_ITEM_KIND_IMAGE }) {
			for id, b := range lineImages(line) {
				if batch.Blobs == nil {
					batch.Blobs = map[string]agent.Blob{}
				}
				batch.Blobs[id] = b
			}
		}
	}
	batch.Cursor = t.Cursor()
	if !proto.Equal(meta, &pb.SessionMeta{}) {
		batch.Meta = meta
	}
	return batch, nil
}

// backfill reads what the branch before the cursor said of the session's
// settings: resumed after a restart, the daemon has not seen them. Costs
// add up and were counted already; they are left out.
func (t *Transcript) backfill(data []byte, meta *pb.SessionMeta) {
	if t.offset <= 0 || t.offset > int64(len(data)) {
		return
	}
	for _, line := range bytes.Split(data[:t.offset], []byte{'\n'}) {
		var e entry
		if json.Unmarshal(line, &e) == nil && t.path[e.ID] {
			parseLine(line, 0, meta)
		}
	}
	meta.CostUsd = 0
}

// activePath returns every entry id of the file, true for those on the
// branch from the last entry up to the root.
func activePath(data []byte) map[string]bool {
	parent := map[string]string{}
	all := map[string]bool{}
	var leaf string
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	for sc.Scan() {
		var e entry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.ID == "" {
			continue
		}
		parent[e.ID], all[e.ID], leaf = e.ParentID, false, e.ID
	}
	for id := leaf; id != ""; id = parent[id] {
		if all[id] {
			break // a cycle would be a corrupt file
		}
		all[id] = true
	}
	return all
}

// sessionTitle is the session's name, or else its first prompt.
func sessionTitle(data []byte, path map[string]bool) string {
	var name, first string
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	for sc.Scan() {
		var e struct {
			entry
			Name    string `json:"name"`
			Message *struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil || !path[e.ID] {
			continue
		}
		switch {
		case e.Type == "session_info" && e.Name != "":
			name = e.Name
		case first == "" && e.Message != nil && e.Message.Role == "user":
			first, _ = content(e.Message.Content)
		}
	}
	if name != "" {
		return name
	}
	return shorten(first)
}

func shorten(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 60 {
		s = string([]rune(s)[:59]) + "…"
	}
	return s
}

// ReadItemAt re-reads one item for its full text.
func ReadItemAt(path, source string) (*pb.Item, error) {
	return jsonl.ReadAt(path, source, parseLine)
}

type message struct {
	Role         string          `json:"role"`
	Content      json.RawMessage `json:"content"`
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage"`
	ToolCallID   string          `json:"toolCallId"`
	ToolName     string          `json:"toolName"`
	IsError      bool            `json:"isError"`
	// bashExecution: a command the user ran with "!".
	Command  string `json:"command"`
	Output   string `json:"output"`
	ExitCode *int   `json:"exitCode"`
	// custom
	Display bool `json:"display"`
	// assistant
	Model string `json:"model"`
	Usage *struct {
		Input      uint64 `json:"input"`
		CacheRead  uint64 `json:"cacheRead"`
		CacheWrite uint64 `json:"cacheWrite"`
		Cost       struct {
			Total float64 `json:"total"`
		} `json:"cost"`
	} `json:"usage"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	MimeType  string          `json:"mimeType"`
	// An image's bytes, base64.
	Data string `json:"data"`
}

// parseLine turns one session entry into items. A turn starts with a user
// message and ends with an assistant message that stops for any reason but
// a tool call.
func parseLine(line []byte, off int64, meta *pb.SessionMeta) ([]*pb.Item, string) {
	var e struct {
		entry
		Timestamp     string          `json:"timestamp"`
		Message       *message        `json:"message"`
		Summary       string          `json:"summary"`
		Content       json.RawMessage `json:"content"`
		Display       bool            `json:"display"`
		Name          string          `json:"name"`
		ModelID       string          `json:"modelId"`
		ThinkingLevel string          `json:"thinkingLevel"`
		TokensBefore  uint64          `json:"tokensBefore"`
	}
	if json.Unmarshal(line, &e) != nil {
		return nil, ""
	}
	if meta != nil {
		switch e.Type {
		case "model_change":
			setIf(&meta.Model, e.ModelID)
		case "thinking_level_change":
			setIf(&meta.Effort, e.ThinkingLevel)
		case "message":
			if m := e.Message; m != nil && m.Role == "assistant" && m.Usage != nil {
				setIf(&meta.Model, m.Model)
				if n := m.Usage.Input + m.Usage.CacheRead + m.Usage.CacheWrite; n > 0 {
					meta.ContextTokens = n
				}
				meta.CostUsd += m.Usage.Cost.Total
			}
		}
	}
	ts := parseTime(e.Timestamp)
	var items []*pb.Item
	add := func(it *pb.Item) {
		it.TsMs, it.Source = ts, jsonl.Source(off, len(items))
		items = append(items, it)
	}
	switch e.Type {
	case "message":
		if e.Message != nil {
			parseMessage(e.Message, e.ID, add)
		}
	case "compaction":
		it := &pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "compacted", Text: "Conversation compacted"}
		if e.TokensBefore > 0 {
			it.Compaction = &pb.Compaction{TokensBefore: e.TokensBefore}
		}
		add(it)
	case "branch_summary":
		add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "branch", Text: e.Summary})
	case "custom_message":
		if t, _ := content(e.Content); e.Display && t != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "extension", Text: t})
		}
	case "session_info":
		return items, e.Name
	}
	return items, ""
}

func setIf(dst *string, v string) {
	if v != "" {
		*dst = v
	}
}

func parseMessage(m *message, entryID string, add func(*pb.Item)) {
	switch m.Role {
	case "user":
		text, images := content(m.Content)
		if text == "" && images > 0 {
			text = fmt.Sprintf("[%d image(s)]", images)
		}
		add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: text, TurnStart: true})
	case "assistant":
		var blocks []block
		json.Unmarshal(m.Content, &blocks)
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: b.Text})
				}
			case "thinking":
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_THINKING, Role: pb.Role_ROLE_ASSISTANT, Text: b.Thinking})
			case "toolCall":
				add(describeTool(b.Name, b.Arguments).Apply(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT,
					ToolUseId: b.ID, ToolName: b.Name, ToolInput: compact(b.Arguments)}))
			}
		}
		switch m.StopReason {
		case "toolUse", "pending", "deferred":
		case "aborted":
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "interrupted", TurnEnd: true})
		case "error":
			// An interrupt shows up as an error (Pi 1.4).
			if strings.Contains(strings.ToLower(m.ErrorMessage), "abort") {
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "interrupted", Text: m.ErrorMessage, TurnEnd: true})
			} else {
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "api_error", Text: m.ErrorMessage, TurnEnd: true})
			}
		default:
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true})
		}
	case "toolResult":
		text, _ := content(m.Content)
		add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: m.ToolCallID, Text: text, IsError: m.IsError})
		// An image the agent looked at (its read tool takes images).
		for _, b := range images(m.Content) {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_IMAGE, Role: pb.Role_ROLE_USER, ToolUseId: m.ToolCallID, Image: agent.Image(b.Mime, b.Data)})
		}
	case "bashExecution":
		failed := m.ExitCode != nil && *m.ExitCode != 0
		id := "bash-" + entryID
		add(agent.Tool{Kind: pb.ToolKind_TOOL_KIND_RUN, Summary: m.Command}.Apply(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE,
			Role: pb.Role_ROLE_USER, ToolUseId: id, ToolName: "bash", ToolInput: m.Command}))
		add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: id, Text: m.Output, IsError: failed})
	case "custom":
		if t, _ := content(m.Content); m.Display && t != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "extension", Text: t})
		}
	}
}

// images decodes the image blocks of a message's content.
func images(raw json.RawMessage) []agent.Blob {
	var blocks []block
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	var out []agent.Blob
	for _, b := range blocks {
		if b.Type != "image" || b.Data == "" {
			continue
		}
		if data, err := base64.StdEncoding.DecodeString(b.Data); err == nil {
			out = append(out, agent.Blob{Mime: b.MimeType, Data: data})
		}
	}
	return out
}

// lineImages returns the images of a session entry, by blob id.
func lineImages(line []byte) map[string]agent.Blob {
	var e struct {
		Message *message `json:"message"`
	}
	if json.Unmarshal(line, &e) != nil || e.Message == nil {
		return nil
	}
	out := map[string]agent.Blob{}
	for _, b := range images(e.Message.Content) {
		out[agent.BlobID(b.Data)] = b
	}
	return out
}

// content reads a string or a list of text and image blocks.
func content(raw json.RawMessage) (text string, images int) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, 0
	}
	var blocks []block
	json.Unmarshal(raw, &blocks)
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "image":
			images++
		}
	}
	return strings.Join(parts, "\n"), images
}

// compact keeps JSON as written (json.Marshal would escape "&&").
func compact(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw)
	}
	return b.String()
}

func parseTime(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

var errNoHeader = errors.New("no session header")

// header is the first line of a session file.
type header struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Cwd  string `json:"cwd"`
}

func readHeader(path string) (*header, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var h header
	if json.Unmarshal(line, &h) != nil || h.Type != "session" || h.ID == "" {
		return nil, errNoHeader
	}
	return &h, nil
}
