package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/jsonl"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Background terminals (docs/protocol.md §6.7). Codex 0.166 runs commands
// in terminals that outlive the tool call: a command still running when
// the call returns ("yields") answers with its terminal's session id, the
// model polls it later, and Codex's footer counts it ("1 background
// terminal running · /ps to view · /stop to close"). Most end within the
// turn; those still running when the turn ends are what the user left
// running, and are reported as background tasks. The rollout shows:
//
//   - the call that started one: code mode's exec cell
//     (`tools.exec_command({cmd:"…", yield_time_ms:1000})`), or a plain
//     exec_command function call ({"cmd": "…"});
//   - its output, still running: JSON with "session_id" and no
//     "exit_code", or "Process running with session ID N";
//   - its end, any time later (also after /stop, exit code -1): a
//     CommandExecution item whose process_id is that session id.
//
// A task's tool_use_id is "proc-<session id>".

const procPrefix = "proc-"

type bgProc struct {
	cmd      string
	at       int64 // when it was seen running
	reported bool
}

// bgTracker follows the terminals of a rollout as it is read.
type bgTracker struct {
	calls   map[string][]string // call_id → the commands it started
	running map[string]*bgProc  // session id →
	inTurn  bool
	// Started in the turn under way: they end there, mostly.
	thisTurn map[string]bool
}

var (
	jsExecRe = regexp.MustCompile(`exec_command\(\s*\{\s*cmd\s*:\s*("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|` + "`[^`]*`" + `)`)
	// "session_id":63621 in a code-mode result, without "exit_code".
	sessionIDRe = regexp.MustCompile(`"session_id"\s*:\s*(\d+)`)
	runningRe   = regexp.MustCompile(`Process running with session ID (\d+)`)
)

// see notes what a rollout line tells of terminals and returns the line's
// items with the markers that go with them.
func (b *bgTracker) see(line []byte, off int64, items []*pb.Item) []*pb.Item {
	var r record
	if json.Unmarshal(line, &r) != nil {
		return items
	}
	var p struct {
		Type      string          `json:"type"`
		Name      string          `json:"name"`
		CallID    string          `json:"call_id"`
		Input     string          `json:"input"`
		Arguments string          `json:"arguments"`
		Output    json.RawMessage `json:"output"`
		Item      json.RawMessage `json:"item"`
	}
	if json.Unmarshal(r.Payload, &p) != nil {
		return items
	}
	ts := parseTime(r.Timestamp)
	switch r.Type + "/" + p.Type {
	case "response_item/custom_tool_call", "response_item/function_call":
		if cmds := startedCommands(p.Name, p.Input, p.Arguments); len(cmds) > 0 {
			if b.calls == nil {
				b.calls = map[string][]string{}
			}
			b.calls[p.CallID] = cmds
		}
	case "response_item/custom_tool_call_output", "response_item/function_call_output":
		cmds := b.calls[p.CallID]
		delete(b.calls, p.CallID)
		for i, id := range runningSessions(outputText(p.Output)) {
			if b.running[id] != nil || len(cmds) == 0 {
				continue // polled again, or not one we saw start
			}
			cmd := cmds[min(i, len(cmds)-1)]
			if b.running == nil {
				b.running, b.thisTurn = map[string]*bgProc{}, map[string]bool{}
			}
			b.running[id] = &bgProc{cmd: cmd, at: ts}
			b.thisTurn[id] = true
		}
	case "event_msg/task_started":
		b.inTurn, b.thisTurn = true, map[string]bool{}
	case "event_msg/task_complete", "event_msg/turn_aborted":
		// Still running as the turn ends: left in the background.
		at := slices.IndexFunc(items, func(it *pb.Item) bool { return it.TurnEnd })
		if at < 0 {
			at = len(items)
		}
		var started []*pb.Item
		for _, id := range slices.Sorted(maps.Keys(b.running)) {
			pr := b.running[id]
			if pr.reported {
				continue
			}
			pr.reported = true
			started = append(started, &pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM,
				NoticeKind: "background_start", ToolUseId: procPrefix + id, ToolName: "shell", Text: pr.cmd, TsMs: pr.at})
		}
		b.inTurn = false
		items = slices.Insert(items, at, started...)
	case "event_msg/item_completed":
		var it struct {
			Type      string `json:"type"`
			ProcessID string `json:"process_id"`
			Status    string `json:"status"`
			ExitCode  *int   `json:"exit_code"`
		}
		if json.Unmarshal(p.Item, &it) != nil || it.Type != "CommandExecution" || it.ProcessID == "" {
			break
		}
		pr := b.running[it.ProcessID]
		delete(b.running, it.ProcessID)
		if b.inTurn && (pr == nil || (!pr.reported && b.thisTurn[it.ProcessID])) {
			break // started and ended in this turn: an ordinary command
		}
		cmd := ""
		if pr != nil {
			cmd = pr.cmd
		}
		code := 0
		if it.ExitCode != nil {
			code = *it.ExitCode
		}
		n := &pb.Item{Kind: pb.ItemKind_ITEM_KIND_MARKER, Role: pb.Role_ROLE_SYSTEM, NoticeKind: "task_notification",
			ToolUseId: procPrefix + it.ProcessID, TsMs: ts}
		switch {
		case code == -1:
			n.Text = fmt.Sprintf("Background terminal %q was stopped", cmd)
		case it.Status == "failed" || code != 0:
			n.Text, n.IsError = fmt.Sprintf("Background terminal %q failed (exit code %d)", cmd, code), true
		default:
			n.Text = fmt.Sprintf("Background terminal %q completed (exit code 0)", cmd)
		}
		items = append(items, n)
	}
	for i, it := range items {
		if it.Source == "" {
			it.Source = jsonl.Source(off, i)
		}
	}
	return items
}

