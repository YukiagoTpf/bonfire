package pi

import (
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

// Commands lists Pi's common commands (docs/features.md §3.7). /new is
// left out: a new conversation starts from the welcome page.
func (a *Adapter) Commands(cwd string) []*pb.CommandOption {
	return agent.Builtin(
		"compact", "压缩上下文",
		"model", "换模型",
		"session", "会话信息",
		"tree", "会话树",
	)
}
