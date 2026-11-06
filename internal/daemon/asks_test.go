package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func codexScreen(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../agent/codex/testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// blockedHost is herdr while Codex waits for an async answer: it will not
// prompt the agent.
type blockedHost struct{ *fakeHost }

func (h blockedHost) AgentPrompt(_ context.Context, target, text string) (*herdr.Agent, error) {
	return nil, &herdr.Error{Code: "agent_blocked", Message: "agent " + target + " is blocked and requires interactive input"}
}

type codexRig struct {
	env     *Env
	host    *fakeHost
	ctx     context.Context
	act     *Actions
	asks    *AskCards
	dialogs *ScreenDialogs
	up      *fakeUplink
	rollout string
	lines   []string
}

func newCodexRig(t *testing.T, blocked bool) *codexRig {
	t.Helper()
	home := t.TempDir()
	day := time.Now()
	dir := filepath.Join(home, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
	os.MkdirAll(dir, 0o755)
	rollout := filepath.Join(dir, "rollout-x-s1.jsonl")
	os.WriteFile(rollout, []byte(`{"timestamp":"2026-11-02T16:00:00Z","type":"session_meta","payload":{"id":"s1","cwd":"/home/me/proj"}}`+"\n"), 0o644)
	src, err := os.ReadFile("../agent/codex/testdata/async_questions.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	host := newFakeHost()
	host.snap = herdr.Snapshot{
		Workspaces: []herdr.Workspace{{WorkspaceID: "w1", Label: "proj"}},
		Tabs:       []herdr.Tab{{TabID: "w1:t1", Label: "1"}},
		Panes: []herdr.Pane{{PaneID: "w1:p1", WorkspaceID: "w1", TabID: "w1:t1", Agent: "codex",
			AgentStatus: herdr.StatusBlocked, Cwd: "/home/me/proj"}},
	}
	host.procs["w1:p1"] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 0, Argv0: "codex", Argv: []string{"codex"}}}}
	host.setScreen("w1:p1", codexScreen(t, "async_question_waiting"))
	var h Host = host
	if blocked {
		h = blockedHost{host}
	}
	ad := []agent.Adapter{&codex.Adapter{Home: home}}
	env := NewEnv("native", h, ad, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go env.Run(ctx)
	up := &fakeUplink{}
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	act := NewActions(env, &Config{Launchers: DefaultLaunchers()}, ad, t.TempDir(), "hook", nil)
	asks := NewAskCards(env, act, nil)
	asks.SetUplink(ctx, up)
	dialogs := NewScreenDialogs(env, NewInteractions(env, ad, nil), act, nil)
	dialogs.SetUplink(ctx, up)
	env.Kick()
	waitFor(t, "session", func() bool { return env.sessionInPane("w1:p1") == "codex:s1" })
	return &codexRig{env: env, host: host, ctx: ctx, act: act, asks: asks, dialogs: dialogs, up: up,
		rollout: rollout, lines: strings.SplitAfter(string(src), "\n")}
}

// write appends records n..m (1-based, as in the fixture) to the rollout.
func (r *codexRig) write(n, m int) {
	f, _ := os.OpenFile(r.rollout, os.O_APPEND|os.O_WRONLY, 0o644)
	defer f.Close()
	for _, l := range r.lines[n-1 : m] {
		f.WriteString(l)
	}
}

// lastOpened returns the card opened last.
func lastOpened(up *fakeUplink) *pb.Interaction {
	var ix *pb.Interaction
	for _, ev := range up.snapshot() {
		if o := ev.GetInteractionOpened(); o != nil {
			ix = o.Interaction
		}
	}
	return ix
}

func countOpened(up *fakeUplink) int {
	n := 0
	for _, ev := range up.snapshot() {
		if ev.GetInteractionOpened() != nil {
			n++
		}
	}
	return n
}

func answers(as ...*pb.Answer) *pb.Resolution {
	return &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: as}}}
}

