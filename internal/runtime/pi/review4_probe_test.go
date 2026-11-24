package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// zzAppendRaw appends raw entry lines to a session file.
func zzAppendRaw(t *testing.T, file string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

func zzUserEntry(id, parent, text string) string {
	p := "null"
	if parent != "" {
		p = fmt.Sprintf("%q", parent)
	}
	return fmt.Sprintf(`{"type":"message","id":%q,"parentId":%s,"timestamp":"2026-11-24T12:00:00.000Z","message":{"role":"user","content":[{"type":"text","text":%q}]}}`, id, p, text)
}

func zzAsstEntry(id, parent, text, stop string) string {
	return fmt.Sprintf(`{"type":"message","id":%q,"parentId":%q,"timestamp":"2026-11-24T12:00:01.000Z","message":{"role":"assistant","content":[{"type":"text","text":%q}],"stopReason":%q}}`, id, parent, text, stop)
}

func zzToolResultEntry(id, parent string) string {
	return fmt.Sprintf(`{"type":"message","id":%q,"parentId":%q,"timestamp":"2026-11-24T12:00:02.000Z","message":{"role":"toolResult","toolCallId":"c1","toolName":"x","content":[{"type":"text","text":"done"}],"isError":false}}`, id, parent)
}

// R1: Fork(latest) while a turn runs, with the running prompt already persisted
// (Pi appends the user message at its message_end, before the answer).
func TestR4ForkLatestWhileRunningPromptPersisted(t *testing.T) {
	file := writeSessionWithUsers(t, "a")
	tr := script(handshakeWithFile(file))
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		// What real Pi does: the prompt lands in the file right away.
		zzAppendRaw(t, file, zzUserEntry("u2", "a1", "long"))
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{frameAgentStart, frameTurnStart, userStart("long"), userEnd("long"), assistantStart()} {
			tr.PushStdoutLine(f)
		}
	})
	host := p3Host(t, tr)
	r, err := New().Open(context.Background(), host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "long"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.MessageEvent); return ok })
	if _, err := r.Fork(context.Background(), runtime.TurnRef{}); err != nil {
		t.Fatalf("Fork(latest): %v", err)
	}
	fork := onlyForkNextTo(t, file)
	got := entryIDs(fork.Entries)
	t.Logf("Fork(latest) mid-turn copied %v", got)
	if !slices.Equal(got, []string{"u1", "a1"}) {
		t.Errorf("Fork(latest) while running copied %v, want [u1 a1] (everything before the running turn)", got)
	}
}

// R2: after idle release / resume (new holder) runtimeenv still sends the old
// TurnID plus Prompt/Skip. The adapter must use the prompt, not fail.
func TestR4ResumedForkByOldTurnIDWithPrompt(t *testing.T) {
	file := newSessionFile(t)
	// Process 1 runs two turns.
	r1, _, _ := openWithFile(t, file)
	runTurns(t, r1, "first ask", "second ask")
	ids := turnIDsOf(t, r1)
	_ = r1.Close(context.Background(), true)

	// Process 2 (another holder) resumes the same file.
	r2, _, _ := zzOpenResumedHolder(t, file, "holder-2")
	for _, at := range []runtime.TurnRef{
		{TurnID: ids[0], Prompt: "first ask"},
		{TurnID: ids[0], Prompt: "first ask", Skip: 0},
	} {
		_, err := r2.Fork(context.Background(), at)
		t.Logf("resumed Fork(%+v) = %v", at, err)
		if err != nil {
			t.Errorf("resumed Fork with old TurnID + Prompt failed: %v (Prompt was supplied)", err)
		}
	}
	_, err := r2.Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{TurnID: ids[1], Prompt: "second ask"}})
	t.Logf("resumed Rewind(old t2 + prompt) = %v", err)
	if err != nil {
		t.Errorf("resumed Rewind with old TurnID + Prompt failed: %v", err)
	}
}

func zzOpenResumedHolder(t *testing.T, file, holder string) (runtime.Runner, *runtimetest.FakeHost, *runtimetest.ReplayTransport) {
	t.Helper()
	tr := script(handshakeWithFile(file))
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdFork:
			tr.PushStdoutLine(resp(cmdFork, id, `{"text":"x","cancelled":false}`))
		case cmdGetState:
			tr.PushStdoutLine(resp(cmdGetState, id, strings.ReplaceAll(stateJSONWithFile(file), sessionID, "01a20d48-0000-7000-8000-0000000000ee")))
		}
	})
	host := p3Host(t, tr)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: holder}, nil
	}
	req := openReq(t)
	req.ResumeNativeID = sessionID
	r, err := New().Open(context.Background(), host, req)
	if err != nil {
		t.Fatal(err)
	}
	return r, host, tr
}

