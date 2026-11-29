package codex

import (
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// A file change that deletes a file marks its approval card destructive;
// one that only edits does not (docs/protocol.md §7.1).
func TestFileChangeDeleteIsDestructive(t *testing.T) {
	for _, c := range []struct {
		kind string
		want bool
	}{{`{"type":"delete"}`, true}, {`"delete"`, true}, {`{"type":"update"}`, false}, {`{"type":"add"}`, false}} {
		r, tr := openFixture(t, "turn.jsonl")
		tr.PushStdoutLine(`{"method":"item/started","params":{"threadId":"01a20d47-fb39-76a2-8adc-c04c59c403f8","turnId":"t1","item":{"type":"fileChange","id":"fc-1","changes":[{"path":"/home/me/project/a.go","kind":` + c.kind + `,"diff":""}],"status":"inProgress"}}}`)
		tr.PushStdoutLine(`{"method":"item/fileChange/requestApproval","id":7,"params":{"threadId":"thr","turnId":"t1","itemId":"fc-1","reason":"cleanup"}}`)
		evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
		p := evs[len(evs)-1].(runtime.InteractionOpenedEvent).Permission
		if p.Destructive != c.want || c.want && !strings.Contains(p.DestructiveReason, "a.go") {
			t.Errorf("kind %s: destructive %v %q", c.kind, p.Destructive, p.DestructiveReason)
		}
	}
}

// A command is judged whole, before the card kept across a restart is cut.
func TestCommandApprovalJudgedWhole(t *testing.T) {
	r, tr := openFixture(t, "turn.jsonl")
	long := "echo " + strings.Repeat("x", 2*maxStoredText) + " && git push --force"
	tr.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":7,"params":{"threadId":"thr","turnId":"t1","itemId":"exec-1","command":"` + long + `","availableDecisions":["accept","cancel"]}}`)
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
	if p := evs[len(evs)-1].(runtime.InteractionOpenedEvent).Permission; !p.Destructive || !strings.Contains(p.DestructiveReason, "git push --force") {
		t.Fatalf("card %v %q", p.Destructive, p.DestructiveReason)
	}
}

// The v2 approval sends the command as a string; the older
// execCommandApproval sends argv. Both show the command and are judged.
func TestCommandApprovalStringOrArgv(t *testing.T) {
	for _, c := range []struct {
		method, command, summary string
		destructive              bool
		reason                   string
	}{
		{"item/commandExecution/requestApproval", `"rm -rf build"`, "rm -rf build", true, "rm -rf build"},
		{"execCommandApproval", `["rm","-rf","build"]`, "rm -rf build", true, "rm -rf build"},
		{"execCommandApproval", `["bash","-lc","git push --force origin main"]`, "bash -lc 'git push --force origin main'", true, "git push --force"},
		{"execCommandApproval", `["ls","-la","my dir"]`, "ls -la 'my dir'", false, ""},
		{"item/commandExecution/requestApproval", `"ls -la"`, "ls -la", false, ""},
	} {
		r, tr := openFixture(t, "turn.jsonl")
		tr.PushStdoutLine(`{"method":"` + c.method + `","id":7,"params":{"conversationId":"thr","threadId":"thr","turnId":"t1","itemId":"exec-1","callId":"call-1","command":` + c.command + `,"cwd":"/home/me/project"}}`)
		evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
		p := evs[len(evs)-1].(runtime.InteractionOpenedEvent).Permission
		if p.Summary != c.summary || p.Input != c.summary {
			t.Errorf("%s %s: summary %q input %q", c.method, c.command, p.Summary, p.Input)
		}
		if p.Destructive != c.destructive || !strings.Contains(p.DestructiveReason, c.reason) {
			t.Errorf("%s %s: destructive %v %q", c.method, c.command, p.Destructive, p.DestructiveReason)
		}
	}
}

func TestDisplayArgv(t *testing.T) {
	for argv, want := range map[string]string{
		`["echo","it's"]`:      `echo 'it'\''s'`,
		`["printf",""]`:        `printf ''`,
		`["a","$HOME","x;y"]`:  `a '$HOME' 'x;y'`,
		`["/bin/ls","-l","."]`: `/bin/ls -l .`,
	} {
		var c approvalCommand
		if err := c.UnmarshalJSON([]byte(argv)); err != nil {
			t.Fatal(err)
		}
		if c.Text != want || c.Argv == nil {
			t.Errorf("%s: %q %v", argv, c.Text, c.Argv)
		}
	}
}
