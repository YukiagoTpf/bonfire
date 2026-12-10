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

// r5ToolUseEntry is an assistant entry that ended on a tool call.
func r5ToolUseEntry(id, parent string) string {
	return fmt.Sprintf(`{"type":"message","id":%q,"parentId":%q,"timestamp":"2026-11-24T12:00:01.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"x","arguments":{}}],"stopReason":"toolUse"}}`, id, parent)
}

func r5ToolResultMsg(phase string) string {
	return fmt.Sprintf(`{"type":"message_%s","message":{"role":"toolResult","toolCallId":"call_a1","toolName":"write","content":[{"type":"text","text":"done"}],"isError":false,"timestamp":1795518445720}}`, phase)
}

// R5-1: the most common steer: typed while a tool ran, Pi injects it right after the
// tool result. It stays in the same Bonfire turn live. Fork(that turn) must copy
// the whole turn. With the new "user after toolResult starts a turn" heuristic the
// last recorded turn falls back to the file structure and is cut at the steer.
func TestR5SteerAfterToolResultInLastTurn(t *testing.T) {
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
			appendRaw(t, file, userEntry("u1", "", text), asstEntry("a1", "u1", "ok", "stop"))
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
				tr.PushStdoutLine(f)
			}
			return
		}
		// Turn 2: tool call, tool result, steer injected after the tool result, final answer.
		appendRaw(t, file,
			userEntry("u2", "a1", text), r5ToolUseEntry("a2", "u2"), toolResultEntry("r2", "a2"),
			userEntry("u3", "r2", "also do X"), asstEntry("a3", "u3", "did X", "stop"))
		for _, f := range []string{
			frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
			assistantStart(), assistantEnd("calling", "toolUse"),
			toolStartFrame, toolEndFrame, r5ToolResultMsg("start"), r5ToolResultMsg("end"), turnEnd("toolUse"),
			frameTurnStart, userStart("also do X"), userEnd("also do X"),
			assistantStart(), assistantEnd("did X", "stop"), turnEnd("stop"),
			frameAgentEnd, frameSettled,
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
	ids := anchorsOf(t, r)
	if len(ids) != 2 {
		t.Fatalf("live turns = %v, want 2 (the steer is an interjection)", ids)
	}
	if _, err := r.Fork(context.Background(), runtime.TurnRef{Anchor: ids[1]}); err != nil {
		t.Fatalf("Fork(t2): %v", err)
	}
	fork := onlyForkNextTo(t, file)
	got := entryIDs(fork.Entries)
	t.Logf("Fork(last turn) copied %v", got)
	want := []string{"u1", "a1", "u2", "a2", "r2", "u3", "a3"}
	if !slices.Equal(got, want) {
		t.Errorf("Fork(last turn with a steer after a tool) copied %v, want the whole turn %v", got, want)
	}
}

// R5-1b: same structure, imported/unrecorded session (no records). Shows that the
// file heuristic now splits the common steer shape for every unrecorded turn.
func TestR5UnrecordedSteerAfterToolResult(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	writeSessionFile(t, file, sessionID, testCwd, []string{
		userEntry("u1", "", "one"), r5ToolUseEntry("a1", "u1"), toolResultEntry("r1", "a1"),
		userEntry("u2", "r1", "steer"), asstEntry("a2", "u2", "ok", "stop"),
		userEntry("u3", "a2", "next"), asstEntry("a3", "u3", "ok", "stop"),
	})
	r, _, _ := openWithFile(t, file)
	if _, err := r.Fork(context.Background(), runtime.TurnRef{Anchor: "u1"}); err != nil {
		t.Fatalf("Fork: %v", err)
	}
	got := entryIDs(onlyForkNextTo(t, file).Entries)
	t.Logf("Fork(anchor u1) copied %v (steer-after-tool read as a new turn when only [u1 a1 r1])", got)
	if want := []string{"u1", "a1", "r1", "u2", "a2"}; !slices.Equal(got, want) {
		t.Errorf("Fork(anchor u1) copied %v, want the turn with its steer %v", got, want)
	}
}

// steerRaceScript: run 1 ends and settles in Pi while the steer is on its way (the
// runner has not read agent_end yet, so it still writes the steer); Pi answers
// "started" and immediately runs it. (A steer sent after the runner read the
// final agent_end is refused before writing: TestSteerAfterRunEndIsBusy.) fast=true pushes the whole steer
// run through agent_settled in the same burst as the response.
func steerRaceScript(t *testing.T, fast bool) *runtimetest.ReplayTransport {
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
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop")} {
				tr.PushStdoutLine(f)
			}
		default:
			if n == 2 {
				tr.PushStdoutLine(frameAgentEnd)
				tr.PushStdoutLine(frameSettled)
			}
			// Pi 1.6.0: preflightResult("started") fires right before agent.prompt,
			// so the response and agent_start arrive back to back.
			lines := []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart(text), userEnd(text)}
			if fast || n > 2 {
				lines = append(lines, assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled)
			}
			tr.PushStdout([]byte(strings.Join(lines, "\n") + "\n"))
			if !fast && n == 2 {
				go func() {
					time.Sleep(80 * time.Millisecond)
					for _, f := range []string{assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
						tr.PushStdoutLine(f)
					}
				}()
			}
		}
	})
	return tr
}

