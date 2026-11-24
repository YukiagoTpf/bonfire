package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder"
	"github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Regressions for the third review round (TestR3* are the reviewer's reproductions).

// A workflow's agent (agent_id is not a task this runner tracks) asks while the main
// turn runs: the CLI keeps waiting after the main turn ends, so the card and the agent's
// running tool call stay open.
func TestR3WorkflowAgentCardExpiresAtTurnEnd(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_w","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_wf","name":"Workflow","input":{}}]}}`)
	tr.PushStdoutLine(`{"type":"system","subtype":"task_started","task_id":"wgt7boe38","task_type":"local_workflow","tool_use_id":"toolu_wf"}`)
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_wf","content":"Workflow launched"}]}}`)
	tr.PushStdoutLine(`{"type":"assistant","parent_tool_use_id":"toolu_wfagent","message":{"id":"msg_wa","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"toolu_wfsub","name":"Bash","input":{"command":"rm -r build"}}]}}`)
	tr.PushStdoutLine(`{"type":"control_request","request_id":"cr-w","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"rm -r build"},"tool_use_id":"toolu_wfsub","agent_id":"abae0aecd913aed3e"}}`)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	if !op.SurvivesTurnEnd {
		t.Errorf("workflow agent card not marked as surviving the turn")
	}
	tr.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r, nil)
	end := find[runtime.TurnEndedEvent](evs)[0]
	for _, cl := range find[runtime.InteractionClosedEvent](evs) {
		if cl.ID == op.ID {
			t.Errorf("workflow agent card closed at main turn end (%s) though the workflow still runs; retained=%v", cl.Reason, end.RetainedInteractionIDs)
		}
	}
	for _, c := range find[runtime.ToolCompletedEvent](evs) {
		if c.ToolUseID == "toolu_wfsub" {
			t.Error("the workflow agent's running tool call was settled with the main turn")
		}
	}
	if err := r.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); err != nil {
		t.Errorf("Respond to the workflow agent's card after the main turn: %v (CLI is still waiting on cr-w)", err)
	}
}

// holderTransport is the holder client seen as a runtime.Transport (runtimeenv will
// provide the real one).
type holderTransport struct {
	*client.Client
	frames chan runtime.Frame
}

func newHolderTransport(c *client.Client) *holderTransport {
	ht := &holderTransport{Client: c, frames: make(chan runtime.Frame)}
	go func() {
		defer close(ht.frames)
		for f := range c.Frames() {
			ht.frames <- runtime.Frame{Seq: f.Seq, Stream: runtime.StreamID(f.Stream), At: f.At, Data: f.Data}
		}
	}()
	return ht
}

func (ht *holderTransport) Frames() <-chan runtime.Frame { return ht.frames }

const fakeClaudeEnv = "BONFIRE_TEST_FAKE_CLAUDE"

// TestFakeClaudeAgent is the agent the holder runs in TestR3HolderRejectedInputStuckBusy:
// it answers initialize, then stops reading its input, like a CLI busy in a long turn.
func TestFakeClaudeAgent(t *testing.T) {
	if os.Getenv(fakeClaudeEnv) != "1" {
		t.Skip("run by the holder as a fake Claude Code")
	}
	line, _ := bufio.NewReader(os.Stdin).ReadBytes('\n')
	var req struct {
		RequestID string `json:"request_id"`
	}
	_ = json.Unmarshal(line, &req)
	fmt.Printf(`{"type":"control_response","response":{"subtype":"success","request_id":%q,"response":%s}}`+"\n", req.RequestID, initAnswer)
	time.Sleep(time.Minute)
	os.Exit(0)
}

