package codex

import (
	"encoding/json"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Codex's plan (docs/protocol.md §5.6): the model keeps a checklist with
// the update_plan tool, {"explanation": "…", "plan": [{"step": "…",
// "status": "pending" | "in_progress" | "completed"}]}, the whole list
// each time. No completed item shows it, only the model's copy of the
// call (a response_item): a function call, or in code mode a line of the
// exec cell (`await tools.update_plan({plan: […]})`). It is reported as
// an update_plan tool call with the plan as JSON, which the hub reads.

const planTool = "update_plan"

// planItems reads an update_plan call from a response_item.
func planItems(payload json.RawMessage, add func(*pb.Item)) {
	var p struct {
		Type      string `json:"type"`
		Name      string `json:"name"`
		CallID    string `json:"call_id"`
		Arguments string `json:"arguments"`
		Input     string `json:"input"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return
	}
	var args []string
	switch {
	case p.Type == "function_call" && p.Name == planTool:
		args = []string{p.Arguments}
	case p.Type == "custom_tool_call" && p.Name == "exec":
		args = jsPlans(p.Input)
	}
	for _, a := range args {
		var plan struct {
			Plan []struct {
				Step   string `json:"step"`
				Status string `json:"status"`
			} `json:"plan"`
		}
		if json.Unmarshal([]byte(a), &plan) != nil {
			continue
		}
		in, _ := json.Marshal(plan)
		tool(add, p.CallID, planTool, string(in), "", false, agent.Tool{Kind: pb.ToolKind_TOOL_KIND_TASKS, Summary: planTool})
	}
}

// jsPlans finds the update_plan calls of a code-mode cell and turns their
// arguments, JavaScript object literals, into JSON.
func jsPlans(src string) []string {
	var out []string
	for {
		i := strings.Index(src, "tools."+planTool+"(")
		if i < 0 {
			return out
		}
		src = src[i+len("tools."+planTool+"("):]
		if obj, ok := jsObject(strings.TrimLeft(src, " \t\r\n")); ok {
			out = append(out, obj)
		}
	}
}

// jsObject reads the object literal at the start of src as JSON: keys
// quoted, strings in double quotes, no trailing commas. It handles the
// plain literals a model writes, not expressions.
func jsObject(src string) (string, bool) {
	if !strings.HasPrefix(src, "{") {
		return "", false
	}
	var b strings.Builder
	depth := 0
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			var s strings.Builder
			for ; j < len(src) && src[j] != c; j++ {
				if src[j] == '\\' && j+1 < len(src) {
					j++
					switch src[j] {
					case 'n':
						s.WriteByte('\n')
					case 't':
						s.WriteByte('\t')
					default:
						s.WriteByte(src[j])
					}
					continue
				}
				s.WriteByte(src[j])
			}
			if j >= len(src) {
				return "", false
			}
			q, _ := json.Marshal(s.String())
			b.Write(q)
			i = j
		case c == '{' || c == '[':
			depth++
			b.WriteByte(c)
		case c == '}' || c == ']':
			// A trailing comma before the close.
			if t := strings.TrimRight(b.String(), " \t\r\n"); strings.HasSuffix(t, ",") {
				r := strings.TrimSuffix(t, ",")
				b.Reset()
				b.WriteString(r)
			}
			b.WriteByte(c)
			if depth--; depth == 0 {
				return b.String(), true
			}
		case isIdent(c):
			j := i
			for j < len(src) && isIdent(src[j]) {
				j++
			}
			word := src[i:j]
			if k := strings.TrimLeft(src[j:], " \t\r\n"); strings.HasPrefix(k, ":") {
				q, _ := json.Marshal(word) // a bare key
				b.Write(q)
			} else {
				b.WriteString(word) // true, false, null, numbers
			}
			i = j - 1
		default:
			b.WriteByte(c)
		}
	}
	return "", false
}

func isIdent(c byte) bool {
	return c == '_' || c == '$' || c == '.' || c == '-' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}
