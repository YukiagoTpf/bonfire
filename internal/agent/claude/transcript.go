// Package claude adapts Claude Code to Bonfire: transcript reading, hooks,
// and screen parsing (docs/architecture.md §5.3).
package claude

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/jsonl"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Transcript reads a Claude Code transcript incrementally.
type Transcript = jsonl.Reader

// OpenTranscript prepares to read path. If history matches the file, reading
// resumes at cursor; otherwise it starts from the beginning.
func OpenTranscript(path, history, cursor string) *Transcript {
	// The prefix changes when the hub must re-read every transcript: c2 for
	// background tasks ended by task id, c4 for starts read only from the
	// first line of a result of a tool that can leave one running.
	r := jsonl.Open(path, "c4", history, cursor, parseLine)
	r.Images = lineImages
	r.Branches = newBranches()
	return r
}

// ReadItemAt re-reads one item for its full text. source is Item.source
// ("o<offset>#<block>").
func ReadItemAt(path, source string) (*pb.Item, error) {
	return jsonl.ReadAt(path, source, parseLine)
}

// --- record parsing

type record struct {
	Type         string          `json:"type"`
	Subtype      string          `json:"subtype"`
	Timestamp    string          `json:"timestamp"`
	IsMeta       bool            `json:"isMeta"`
	IsSummary    bool            `json:"isCompactSummary"`
	IsSidechain  bool            `json:"isSidechain"`
	IsAPIError   bool            `json:"isApiErrorMessage"`
	TurnOrigin   string          `json:"turnOrigin"`
	PromptSource string          `json:"promptSource"`
	Message      *message        `json:"message"`
	AITitle      string          `json:"aiTitle"`
	CustomTitle  string          `json:"customTitle"`
	Content      json.RawMessage `json:"content"`
	RetryAttempt int             `json:"retryAttempt"`
	MaxRetries   int             `json:"maxRetries"`
	Error        json.RawMessage `json:"error"`
	Operation    string          `json:"operation"`
	Attachment   *attachment     `json:"attachment"`
	// The session's settings: the model asked for ("claude-opus-5-5[1m]"),
	// the thinking effort, the permission mode (on user records).
	RequestedModel  string `json:"requestedModel"`
	Effort          string `json:"effort"`
	PermissionMode  string `json:"permissionMode"`
	CompactMetadata *struct {
		Trigger    string `json:"trigger"`
		PreTokens  uint64 `json:"preTokens"`
		PostTokens uint64 `json:"postTokens"`
		DurationMs int64  `json:"durationMs"`
	} `json:"compactMetadata"`
}

// attachment is what Claude adds to the conversation besides messages; a
// queued_command is a message typed while it worked, taken in mid-turn.
type attachment struct {
	Type        string          `json:"type"`
	Prompt      json.RawMessage `json:"prompt"`
	CommandMode string          `json:"commandMode"`
	Origin      struct {
		Kind string `json:"kind"`
	} `json:"origin"`
}

