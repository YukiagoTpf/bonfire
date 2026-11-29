// Package danger tells which actions an agent asks permission for cannot
// be undone (docs/protocol.md §7.1): deleting files in bulk, force-pushing,
// throwing away uncommitted work, wiping disks and databases. Clients never
// let those be allowed in one tap.
//
// It reads commands, it does not run them: a command it cannot see into
// (a script file, an alias) passes. It aims for few false alarms: `rm
// file.txt` and `git push` pass, `rm -rf build` and `git push -f` do not.
package danger

import (
	"encoding/json"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Verdict says whether an action is destructive and, if it is, why in a
// few words for the card.
type Verdict struct {
	Destructive bool
	Reason      string
}

func yes(reason string) Verdict { return Verdict{Destructive: true, Reason: reason} }

// maxDepth bounds commands inside commands (sh -c, ssh, $(...)).
const maxDepth = 4

// Command classifies a shell command line.
func Command(cmd string) Verdict { return command(cmd, 0) }

// Argv classifies a command given as its argument vector.
func Argv(argv []string) Verdict { return runSeg(&seg{words: argv}, nil, 0, 0) }

// Check classifies a permission request from what the agent says: its tool
// name, the tool's kind when the agent gives one (ACP: "execute",
// "delete"), the tool input (JSON text, or the command itself) and the
// one-line summary.
func Check(tool, kind, input, summary string) Verdict {
	t := strings.ToLower(tool)
	k := strings.ToLower(kind)
	shell := k == "execute" || isShellTool(t)
	if k == "delete" || isDeleteTool(t) {
		return yes(reasonDeleteTool)
	}
	in := strings.TrimSpace(input)
	found := false
	if strings.HasPrefix(in, "{") || strings.HasPrefix(in, "[") {
		var v any
		if json.Unmarshal([]byte(in), &v) == nil {
			if argv, ok := strs(v); ok {
				if shell && len(argv) > 0 {
					return Argv(argv)
				}
			} else if m, ok := v.(map[string]any); ok {
				var verdict Verdict
				verdict, found = checkObject(m, t, k, shell)
				if verdict.Destructive {
					return verdict
				}
			}
			if found {
				return Verdict{}
			}
		} else if shell {
			// Not JSON after all, or cut short: read it as a command, and the
			// summary too.
			if v := Command(in); v.Destructive {
				return v
			}
		}
	} else if in != "" && shell {
		found = true
		if v := Command(in); v.Destructive {
			return v
		}
	}
	if isPatchTool(t) && hasDeletedFile(in+"\n"+summary) {
		return yes(reasonDeleteTool)
	}
	if !found && shell {
		return Command(summary)
	}
	return Verdict{}
}

// Fill sets the request's destructive fields from what it asks for; an
// option the agent itself marks destructive counts too. It keeps a
// verdict already set.
func Fill(p *pb.PermissionRequest, kind string) {
	if p == nil {
		return
	}
	if !p.Destructive {
		if v := Check(p.GetToolName(), kind, p.GetInput(), p.GetSummary()); v.Destructive {
			p.Destructive, p.DestructiveReason = true, v.Reason
		}
	}
	if !p.Destructive {
		for _, o := range p.GetOptions() {
			if o.GetDestructive() {
				p.Destructive, p.DestructiveReason = true, reasonAgentWarned
				break
			}
		}
	}
}

// Of says whether a permission request is destructive, by the request's own
// flag or any of its options'.
func Of(p *pb.PermissionRequest) bool {
	if p.GetDestructive() {
		return true
	}
	for _, o := range p.GetOptions() {
		if o.GetDestructive() {
			return true
		}
	}
	return false
}

// commandKeys are the input fields agents put a shell command in.
var commandKeys = []string{"command", "cmd", "commandline", "command_line", "script", "argv"}

// pathKeys are the input fields agents put the file a tool writes in.
var pathKeys = []string{"file_path", "filepath", "path", "notebook_path", "target_file", "targetfile", "absolutepath", "file", "destination"}

// checkObject looks into a JSON tool input. found: it had a command.
func checkObject(m map[string]any, tool, kind string, shell bool) (Verdict, bool) {
	lower := make(map[string]any, len(m))
	for k, v := range m {
		lower[strings.ToLower(k)] = v
	}
	keys := commandKeys
	if shell {
		keys = append(keys, "args", "input")
	}
	for _, k := range keys {
		switch v := lower[k].(type) {
		case string:
			if strings.TrimSpace(v) == "" {
				continue
			}
			return Command(v), true
		case []any:
			if argv, ok := strs(v); ok && len(argv) > 0 {
				return Argv(argv), true
			}
		}
	}
	if isWriteTool(tool) || kind == "edit" || kind == "move" {
		for _, k := range pathKeys {
			if p, ok := lower[k].(string); ok {
				if r := sensitive(p); r != "" {
					return yes(r), false
				}
			}
		}
	}
	if isPatchTool(tool) {
		for _, v := range lower {
			if s, ok := v.(string); ok && hasDeletedFile(s) {
				return yes(reasonDeleteTool), false
			}
		}
	}
	return Verdict{}, false
}

func strs(v any) ([]string, bool) {
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		s, ok := e.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// isShellTool: the tool runs a command line. Names from Claude (Bash,
// PowerShell), Codex (exec, commandExecution, write_stdin, local_shell), Pi
// (bash) and ACP agents (run_command, run_shell_command, execute...).
func isShellTool(t string) bool {
	switch t {
	case "exec", "run", "sh", "cmd", "pwsh", "write_stdin", "commandexecution", "execute":
		return true
	}
	for _, s := range []string{"bash", "shell", "terminal", "powershell", "command", "exec_"} {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}

func isDeleteTool(t string) bool {
	for _, s := range []string{"delete_file", "deletefile", "remove_file", "removefile", "delete_path", "delete_dir", "remove_dir"} {
		if strings.Contains(strings.ReplaceAll(t, "-", "_"), s) {
			return true
		}
	}
	return false
}

func isWriteTool(t string) bool {
	for _, s := range []string{"write", "edit", "create", "replace", "patch", "move", "rename", "save", "insert"} {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}

func isPatchTool(t string) bool {
	return strings.Contains(t, "patch") || t == "filechange"
}

// hasDeletedFile: a patch (or Codex's summary of one) deletes a file.
func hasDeletedFile(s string) bool {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "*** Delete File:") || strings.HasPrefix(l, "• Deleted ") {
			return true
		}
	}
	return false
}
