// Package codex adapts Codex to Bonfire: transcript reading, session
// identification and screen parsing. The first version injects no hooks
// (docs/architecture.md §5.3): dialogs are answered from the screen.
package codex

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/jsonl"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Transcript reads a Codex rollout file
// (~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl).
type Transcript struct {
	*jsonl.Reader
	titled bool
	// efforts, if set, tells the efforts a model offers.
	efforts func(model string) []string
}

// OpenTranscript prepares to read path. If history matches the file, reading
// resumes at cursor; otherwise it starts from the beginning.
func OpenTranscript(path, history, cursor string) *Transcript {
	s := &steering{}
	segs, err := chain(path) // after going back, several files (forks.go)
	if err != nil {
		segs = []segment{{path: path, to: -1}}
	}
	r := jsonl.Open(path, historyPrefix(path, segs), history, cursor, s.parse)
	if len(segs) > 1 {
		r.Open = func() (jsonl.File, error) { return openChain(segs) }
	}
	r.Images = s.images
	return &Transcript{Reader: r}
}

// Read returns new items. The session's title is its first prompt, as
// Codex records no title of its own.
func (t *Transcript) Read(budget int64) (*agent.Batch, error) {
	b, err := t.Reader.Read(budget)
	if err != nil {
		return nil, err
	}
	if !t.titled {
		if title := firstPrompt(t.Path); title != "" {
			b.Title, t.titled = title, true
		}
	}
	if m := b.Meta; m != nil && m.Model != "" && t.efforts != nil {
		m.Efforts = t.efforts(m.Model)
	}
	return b, nil
}

// ReadItemAt re-reads one item for its full text.
func ReadItemAt(path, source string) (*pb.Item, error) {
	segs, err := chain(path)
	if err != nil {
		return nil, err
	}
	f, err := openChain(segs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return jsonl.ReadAtFile(f, source, parseLine)
}

// firstPrompt returns the first user message, shortened to a title.
func firstPrompt(path string) string {
	segs, err := chain(path)
	if err != nil {
		return ""
	}
	f, err := openChain(segs)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for n := 0; sc.Scan() && n < 200; n++ {
		items, _ := parseLine(sc.Bytes(), 0, nil)
		for _, it := range items {
			if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
				return title(it.Text)
			}
		}
	}
	return ""
}

func title(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 60 {
		s = string([]rune(s)[:59]) + "…"
	}
	return s
}

type record struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type event struct {
	Type   string          `json:"type"`
	Item   json.RawMessage `json:"item"`
	Reason string          `json:"reason"`
	// token_count
	Info *struct {
		Last struct {
			Total uint64 `json:"total_tokens"`
		} `json:"last_token_usage"`
		Window uint64 `json:"model_context_window"`
	} `json:"info"`
	RateLimits *struct {
		Primary   *rateLimit `json:"primary"`
		Secondary *rateLimit `json:"secondary"`
		Plan      string     `json:"plan_type"`
	} `json:"rate_limits"`
}

type rateLimit struct {
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes uint32  `json:"window_minutes"`
	ResetsAt      int64   `json:"resets_at"` // Unix seconds
}

// approval is a turn's approval policy: a name ("on-request"), or since
// Codex 0.166 an object named by its one key ({"granular": {...}}).
type approval string

func (a *approval) UnmarshalJSON(b []byte) error {
	var name string
	if json.Unmarshal(b, &name) == nil {
		*a = approval(name)
		return nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(b, &obj); err != nil {
		return err
	}
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		*a = approval(k)
		break
	}
	return nil
}

// turnContext is the settings a turn runs with.
type turnContext struct {
	Model    string   `json:"model"`
	Effort   string   `json:"effort"`
	Approval approval `json:"approval_policy"`
	Sandbox  struct {
		Type string `json:"type"`
	} `json:"sandbox_policy"`
	// "auto_review" when Codex reviews approvals itself (Approve for me).
	Reviewer string `json:"approvals_reviewer"`
}

type text struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// item is a completed item as the TUI shows it (event_msg/item_completed).
type item struct {
	Type        string   `json:"type"`
	ID          string   `json:"id"`
	Content     []text   `json:"content"`
	SummaryText []string `json:"summary_text"`
	// CommandExecution
	Command   []string `json:"command"`
	ParsedCmd []struct {
		Type string `json:"type"` // read, search, list_files, unknown
		Cmd  string `json:"cmd"`
		Name string `json:"name"`
		Path string `json:"path"`
	} `json:"parsed_cmd"`
	Status           string `json:"status"`
	AggregatedOutput string `json:"aggregated_output"`
	ExitCode         *int   `json:"exit_code"`
	// McpToolCall
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Result    *struct {
		Content []text `json:"content"`
		IsError bool   `json:"isError"`
	} `json:"result"`
	// Extension (web search)
	Kind    string `json:"kind"`
	Query   string `json:"query"`
	Results []struct {
		Title string `json:"title"`
		URL   string `json:"url"`
	} `json:"results"`
	// ImageView
	Path string `json:"path"`
	// FileChange: path → {type: add|delete|update, content, unified_diff}
	Changes map[string]struct {
		Type        string `json:"type"`
		Content     string `json:"content"`
		UnifiedDiff string `json:"unified_diff"`
		MovePath    string `json:"move_path"`
	} `json:"changes"`
}