type message struct {
	ID      string          `json:"id"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
	Model   string          `json:"model"`
	Usage   *struct {
		Input         uint64 `json:"input_tokens"`
		CacheCreation uint64 `json:"cache_creation_input_tokens"`
		CacheRead     uint64 `json:"cache_read_input_tokens"`
	} `json:"usage"`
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
func parseLine(line []byte, off int64, meta *pb.SessionMeta) (items []*pb.Item, title string) {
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
	if meta != nil {
		readMeta(&r, meta)
	}
	ts := parseTime(r.Timestamp)
	n := 0
	add := func(it *pb.Item) {
		it.TsMs = ts
		it.Source = jsonl.Source(off, n)
		n++
		items = append(items, it)
	}

	switch r.Type {
	case "ai-title":
		return nil, r.AITitle
	case "custom-title":
		return nil, r.CustomTitle
	case "queue-operation":
		// Messages typed while Claude works wait in its queue
		// (docs/protocol.md §6.5). Background task notifications queue up
		// the same way; they start with a tag.
		text := queueText(rawString(r.Content))
		if text == "" || strings.HasPrefix(text, "<") {
			return nil, ""
		}
		switch r.Operation {
		case "enqueue":
			add(marker("queue_add", text))
		case "remove", "popAll":
			// popAll: Up took every queued message back into the
			// prompt box, one record each.
			add(marker("queue_take", text))
		}
		// "dequeue" names no message; the queued prompt that follows does.
	case "attachment":
		if a := r.Attachment; a != nil && a.Type == "queued_command" && a.CommandMode == "prompt" && a.Origin.Kind == "human" {
			// Its images ride on it, not as steps: the apps show them in
			// its bubble.
			text, images := unwrapPasted(promptText(a.Prompt)), promptImages(a.Prompt)
			if len(images) > 0 {
				text = strings.TrimSpace(imageRef.ReplaceAllString(text, ""))
			}
			if text != "" || len(images) > 0 {
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: text, Attachments: images, Queued: true})
			}
		} else if a != nil && a.Type == "queued_command" {
			// A background-task notice taken in mid-turn: not shown.
			// TaskEnded is set when it closes the task; a Monitor event does not.
			if text := promptText(a.Prompt); strings.HasPrefix(strings.TrimSpace(text), "<task-notification>") {
				it := taskNotice(text)
				it.Kind = pb.ItemKind_ITEM_KIND_MARKER
				add(it)
			}
		}
	case "user":
		if r.IsMeta && r.TurnOrigin == "scheduled" && r.Message != nil {
			// A scheduled wakeup (/loop, ScheduleWakeup): Claude queued its
			// prompt a moment ago and takes it now. Not the user's words;
			// a line saying so starts the turn.
			text := unwrapPasted(promptText(r.Message.Content))
			add(marker("queue_take", text))
			it := notice("wakeup", text)
			it.TurnStart = true
			add(it)
			return items, ""
		}
		// The summary Claude writes after compacting is for the model; the
		// compact_boundary before it already says what happened.
		if r.IsMeta || r.IsSummary || r.Message == nil {
			return nil, ""
		}
		parseUser(&r, add)
	case "assistant":
		if r.Message == nil {
			return nil, ""
		}
		if r.IsAPIError {
			// Claude gave up on the turn: its words are the error, not an
			// answer (docs/protocol.md §6.8).
			for _, b := range contentBlocks(r.Message.Content) {
				if b.Type == "text" {
					it := notice("api_error", b.Text)
					it.ApiError = agent.ClassifyAPIError(b.Text, true)
					add(it)
				}
			}
			return items, ""
		}
		for _, b := range contentBlocks(r.Message.Content) {
			switch b.Type {
			case "thinking", "redacted_thinking":
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_THINKING, Role: pb.Role_ROLE_ASSISTANT, Text: b.Thinking})
			case "text":
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: b.Text})
			case "tool_use":
				add(describeTool(b.Name, b.Input).Apply(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT,
					ToolUseId: b.ID, ToolName: b.Name, ToolInput: compactJSON(b.Input)}))
			}
		}
	case "system":
		switch r.Subtype {
		case "turn_duration":
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true})
		case "compact_boundary":
			it := notice("compacted", rawString(r.Content))
			if c := r.CompactMetadata; c != nil {
				it.Compaction = &pb.Compaction{Manual: c.Trigger == "manual", TokensBefore: c.PreTokens, TokensAfter: c.PostTokens, DurationMs: c.DurationMs}
			}
			add(it)
		case "api_error":
			// Claude writes one line per retry; show the first and the last.
			if r.RetryAttempt <= 1 || r.RetryAttempt >= r.MaxRetries {
				it := notice("api_error", apiErrorText(r.Error))
				it.ApiError = agent.ClassifyAPIError(it.Text, r.MaxRetries > 0 && r.RetryAttempt >= r.MaxRetries)
				add(it)
			}
		case "local_command":
			// Newer versions write some commands and their output here
			// rather than as the user's.
			if s := rawString(r.Content); strings.Contains(s, "<command-name>") {
				add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: slashCommand(s), TurnStart: true})
			} else {
				add(commandOutput(s))
			}
		case "away_summary":
			add(notice("away_summary", rawString(r.Content)))
		}
	}
	return items, ""
}

var (
	effortSetRe = regexp.MustCompile(`Set effort level to (\w+)`)
	modelSetRe  = regexp.MustCompile("Set model to `?([^`<]+?)`?(?: for this session only)?</local-command-stdout>")
)

// Context windows: "[1m]" on the model asks for a million tokens.
const (
	contextWindow     = 200_000
	contextWindowLong = 1_000_000
)

// readMeta notes what a record says of the session's settings and use
// (docs/features.md §3.10).
func readMeta(r *record, m *pb.SessionMeta) {
	switch r.Type {
	case "user":
		if r.PermissionMode != "" {
			m.PermissionMode = r.PermissionMode
		}
		// /effort and /model say what they set.
		var s string
		if r.Message == nil || json.Unmarshal(r.Message.Content, &s) != nil || !strings.Contains(s, "<local-command-stdout>Set ") {
			return
		}
		if e := effortSetRe.FindStringSubmatch(s); e != nil {
			m.Effort = e[1]
		}
		if e := modelSetRe.FindStringSubmatch(s); e != nil {
			// "Opus 5.5 (1M context) (default)" as "Opus 5.5[1m]".
			name := strings.TrimSpace(strings.ReplaceAll(e[1], "(default)", ""))
			name, long := strings.CutSuffix(name, "(1M context)")
			m.Model, m.ContextWindow = strings.TrimSpace(name), contextWindow
			if long {
				m.Model, m.ContextWindow = m.Model+"[1m]", contextWindowLong
			}
		}
	case "assistant":
		msg := r.Message
		// Claude writes its own messages (an API error) as "<synthetic>".
		if msg == nil || msg.Model == "" || strings.HasPrefix(msg.Model, "<") {
			return
		}
		m.Model = msg.Model
		if r.RequestedModel != "" {
			m.Model = r.RequestedModel
		}
		if r.Effort != "" {
			m.Effort = r.Effort
		}
		m.ContextWindow = contextWindow
		if strings.HasSuffix(strings.ToLower(m.Model), "[1m]") {
			m.ContextWindow = contextWindowLong
		}
		// As Claude Code's status line counts it.
		if u := msg.Usage; u != nil {
			if n := u.Input + u.CacheCreation + u.CacheRead; n > 0 {
				m.ContextTokens = n
			}
		}
	case "system":
		if c := r.CompactMetadata; r.Subtype == "compact_boundary" && c != nil && c.PostTokens > 0 {
			m.ContextTokens = c.PostTokens
		}
	}
}

func parseUser(r *record, add func(*pb.Item)) {
	prompt := r.TurnOrigin == "human" || r.TurnOrigin == "sdk" ||
		(r.TurnOrigin == "" && r.PromptSource != "" && r.PromptSource != "system")
	queued := r.PromptSource == "queued"

	var s string
	if json.Unmarshal(r.Message.Content, &s) == nil {
		s = unwrapPasted(s)
		switch {
		case r.TurnOrigin == "task_notification":
			it := taskNotice(s)
			it.TurnStart = true
			add(it)
		case strings.HasPrefix(s, interruptedPrefix):
			it := notice("interrupted", "")
			it.TurnEnd = true
			add(it)
		case strings.Contains(s, "<command-name>"):
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: slashCommand(s), TurnStart: true})
		case strings.Contains(s, "<local-command-stdout>"):
			add(commandOutput(s))
		default:
			if queued {
				add(marker("queue_take", queueText(s)))
			}
			// Old transcripts have no turnOrigin: a plain string is a prompt.
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: s,
				TurnStart: prompt || (r.TurnOrigin == "" && r.PromptSource == ""), Queued: queued})
		}
		return
	}

	blocks := contentBlocks(r.Message.Content)
	var images []*pb.Item
	for _, b := range blocks {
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
			if queued && prompt {
				add(marker("queue_take", queueText(b.Text)))
			}
			text := unwrapPasted(b.Text)
			if hasImageBlock(blocks) {
				// Pasted images show as "[Image #1]" in the prompt; the
				// images themselves follow.
				text = strings.TrimSpace(imageRef.ReplaceAllString(text, ""))
			}
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: text, TurnStart: prompt, Queued: queued})
			prompt = false // one turn start per record
		case "image":
			images = append(images, imageItem(b, pb.Role_ROLE_USER))
		}
	}
	// After the prompt they came with, wherever they stand in the record.
	for _, img := range images {
		add(img)
	}
}

