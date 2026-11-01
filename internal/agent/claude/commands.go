package claude

import (
	"path/filepath"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Commands lists Claude Code's common commands, then the skills and
// custom commands of the user and of the project (docs/features.md §3.7).
// /clear is left out: a new conversation starts from the welcome page.
func (a *Adapter) Commands(cwd string) []*pb.CommandOption {
	home := agent.Home()
	var mine, project []string
	if home != "" {
		mine = []string{filepath.Join(home, ".claude")}
	}
	if cwd != "" {
		project = []string{filepath.Join(cwd, ".claude")}
	}
	dirs := func(sub string) []string {
		var out []string
		for _, d := range append(project, mine...) {
			out = append(out, filepath.Join(d, sub))
		}
		return out
	}
	extra := agent.MergeCommands(agent.Skills(dirs("skills")...), agent.CommandFiles("", dirs("commands")...))
	agent.SortCommands(extra)
	return agent.MergeCommands(agent.Builtin(
		"compact", "压缩上下文",
		"context", "上下文占用",
		"usage", "用量和额度",
		"model", "换模型",
		"effort", "思考强度",
		"review", "审查改动",
		"rewind", "回到之前某一步",
		"init", "生成 CLAUDE.md",
	), extra)
}
