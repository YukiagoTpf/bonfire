package daemon

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func screenOf(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../agent/claude/testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type actionRig struct {
	*hookRig
	act *Actions
	cfg *Config
}

func newActionRig(t *testing.T) *actionRig {
	t.Helper()
	r := newHookRig(t)
	cfg := &Config{Launchers: DefaultLaunchers()}
	ad := []agent.Adapter{&claude.Adapter{ConfigDir: t.TempDir()}}
	act := NewActions(r.env, cfg, ad, t.TempDir(), `'/opt/bonfire' hook`, nil)
	return &actionRig{hookRig: r, act: act, cfg: cfg}
}

var s1 = &pb.SessionRef{EnvId: "native", SessionId: "claude:s1"}

func refusalOf(err error) pb.Refusal {
	if pe, ok := err.(*protocol.Error); ok {
		return pe.Msg.GetRefusal().GetRefusal()
	}
	return pb.Refusal_REFUSAL_UNSPECIFIED
}

func countPrefix(log []string, prefix string) int {
	n := 0
	for _, l := range log {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func TestSendMessageOnIdleScreen(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh")) // gray suggestion only
	res, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "run the tests", ClientMsgId: "m1"})
	if err != nil || res.Delivery != pb.Delivery_DELIVERY_YES {
		t.Fatalf("send: %v, %v", res, err)
	}
	// Same client_msg_id again: answered from memory, typed once.
	if _, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "run the tests", ClientMsgId: "m1"}); err != nil {
		t.Fatal(err)
	}
	if n := countPrefix(r.host.sentLog(), "prompt w1:p1 run the tests"); n != 1 {
		t.Fatalf("typed %d times, want once", n)
	}
}

func TestSendMessageRefusals(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "dialog_permission"))
	_, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "hi", ClientMsgId: "m1"})
	if refusalOf(err) != pb.Refusal_REFUSAL_DIALOG_OPEN {
		t.Fatalf("dialog: %v", err)
	}

	r.host.setScreen("w1:p1", screenOf(t, "idle_draft"))
	_, err = r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "hi", ClientMsgId: "m1"})
	pe, _ := err.(*protocol.Error)
	if refusalOf(err) != pb.Refusal_REFUSAL_INPUT_DRAFT || pe.Msg.GetRefusal().GetClearable() != "half typed draft here" {
		t.Fatalf("draft: %v", err)
	}
	// A refused message typed nothing, so the same id may be retried: now
	// with "clear the draft", which empties the box first.
	r.host.onKeys = func(pane string, keys []string) { r.host.setScreen(pane, screenOf(t, "idle_fresh")) }
	res, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "hi", ClientMsgId: "m1", ClearDraft: "half typed draft here"})
	if err != nil || res.Delivery != pb.Delivery_DELIVERY_YES {
		t.Fatalf("clear and send: %v, %v", res, err)
	}

	r.host.setScreen("w1:p1", screenOf(t, "idle_draft_multiline"))
	_, err = r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "hi", ClientMsgId: "m2", ClearDraft: "first line"})
	if pe, _ := err.(*protocol.Error); refusalOf(err) != pb.Refusal_REFUSAL_INPUT_DRAFT || pe.Msg.GetRefusal().GetClearable() != "" {
		t.Fatalf("multi-line drafts are never cleared remotely: %v", err)
	}
}

// Typing broke midway: the message may be in. A resend of the same
// client_msg_id (say, from the client after the hub restarted and forgot
// it) gets the same answer and types nothing.
func TestSendMessageUnknownNotRetyped(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh"))
	r.host.mu.Lock()
	r.host.promptErr = errors.New("connection reset")
	r.host.mu.Unlock()
	for i := 0; i < 2; i++ {
		_, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "run the tests", ClientMsgId: "m1"})
		pe, _ := err.(*protocol.Error)
		if pe == nil || !pe.Msg.GetInFlight() || pe.Msg.GetRefusal().GetDelivery() != pb.Delivery_DELIVERY_UNKNOWN {
			t.Fatalf("attempt %d: %v, want in-flight unknown", i, err)
		}
	}
	if n := countPrefix(r.host.sentLog(), "prompt w1:p1 run the tests"); n != 1 {
		t.Fatalf("typed %d times, want once", n)
	}
}

func TestSendMessagePaneChanged(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh"))
	release := holdEnv(t, r.env, r.ctx)
	defer release()
	// The pane now runs another Claude process with another session.
	// Hold the reconciler so it cannot mark s1 offline before we send
	// (watch's Kick after subscribe raced with this swap).
	r.host.mu.Lock()
	r.host.procs["w1:p1"] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 9999, Argv0: "claude"}}}
	r.host.mu.Unlock()
	_, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "hi", ClientMsgId: "m1"})
	if refusalOf(err) != pb.Refusal_REFUSAL_PANE_CHANGED {
		t.Fatalf("got %v, want pane_changed", err)
	}
	if countPrefix(r.host.sentLog(), "prompt") != 0 {
		t.Fatal("nothing may be typed into a changed pane")
	}
}