// startTestHolder runs a real holder whose agent is this test binary running agentTest
// (with env=1 set), and connects to it. inputQueue 0 keeps the holder's default.
func startTestHolder(t *testing.T, ctx context.Context, agentTest, env string, inputQueue int) (*holderTransport, string) {
	t.Helper()
	base := ""
	if goruntime.GOOS != "windows" {
		base = "/tmp" // unix socket paths must stay short
	}
	root, err := os.MkdirTemp(base, "bc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	id, err := holder.NewID()
	if err != nil {
		t.Fatal(err)
	}
	hctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- holder.Run(hctx, holder.Config{
			HolderID: id, SessionDir: filepath.Join(root, "session"), RunDir: filepath.Join(root, "run"), WorkingDir: root,
			Command:          []string{os.Args[0], "-test.run=^" + agentTest + "$"},
			Env:              append(os.Environ(), env+"=1"),
			InputQueueBytes:  inputQueue,
			PipeDrainTimeout: 200 * time.Millisecond,
			LogPath:          filepath.Join(root, "holder.log"),
			Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})
	var md discovery.Metadata
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if m, err := discovery.Load(discovery.Path(filepath.Join(root, "session"))); err == nil && m.Status == discovery.StatusRunning {
			md = m
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("holder did not start")
		}
	}
	c, err := client.Connect(ctx, md, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return newHolderTransport(c), id
}

// A real holder that advertises input_result rejects an input its queue cannot take
// (here one larger than the queue) in the Write call itself. Send rolls the message
// back: the session is never stuck busy and no checkpoint records the message. The
// holder refuses only that input: a later small message is taken as usual.
func TestR3HolderRejectedInputStuckBusy(t *testing.T) {
	ctx := ctx5(t)
	ht, id := startTestHolder(t, ctx, "TestFakeClaudeAgent", fakeClaudeEnv, 256<<10)
	if !slices.Contains(ht.Capabilities(), "input_result") {
		t.Fatalf("holder lacks input_result: %v", ht.Capabilities())
	}
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: ht, HolderID: id}, nil
	}
	r, err := newTestAdapter().Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatalf("Open through the holder: %v", err)
	}
	t.Cleanup(func() { _ = r.Close(context.Background(), true) })
	go func() {
		for range r.Events() {
		}
	}()

	big := strings.Repeat("x", 512<<10)
	_, err = r.Send(ctx, runtime.TurnInput{Text: big})
	var we *client.WriteError
	if !errors.As(err, &we) || we.Kind != "input_queue_overflow" {
		t.Fatalf("Send larger than the holder queue: %v", err)
	}
	if s := adapterState(t, r.State()); s.OpenerPending != "" || len(s.Sent) != 0 {
		t.Errorf("state keeps the rejected message: %+v", s.Sent)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Errorf("CanIdleRelease after a rejected input: false (%s)", why)
	}
	// The fake CLI no longer reads, but the holder's queue takes a small message.
	res, err := r.Send(ctx, runtime.TurnInput{Text: "again"})
	if err != nil {
		t.Fatalf("small Send after a rejected input: %v", err)
	}
	if s := adapterState(t, r.State()); s.OpenerPending != res.MessageID || s.Sent[res.MessageID] == nil {
		t.Errorf("checkpoint after the accepted Send: opener %q, sent %v", s.OpenerPending, s.Sent)
	}
	if ok, _ := r.CanIdleRelease(); ok {
		t.Error("CanIdleRelease while the accepted message waits for the CLI: true")
	}
}

// A failed interrupt write does not mark the turn as stopped by the user; a later API
// error of that turn is reported as failed, with the error.
func TestR3FailedInterruptStillMarksTurn(t *testing.T) {
	ctx := ctx5(t)
	fw := &failingWrites{ReplayTransport: manualScenario(nil).Transport}
	r := openTransport(t, fw)
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	fw.ReplayTransport.PushStdoutLine(lifecycle(res.MessageID, "started"))
	fw.ReplayTransport.PushStdoutLine(initLine)
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	fw.fail.Store(true)
	if _, err := r.Interrupt(ctx); err == nil {
		t.Fatal("Interrupt succeeded over a broken pipe")
	}
	fw.fail.Store(false)
	seq := fw.ReplayTransport.PushStdoutLine(`{"type":"system","subtype":"status","status":null}`)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool { return c.State.LastSeq >= seq }))
	if s := adapterState(t, cps[len(cps)-1].State); s.Turn != nil && s.Turn.InterruptRequested {
		t.Errorf("checkpoint after a failed Interrupt records interrupt_requested=true")
	}
	fw.ReplayTransport.PushStdoutLine(`{"type":"result","subtype":"success","is_error":true,"api_error_status":500,"result":"API Error: 500 internal server error","terminal_reason":"completed","session_id":"` + fixtureSession + `"}`)
	end := find[runtime.TurnEndedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil))[0]
	if end.Status != runtime.TurnFailed || end.Error == nil {
		t.Errorf("API error after a failed Interrupt reported as %s (error %+v), want failed with the API error", end.Status, end.Error)
	}
}

