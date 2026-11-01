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
