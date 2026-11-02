package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/agent/pi"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// What each agent offers the phone (AgentInfo.actions).
func TestAgentActions(t *testing.T) {
	for _, c := range []struct {
		ad   agent.Adapter
		want []string
	}{
		{&claude.Adapter{}, []string{"queue.send_now", "queue.withdraw", "rewind", "rewind.code", "background.stop"}},
		{&codex.Adapter{}, []string{"queue.send_now", "rewind", "background.stop_all"}},
		{&pi.Adapter{}, []string{"queue.send_now", "queue.withdraw", "rewind"}},
	} {
		if got := agent.Actions(c.ad); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", c.ad.Kind(), got)
		}
	}
}

func piSession(t *testing.T, r *piRig) *pb.SessionRef {
	t.Helper()
	r.env.Kick()
	waitFor(t, "session", func() bool { return r.env.sessionInPane("w1:p1") != "" })
	return &pb.SessionRef{EnvId: "native", SessionId: r.env.sessionInPane("w1:p1")}
}

// Pi shows its queue cut short and writes it nowhere: a message typed from
// the phone is known in full, and can be taken back.
func TestPiQueue(t *testing.T) {
	r := newPiRig(t)
	ref := piSession(t, r)
	if _, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: ref, Text: "steer one: also say hi", ClientMsgId: "m1"}); err != nil {
		t.Fatal(err)
	}
	r.host.setScreen("w1:p1", piScreen(t, "busy_steering"))
	clears := 0
	r.host.onKeys = func(pane string, keys []string) {
		switch keys[0] {
		case "alt+up":
			r.host.setScreen(pane, piScreen(t, "tree_done")) // one line back in the editor
		case "ctrl+u":
			if clears++; clears == 1 {
				r.host.setScreen(pane, piScreen(t, "idle_fresh"))
			}
		}
	}
	before := len(r.host.sentLog())
	res, err := r.act.QueueAction(r.ctx, &pb.QueueAction{Session: ref, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, Text: "steer one: also say hi"})
	if err != nil || res.Text != "steer one: also say hi" {
		t.Fatalf("withdraw %v %v", res, err)
	}
	if got := r.host.sentLog()[before:]; !slices.Equal(got, []string{"keys w1:p1 alt+up", "keys w1:p1 ctrl+u"}) {
		t.Fatalf("sent %q", got)
	}

	// Typed on the computer: refused before any key.
	r.host.setScreen("w1:p1", strings.Replace(piScreen(t, "busy_steering"), "steer one: also say hi", "typed by hand", 1))
	before = len(r.host.sentLog())
	if _, err := r.act.QueueAction(r.ctx, &pb.QueueAction{Session: ref, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW, Text: "typed by hand"}); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("unknown in full: %v", err)
	}
	if n := len(r.host.sentLog()) - before; n != 0 {
		t.Fatalf("pressed %d keys", n)
	}

	// Send now: Esc stops Pi and puts the queue in the editor; Enter sends it.
	r.host.setScreen("w1:p1", piScreen(t, "busy_steering"))
	r.host.onKeys = func(pane string, keys []string) {
		switch keys[0] {
		case "esc":
			r.host.setScreen(pane, piScreen(t, "tree_done"))
		case "enter":
			r.host.setScreen(pane, piScreen(t, "idle_fresh"))
		}
	}
	before = len(r.host.sentLog())
	if _, err := r.act.QueueAction(r.ctx, &pb.QueueAction{Session: ref, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW}); err != nil {
		t.Fatal(err)
	}
	if got := r.host.sentLog()[before:]; !slices.Equal(got, []string{"keys w1:p1 esc", "keys w1:p1 enter"}) {
		t.Fatalf("sent %q", got)
	}
}

func TestPiRewind(t *testing.T) {
	r := newPiRig(t)
	ref := piSession(t, r)
	r.host.onPrompt = func(pane, text string) {
		if text == "/tree" {
			r.host.setScreen(pane, piScreen(t, "tree"))
		}
	}
	r.host.onKeys = func(pane string, keys []string) {
		cur := r.host.current(pane)
		switch {
		case keys[0] == "ctrl+u" && cur == piScreen(t, "tree"):
			r.host.setScreen(pane, piScreen(t, "tree_user"))
		case keys[0] == "enter" && cur == piScreen(t, "tree_user"):
			r.host.setScreen(pane, piScreen(t, "tree_summary"))
		case keys[0] == "enter":
			r.host.setScreen(pane, piScreen(t, "tree_done"))
		case keys[0] == "ctrl+u":
			r.host.setScreen(pane, piScreen(t, "idle_fresh"))
		}
	}
	if _, err := r.act.Rewind(r.ctx, &pb.Rewind{Session: ref, Prompt: "Reply with the word plum."}); err != nil {
		t.Fatal(err)
	}
	want := []string{"prompt w1:p1 /tree", "keys w1:p1 ctrl+u", "keys w1:p1 enter", "keys w1:p1 enter", "keys w1:p1 ctrl+u"}
	if got := r.host.sentLog(); !slices.Equal(got, want) {
		t.Fatalf("sent %q", got)
	}
}

