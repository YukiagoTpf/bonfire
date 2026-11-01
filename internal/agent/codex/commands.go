package codex

import (
	"path/filepath"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Commands lists Codex's common commands, then the user's custom prompts
// (docs/features.md §3.7). /new is left out: a new conversation starts
// from the welcome page.
func (a *Adapter) Commands(cwd string) []*pb.CommandOption {
	var prompts []*pb.CommandOption
	if home := agent.Home(); home != "" {
		prompts = agent.CommandFiles("prompts:", filepath.Join(home, ".codex", "prompts"))
		agent.SortCommands(prompts)
	}
	return agent.MergeCommands(agent.Builtin(
		"compact", "压缩上下文",
		"status", "状态和用量",
		"model", "换模型",
		"permissions", "权限",
		"diff", "看改动",
		"review", "审查改动",
		"init", "生成 AGENTS.md",
	), prompts)
}
