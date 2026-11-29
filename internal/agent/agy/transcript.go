package agy

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/agent/jsonl"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const maxRecordBytes = 8 << 20

type step struct {
	Index    int             `json:"step_index"`
	Type     string          `json:"type"`
	Status   string          `json:"status"`
	Created  time.Time       `json:"created_at"`
	Content  json.RawMessage `json:"content"`
	Thinking string          `json:"thinking"`
	Model    string          `json:"model"`
	Calls    []toolCall      `json:"tool_calls"`
}

type toolCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

func parseLine(line []byte, off int64, meta *pb.SessionMeta) ([]*pb.Item, string) {
	var s step
	if json.Unmarshal(line, &s) != nil {
		return nil, ""
	}
	var items []*pb.Item
	add := func(item *pb.Item) {
		item.Source = jsonl.Source(off, len(items))
		if !s.Created.IsZero() {
			item.TsMs = s.Created.UnixMilli()
		}
		items = append(items, item)
	}
	var content, title string
	_ = json.Unmarshal(s.Content, &content)
	switch s.Type {
	case "USER_INPUT":
		content = userRequest(content)
		if content != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_USER, Text: content, TurnStart: true})
			if s.Index == 0 {
				head := strings.Join(strings.Fields(content), " ")
				title = head
				if utf8.RuneCountInString(head) > 80 {
					title = string([]rune(head)[:80]) + "…"
				}
			}
		}
	case "PLANNER_RESPONSE":
		if meta != nil && s.Model != "" {
			meta.Model = s.Model
			meta.Effort = ""
			for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
				if strings.HasSuffix(s.Model, "-"+effort) {
					meta.Effort = effort
					break
				}
			}
		}
		if s.Thinking != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_THINKING, Role: pb.Role_ROLE_ASSISTANT, Text: s.Thinking})
		}
		if content != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TEXT, Role: pb.Role_ROLE_ASSISTANT, Text: content})
		}
		for _, call := range s.Calls {
			if call.Name == "" {
				continue
			}
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT,
				ToolName: call.Name, ToolKind: toolKind(call.Name), Text: string(call.Args), ToolSummary: toolSummary(call.Args)})
		}
		if s.Status == "DONE" && len(s.Calls) == 0 && content != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true})
		}
	case "GENERIC":
		// Agy writes these as tool outputs without a call ID.
		if content != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_ASSISTANT, Text: content})
		}
	}
	return items, title
}

func toolSummary(args json.RawMessage) string {
	var hint struct {
		Path string
	}
	if json.Unmarshal(args, &hint) == nil && utf8.RuneCountInString(hint.Path) <= 200 {
		return hint.Path
	}
	return ""
}

func userRequest(s string) string {
	rest, ok := strings.CutPrefix(s, "<USER_REQUEST>\n")
	if !ok {
		return strings.TrimSpace(s)
	}
	if end := strings.LastIndex(rest, "\n</USER_REQUEST>"); end >= 0 {
		return rest[:end]
	}
	return ""
}

func toolKind(name string) pb.ToolKind {
	switch name {
	case "read_file", "list_directory", "view_file":
		return pb.ToolKind_TOOL_KIND_READ
	case "write_to_file", "replace_file_content", "multi_replace_file_content", "apply_patch":
		return pb.ToolKind_TOOL_KIND_EDIT
	case "run_command", "command":
		return pb.ToolKind_TOOL_KIND_RUN
	case "grep_search", "find_by_name", "codesearch":
		return pb.ToolKind_TOOL_KIND_SEARCH
	case "search_web", "read_url_content":
		return pb.ToolKind_TOOL_KIND_WEB
	default:
		return pb.ToolKind_TOOL_KIND_OTHER
	}
}