// After going back, Codex writes on in a new rollout file: the session's
// transcript moves there, and the hub is told to read it all again.
func TestCodexTranscriptMoves(t *testing.T) {
	home := t.TempDir()
	day := filepath.Join(home, "sessions", time.Now().Format("2006"), time.Now().Format("01"), time.Now().Format("02"))
	os.MkdirAll(day, 0o755)
	const thread = "01a19cfe-0000-7000-8000-000000000001"
	turn := func(prompt string) string {
		return `{"timestamp":"2026-11-03T00:00:00.000Z","type":"event_msg","payload":{"type":"task_started"}}` + "\n" +
			`{"timestamp":"2026-11-03T00:00:01.000Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u","content":[{"type":"text","text":"` + prompt + `"}]}}}` + "\n" +
			`{"timestamp":"2026-11-03T00:00:02.000Z","type":"event_msg","payload":{"type":"task_complete"}}` + "\n"
	}
	meta := func(base string, at int) string {
		b := ""
		if base != "" {
			b = `,"history_base":{"thread_id":"` + base + `","end_byte_offset":` + strconv.Itoa(at) + `}`
		}
		return `{"timestamp":"2026-11-03T00:00:00.000Z","type":"session_meta","payload":{"id":"` + thread + `","cwd":"/home/me/proj"` + b + `}}` + "\n"
	}
	root := filepath.Join(day, "rollout-2026-11-03T00-00-00-"+thread+".jsonl")
	head := meta("", 0) + turn("one")
	os.WriteFile(root, []byte(head+turn("two")), 0o644)

	host := newFakeHost()
	host.snap = herdr.Snapshot{
		Workspaces: []herdr.Workspace{{WorkspaceID: "w1", Label: "proj"}},
		Tabs:       []herdr.Tab{{TabID: "w1:t1"}},
		Panes: []herdr.Pane{{PaneID: "w1:p1", WorkspaceID: "w1", TabID: "w1:t1", Agent: "codex",
			AgentStatus: herdr.StatusIdle, Cwd: "/home/me/proj"}},
	}
	host.procs["w1:p1"] = &herdr.ProcessInfo{Foreground: []herdr.Process{{Name: "codex", Argv0: "codex"}}}
	env := NewEnv("native", host, []agent.Adapter{&codex.Adapter{Home: home}}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go env.Run(ctx)
	up := &fakeUplink{}
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	sid := "codex:" + thread
	prompts := func(r *pb.ItemsReport) []string {
		var out []string
		for _, it := range r.Items {
			if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
				out = append(out, it.Text)
			}
		}
		return out
	}
	waitFor(t, "items", func() bool { n, _, _ := up.items(sid); return n > 0 })

	fork := filepath.Join(day, "rollout-2026-11-03T00-10-00-"+thread+"_01a19d0a-0000-7000-8000-000000000002.jsonl")
	os.WriteFile(fork, []byte(meta(thread, len(head))+turn("three")), 0o644)
	os.Chtimes(fork, time.Now().Add(time.Second), time.Now().Add(time.Second))
	env.Kick()
	waitFor(t, "read again", func() bool {
		_, _, reps := up.items(sid)
		last := reps[len(reps)-1]
		return last.Rewritten && slices.Equal(prompts(last), []string{"one", "three"})
	})
}

func (h *fakeHost) current(pane string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.screen[pane]
}

// Claude's /tasks: the task's row, then x.
func TestStopBackgroundTask(t *testing.T) {
	r := newActionRig(t)
	_, _, ident, _ := r.env.lookup("claude:s1")
	f, _ := os.OpenFile(ident.Transcript, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_7","name":"Bash","input":{"command":"sleep 700 && echo later","run_in_background":true}}]}}` + "\n")
	f.Close()
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh"))
	r.host.onPrompt = func(pane, text string) {
		if text == "/tasks" {
			r.host.setScreen(pane, screenOf(t, "tasks_list"))
		}
	}
	r.host.onKeys = func(pane string, keys []string) {
		switch keys[0] {
		case "x":
			r.host.setScreen(pane, screenOf(t, "tasks_list_stopped"))
		case "esc":
			r.host.setScreen(pane, screenOf(t, "idle_fresh"))
		}
	}
	if err := r.act.StopBackgroundTask(r.ctx, &pb.StopBackgroundTask{Session: s1, ToolUseId: "toolu_7"}); err != nil {
		t.Fatal(err)
	}
	if got := r.host.sentLog(); !slices.Equal(got, []string{"prompt w1:p1 /tasks", "keys w1:p1 x", "keys w1:p1 esc"}) {
		t.Fatalf("sent %q", got)
	}
	// Claude stops one at a time: "all" is Codex's.
	if err := r.act.StopBackgroundTask(r.ctx, &pb.StopBackgroundTask{Session: s1, All: true}); protocol.CodeOf(err) != protocol.CodeUnsupported {
		t.Fatalf("all: %v", err)
	}
}
