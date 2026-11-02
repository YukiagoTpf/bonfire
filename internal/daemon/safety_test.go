package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Send safety nets (docs/ui-research.md R18).

func TestEnterAgainAfterImages(t *testing.T) {
	old := submitRecheck
	submitRecheck = 50 * time.Millisecond
	t.Cleanup(func() { submitRecheck = old })
	r := newActionRig(t)
	r.env.files = NewFiles(t.TempDir())
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh"))
	data := []byte("png")
	img := &pb.Attachment{BlobId: agent.BlobID(data), Name: "shot.png", Mime: "image/png", Size: 3}
	if _, err := r.env.files.Put(&pb.PutFile{Session: s1, File: img, Data: data, Last: true}); err != nil {
		t.Fatal(err)
	}
	// Claude was still taking the image in: the message stays in the box.
	stuck := strings.Replace(screenOf(t, "idle_draft"), "half typed draft here", "[Image #1] look at this", 1)
	r.host.onPrompt = func(pane, text string) { r.host.setScreen(pane, stuck) }
	r.host.onKeys = func(pane string, keys []string) { r.host.setScreen(pane, screenOf(t, "idle_fresh")) }
	if _, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "look at  this", Attachments: []*pb.Attachment{img}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Enter again", func() bool { return countPrefix(r.host.sentLog(), "keys w1:p1 enter") == 1 })

	// Something else in the box (typed on the computer): left alone.
	waitFor(t, "box empty", func() bool {
		st, _ := r.act.readScreen(r.ctx, "w1:p1", r.env.adapters["claude"])
		return st.Draft == ""
	})
	r.host.onPrompt = func(pane, text string) { r.host.setScreen(pane, screenOf(t, "idle_draft")) }
	if _, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "and this", Attachments: []*pb.Attachment{img}, ClientMsgId: "m2"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * submitRecheck)
	if n := countPrefix(r.host.sentLog(), "keys w1:p1 enter"); n != 1 {
		t.Fatalf("pressed Enter over someone's draft: %d", n)
	}
}

func TestStillTyped(t *testing.T) {
	for _, c := range []struct {
		draft, text string
		want        bool
	}{
		{"[Image #1] look at this", "look at this", true},
		{"[Image #1] [Image #2] look at\nthis", "look at this", true},
		{"[Image #1]", "", true},
		{"", "", false},
		{"look at this", "look at that", false},
		{"[Image #1] typed on the computer", "", false},
	} {
		if got := stillTyped(c.draft, c.text); got != c.want {
			t.Errorf("stillTyped(%q, %q) = %v", c.draft, c.text, got)
		}
	}
}

func TestEffortPinnedOnTheComputer(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_done"))
	r.host.setStatus("w1:p1", herdr.StatusIdle)
	r.env.Kick()
	waitFor(t, "idle", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusIdle })
	cfg := r.env.adapters["claude"].(*claude.Adapter).ConfigDir
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"env":{"CLAUDE_CODE_EFFORT_LEVEL":"high"}}`), 0o600)

	err := r.act.SetSessionOptions(r.ctx, &pb.SetSessionOptions{Session: s1, Effort: "low"})
	if refusalOf(err) != pb.Refusal_REFUSAL_PINNED || !strings.Contains(err.Error(), "CLAUDE_CODE_EFFORT_LEVEL=high") {
		t.Fatalf("got %v", err)
	}
	if got := r.host.sentLog(); len(got) != 0 {
		t.Fatalf("typed %q for an effort that cannot change", got)
	}
}

func TestResumeASessionOpenAlready(t *testing.T) {
	r := newActionRig(t)
	// Open in w1:p1: the app goes on with it there.
	sum, err := r.act.StartSession(r.ctx, &pb.StartSession{EnvId: "native", Cwd: "/home/me/proj", ResumeAgentSessionId: "claude:s1"})
	if err != nil || sum.GetPaneId() != "w1:p1" || sum.GetRef().GetSessionId() != "claude:s1" {
		t.Fatalf("resume: %v, %v", sum, err)
	}
	if log := r.host.sentLog(); len(log) != 0 {
		t.Fatalf("started a second copy: %q", log)
	}
	// Asked for another model, it cannot be the same pane.
	_, err = r.act.StartSession(r.ctx, &pb.StartSession{EnvId: "native", Cwd: "/home/me/proj", ResumeAgentSessionId: "claude:s1", Model: "sonnet"})
	if refusalOf(err) != pb.Refusal_REFUSAL_OPEN_ELSEWHERE {
		t.Fatalf("with a model: %v", err)
	}

	// Opened in a second pane on the computer: which one is not clear.
	r.host.mu.Lock()
	r.host.snap.Panes = append(r.host.snap.Panes, herdr.Pane{PaneID: "w1:p2", WorkspaceID: "w1", TabID: "w1:t1", Agent: "claude", AgentStatus: herdr.StatusIdle, Cwd: "/home/me/proj"})
	r.host.procs["w1:p2"] = r.host.procs["w1:p1"]
	r.host.mu.Unlock()
	_, err = r.act.StartSession(r.ctx, &pb.StartSession{EnvId: "native", Cwd: "/home/me/proj", ResumeAgentSessionId: "claude:s1"})
	if refusalOf(err) != pb.Refusal_REFUSAL_OPEN_ELSEWHERE {
		t.Fatalf("in two panes: %v", err)
	}
	if log := r.host.sentLog(); len(log) != 0 {
		t.Fatalf("typed %q", log)
	}
}