// steering follows a rollout's turns to tell the user messages Codex takes
// in while it works: Enter while it works "steers" the turn, and the
// message is recorded in the same turn as one more user message, with no
// mark (docs/features.md §3.2). The second and later user messages of a
// turn are marked queued, so they show as taken in mid-turn.
//
// It also carries the images a prompt came with. Codex writes them, as it
// sent them, into the model's copy of the message (a response_item), and
// then the message as the user wrote it (item_completed), "[Image #1]"
// where each image went: the images follow the prompt's words.
type steering struct {
	inTurn, prompted bool
	pending          []agent.Blob          // images of the next prompt
	blobs            map[string]agent.Blob // of the line just parsed
	bg               bgTracker             // background terminals (background.go)
}

func (s *steering) parse(line []byte, off int64, meta *pb.SessionMeta) ([]*pb.Item, string) {
	if imgs := promptImages(line); imgs != nil {
		s.pending = imgs
		return nil, ""
	}
	items, title := parseLine(line, off, meta)
	for i, it := range items {
		if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER && len(s.pending) > 0 {
			var imgs []*pb.Item
			s.blobs = map[string]agent.Blob{}
			for k, b := range s.pending {
				img := agent.Image(b.Mime, b.Data)
				s.blobs[img.BlobId] = b
				imgs = append(imgs, &pb.Item{Kind: pb.ItemKind_ITEM_KIND_IMAGE, Role: pb.Role_ROLE_USER, Image: img,
					TsMs: it.TsMs, Source: fmt.Sprintf("%s.i%d", it.Source, k)})
			}
			s.pending = nil
			items = slices.Insert(items, i+1, imgs...)
			break
		}
	}
	for _, it := range items {
		switch {
		case it.TurnStart:
			s.inTurn, s.prompted = true, false
		case it.TurnEnd:
			s.inTurn = false
		case it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER:
			if s.inTurn && s.prompted {
				it.Queued = true
			}
			s.prompted = true
		}
	}
	return s.bg.see(line, off, items), title
}

// images hands over the images of the line just parsed.
func (s *steering) images([]byte) map[string]agent.Blob {
	b := s.blobs
	s.blobs = nil
	return b
}

var imageRef = regexp.MustCompile(`\[Image #\d+\]`)