// R3: Attach from the final (exited) checkpoint, then any call that emits.
func TestR4EndedAttachThenSend(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	host := p3Host(t, tr)
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	tr.PushExit(1, "boom")
	var last runtime.CheckpointEvent
	for ev := range r.Events() {
		if cp, ok := ev.(runtime.CheckpointEvent); ok {
			last = cp
		}
	}
	var st adapterState
	_ = json.Unmarshal(last.State.AdapterState, &st)
	if !st.Ended {
		t.Fatalf("final checkpoint not ended: %+v", st)
	}
	tr2 := tr.ResumeFrom(last.State.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, last.State)
	if err != nil {
		t.Fatal(err)
	}
	for range r2.Events() {
	}
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("Send on an exited-attach runner panicked: %v", p)
		}
	}()
	_, err = r2.Send(ctx, runtime.TurnInput{Text: "hi"})
	t.Logf("Send after exited Attach: %v", err)
}

// R4: a steer Pi delivers after a *final* assistant message (no tool call) stays
// in the same Bonfire turn live, but the file looks like a new prompt.
func TestR4SteerAfterFinalAnswerSplitsTurn(t *testing.T) {
	file := newSessionFile(t)
	n := 0
	tr := script(handshakeWithFile(file))
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		n++
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		if n == 1 {
			// File: prompt, final answer, then a steer the agent loop picked up after
			// the final answer, and the answer to it - one Bonfire turn.
			zzAppendRaw(t, file,
				zzUserEntry("u1", "", text), zzAsstEntry("a1", "u1", "ok", "stop"),
				zzUserEntry("u2", "a1", "also do X"), zzAsstEntry("a2", "u2", "did X", "stop"))
			for _, f := range []string{
				frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
				assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"),
				frameTurnStart, userStart("also do X"), userEnd("also do X"),
				assistantStart(), assistantEnd("did X", "stop"), turnEnd("stop"),
				frameAgentEnd, frameSettled,
			} {
				tr.PushStdoutLine(f)
			}
			return
		}
		zzAppendRaw(t, file, zzUserEntry("u3", "a2", text), zzAsstEntry("a3", "u3", "ok3", "stop"))
		for _, f := range []string{
			frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
			assistantStart(), assistantEnd("ok3", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	})
	host := p3Host(t, tr)
	r, err := New().Open(context.Background(), host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	runTurns(t, r, "first", "second")
	ids := turnIDsOf(t, r)
	if len(ids) != 2 {
		t.Fatalf("live turns = %v, want 2", ids)
	}
	if _, err := r.Fork(context.Background(), runtime.TurnRef{TurnID: ids[0]}); err != nil {
		t.Fatalf("Fork(t1): %v", err)
	}
	fork := onlyForkNextTo(t, file)
	got := entryIDs(fork.Entries)
	t.Logf("Fork(first live turn) copied %v", got)
	if !slices.Equal(got, []string{"u1", "a1", "u2", "a2"}) {
		t.Errorf("Fork(t1) copied %v, want the whole first turn [u1 a1 u2 a2]", got)
	}
}

// R5: a run that ended on a tool result (terminating tool / finishTurn "end"),
// then a new prompt. Round 6 decided the file rule the other way (a user message
// after a tool result is a steer, as in R6-G), so the expectation follows it.
func TestR4PromptAfterToolResultEndedRun(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	writeSessionFile(t, file, sessionID, testCwd, []string{
		zzUserEntry("u1", "", "one"),
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-11-24T12:00:01.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"x","arguments":{}}],"stopReason":"toolUse"}}`,
		zzToolResultEntry("r1", "a1"),
		zzUserEntry("u2", "r1", "two"),
		zzAsstEntry("a2", "u2", "ok", "stop"),
	})
	r, _, _ := openWithFile(t, file)
	if _, err := r.Fork(context.Background(), runtime.TurnRef{Anchor: "u1"}); err != nil {
		t.Fatalf("Fork: %v", err)
	}
	fork := onlyForkNextTo(t, file)
	got := entryIDs(fork.Entries)
	t.Logf("Fork(anchor u1) copied %v", got)
	if !slices.Equal(got, []string{"u1", "a1", "r1", "u2", "a2"}) {
		t.Errorf("Fork(turn one) copied %v, want [u1 a1 r1 u2 a2]", got)
	}
}

// R7: a startup dialog with an agent timeout that runs out before the handshake
// completes: it was never announced, yet it is closed, and a checkpoint goes out
// before SessionBound.
func TestR4StartupDialogExpiresDuringHandshake(t *testing.T) {
	ctx := context.Background()
	tr := runtimetest.NewReplayTransport()
	var host *runtimetest.FakeHost
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdGetState {
			return
		}
		id, _ := cmd["id"].(string)
		tr.PushStdoutLine(`{"type":"extension_ui_request","id":"uuid-c","method":"confirm","title":"T","message":"M","timeout":1000}`)
		go func() {
			time.Sleep(100 * time.Millisecond)
			host.Advance(5 * time.Second)
			time.Sleep(600 * time.Millisecond)
			tr.PushStdoutLine(resp(cmdGetState, id, stateJSON))
		}()
	})
	host = p3Host(t, tr)
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	evs := drainEvents(r.Events(), 300*time.Millisecond)
	bound := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.SessionBoundEvent:
			bound = true
		case runtime.CheckpointEvent:
			if !bound {
				t.Errorf("checkpoint before SessionBound: ref=%+v lastSeq=%d", e.State.Ref, e.State.LastSeq)
			}
		case runtime.InteractionOpenedEvent:
			t.Logf("opened %s", e.ID)
		case runtime.InteractionClosedEvent:
			t.Logf("closed %s (%s) bound=%v", e.ID, e.Reason, bound)
		}
	}
	_ = r.Close(ctx, true)
}

// R8: Rewind reuses user item ids already emitted for the abandoned branch.
func TestR4RewindReusesItemIDs(t *testing.T) {
	const forkedID = "01a20d48-0000-7000-8000-0000000000f5"
	file := newSessionFile(t)
	r, _, _ := openWithFile(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdFork:
			tr.PushStdoutLine(resp(cmdFork, id, `{"text":"x","cancelled":false}`))
		case cmdGetState:
			tr.PushStdoutLine(resp(cmdGetState, id, strings.ReplaceAll(stateJSONWithFile(file), sessionID, forkedID)))
		}
	})
	var items []string
	collectItems := func() {
		for _, ev := range drainEvents(r.Events(), 100*time.Millisecond) {
			if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser {
				items = append(items, m.ItemID)
			}
		}
	}
	for _, p := range []string{"one", "two"} {
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: p}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		collectItems()
	}
	ids := turnIDsOf(t, r)
	if _, err := r.Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{TurnID: ids[1]}}); err != nil {
		t.Fatal(err)
	}
	collectItems()
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "three"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	collectItems()
	t.Logf("user item ids across rewind: %v", items)
	_ = errors.New
}

// R9 (pre-existing): a steer that reaches Pi just after the run settled starts a
// new run ("started"), but the adapter reports Steered and leaves the steer in
// pending forever.
func TestR4SteerRacingSettle(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	n := 0
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		n++
		switch n {
		case 1:
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd} {
				tr.PushStdoutLine(f)
			}
		default:
			if n == 2 {
				// Pi had already settled run 1 when the steer arrived.
				tr.PushStdoutLine(frameSettled)
			}
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
				tr.PushStdoutLine(f)
			}
		}
	})
	host := p3Host(t, tr)
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.MessageEvent); return ok })
	time.Sleep(50 * time.Millisecond)
	res, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer, ClientMsgID: "c2"})
	t.Logf("steer send: %+v %v", res, err)
	time.Sleep(100 * time.Millisecond)
	res, err = r.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c3"})
	t.Logf("next send: %+v %v", res, err)
	time.Sleep(100 * time.Millisecond)
	for _, ev := range drainEvents(r.Events(), 200*time.Millisecond) {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			t.Logf("TurnStarted trig=%s agentInit=%v client=%q prompt=%q", ts.Trigger, ts.AgentInitiated, ts.ClientMsgID, ts.Prompt)
		}
	}
	ok, why := r.CanIdleRelease()
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	t.Logf("CanIdleRelease=%v (%s) pending=%+v", ok, why, st.Pending)
}

// R10: Echo keeps the full prompt in every checkpoint.
func TestR4EchoBloatsAdapterState(t *testing.T) {
	file := newSessionFile(t)
	r, _, _ := openWithFile(t, file)
	big := strings.Repeat("log line 0123456789 ", 2500) // ~50 KB pasted log
	before := len(r.State().AdapterState)
	runTurns(t, r, big, big+"2", big+"3")
	after := len(r.State().AdapterState)
	t.Logf("AdapterState: %d bytes before, %d bytes after three 50 KB prompts (soft limit ~8 KiB)", before, after)
}

// R11: an entry Go cannot decode into sessionEntry silently breaks the copied chain.
func TestR4UndecodableEntryBreaksForkChain(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	writeSessionFile(t, file, sessionID, testCwd, []string{
		zzUserEntry("u1", "", "one"),
		zzAsstEntry("a1", "u1", "ok", "stop"),
		`{"type":"compaction","id":"c1","parentId":"a1","timestamp":"2026-11-24T12:00:03.000Z","summary":"s","firstKeptEntryId":"u1","tokensBefore":1234.5}`,
		zzUserEntry("u2", "c1", "two"),
		zzAsstEntry("a2", "u2", "ok", "stop"),
	})
	_, newID, err := writeForkFile(file, "", true)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), newID) {
			got, _ := readSessionLines(filepath.Join(dir, e.Name()))
			t.Logf("clone of a 5-entry branch kept %d entries: %v", len(got.entries), zzMetaIDs(got.entries))
		}
	}
}

// R12: TestForkCancelledFails now passes for an unrelated reason.
func TestR4ForkCancelledReason(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	host := p3Host(t, tr)
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Fork(ctx, runtime.TurnRef{})
	t.Logf("Fork(latest) in the 'cancelled' setup fails with: %v; writes=%v", err, tr.WriteLines())
}

func zzMetaIDs(es []entryMeta) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}