// R5-2: steer that Pi turns into a new run. Expect: the steer's run is a user turn
// carrying c2, the next prompt's run carries c3, nothing stays pending.
func TestR5SteerStartedAttribution(t *testing.T) {
	ctx := context.Background()
	tr := steerRaceScript(t, false)
	host := p3Host(t, tr)
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.MessageEvent); return ok })
	time.Sleep(30 * time.Millisecond)
	res, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer, ClientMsgID: "c2"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Disposition != runtime.DispositionStarted {
		t.Errorf("steer disposition = %s, want started", res.Disposition)
	}
	time.Sleep(200 * time.Millisecond)
	res, err = r.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c3"})
	if err != nil {
		t.Fatalf("next send: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	var starts []runtime.TurnStartedEvent
	for _, ev := range drainEvents(r.Events(), 150*time.Millisecond) {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			starts = append(starts, ts)
		}
	}
	for _, ts := range starts {
		t.Logf("TurnStarted trig=%s agentInit=%v client=%q prompt=%q", ts.Trigger, ts.AgentInitiated, ts.ClientMsgID, ts.Prompt)
	}
	if len(starts) != 2 || starts[0].ClientMsgID != "c2" || starts[1].ClientMsgID != "c3" || starts[1].Prompt != "next" {
		t.Errorf("turn attribution wrong: want [c2 steer, c3 next]")
	}
	if ok, why := r.CanIdleRelease(); !ok {
		var st adapterState
		_ = json.Unmarshal(r.State().AdapterState, &st)
		t.Errorf("CanIdleRelease=false (%s) pending=%+v", why, st.Pending)
	}
}

// R5-3: the steer's run finishes in the same burst as the "started" response. The
// late awaitingStart=true from Send must not leave the session busy forever.
func TestR5SteerStartedFastRunLeavesBusy(t *testing.T) {
	ctx := context.Background()
	stuck := 0
	const rounds = 30
	for i := 0; i < rounds; i++ {
		tr := steerRaceScript(t, true)
		host := p3Host(t, tr)
		r, err := New().Open(ctx, host, openReq(t))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
			t.Fatal(err)
		}
		lastSeq := tr.LastSeq()
		waitFor(t, r.Events(), func(ev runtime.Event) bool {
			cp, ok := ev.(runtime.CheckpointEvent)
			return ok && cp.State.LastSeq >= lastSeq
		})
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "steer", When: runtime.WhenSteer, ClientMsgID: "c2"}); err != nil {
			t.Fatal(err)
		}
		// agent_settled starts the native-anchor lookup. The steer's turn
		// ends only once that lookup finishes.
		var steerTurn string
		waitFor(t, r.Events(), func(ev runtime.Event) bool {
			if start, ok := ev.(runtime.TurnStartedEvent); ok && start.ClientMsgID == "c2" {
				steerTurn = start.TurnID
			}
			end, ok := ev.(runtime.TurnEndedEvent)
			return ok && steerTurn != "" && end.TurnID == steerTurn
		})
		var st adapterState
		_ = json.Unmarshal(r.State().AdapterState, &st)
		ok, why := r.CanIdleRelease()
		sendCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		_, sendErr := r.Send(sendCtx, runtime.TurnInput{Text: "after", ClientMsgID: "c3"})
		cancel()
		if !ok || errors.Is(sendErr, runtime.ErrTurnBusy) {
			stuck++
			if stuck == 1 {
				t.Logf("round %d: CanIdleRelease=%v (%s) awaiting=%v pending=%+v next Send=%v", i, ok, why, st.AwaitingTurn, st.Pending, sendErr)
			}
		}
		_ = r.Close(ctx, true)
	}
	if stuck > 0 {
		t.Errorf("%d/%d rounds left the idle session busy after a steer that Pi ran as a new turn", stuck, rounds)
	}
}