var imageRef = regexp.MustCompile(`\[Image #\d+\]`)

// queueText is a waiting message as the queue shows it: what was pasted,
// and its images as [图片] (they come with it once it is taken in).
func queueText(s string) string {
	return imageRef.ReplaceAllString(unwrapPasted(s), "[图片]")
}

// pastedTag marks text pasted into the prompt box, as Claude Code 2.1.3xx
// writes it: <pasted_content id="d87e">\n…\n</pasted_content id="d87e">.
var pastedTag = regexp.MustCompile(`(?s)<pasted_content id="([0-9a-zA-Z]*)">\n?(.*?)\n?</pasted_content(?: id="[0-9a-zA-Z]*")?>\n?`)

// unwrapPasted keeps what was pasted, without the tags around it.
func unwrapPasted(s string) string {
	if !strings.Contains(s, "<pasted_content") {
		return s
	}
	return strings.TrimSpace(pastedTag.ReplaceAllString(s, "$2"))
}

func hasImageBlock(blocks []block) bool {
	for _, b := range blocks {
		if b.Type == "image" {
			return true
		}
	}
	return false
}

// commandOutput is what a command Claude runs itself printed. A picker
// closed without a choice ("Cancelled", "Kept model as …") changed
// nothing: "unchanged", which the apps leave out.
func commandOutput(s string) *pb.Item {
	text := stripTags(s)
	if strings.TrimSuffix(text, ".") == "Cancelled" || strings.HasPrefix(text, "Kept ") {
		return notice("unchanged", text)
	}
	return notice("local_command", text)
}

