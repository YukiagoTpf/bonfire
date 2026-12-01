package agent

import (
	"cmp"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// CodexCommandAction is Codex's parse of one part of a shell command. The
// rollout calls its text cmd, while the app-server calls it command.
type CodexCommandAction struct {
	Type    string `json:"type"`
	Cmd     string `json:"cmd"`
	Command string `json:"command"`
	Name    string `json:"name"`
	Path    string `json:"path"`
}

// DescribeCodexCommand labels a command using Codex's own parse. Only commands
// entirely made of reads or entirely made of searches get those tool kinds.
func DescribeCodexCommand(fallback string, actions []CodexCommandAction) Tool {
	var parts []string
	var kind pb.ToolKind
	mixed := false
	for _, action := range actions {
		if command := cmp.Or(action.Command, action.Cmd); command != "" {
			parts = append(parts, command)
		}
		actionKind := pb.ToolKind_TOOL_KIND_RUN
		switch action.Type {
		case "read":
			actionKind = pb.ToolKind_TOOL_KIND_READ
		case "search", "list_files", "listFiles":
			actionKind = pb.ToolKind_TOOL_KIND_SEARCH
		}
		mixed = mixed || (kind != pb.ToolKind_TOOL_KIND_UNSPECIFIED && kind != actionKind)
		kind = actionKind
	}
	if kind == pb.ToolKind_TOOL_KIND_UNSPECIFIED || mixed {
		kind = pb.ToolKind_TOOL_KIND_RUN
	}
	t := Tool{Kind: kind, Summary: cmp.Or(strings.Join(parts, " && "), fallback)}
	if kind == pb.ToolKind_TOOL_KIND_READ && len(actions) == 1 {
		t.Path = cmp.Or(actions[0].Path, actions[0].Name)
	}
	return t
}