// openOnHost opens (or resumes) a runner on a shared host so the StateDir - and
// with it the turn sidecar - is the same across holders, as in the daemon.
func openOnHost(t *testing.T, host *runtimetest.FakeHost, file, holder string, resume bool, forkFile string) runtime.Runner {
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
			return
		case cmdGetState:
			target := file
			if forkFile != "" {
				target = forkFile
			}
			tr.PushStdoutLine(resp(cmdGetState, id, strings.ReplaceAll(stateJSONWithFile(target), sessionID, "01a20d48-0000-7000-8000-0000000000ee")))
			return
		case cmdPrompt:
		default:
			return
		}
		text, _ := cmd["message"].(string)
		appendSessionTurn(t, file, text)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
			tr.PushStdoutLine(f)
		}
	})
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: holder}, nil
	}
	req := openReq(t)
	if resume {
		req.ResumeNativeID = sessionID
	}
	r, err := New().Open(context.Background(), host, req)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// R5-6: Pi resolves labels over the whole file (labelsById), not only the label
// entries on the kept path. A label added late for an early entry is kept by Pi's
// createBranchedSession; a label cleared after the cut is dropped by Pi.
func TestR5ForkLabelsLikePi(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	writeSessionFile(t, file, sessionID, testCwd, []string{
		userEntry("u1", "", "one"),
		asstEntry("a1", "u1", "ok", "stop"),
		`{"type":"label","id":"l1","parentId":"a1","timestamp":"2026-11-24T12:00:01.500Z","targetId":"a1","label":"old"}`,
		userEntry("u2", "l1", "two"),
		asstEntry("a2", "u2", "ok", "stop"),
		// Late label for u1, and the a1 label cleared - both after the cut.
		`{"type":"label","id":"l2","parentId":"a2","timestamp":"2026-11-24T12:00:05.000Z","targetId":"u1","label":"start"}`,
		`{"type":"label","id":"l3","parentId":"l2","timestamp":"2026-11-24T12:00:06.000Z","targetId":"a1"}`,
	})
	path, _, err := writeForkFile(file, "u2", false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	t.Logf("fork file:\n%s", raw)
	if !strings.Contains(string(raw), `"label":"start"`) {
		t.Errorf("label for u1 (set after the cut) dropped; Pi's createBranchedSession keeps it")
	}
	if strings.Contains(string(raw), `"label":"old"`) {
		t.Errorf("label for a1 was cleared later; Pi's createBranchedSession does not write it")
	}
}

// R5-7: fork file and sidecar permissions: os.CreateTemp is 0600, Pi's own files
// are 0644 (umask-dependent).
func TestR5ForkFileMode(t *testing.T) {
	file := writeSessionWithUsers(t, "a", "b")
	path, _, err := writeForkFile(file, "", true)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	pst, _ := os.Stat(file)
	t.Logf("fork mode %v, parent mode %v", st.Mode().Perm(), pst.Mode().Perm())
	if st.Mode().Perm() != pst.Mode().Perm() {
		t.Errorf("fork mode %v, want the parent's %v (Pi creates both under the same umask)", st.Mode().Perm(), pst.Mode().Perm())
	}
}

// R5-8: re-encoding through map[string]any changes lone surrogates (JS can write
// them; Go decodes them to U+FFFD) - Pi's own createBranchedSession keeps them.
func TestR5ForkKeepsLoneSurrogate(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	writeSessionFile(t, file, sessionID, testCwd, []string{
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-11-24T12:00:00.000Z","message":{"role":"user","content":[{"type":"text","text":"cut \ud83d here <b>&"}]}}`,
		asstEntry("a1", "u1", "ok", "stop"),
	})
	path, _, err := writeForkFile(file, "", true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	t.Logf("fork:\n%s", raw)
	if !strings.Contains(string(raw), `\ud83d`) {
		t.Errorf("lone surrogate replaced in the copy")
	}
}

// R5-11: the replayed-exit branch proper: a state whose LastSeq covers the exit
// frame but that was taken before handleExit marked it Ended (State() only holds
// r.mu). The author's TestReplayedExitFrameClosesAsCrashed attaches from the
// Ended checkpoint and never reaches handleFrame.
func TestR5ReplayedExitBranch(t *testing.T) {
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
	state := last.State
	var st adapterState
	_ = json.Unmarshal(state.AdapterState, &st)
	st.Ended, st.EndReason, st.EndExit, st.EndErr = false, "", 0, ""
	state.AdapterState, _ = json.Marshal(st)
	r2, err := ad.Attach(ctx, host, withEntries(tr.ResumeFrom(state.LastSeq-1), ""), state)
	if err != nil {
		t.Fatal(err)
	}
	evs := drain(t, r2.Events())
	closed, ok := evs[len(evs)-1].(runtime.SessionClosedEvent)
	if !ok || closed.Reason != runtime.CloseCrashed {
		t.Fatalf("replayed exit closed as %+v, want crashed", evs[len(evs)-1])
	}
}
