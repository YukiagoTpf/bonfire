// Package claude adapts Claude Code to Bonfire: transcript reading, hooks,
// and screen parsing (docs/architecture.md §5.3).
package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Batch is what one Read returns.
type Batch struct {
	Items []*pb.Item
	// Latest session title seen in this batch, if any.
	Title string
	// Byte offset after the last complete line read so far.
	Cursor string
	// The file was replaced or truncated; Items start from the beginning.
	Reset bool
}

// Transcript reads a Claude Code transcript (one JSON record per line)
// incrementally. Claude only appends to it.
type Transcript struct {
	Path    string
	offset  int64
	history string
}

// OpenTranscript prepares to read path. If history matches the file, reading
// resumes at cursor; otherwise it starts from the beginning.
func OpenTranscript(path, history, cursor string) *Transcript {
	t := &Transcript{Path: path, history: history}
	if off, err := strconv.ParseInt(cursor, 10, 64); err == nil && history != "" {
		t.offset = off
	}
	return t
}

// History identifies the file's content; it changes if the file is replaced.
func (t *Transcript) History() string { return t.history }

// Cursor is the byte offset of the next unread line.
func (t *Transcript) Cursor() string { return strconv.FormatInt(t.offset, 10) }

// Read returns the records appended since the last call, up to roughly
// budget bytes of complete lines. A trailing partial line is left for later.
func (t *Transcript) Read(budget int64) (*Batch, error) {
	f, err := os.Open(t.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	batch := &Batch{}
	first, err := readFirstLine(f)
	if err != nil {
		return nil, err
	}
	if first == nil {
		return batch, nil // empty file
	}
	hist := fmt.Sprintf("c1-%08x", crc32.ChecksumIEEE(first))
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if hist != t.history || st.Size() < t.offset {
		batch.Reset = t.history != "" || t.offset != 0
		t.history, t.offset = hist, 0
	}

	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(f, 256<<10)
	var read int64
	for read < budget {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break // partial or no line: wait for the rest
		}
		if err != nil {
			return nil, err
		}
		off := t.offset
		t.offset += int64(len(line))
		read += int64(len(line))
		items, title := parseLine(bytes.TrimSpace(line), off)
		batch.Items = append(batch.Items, items...)
		if title != "" {
			batch.Title = title
		}
	}
	batch.Cursor = t.Cursor()
	return batch, nil
}

func readFirstLine(f *os.File) ([]byte, error) {
	r := bufio.NewReader(f)
	line, err := r.ReadBytes('\n')
	if errors.Is(err, io.EOF) {
		return nil, nil // no complete first line yet
	}
	if _, serr := f.Seek(0, io.SeekStart); serr != nil {
		return nil, serr
	}
	return line, err
}