func TestSendMessageOfflineAfterPaneReconcile(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh"))
	r.host.mu.Lock()
	r.host.procs["w1:p1"] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 9999, Argv0: "claude"}}}
	r.host.mu.Unlock()
	r.env.Kick()
	waitFor(t, "reconciler dropped s1", func() bool {
		_, _, _, live := r.env.lookup("claude:s1")
		return !live
	})
	_, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "hi", ClientMsgId: "m1"})
	if refusalOf(err) != pb.Refusal_REFUSAL_SESSION_OFFLINE {
		t.Fatalf("got %v, want session_offline", err)
	}
	if countPrefix(r.host.sentLog(), "prompt") != 0 {
		t.Fatal("nothing may be typed into an offline session")
	}
}

func TestStartSession(t *testing.T) {
	r := newActionRig(t)
	sum, err := r.act.StartSession(r.ctx, &pb.StartSession{EnvId: "native", Cwd: "/home/me/proj", Launcher: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sum.Ref.SessionId, "claude:") || !sum.LaunchedByBonfire {
		t.Fatalf("summary %v", sum)
	}
	log := r.host.sentLog()
	// The "proj" workspace exists, so a tab is added to it.
	if countPrefix(log, "tab w1") != 1 || countPrefix(log, "workspace") != 0 {
		t.Fatalf("host calls %v", log)
	}
	typed := log[len(log)-1]
	if !strings.Contains(typed, "claude --session-id "+strings.TrimPrefix(sum.Ref.SessionId, "claude:")) || !strings.Contains(typed, "--settings") || !strings.HasSuffix(typed, " enter") {
		t.Fatalf("typed command %q", typed)
	}
	if r.host.lastEnv["BONFIRE_LAUNCH"] == "" || r.host.lastEnv["BONFIRE_HOME"] == "" {
		t.Fatal("launched process must carry BONFIRE_LAUNCH and BONFIRE_HOME")
	}

	// What the welcome page picked goes on the command line.
	if _, err := r.act.StartSession(r.ctx, &pb.StartSession{EnvId: "native", Cwd: "/home/me/proj", Launcher: "claude", Model: "sonnet", Effort: "high", PermissionMode: "plan"}); err != nil {
		t.Fatal(err)
	}
	log = r.host.sentLog()
	if typed := log[len(log)-1]; !strings.Contains(typed, "--model sonnet --effort high --permission-mode plan") {
		t.Fatalf("typed command %q", typed)
	}
	if _, err := r.act.StartSession(r.ctx, &pb.StartSession{Cwd: "/home/me/proj", Launcher: "claude", Model: "sonnet; echo hi"}); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("an option with spaces: %v", err)
	}

	// A session started on the computer has no launcher: its agent's first.
	if _, err := r.act.StartSession(r.ctx, &pb.StartSession{EnvId: "native", Cwd: "/home/me/proj", ResumeAgentSessionId: "claude:abc", Model: "claude-opus-4-7"}); err != nil {
		t.Fatal(err)
	}
	log = r.host.sentLog()
	if typed := log[len(log)-1]; !strings.Contains(typed, "claude --resume abc") || !strings.Contains(typed, "--model claude-opus-4-7") {
		t.Fatalf("typed command %q", typed)
	}

	if _, err := r.act.StartSession(r.ctx, &pb.StartSession{Cwd: "/home/me/proj", Launcher: "nope"}); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("unknown launcher: %v", err)
	}
	r.cfg.Policy.AllowedDirs = []string{"/srv/work"}
	if _, err := r.act.StartSession(r.ctx, &pb.StartSession{Cwd: "/home/me/proj", Launcher: "claude"}); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("directory outside policy: %v", err)
	}
}