// A session whose own file is gone (aged out while idle) falls back to the launcher's
// machine cache, and Reconfigure no longer refuses a model the handshake listed.
func TestR3StaticCleanupHitsLiveSession(t *testing.T) {
	ctx := ctx5(t)
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	var trs []*runtimetest.ReplayTransport
	holders := []string{"holder-a", "holder-b"}
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		sc := manualScenario(nil)
		trs = append(trs, sc.Transport)
		return runtime.SpawnResult{Transport: sc.Transport, HolderID: holders[len(trs)-1]}, nil
	}
	ra, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	until[runtime.CommandsUpdatedEvent](t, ctx, ra, nil)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, ra, nil))
	st := cps[len(cps)-1].State
	pathA := staticPath(host, adapterState(t, st).StaticKey)
	old := host.Now().Add(-91 * 24 * time.Hour)
	if err := os.Chtimes(pathA, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := ad.Open(ctx, host, defaultReq()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = trs[1].Detach() })
	if _, err := os.Stat(pathA); err == nil {
		t.Fatal("a file untouched for 91 days was kept")
	}
	_ = trs[0].Detach()
	runtimetest.DrainAll(t, ctx, ra.Events())
	tr2 := trs[0].ResumeFrom(st.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := r2.Models(ctx); len(m) == 0 {
		t.Error("no models from the launcher's machine cache")
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, err := r2.Reconfigure(short, runtime.SessionOptions{Model: "claude-opus-5-5"}); errors.Is(err, runtime.ErrInvalidOption) {
		t.Errorf("after Attach with the static file gone, a model the handshake listed is refused: %v", err)
	}
}

// A live session touches its file at each turn end and on Attach, so another session's
// age-out never removes it.
func TestStaticFileKeptWhileLive(t *testing.T) {
	ctx := ctx5(t)
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	var trs []*runtimetest.ReplayTransport
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		sc := manualScenario(nil)
		trs = append(trs, sc.Transport)
		return runtime.SpawnResult{Transport: sc.Transport, HolderID: []string{"holder-a", "holder-b"}[len(trs)-1]}, nil
	}
	ra, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = trs[0].Detach() })
	until[runtime.CommandsUpdatedEvent](t, ctx, ra, nil) // the handshake set the session key
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, ra, nil))
	pathA := staticPath(host, adapterState(t, cps[len(cps)-1].State).StaticKey)
	old := host.Now().Add(-91 * 24 * time.Hour)
	if err := os.Chtimes(pathA, old, old); err != nil {
		t.Fatal(err)
	}
	res := send(t, ctx, ra, runtime.TurnInput{Text: "go"})
	trs[0].PushStdoutLine(lifecycle(res.MessageID, "started"))
	trs[0].PushStdoutLine(initLine)
	trs[0].PushStdoutLine(resultLine)
	until[runtime.TurnEndedEvent](t, ctx, ra, nil)
	if _, err := ad.Open(ctx, host, defaultReq()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = trs[1].Detach() })
	if _, err := os.Stat(pathA); err != nil {
		t.Errorf("a live session's file was removed: %v", err)
	}
	if strings.Contains(pathA, "holder-a") {
		t.Errorf("holder id used as a file name: %s", pathA)
	}
}

// Send wrote the message; the daemon stopped before its checkpoint was saved. After an
// Attach from the previous checkpoint the CLI's turn for it is still reported and ends.
func TestR3SendCrashWindow(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	ad, host, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	until[runtime.CommandsUpdatedEvent](t, ctx, r, nil)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, nil))
	before := cps[len(cps)-1].State
	res := send(t, ctx, r, runtime.TurnInput{Text: "hello", ClientMsgID: "c-1"})
	_ = tr.Detach()
	runtimetest.DrainAll(t, ctx, r.Events())
	tr2 := tr.ResumeFrom(before.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, before)
	if err != nil {
		t.Fatal(err)
	}
	tr2.PushStdoutLine(lifecycle(res.MessageID, "queued"))
	tr2.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr2.PushStdoutLine(initLine)
	tr2.PushStdoutLine(`{"type":"user","isReplay":true,"uuid":"` + res.MessageID + `","message":{"role":"user","content":"hello"}}`)
	tr2.PushStdoutLine(resultLine)
	evs := until[runtime.TurnEndedEvent](t, ctx, r2, nil)
	if st := find[runtime.TurnStartedEvent](evs); len(st) != 1 || st[0].Prompt != "hello" {
		t.Errorf("turn after the crash window: %+v", st)
	}
	if ok, why := r2.CanIdleRelease(); !ok {
		t.Errorf("busy after the turn: %s", why)
	}
}

// deferredKill is a holder that stops the process only later: the exit frame arrives
// after the daemon restarted.
type deferredKill struct{ *runtimetest.ReplayTransport }

func (d *deferredKill) Terminate(context.Context, bool) error { return nil }

