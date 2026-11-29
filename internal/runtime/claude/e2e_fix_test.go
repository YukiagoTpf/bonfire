package claude

import (
	"slices"
	"strings"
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

// A launcher that already has the protocol flags with the wrong value must
// not keep that value: stream-json and stdio permission cards would break.
func TestProtocolFlagsWrongValuesOverridden(t *testing.T) {
	base := []string{"claude", "-p",
		"--input-format", "text",
		"--output-format=text",
		"--permission-prompt-tool", "mcp__x",
	}
	args := buildArgs(base, runtime.OpenReq{}, launchPlan{nativeID: "n1"}, false)
	joined := strings.Join(args, " ")
	if strings.Contains(joined, " text") || strings.Contains(joined, "=text") {
		t.Fatalf("wrong format left in %q", args)
	}
	if slices.Contains(args, "mcp__x") || strings.Contains(joined, "mcp__x") {
		t.Fatalf("wrong permission-prompt-tool left in %q", args)
	}
	if !flagValueIs(args, "--input-format", "stream-json") {
		t.Fatalf("--input-format is not stream-json in %q", args)
	}
	if !flagValueIs(args, "--output-format", "stream-json") {
		t.Fatalf("--output-format is not stream-json in %q", args)
	}
	if !flagValueIs(args, "--permission-prompt-tool", "stdio") {
		t.Fatalf("--permission-prompt-tool is not stdio in %q", args)
	}
}

func flagValueIs(args []string, name, want string) bool {
	for i, a := range args {
		if a == name {
			return i+1 < len(args) && args[i+1] == want
		}
		if strings.HasPrefix(a, name+"=") {
			return a == name+"="+want
		}
	}
	return false
}