// promptImages reads the images of a user's message in the model's copy
// (data: URLs); nil for any other line.
func promptImages(line []byte) []agent.Blob {
	if !bytes.Contains(line, []byte(`"input_image"`)) || !bytes.Contains(line, []byte(`"response_item"`)) {
		return nil
	}
	var r struct {
		Type    string `json:"type"`
		Payload struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			Content []struct {
				Type     string `json:"type"`
				ImageURL string `json:"image_url"`
			} `json:"content"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &r) != nil || r.Type != "response_item" || r.Payload.Type != "message" || r.Payload.Role != "user" {
		return nil
	}
	var out []agent.Blob
	for _, c := range r.Payload.Content {
		if c.Type != "input_image" {
			continue
		}
		head, data, ok := strings.Cut(c.ImageURL, ",")
		mime, b64 := strings.CutPrefix(head, "data:")
		mime, base := strings.CutSuffix(mime, ";base64")
		if !ok || !b64 || !base {
			continue
		}
		if raw, err := base64.StdEncoding.DecodeString(data); err == nil {
			out = append(out, agent.Blob{Mime: mime, Data: raw})
		}
	}
	return out
}

// questionReplyTag starts the user message that answers a question Codex
// asked (request_user_input): the tag, then JSON with the questions and
// the answers.
const questionReplyTag = "<send_user_message_question_reply>"

// questionReply shows an answer to Codex's question as the user's words,
// quoting the question as the apps quote an answer: 「question」 then the
// answer.
func questionReply(s string) string {
	var qs []struct {
		Question string          `json:"question"`
		Answer   json.RawMessage `json:"answer"`
	}
	body := strings.TrimSpace(strings.TrimPrefix(s, questionReplyTag))
	body = strings.TrimSpace(strings.TrimSuffix(body, questionReplyEnd))
	if json.Unmarshal([]byte(body), &qs) != nil || len(qs) == 0 {
		return body
	}
	var out []string
	for _, q := range qs {
		var answer string
		var list []string
		switch {
		case json.Unmarshal(q.Answer, &answer) == nil:
		case json.Unmarshal(q.Answer, &list) == nil:
			answer = strings.Join(list, "、")
		default:
			answer = compact(q.Answer)
		}
		question, _, _ := strings.Cut(strings.TrimSpace(q.Question), "\n")
		if r := []rune(question); len(r) > 60 {
			question = string(r[:59]) + "…"
		}
		if question != "" {
			out = append(out, "「"+question+"」\n"+answer)
		} else {
			out = append(out, answer)
		}
	}
	return strings.Join(out, "\n\n")
}

// parseLine turns one rollout record into items. Turns are marked by
// task_started and task_complete (or turn_aborted); content comes from the
// completed items, which are what the TUI shows. The model-level records
// (response_item) repeat the same content and are skipped.
func parseLine(line []byte, off int64, meta *pb.SessionMeta) ([]*pb.Item, string) {
	var r record
	if json.Unmarshal(line, &r) != nil {
		return nil, ""
	}
	ts := parseTime(r.Timestamp)
	var items []*pb.Item
	add := func(it *pb.Item) {
		it.TsMs, it.Source = ts, jsonl.Source(off, len(items))
		items = append(items, it)
	}
	switch r.Type {
	case "turn_context":
		var c turnContext
		if meta != nil && json.Unmarshal(r.Payload, &c) == nil {
			setIf(&meta.Model, c.Model)
			setIf(&meta.Effort, c.Effort)
			if c.Approval != "" || c.Sandbox.Type != "" {
				meta.PermissionMode = string(c.Approval) + ":" + c.Sandbox.Type
				if c.Reviewer == "auto_review" {
					meta.PermissionMode += ":auto_review"
				}
			}
		}
		return nil, ""
	case "compacted":
		add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "compacted", Text: "Conversation compacted"})
		return items, ""
	case "response_item":
		// Only the plan, which no completed item shows (plan.go).
		planItems(r.Payload, add)
		return items, ""
	case "event_msg":
	default:
		return nil, ""
	}
	var e event
	if json.Unmarshal(r.Payload, &e) != nil {
		return nil, ""
	}
	switch e.Type {
	case "token_count":
		if meta != nil {
			readUsage(&e, ts, meta)
		}
	case "task_started":
		add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnStart: true})
	case "task_complete":
		add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true})
	case "turn_aborted":
		add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_NOTICE, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "interrupted", Text: e.Reason, TurnEnd: true})
	case "item_completed":
		var it item
		if json.Unmarshal(e.Item, &it) == nil {
			parseItem(&it, e.Item, add)
		}
	}
	return items, ""
}

func setIf(dst *string, v string) {
	if v != "" {
		*dst = v
	}
}

// readUsage notes the context a response left and the account's limits.
func readUsage(e *event, ts int64, m *pb.SessionMeta) {
	if i := e.Info; i != nil {
		if i.Last.Total > 0 {
			m.ContextTokens = i.Last.Total
		}
		if i.Window > 0 {
			m.ContextWindow = i.Window
		}
	}
	rl := e.RateLimits
	if rl == nil {
		return
	}
	var quotas []*pb.Quota
	for _, l := range []*rateLimit{rl.Primary, rl.Secondary} {
		if l == nil || l.WindowMinutes == 0 {
			continue
		}
		quotas = append(quotas, &pb.Quota{
			Agent: "codex", WindowMinutes: l.WindowMinutes, UsedPercent: l.UsedPercent,
			ResetsAtMs: l.ResetsAt * 1000, Plan: rl.Plan, UpdatedAtMs: ts,
		})
	}
	if len(quotas) > 0 {
		m.Quotas = quotas
	}
}

func parseItem(it *item, raw json.RawMessage, add func(*pb.Item)) {
	switch it.Type {
	case "UserMessage":
		t := joinText(it.Content)
		if slices.ContainsFunc(it.Content, func(c text) bool { return c.Type == "local_image" }) {
			// "[Image #1]" where an image went; the images follow.
			t = strings.TrimSpace(imageRef.ReplaceAllString(t, ""))
		}
		if strings.HasPrefix(t, questionReplyTag) {
			// Always mid-turn: the turn waited for this answer.
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: questionReply(t), Queued: true})
		} else if t != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: t})
		}
	case "AgentMessage":
		if t := joinText(it.Content); t != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: t})
		}
	case "Reasoning":
		add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_THINKING, Role: pb.Role_ROLE_ASSISTANT, Text: strings.Join(it.SummaryText, "\n")})
	case "CommandExecution":
		failed := it.Status == "failed" || (it.ExitCode != nil && *it.ExitCode != 0)
		tool(add, it.ID, "exec", commandLine(it), it.AggregatedOutput, failed, describeCommand(it))
	case "FileChange":
		// One call per file, in a stable order.
		paths := make([]string, 0, len(it.Changes))
		for p := range it.Changes {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		failed := it.Status == "failed" || it.Status == "declined"
		for i, p := range paths {
			c := it.Changes[p]
			t := agent.Tool{Kind: pb.ToolKind_TOOL_KIND_EDIT, Summary: p, Path: p}
			switch c.Type {
			case "add":
				t.Added, t.Diff = agent.Lines(c.Content), agent.AddedDiff(c.Content)
			case "delete":
				t.Removed, t.Diff = agent.Lines(c.Content), agent.RemovedDiff(c.Content)
			default:
				t.Added, t.Removed = agent.DiffDelta(c.UnifiedDiff)
				t.Diff = agent.UnifiedDiff(c.UnifiedDiff)
			}
			input := c.UnifiedDiff
			if input == "" {
				input = c.Content
			}
			id := it.ID
			if i > 0 {
				id = fmt.Sprintf("%s#%d", it.ID, i)
			}
			tool(add, id, "apply_patch", input, "", failed, t)
		}
	case "McpToolCall":
		var out string
		failed := it.Status == "failed"
		if it.Result != nil {
			out, failed = joinText(it.Result.Content), failed || it.Result.IsError
		}
		tool(add, it.ID, it.Server+"."+it.Tool, compact(it.Arguments), out, failed,
			agent.Tool{Kind: pb.ToolKind_TOOL_KIND_OTHER, Summary: it.Server + "." + it.Tool})
	case "Extension":
		var lines []string
		for _, r := range it.Results {
			lines = append(lines, r.Title+" — "+r.URL)
		}
		tool(add, it.ID, it.Kind, it.Query, strings.Join(lines, "\n"), false, agent.Tool{Kind: pb.ToolKind_TOOL_KIND_WEB, Summary: it.Query})
	case "ImageView":
		path := strings.TrimPrefix(it.Path, "file://")
		add(agent.Tool{Kind: pb.ToolKind_TOOL_KIND_READ, Summary: path, Path: path}.Apply(&pb.Item{
			Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: it.ID, ToolName: "view_image", ToolInput: path}))
	default:
		// Kinds we do not know yet still show, as a generic tool call.
		add(agent.Tool{Kind: pb.ToolKind_TOOL_KIND_OTHER, Summary: strings.ToLower(it.Type)}.Apply(&pb.Item{
			Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: it.ID,
			ToolName: strings.ToLower(it.Type), ToolInput: compact(raw)}))
	}
}

func tool(add func(*pb.Item), id, name, input, output string, failed bool, t agent.Tool) {
	add(t.Apply(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT, ToolUseId: id, ToolName: name, ToolInput: input}))
	add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_USER, ToolUseId: id, Text: output, IsError: failed})
}

// describeCommand says what a command does, from Codex's own parse: only
// reading files, searching, or anything else.
func describeCommand(it *item) agent.Tool {
	t := agent.Tool{Kind: pb.ToolKind_TOOL_KIND_RUN, Summary: commandLine(it)}
	if len(it.ParsedCmd) == 0 {
		return t
	}
	kind := pb.ToolKind_TOOL_KIND_UNSPECIFIED
	for _, p := range it.ParsedCmd {
		k := pb.ToolKind_TOOL_KIND_RUN
		switch p.Type {
		case "read":
			k = pb.ToolKind_TOOL_KIND_READ
		case "search", "list_files":
			k = pb.ToolKind_TOOL_KIND_SEARCH
		}
		if kind != pb.ToolKind_TOOL_KIND_UNSPECIFIED && kind != k {
			return t // a mix counts as running a command
		}
		kind = k
	}
	t.Kind = kind
	if kind == pb.ToolKind_TOOL_KIND_READ && len(it.ParsedCmd) == 1 {
		t.Path = firstNonEmpty(it.ParsedCmd[0].Path, it.ParsedCmd[0].Name)
	}
	return t
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// commandLine is the command as typed: the parsed commands, or the shell's
// -c argument.
func commandLine(it *item) string {
	var parts []string
	for _, p := range it.ParsedCmd {
		if p.Cmd != "" {
			parts = append(parts, p.Cmd)
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, " && ")
	}
	if n := len(it.Command); n > 0 {
		return it.Command[n-1]
	}
	return ""
}

func joinText(ts []text) string {
	var parts []string
	for _, t := range ts {
		if s := strings.TrimSpace(t.Text); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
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
