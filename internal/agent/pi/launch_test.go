package pi

import (
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
)

func TestLaunchOptions(t *testing.T) {
	spec, err := (&Adapter{}).Launch(agent.LaunchRequest{SessionID: "s1", Model: "deepseek/deepseek-flash", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(spec.Argv, " "); got != "pi --session-id s1 --model deepseek/deepseek-flash --thinking high" {
		t.Fatalf("argv %q", got)
	}

	// How to show the user a file, for this process.
	spec, _ = (&Adapter{}).Launch(agent.LaunchRequest{SessionID: "s1", ShareCommand: "/opt/bonfire share"})
	if n := len(spec.Argv); n < 2 || spec.Argv[n-2] != "--append-system-prompt" || !strings.Contains(spec.Argv[n-1], "/opt/bonfire share") {
		t.Fatalf("argv %q", spec.Argv)
	}
}
