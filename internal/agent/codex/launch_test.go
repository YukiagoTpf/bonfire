package codex

import (
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

func TestLaunchOptions(t *testing.T) {
	spec, err := (&Adapter{}).Launch(agent.LaunchRequest{
		Model: "gpt-6-luna", Effort: "high", PermissionMode: "on-request:workspace-write",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(spec.Argv, " "); got != "codex -m gpt-6-luna -a on-request -s workspace-write" {
		t.Fatalf("argv %q", got)
	}
	if len(spec.AfterStart) != 1 || spec.AfterStart[0] != "/model --reasoning=high" {
		t.Fatalf("the effort is set once it runs: %q", spec.AfterStart)
	}
}