// The first prompt waits for its agent past the request, not past the
// environment.
func TestFirstPromptEndsWithTheEnv(t *testing.T) {
	env := NewEnv("native", newFakeHost(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go env.Run(ctx)
	act := NewActions(env, &Config{Launchers: DefaultLaunchers()}, nil, "", "hook", nil)
	done := make(chan struct{})
	go func() {
		act.firstPrompt(context.Background(), "claude:s1", "w1:p1", nil, "hi", nil)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for an agent after the environment stopped")
	}
}

func TestScreenDialogCard(t *testing.T) {
	r := newActionRig(t)
	up := &fakeUplink{}
	dlg := NewScreenDialogs(r.env, r.ix, r.act, nil)
	dlg.SetUplink(r.ctx, up)
	r.host.setScreen("w1:p1", screenOf(t, "dialog_permission_cursor2"))
	r.host.setStatus("w1:p1", herdr.StatusBlocked)
	r.env.Kick()
	waitFor(t, "blocked", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusBlocked })
	dlg.scan(r.ctx)

	ix := openedIx(up)
	if ix == nil || ix.Via != pb.InteractionVia_INTERACTION_VIA_SCREEN || len(ix.GetDialog().GetOptions()) != 4 {
		t.Fatalf("screen card %v", ix)
	}
	rev := ix.GetDialog().GetRev()

	// A stale rev presses nothing.
	_, err := dlg.Resolve(r.ctx, ix.Id, &pb.Resolution{Decision: &pb.Resolution_Dialog{Dialog: &pb.DialogChoice{OptionKey: "1", Rev: "stale"}}})
	if protocol.CodeOf(err) != protocol.CodePromptChanged || countPrefix(r.host.sentLog(), "keys") != 0 {
		t.Fatalf("stale rev: %v, keys %v", err, r.host.sentLog())
	}

	dlg.scan(r.ctx) // the card comes back for the same dialog
	ix = openedIx(up)
	handled, err := dlg.Resolve(r.ctx, ix.Id, &pb.Resolution{Decision: &pb.Resolution_Dialog{Dialog: &pb.DialogChoice{OptionKey: "1", Rev: rev}}})
	if !handled || err != nil {
		t.Fatalf("resolve: %v, %v", handled, err)
	}
	if got := r.host.sentLog(); got[len(got)-1] != "keys w1:p1 up,enter" {
		t.Fatalf("keys %v (cursor was on option 2)", got)
	}
	if closeReason(up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED {
		t.Fatal("card not closed as resolved")
	}

	// Answered on the computer: the dialog goes away and the card closes.
	r.host.setScreen("w1:p1", screenOf(t, "dialog_trust"))
	dlg.scan(r.ctx)
	trust := openedIx(&fakeUplink{evs: up.snapshot()[len(up.snapshot())-1:]})
	r.host.setStatus("w1:p1", herdr.StatusWorking)
	r.env.Kick()
	waitFor(t, "working", func() bool { return r.env.statusOfSession("claude:s1") == herdr.StatusWorking })
	dlg.scan(r.ctx)
	if trust == nil || closeReason(up, trust.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY {
		t.Fatal("a dialog that disappeared must close its card")
	}
}

func TestShellQuote(t *testing.T) {
	var out []string
	for _, s := range []string{"claude", "--settings", "/home/me/.bonfire/claude-hooks.json", "it's", "a b"} {
		out = append(out, shellQuoteFor("linux", s))
	}
	if got, want := strings.Join(out, " "), `claude --settings /home/me/.bonfire/claude-hooks.json 'it'\''s' 'a b'`; got != want {
		t.Errorf("got %s", got)
	}
	out = nil
	for _, s := range []string{"claude", "--settings", `C:\Users\me\.bonfire\claude-hooks.json`, `D:\My Projects`} {
		out = append(out, shellQuoteFor("windows", s))
	}
	if got, want := strings.Join(out, " "), `claude --settings C:\Users\me\.bonfire\claude-hooks.json "D:\My Projects"`; got != want {
		t.Errorf("windows: got %s", got)
	}
}

func TestHookCommand(t *testing.T) {
	for _, c := range []struct{ goos, exe, want string }{
		{"darwin", "/Users/me/.bonfire/bin/bonfire", "/Users/me/.bonfire/bin/bonfire"},
		{"linux", "/home/me/my tools/bonfire", "'/home/me/my tools/bonfire'"},
		{"windows", `C:\Users\me\.bonfire\bin\bonfirew.exe`, "C:/Users/me/.bonfire/bin/bonfire.exe"},
		{"windows", `C:\Users\Me Too\.bonfire\bin\bonfire.exe`, `"C:/Users/Me Too/.bonfire/bin/bonfire.exe"`},
	} {
		if got := hookCommand(c.goos, c.exe); got != c.want {
			t.Errorf("%s %s: got %s", c.goos, c.exe, got)
		}
	}
}

func TestFirstPromptCommands(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", screenOf(t, "idle_fresh"))
	r.act.firstPrompt(r.ctx, "claude:s1", "w1:p1", []string{"/model --reasoning=high"}, "run the tests", nil)
	log := r.host.sentLog()
	if len(log) != 2 || log[0] != "prompt w1:p1 /model --reasoning=high" || !strings.HasPrefix(log[1], "prompt w1:p1 run the tests") {
		t.Fatalf("typed %q", log)
	}
}

func TestNewSessionModels(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY"} {
		t.Setenv(k, "")
	}
	r := newActionRig(t)
	list, err := r.act.ListModels(r.ctx, &pb.ListModels{Launcher: "claude"})
	if err != nil || len(list.GetModels()) == 0 || list.Models[0].Label != "opus" {
		t.Fatalf("models for a new session: %v, %v", list, err)
	}
	if _, err := r.act.ListModels(r.ctx, &pb.ListModels{Launcher: "nope"}); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("unknown launcher: %v", err)
	}
}
