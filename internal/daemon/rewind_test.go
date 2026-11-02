package daemon

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// rewindList draws Claude's /rewind list with entry sel selected.
func rewindList(entries []string, sel int) string {
	var b strings.Builder
	b.WriteString("   Rewind\n   Restore the code and/or conversation to the point before…\n")
	for i, e := range entries {
		mark := "     "
		if i == sel {
			mark = "   ❯ "
		}
		b.WriteString(mark + e + "\n     No code changes\n")
	}
	b.WriteString("   Enter to continue · Esc to cancel\n")
	return b.String()
}

func TestRewind(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_done"))
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })
	confirm, err := os.ReadFile("../agent/claude/testdata/screens/rewind_confirm.text.txt")
	if err != nil {
		t.Fatal(err)
	}

	entries := []string{"same words", "Append a line beta to notes.txt. Then reply ok.", "same words", "(current)"}
	sel, where := 0, ""
	r.host.onPrompt = func(pane, text string) {
		if text == "/rewind" {
			sel, where = len(entries)-1, "list"
			r.host.setScreen(pane, rewindList(entries, sel))
		}
	}
	r.host.onKeys = func(pane string, keys []string) {
		switch {
		case where == "list" && keys[0] == "up" && sel > 0:
			sel--
			r.host.setScreen(pane, rewindList(entries, sel))
		case where == "list" && keys[0] == "enter":
			where = "confirm"
			r.host.setScreen(pane, string(confirm))
		case where == "list" && keys[0] == "esc":
			where = ""
			r.host.setScreen(pane, screenOf(t, "idle_done"))
		case where == "confirm" && slices.Contains(keys, "enter"):
			where = "box"
			r.host.setScreen(pane, screenOf(t, "idle_draft")) // the message is back in the box
		case where == "box" && keys[0] == "ctrl+u":
			r.host.setScreen(pane, screenOf(t, "idle_done"))
		}
	}

	// The older of two same messages: past one match.
	before := len(r.host.sentLog())
	res, err := r.act.Rewind(r.ctx, &pb.Rewind{Session: s1, Prompt: "same words", Skip: 1, RestoreCode: true})
	if err != nil || !res.CodeRestored {
		t.Fatalf("rewind %v %v", res, err)
	}
	want := []string{"prompt w1:p1 /rewind", "keys w1:p1 up", "keys w1:p1 up", "keys w1:p1 up", "keys w1:p1 enter", "keys w1:p1 enter", "keys w1:p1 ctrl+u"}
	if got := r.host.sentLog()[before:]; !slices.Equal(got, want) {
		t.Fatalf("sent\n%s", strings.Join(got, "\n"))
	}

	// Conversation only: one down from the first option.
	where, before = "", len(r.host.sentLog())
	if _, err := r.act.Rewind(r.ctx, &pb.Rewind{Session: s1, Prompt: "Append a line beta to notes.txt. Then reply ok."}); err != nil {
		t.Fatal(err)
	}
	if got := r.host.sentLog()[before:]; !slices.Contains(got, "keys w1:p1 down,enter") {
		t.Fatalf("sent\n%s", strings.Join(got, "\n"))
	}

	// Not in the list: up to the top, then the list is closed.
	if _, err := r.act.Rewind(r.ctx, &pb.Rewind{Session: s1, Prompt: "never said"}); protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("not in the list: %v", err)
	}
	if where != "" {
		t.Fatalf("left the list open (%s)", where)
	}
}