// startedCommands reads the commands a tool call starts.
func startedCommands(name, input, arguments string) []string {
	switch name {
	case "exec":
		var out []string
		for _, m := range jsExecRe.FindAllStringSubmatch(input, -1) {
			if s := jsString(m[1]); s != "" {
				out = append(out, s)
			}
		}
		return out
	case "exec_command":
		var a struct {
			Cmd string `json:"cmd"`
		}
		if json.Unmarshal([]byte(arguments), &a) == nil && a.Cmd != "" {
			return []string{a.Cmd}
		}
	}
	return nil
}

// jsString reads a JavaScript string literal.
func jsString(lit string) string {
	if len(lit) < 2 {
		return ""
	}
	switch lit[0] {
	case '"':
		if s, err := strconv.Unquote(lit); err == nil {
			return s
		}
		var s string
		if json.Unmarshal([]byte(lit), &s) == nil {
			return s
		}
	case '\'':
		body := strings.ReplaceAll(lit[1:len(lit)-1], `\'`, `'`)
		if s, err := strconv.Unquote(`"` + strings.ReplaceAll(body, `"`, `\"`) + `"`); err == nil {
			return s
		}
		return body
	case '`':
		return lit[1 : len(lit)-1]
	}
	return ""
}

// outputText is a tool output: a string, or a list of text parts.
func outputText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []text
	json.Unmarshal(raw, &parts)
	var b strings.Builder
	for _, t := range parts {
		b.WriteString(t.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// runningSessions finds the terminals an output says still run.
func runningSessions(out string) []string {
	var ids []string
	for _, m := range runningRe.FindAllStringSubmatch(out, -1) {
		ids = append(ids, m[1])
	}
	// Code mode: one JSON object per result.
	for _, l := range strings.Split(out, "\n") {
		if !strings.Contains(l, `"session_id"`) || strings.Contains(l, `"exit_code"`) {
			continue
		}
		if m := sessionIDRe.FindStringSubmatch(l); m != nil {
			ids = append(ids, m[1])
		}
	}
	return ids
}

// StopAllBackground stops every background terminal (/stop): Codex has no
// way to stop one.
func (a *Adapter) StopAllBackground(ctx context.Context, d agent.Driver) error {
	// An earlier /stop may still show: count them.
	stopping := func(t []string) int {
		n := 0
		for _, l := range t {
			if strings.Contains(l, "Stopping all background terminals") || strings.Contains(l, "No background terminals") {
				n++
			}
		}
		return n
	}
	texts, err := agent.ScreenTexts(ctx, d)
	if err != nil {
		return err
	}
	before := stopping(texts)
	if err := d.Command(ctx, "/stop"); err != nil {
		return err
	}
	if _, ok := agent.Await(ctx, d, func(t []string) bool { return stopping(t) > before }); !ok {
		return agent.ErrNotConfirmed
	}
	return nil
}
