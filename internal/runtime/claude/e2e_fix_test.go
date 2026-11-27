package claude

import (
	"slices"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Found running the real Claude Code: the default runtime launcher's command
// already carries the stream-json flags and the adapter appended them again,
// so every flag was on the command line twice.
func TestE2EProtocolFlagsOnce(t *testing.T) {
	full := []string{"claude", "-p", "--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--include-partial-messages", "--replay-user-messages", "--permission-prompt-tool=stdio"}
	for _, base := range [][]string{{"claude"}, full, {"claude", "--print", "--permission-prompt-tool", "stdio"}} {
		args := buildArgs(base, runtime.OpenReq{}, launchPlan{nativeID: "n1"}, false)
		for _, f := range protocolFlags {
			n := 0
			for _, a := range args {
				if slices.Contains(f.names, a) || (len(a) > len(f.names[0]) && a[:len(f.names[0])+1] == f.names[0]+"=") {
					n++
				}
			}
			if n != 1 {
				t.Errorf("base %q: %v appears %d times in %q", base, f.names, n, args)
			}
		}
		if !slices.Contains(args, "--session-id") {
			t.Errorf("base %q: no --session-id in %q", base, args)
		}
	}
}