// ReadItemAt re-reads the line at a byte offset, for full text on demand.
// source is Item.source ("o<offset>#<block>").
func ReadItemAt(path, source string) (*pb.Item, error) {
	var off int64
	var block int
	if _, err := fmt.Sscanf(source, "o%d#%d", &off, &block); err != nil {
		return nil, fmt.Errorf("bad source %q", source)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	items, _ := parseLine(bytes.TrimSpace(line), off)
	for _, it := range items {
		if it.Source == source {
			return it, nil
		}
	}
	return nil, fmt.Errorf("no item at %s", source)
}

// --- record parsing

type record struct {
	Type         string          `json:"type"`
	Subtype      string          `json:"subtype"`
	Timestamp    string          `json:"timestamp"`
	IsMeta       bool            `json:"isMeta"`
	IsSidechain  bool            `json:"isSidechain"`
	TurnOrigin   string          `json:"turnOrigin"`
	PromptSource string          `json:"promptSource"`
	Message      *message        `json:"message"`
	AITitle      string          `json:"aiTitle"`
	CustomTitle  string          `json:"customTitle"`
	Content      json.RawMessage `json:"content"`
	RetryAttempt int             `json:"retryAttempt"`
	MaxRetries   int             `json:"maxRetries"`
	Error        json.RawMessage `json:"error"`
}

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	ToolName  string          `json:"tool_name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
	Source    *struct {
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	} `json:"source"`
}

const interruptedPrefix = "[Request interrupted by user"

// parseLine turns one transcript record into items. off is the line's byte
// offset, used for Item.source.
func parseLine(line []byte, off int64) (items []*pb.Item, title string) {
	if len(line) == 0 {
		return nil, ""
	}
	var r record
	if err := json.Unmarshal(line, &r); err != nil {
		return nil, ""
	}
	if r.IsSidechain {
		return nil, ""
	}
	ts := parseTime(r.Timestamp)
	n := 0
	add := func(it *pb.Item) {
		it.TsMs = ts
		it.Source = fmt.Sprintf("o%d#%d", off, n)
		n++
		items = append(items, it)
	}

	switch r.Type {
	case "ai-title":
		return nil, r.AITitle
	case "custom-title":
		return nil, r.CustomTitle
	case "user":
		if r.IsMeta || r.Message == nil {
			return nil, ""
		}
		parseUser(&r, add)
	case "assistant":
		if r.Message == nil {
			return nil, ""
		}
		for _, b := range contentBlocks(r.Message.Content) {
			switch b.Type {
			case "thinking", "redacted_thinking":
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_THINKING, Role: pb.Role_ROLE_ASSISTANT, Text: b.Thinking})
			case "text":
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: b.Text})
			case "tool_use":
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT,
					ToolUseId: b.ID, ToolName: b.Name, ToolInput: compactJSON(b.Input)})
			}
		}
	case "system":
		switch r.Subtype {
		case "turn_duration":
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true})
		case "compact_boundary":
			add(notice("compacted", rawString(r.Content)))
		case "api_error":
			// Claude writes one line per retry; show the first and the last.
			if r.RetryAttempt <= 1 || r.RetryAttempt >= r.MaxRetries {
				add(notice("api_error", apiErrorText(r.Error)))
			}
		case "local_command":
			add(notice("local_command", stripTags(rawString(r.Content))))
		case "away_summary":
			add(notice("away_summary", rawString(r.Content)))
		}
	}
	return items, ""
}

func parseUser(r *record, add func(*pb.Item)) {
	prompt := r.TurnOrigin == "human" || r.TurnOrigin == "sdk" ||
		(r.TurnOrigin == "" && r.PromptSource != "" && r.PromptSource != "system")
	queued := r.PromptSource == "queued"

	var s string
	if json.Unmarshal(r.Message.Content, &s) == nil {
		switch {
		case r.TurnOrigin == "task_notification":
			it := notice("task_notification", stripTags(s))
			it.TurnStart = true
			add(it)
		case strings.HasPrefix(s, interruptedPrefix):
			it := notice("interrupted", "")
			it.TurnEnd = true
			add(it)
		case strings.Contains(s, "<command-name>"):
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: slashCommand(s), TurnStart: true})
		case strings.Contains(s, "<local-command-stdout>"):
			add(notice("local_command", stripTags(s)))
		default:
			// Old transcripts have no turnOrigin: a plain string is a prompt.
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: s,
				TurnStart: prompt || (r.TurnOrigin == "" && r.PromptSource == ""), Queued: queued})
		}
		return
	}

	for _, b := range contentBlocks(r.Message.Content) {
		switch b.Type {
		case "tool_result":
			text, images := toolResultContent(b.Content)
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER,
				ToolUseId: b.ToolUseID, Text: text, IsError: b.IsError})
			for _, img := range images {
				img.ToolUseId = b.ToolUseID
				add(img)
			}
		case "text":
			if strings.HasPrefix(b.Text, interruptedPrefix) {
				it := notice("interrupted", "")
				it.TurnEnd = true
				add(it)
				continue
			}
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: b.Text, TurnStart: prompt, Queued: queued})
			prompt = false // one turn start per record
		case "image":
			add(imageItem(b, pb.Role_ROLE_USER))
		}
	}
}

func notice(kind, text string) *pb.Item {
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: kind, Text: text}
}

func contentBlocks(raw json.RawMessage) []block {
	var bs []block
	if json.Unmarshal(raw, &bs) != nil {
		return nil
	}
	return bs
}

func toolResultContent(raw json.RawMessage) (string, []*pb.Item) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	var texts []string
	var images []*pb.Item
	for _, b := range contentBlocks(raw) {
		switch b.Type {
		case "text":
			texts = append(texts, b.Text)
		case "image":
			images = append(images, imageItem(b, pb.Role_ROLE_USER))
		case "tool_reference":
			texts = append(texts, "→ "+b.ToolName)
		}
	}
	return strings.Join(texts, "\n"), images
}

func imageItem(b block, role pb.Role) *pb.Item {
	img := &pb.Image{}
	if b.Source != nil {
		img.Mime = b.Source.MediaType
		img.Size = uint64(len(b.Source.Data) * 3 / 4) // decoded size of the base64 data
	}
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_IMAGE, Role: role, Image: img}
}

func compactJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil {
		return string(raw)
	}
	return buf.String()
}

// rawString accepts a JSON string or anything else (returned as JSON text).
func rawString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func apiErrorText(raw json.RawMessage) string {
	var e struct {
		Formatted string `json:"formatted"`
		Message   string `json:"message"`
	}
	if json.Unmarshal(raw, &e) == nil {
		if e.Formatted != "" {
			return e.Formatted
		}
		if e.Message != "" {
			return e.Message
		}
	}
	return rawString(raw)
}

var (
	tagRe     = regexp.MustCompile(`</?[a-z][a-z0-9-]*>`)
	cmdNameRe = regexp.MustCompile(`<command-name>(.*?)</command-name>`)
	cmdArgsRe = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
)

func stripTags(s string) string { return strings.TrimSpace(tagRe.ReplaceAllString(s, "")) }

func slashCommand(s string) string {
	name := ""
	if m := cmdNameRe.FindStringSubmatch(s); m != nil {
		name = strings.TrimSpace(m[1])
	}
	if m := cmdArgsRe.FindStringSubmatch(s); m != nil && strings.TrimSpace(m[1]) != "" {
		return name + " " + strings.TrimSpace(m[1])
	}
	return name
}

func parseTime(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}
