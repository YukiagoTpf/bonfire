package agy

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/jsonl"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	maxRecordBytes        = 8 << 20
	resultSourceSeparator = "/call/"
)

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

// Native Agy records output in GENERIC steps without an ID. Pair those with
// the preceding planner's calls in order. The reader's pre-scan restores
// the pending calls when a cursor lands between the planner and its results.
type toolPairing struct {
	pending  []string
	resultID string
	offset   int64
}

func (p *toolPairing) Reset() { *p = toolPairing{} }

func (p *toolPairing) See(line []byte, off int64) int64 {
	p.resultID, p.offset = "", off
	var record struct {
		Type  string `json:"type"`
		Calls []struct {
			Name string `json:"name"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal(line, &record) != nil {
		p.pending = nil
		return -1
	}
	switch record.Type {
	case "GENERIC":
		if len(p.pending) > 0 {
			p.resultID, p.pending = p.pending[0], p.pending[1:]
		}
	case "PLANNER_RESPONSE":
		p.pending = make([]string, len(record.Calls))
		for i, call := range record.Calls {
			if call.Name != "" {
				p.pending[i] = toolCallID(off, i)
			}
		}
	default:
		p.pending = nil
	}
	return -1 // Agy's log is linear.
}

func (p *toolPairing) parseLine(line []byte, off int64, meta *pb.SessionMeta) ([]*pb.Item, string) {
	var callID string
	if p.offset == off {
		callID = p.resultID
	}
	items, title := parseLine(line, off, meta, callID)
	if callID != "" && len(items) == 1 && items[0].Kind == pb.ItemKind_ITEM_KIND_TOOL_RESULT {
		// SourceItemFull rereads just the result line.
		items[0].Source += resultSourceSeparator + callID
	}
	return items, title
}

func toolCallID(off int64, index int) string {
	return fmt.Sprintf("agy-%d-%d", off, index)
}

func parseLine(line []byte, off int64, meta *pb.SessionMeta, resultID string) ([]*pb.Item, string) {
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
		for i, call := range s.Calls {
			if call.Name == "" {
				continue
			}
			path, summary := toolDetails(call.Args)
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, Role: pb.Role_ROLE_ASSISTANT,
				ToolUseId: toolCallID(off, i), ToolName: call.Name, ToolKind: toolKind(call.Name),
				ToolInput: string(call.Args), FilePath: path, ToolSummary: summary})
		}
		if s.Status == "DONE" && len(s.Calls) == 0 && content != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, TurnEnd: true})
		}
	case "GENERIC":
		if content != "" || resultID != "" {
			add(&pb.Item{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Role: pb.Role_ROLE_ASSISTANT,
				ToolUseId: resultID, Text: content, IsError: toolFailed(s.Status, content)})
		}
	}
	return items, title
}

func toolDetails(args json.RawMessage) (path, summary string) {
	var hint struct {
		Path        string
		CommandLine string
	}
	if json.Unmarshal(args, &hint) != nil {
		return "", ""
	}
	summary = agent.Brief(hint.Path, 200)
	if summary == "" {
		summary = agent.Brief(hint.CommandLine, 200)
	}
	return hint.Path, summary
}

func toolFailed(status, output string) bool {
	switch status {
	case "ERROR", "FAILED", "CANCELLED", "CANCELED", "ABORTED":
		return true
	}
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Created At:") || strings.HasPrefix(line, "Completed At:") {
			continue
		}
		if code, ok := strings.CutPrefix(line, "Command exited with code "); ok {
			exitCode, err := strconv.Atoi(strings.TrimSuffix(code, "."))
			return err == nil && exitCode != 0
		}
		return strings.HasPrefix(line, "permission check failed for unsandboxed ")
	}
	return false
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
