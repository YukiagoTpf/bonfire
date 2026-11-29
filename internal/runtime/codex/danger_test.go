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