// A forced Close is part of the state: when the exit is only seen after a restart, it is
// still reported as killed, with the turn interrupted.
func TestCloseIntentSurvivesRestart(t *testing.T) {
	ctx := ctx5(t)
	dk := &deferredKill{ReplayTransport: manualScenario(nil).Transport}
	ad := newTestAdapter()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: dk, HolderID: "holder-k"}, nil
	}
	r, err := ad.Open(ctx, host, defaultReq())
	if err != nil {
		t.Fatal(err)
	}
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	dk.PushStdoutLine(lifecycle(res.MessageID, "started"))
	dk.PushStdoutLine(initLine)
	until[runtime.TurnStartedEvent](t, ctx, r, nil)
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_ = r.Close(short, true)
	cps := find[runtime.CheckpointEvent](until[runtime.CheckpointEvent](t, ctx, r, func(c runtime.CheckpointEvent) bool {
		return adapterState(t, c.State).Forced
	}))
	st := cps[len(cps)-1].State
	_ = dk.Detach()
	runtimetest.DrainAll(t, ctx, r.Events())

	tr2 := dk.ResumeFrom(st.LastSeq)
	t.Cleanup(func() { _ = tr2.Detach() })
	r2, err := ad.Attach(ctx, host, tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	tr2.PushExit(-1, "killed")
	evs := runtimetest.DrainAll(t, ctx, r2.Events())
	end := find[runtime.TurnEndedEvent](evs)
	closed := evs[len(evs)-1].(runtime.SessionClosedEvent)
	if len(end) != 1 || end[0].Status != runtime.TurnInterrupted || closed.Reason != runtime.CloseKilled {
		t.Errorf("after restart: turn %+v, closed %s", end, closed.Reason)
	}
}

// The CLI may ask twice for one tool call: each request is its own card, answered with
// its own request id and naming the tool call; the tool result closes both.
func TestTwoCardsForOneToolCall(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	tr := sc.Transport
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	tr.PushStdoutLine(lifecycle(res.MessageID, "started"))
	tr.PushStdoutLine(initLine)
	for _, id := range []string{"cr-a", "cr-b"} {
		tr.PushStdoutLine(`{"type":"control_request","request_id":"` + id + `","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make"},"tool_use_id":"toolu_m"}}`)
	}
	evs := until[runtime.InteractionOpenedEvent](t, ctx, r, nil)
	evs = append(evs, until[runtime.InteractionOpenedEvent](t, ctx, r, nil)...)
	ops := find[runtime.InteractionOpenedEvent](evs)
	if len(ops) != 2 || ops[0].ID == ops[1].ID {
		t.Fatalf("cards %+v", ops)
	}
	tr.ResetWrites()
	if err := r.Respond(ctx, ops[0].ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); err != nil {
		t.Fatal(err)
	}
	if w := lastWrite(t, tr); !strings.Contains(w, `"request_id":"cr-a"`) || !strings.Contains(w, `"toolUseID":"toolu_m"`) {
		t.Errorf("answer %s", w)
	}
	tr.PushStdoutLine(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_m","content":"ok"}]}}`)
	cl := find[runtime.InteractionClosedEvent](until[runtime.ToolCompletedEvent](t, ctx, r, nil))
	if len(cl) != 2 || cl[1].ID != ops[1].ID {
		t.Errorf("closed %+v", cl)
	}
}

// Sign-in errors: only Claude Code's own messages count at the handshake, and a turn
// that fails for want of sign-in says so in its error kind.
func TestSignInErrors(t *testing.T) {
	for _, c := range []struct {
		stderr string
		auth   bool
	}{
		{"Error: Invalid API key · Please run /login", true},
		{"OAuth token revoked · Please run /login", true},
		{"Voice mode requires a Claude.ai account. Please run /login to sign in.", false},
		{"see https://example.com/login for help", false},
	} {
		if needsLogin(c.stderr) != c.auth {
			t.Errorf("needsLogin(%q) = %v", c.stderr, !c.auth)
		}
	}
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	res := send(t, ctx, r, runtime.TurnInput{Text: "go"})
	sc.Transport.PushStdoutLine(lifecycle(res.MessageID, "started"))
	sc.Transport.PushStdoutLine(initLine)
	sc.Transport.PushStdoutLine(`{"type":"result","subtype":"success","is_error":true,"api_error_status":401,"result":"Invalid API key · Please run /login","terminal_reason":"completed","session_id":"` + fixtureSession + `"}`)
	end := find[runtime.TurnEndedEvent](until[runtime.TurnEndedEvent](t, ctx, r, nil))[0]
	if end.Status != runtime.TurnFailed || end.Error == nil || end.Error.Kind != "auth" {
		t.Errorf("turn without sign-in ended %s %+v", end.Status, end.Error)
	}
}
