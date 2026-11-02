package daemon

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestQueueActions(t *testing.T) {
	r := newActionRig(t)
	_, _, ident, _ := r.env.lookup("claude:s1")
	f, err := os.OpenFile(ident.Transcript, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"first queued: reply A", "second queued: reply B", "third queued: reply C"} {
		f.WriteString(`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-11-02T11:20:00.000Z","content":"` + m + `"}` + "\n")
	}
	f.Close()

	// Send now: one chord.
	if _, err := r.act.QueueAction(r.ctx, &pb.QueueAction{Session: s1, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW}); err != nil {
		t.Fatal(err)
	}
	if log := r.host.sentLog(); log[len(log)-1] != "keys w1:p1 ctrl+x,ctrl+s" {
		t.Fatalf("sent %q", log)
	}

	// Withdraw the second: the three come back into the box, which empties
	// line by line, and the other two are queued again in order.
	queued, pulled := screenOf(t, "busy_queued"), screenOf(t, "busy_queue_pulled")
	r.host.setScreen("w1:p1", queued)
	clears := 0
	r.host.onKeys = func(pane string, keys []string) {
		switch keys[0] {
		case "up":
			r.host.setScreen(pane, pulled)
		case "ctrl+u":
			// Three lines: two presses each, but the first line's newline.
			if clears++; clears == 5 {
				r.host.setScreen(pane, queued)
			}
		}
	}
	before := len(r.host.sentLog())
	res, err := r.act.QueueAction(r.ctx, &pb.QueueAction{Session: s1, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, Index: 1, Text: "second queued: reply B"})
	if err != nil || res.Text != "second queued: reply B" {
		t.Fatalf("withdraw %v %v", res, err)
	}
	want := []string{"keys w1:p1 up", "keys w1:p1 ctrl+u", "keys w1:p1 ctrl+u", "keys w1:p1 ctrl+u", "keys w1:p1 ctrl+u", "keys w1:p1 ctrl+u",
		"prompt w1:p1 first queued: reply A", "prompt w1:p1 third queued: reply C"}
	if got := r.host.sentLog()[before:]; !slices.Equal(got, want) {
		t.Fatalf("sent\n%s", strings.Join(got, "\n"))
	}

	// Gone from the queue by now, or text on the computer: nothing typed.
	before = len(r.host.sentLog())
	if _, err := r.act.QueueAction(r.ctx, &pb.QueueAction{Session: s1, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, Text: "not queued"}); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("not queued: %v", err)
	}
	r.host.setScreen("w1:p1", screenOf(t, "idle_draft"))
	if _, err := r.act.QueueAction(r.ctx, &pb.QueueAction{Session: s1, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, Text: "first queued: reply A"}); refusalOf(err) != pb.Refusal_REFUSAL_INPUT_DRAFT {
		t.Fatalf("draft on the computer: %v", err)
	}
	if n := len(r.host.sentLog()) - before; n != 0 {
		t.Fatalf("typed %d times", n)
	}
}
