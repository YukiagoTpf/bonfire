package daemon

import (
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestCompact(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_done"))

	// Not while it works.
	if err := r.act.Compact(r.ctx, &pb.Compact{Session: s1}); refusalOf(err) != pb.Refusal_REFUSAL_BUSY {
		t.Fatalf("working: %v", err)
	}
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })

	// Nor over a draft on the computer.
	r.host.setScreen("w1:p1", screenOf(t, "idle_draft"))
	if err := r.act.Compact(r.ctx, &pb.Compact{Session: s1}); refusalOf(err) != pb.Refusal_REFUSAL_INPUT_DRAFT {
		t.Fatalf("draft: %v", err)
	}

	r.host.setScreen("w1:p1", screenOf(t, "idle_done"))
	if err := r.act.Compact(r.ctx, &pb.Compact{Session: s1, Instructions: "keep  the\\nAPI design"}); err != nil {
		t.Fatal(err)
	}
	if got := r.host.sentLog(); len(got) != 1 || got[0] != `prompt w1:p1 /compact keep the\nAPI design` {
		t.Fatalf("sent %q", got)
	}
}

func TestNewConversation(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_done"))
	if err := r.act.NewConversation(r.ctx, &pb.NewConversation{Session: s1}); refusalOf(err) != pb.Refusal_REFUSAL_BUSY {
		t.Fatalf("working: %v", err)
	}
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })
	if err := r.act.NewConversation(r.ctx, &pb.NewConversation{Session: s1}); err != nil {
		t.Fatal(err)
	}
	if got := r.host.sentLog(); len(got) != 1 || got[0] != "prompt w1:p1 /clear" {
		t.Fatalf("sent %q", got)
	}
}

func TestEndSession(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_done"))

	// Not while it works.
	if err := r.act.EndSession(r.ctx, &pb.EndSession{Session: s1}); refusalOf(err) != pb.Refusal_REFUSAL_BUSY {
		t.Fatalf("working: %v", err)
	}
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })

	// Exit, leaving the pane.
	if err := r.act.EndSession(r.ctx, &pb.EndSession{Session: s1}); err != nil {
		t.Fatal(err)
	}
	if got := r.host.sentLog(); len(got) != 1 || got[0] != "prompt w1:p1 /exit" {
		t.Fatalf("exit sent %q", got)
	}

	// With close_pane: wait for the agent to go, then close the pane.
	r.host.onPrompt = func(pane, text string) {
		if text == "/exit" {
			r.host.setAgent(pane, "")
		}
	}
	if err := r.act.EndSession(r.ctx, &pb.EndSession{Session: s1, ClosePane: true}); err != nil {
		t.Fatal(err)
	}
	if got := r.host.sentLog(); got[len(got)-1] != "close w1:p1" {
		t.Fatalf("close not sent: %q", got)
	}
}

func TestSetPermissionMode(t *testing.T) {
	r := newActionRig(t)
	next := map[string]string{"mode_manual": "mode_accept", "mode_accept": "mode_plan", "mode_plan": "mode_auto", "mode_auto": "mode_manual"}
	at := "mode_manual"
	r.host.setScreen("w1:p1", screenOf(t, at))
	r.host.onKeys = func(pane string, keys []string) {
		if keys[0] == "shift+tab" {
			at = next[at]
			r.host.setScreen(pane, screenOf(t, at))
		}
	}
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })

	if err := r.act.SetSessionOptions(r.ctx, &pb.SetSessionOptions{Session: s1, PermissionMode: "plan"}); err != nil {
		t.Fatal(err)
	}
	if at != "mode_plan" || countPrefix(r.host.sentLog(), "keys w1:p1 shift+tab") != 2 {
		t.Fatalf("at %s after %q", at, r.host.sentLog())
	}
	// Reported before the transcript says it.
	r.env.mu.Lock()
	m := r.env.sessions["claude:s1"].meta
	r.env.mu.Unlock()
	if m.GetPermissionMode() != "plan" {
		t.Fatalf("meta %v", m)
	}
}