// Codex asks two questions without stopping; the card answers one of them
// in Codex's reply format, typed while herdr counts the agent as blocked;
// the other comes back on a card of its own, until the user moves on.
func TestAsyncQuestionCards(t *testing.T) {
	r := newCodexRig(t, true)
	r.write(1, 5)
	r.asks.scan(r.ctx)
	ix := lastOpened(r.up)
	qs := ix.GetQuestion().GetQuestions()
	if ix == nil || ix.Via != pb.InteractionVia_INTERACTION_VIA_TRANSCRIPT || ix.Title != "Pick a color" || len(qs) != 2 ||
		qs[0].Options[1].Label != "blue" || len(qs[1].Options) != 0 {
		t.Fatalf("card %v", ix)
	}
	r.asks.scan(r.ctx)
	if countOpened(r.up) != 1 {
		t.Fatal("the same questions must keep their card")
	}

	handled, err := r.asks.Resolve(r.ctx, ix.Id, answers(&pb.Answer{Question: "Pick a color", Selected: []string{"blue"}}))
	if !handled || err != nil {
		t.Fatalf("resolve: %v %v", handled, err)
	}
	log := r.host.sentLog()
	want := `input w1:p1 <send_user_message_question_reply>[{"answer":"blue","question":"Pick a color","questionItemId":"[\"request_user_input_async\",\"call_q1\",0]"}]</send_user_message_question_reply> `
	if len(log) < 2 || log[len(log)-2] != want || log[len(log)-1] != "keys w1:p1 enter" {
		t.Fatalf("typed %q", log)
	}
	if closeReason(r.up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED {
		t.Fatal("card not closed as resolved")
	}
	// Before the reply reaches the transcript, only the other question is
	// left on a card.
	r.asks.scan(r.ctx)
	rest := lastOpened(r.up)
	if rest.Id == ix.Id || len(rest.GetQuestion().GetQuestions()) != 1 || rest.Title != "Name a city" {
		t.Fatalf("rest %v", rest)
	}
	r.write(6, 7) // the reply, the end of the turn
	r.asks.scan(r.ctx)
	if closeReason(r.up, rest.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_UNSPECIFIED {
		t.Fatal("a question stays after its turn ends")
	}
	// A draft in the prompt box: nothing is typed.
	r.host.setScreen("w1:p1", codexScreen(t, "idle_draft"))
	n := len(r.host.sentLog())
	if _, err := r.asks.Resolve(r.ctx, rest.Id, answers(&pb.Answer{Question: "Name a city", Text: "Lisbon"})); refusalOf(err) != pb.Refusal_REFUSAL_INPUT_DRAFT || len(r.host.sentLog()) != n {
		t.Fatalf("draft: %v", err)
	}
	// The user moves on: a new prompt after the turn.
	r.write(8, 9)
	r.asks.scan(r.ctx)
	if closeReason(r.up, rest.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY {
		t.Fatal("card not closed when the user moved on")
	}

	// Handed back: the question stays with the computer.
	r.write(10, 10)
	r.asks.scan(r.ctx)
	q2 := lastOpened(r.up)
	if q2.Title != "Which file?" {
		t.Fatalf("card %v", q2)
	}
	r.asks.Resolve(r.ctx, q2.Id, &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}})
	opened := countOpened(r.up)
	r.asks.scan(r.ctx)
	if closeReason(r.up, q2.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HANDED_BACK || countOpened(r.up) != opened {
		t.Fatal("a handed-back question must not come back")
	}

	// The session ends: no cards left.
	r.lines = append(r.lines, strings.ReplaceAll(r.lines[9], "call_q2", "call_q3"))
	r.write(len(r.lines), len(r.lines))
	r.asks.scan(r.ctx)
	again := lastOpened(r.up)
	r.host.mu.Lock()
	r.host.snap.Panes = nil
	r.host.mu.Unlock()
	r.env.Kick()
	waitFor(t, "session gone", func() bool { _, _, _, live := r.env.lookup("codex:s1"); return !live })
	r.asks.scan(r.ctx)
	if again.Id == q2.Id || closeReason(r.up, again.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_SESSION_GONE {
		t.Fatalf("card %v not closed with the session", again)
	}
}

// Codex's approvals are permission cards; a denial with a reason stops the
// turn and sends the reason as the next message.
func TestCodexApprovalCard(t *testing.T) {
	r := newCodexRig(t, false)
	r.host.setScreen("w1:p1", codexScreen(t, "approval_exec_prefix"))
	r.dialogs.scan(r.ctx)
	ix := lastOpened(r.up)
	p := ix.GetPermission()
	if p == nil || p.ToolName != "exec" || p.Summary != "touch ../outside.txt" || ix.Title != "exec: touch ../outside.txt" ||
		len(p.Grants) != 1 || p.Grants[0].Scope != pb.PermissionScope_PERMISSION_SCOPE_ALWAYS || p.Reason == "" {
		t.Fatalf("card %v", ix)
	}
	r.host.onKeys = func(pane string, keys []string) { r.host.setScreen(pane, codexScreen(t, "idle_fresh")) }
	handled, err := r.dialogs.Resolve(r.ctx, ix.Id, &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{Message: "write it under /tmp"}}})
	if !handled || err != nil {
		t.Fatalf("resolve: %v %v", handled, err)
	}
	log := r.host.sentLog()
	if len(log) < 2 || log[len(log)-2] != "keys w1:p1 down,down,enter" || log[len(log)-1] != "prompt w1:p1 write it under /tmp" {
		t.Fatalf("sent %q", log)
	}
}

// A question of Plan mode is a question card answered with keys.
func TestCodexPlanQuestionCard(t *testing.T) {
	r := newCodexRig(t, false)
	r.host.setScreen("w1:p1", codexScreen(t, "plan_q1"))
	r.dialogs.scan(r.ctx)
	ix := lastOpened(r.up)
	if q := ix.GetQuestion().GetQuestions(); len(q) != 1 || q[0].Header != "Question 1/2" || len(q[0].Options) != 2 {
		t.Fatalf("card %v", ix)
	}
	if _, err := r.dialogs.Resolve(r.ctx, ix.Id, answers(&pb.Answer{Question: "Which word?", Text: "hey"})); err != nil {
		t.Fatal(err)
	}
	log := r.host.sentLog()
	if len(log) < 2 || log[len(log)-2] != "keys w1:p1 down,down,tab" || log[len(log)-1] != "input w1:p1 hey enter" {
		t.Fatalf("sent %q", log)
	}
}

// Typing an answer broke midway: it may be in, so the card closes and a
// second answer (a hub resend, or the card shown again) types nothing.
func TestAsyncQuestionAnswerUnknown(t *testing.T) {
	r := newCodexRig(t, false)
	r.write(1, 5)
	r.asks.scan(r.ctx)
	ix := lastOpened(r.up)
	r.host.mu.Lock()
	r.host.promptErr = errors.New("connection reset")
	r.host.mu.Unlock()
	res := answers(&pb.Answer{Question: "Pick a color", Selected: []string{"blue"}})
	if _, err := r.asks.Resolve(r.ctx, ix.Id, res); err == nil {
		t.Fatal("want an in-flight error")
	}
	if closeReason(r.up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED {
		t.Fatal("card must close: the answer may be in")
	}
	n := countPrefix(r.host.sentLog(), "prompt w1:p1")
	if handled, _ := r.asks.Resolve(r.ctx, ix.Id, res); handled {
		t.Fatal("the closed card must not be answered again")
	}
	if countPrefix(r.host.sentLog(), "prompt w1:p1") != n || n != 1 {
		t.Fatalf("typed %d times, want once", n)
	}
}