func marker(kind, text string) *pb.Item {
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, NoticeKind: kind, Text: text}
}

// promptImages are a queued prompt's images, as attachments.
func promptImages(raw json.RawMessage) []*pb.Attachment {
	var out []*pb.Attachment
	for _, b := range contentBlocks(raw) {
		if b.Type != "image" {
			continue
		}
		if img := imageItem(b, pb.Role_ROLE_USER).GetImage(); img.GetBlobId() != "" {
			out = append(out, &pb.Attachment{BlobId: img.BlobId, Mime: img.Mime, Size: img.Size, Width: img.Width, Height: img.Height})
		}
	}
	return out
}

// promptText is a queued prompt's text: a string, or the text of its blocks.
func promptText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []string
	for _, b := range contentBlocks(raw) {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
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
	if data := imageData(b); data != nil {
		img = agent.Image(b.Source.MediaType, data)
	} else if b.Source != nil {
		img.Mime = b.Source.MediaType
	}
	return &pb.Item{Kind: pb.ItemKind_ITEM_KIND_IMAGE, Role: role, Image: img}
}

// imageData decodes an image block's inline bytes; nil for images given
// by URL or not readable.
func imageData(b block) []byte {
	if b.Source == nil || b.Source.Data == "" {
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(b.Source.Data)
	if err != nil {
		return nil
	}
	return data
}

// lineImages returns the bytes of the images in a record: the user's and
// those in tool results.
func lineImages(line []byte) map[string]agent.Blob {
	var r record
	if json.Unmarshal(line, &r) != nil {
		return nil
	}
	out := map[string]agent.Blob{}
	keep := func(b block) {
		if data := imageData(b); data != nil {
			out[agent.BlobID(data)] = agent.Blob{Mime: b.Source.MediaType, Data: data}
		}
	}
	var content json.RawMessage
	switch {
	case r.Message != nil:
		content = r.Message.Content
	case r.Attachment != nil && r.Attachment.Type == "queued_command":
		// A message taken in mid-turn.
		content = r.Attachment.Prompt
	default:
		return nil
	}
	for _, b := range contentBlocks(content) {
		switch b.Type {
		case "image":
			keep(b)
		case "tool_result":
			for _, c := range contentBlocks(b.Content) {
				if c.Type == "image" {
					keep(c)
				}
			}
		}
	}
	return out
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

// monitorExpired is Claude Code's terminal Monitor event: no <status>, no
// tool-use-id, only this wording in <event>.
func monitorExpired(event string) bool {
	return strings.HasPrefix(strings.TrimSpace(event), "[Monitor expired")
}

// taskNotice reads a background task's notification: the agent's summary,
// the native task id, the tool call that started it (tool_use_id), and
// whether this notice ends the task (docs/protocol.md §6.7).
func taskNotice(s string) *pb.Item {
	tag := func(name string) string {
		_, rest, ok := strings.Cut(s, "<"+name+">")
		if !ok {
			return ""
		}
		v, _, _ := strings.Cut(rest, "</"+name+">")
		return strings.TrimSpace(v)
	}
	it := notice("task_notification", tag("summary"))
	if it.Text == "" {
		it.Text = stripTags(s)
	}
	it.ToolUseId = tag("tool-use-id")
	it.TaskId = tag("task-id")
	status := tag("status")
	it.IsError = status == "failed"
	it.TaskEnded = status != "" || monitorExpired(tag("event"))
	if (status == "killed" || status == "stopped") &&
		!strings.Contains(strings.ToLower(it.Text), "killed") &&
		!strings.Contains(strings.ToLower(it.Text), "stopped") {
		it.Text = strings.TrimSpace(status + " " + it.Text)
	}
	return it
}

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
