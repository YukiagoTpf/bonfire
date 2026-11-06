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

func TestLaunchApproveForMe(t *testing.T) {
	spec, err := (&Adapter{}).Launch(agent.LaunchRequest{PermissionMode: "on-request:workspace-write:auto_review"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(spec.Argv, " "); got != "codex --approve-for-me" {
		t.Fatalf("argv %q", got)
	}
}

// A team session's mode replaces the launcher's own approval and sandbox.
func TestLaunchModeOverridesTheLaunchers(t *testing.T) {
	a := &Adapter{}
	spec, err := a.Launch(agent.LaunchRequest{PermissionMode: "never:danger-full-access",
		Launcher: agent.Launcher{Command: []string{"codex", "-a", "on-request", "--sandbox=workspace-write", "--search"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(spec.Argv, " "); got != "codex --search -a never -s danger-full-access" {
		t.Fatalf("argv %q", got)
	}
}
