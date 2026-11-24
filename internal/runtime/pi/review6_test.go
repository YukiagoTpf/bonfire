package pi

import (
	"context"
	"encoding/json"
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

// templateScript: turn 1 runs a tool; a queued message sent meanwhile is a prompt
// template, so Pi queues (and later delivers) the *expanded* text. Turn 2 is a
// plain prompt.
func templateScript(t *testing.T, behavior string) *runtimetest.ReplayTransport {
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
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("calling", "toolUse"), toolStartFrame} {
				tr.PushStdoutLine(f)
			}
		case 2:
			// Pi 1.6.0 _preparePrompt: expandPromptTemplate, then _queueSteer/_queueFollowUp
			// push the expanded text and emit queue_update before the response.
			expanded := "Review the diff carefully. " + strings.TrimPrefix(text, "/review ")
			key := "steering"
			if behavior == "followUp" {
				key = "followUp"
			}
			other := "followUp"
			if key == "followUp" {
				other = "steering"
			}
			tr.PushStdoutLine(fmt.Sprintf(`{"type":"queue_update",%q:[%q],%q:[]}`, key, expanded, other))
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
			lines := []string{toolEndFrame, r5ToolResultMsg("start"), r5ToolResultMsg("end"), turnEnd("toolUse")}
			if behavior == "followUp" {
				lines = append(lines, frameTurnStart, assistantStart(), assistantEnd("done", "stop"), turnEnd("stop"))
			}
			lines = append(lines,
				frameTurnStart,
				`{"type":"queue_update","steering":[],"followUp":[]}`,
				userStart(expanded), userEnd(expanded),
				assistantStart(), assistantEnd("reviewed", "stop"), turnEnd("stop"),
				frameAgentEnd, frameSettled)
			for _, f := range lines {
				tr.PushStdoutLine(f)
			}
		default:
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
				tr.PushStdoutLine(f)
			}
		}
	})
	return tr
}

func runTemplateCase(t *testing.T, when runtime.TurnWhen, behavior string) {
	ctx := context.Background()
	tr := templateScript(t, behavior)
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.ToolStartedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "/review main.go", When: when, ClientMsgID: "c2"}); err != nil {
		t.Fatal(err)
	}
	var evs []runtime.Event
	ends := 0
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == map[string]int{"steer": 1, "followUp": 2}[behavior]
	})...)
	time.Sleep(50 * time.Millisecond)
	ok, why := r.CanIdleRelease()
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	if !ok {
		t.Errorf("idle after the turn but CanIdleRelease=false (%s); pending=%+v", why, st.Pending)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "next", ClientMsgID: "c3"}); err != nil {
		t.Fatalf("next Send: %v", err)
	}
	evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			t.Logf("TurnStarted client=%q prompt=%q trigger=%s", ts.ClientMsgID, ts.Prompt, ts.Trigger)
		}
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser {
			t.Logf("  user item client=%q interjection=%v text=%q", m.ClientMsgID, m.Interjection, m.Text)
		}
	}
	last := evs[0]
	for _, ev := range evs {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			last = ts
		}
	}
	if ts := last.(runtime.TurnStartedEvent); ts.ClientMsgID != "c3" || ts.Prompt != "next" {
		t.Errorf("turn for Send(next, c3) started as client=%q prompt=%q", ts.ClientMsgID, ts.Prompt)
	}
	_ = r.Close(ctx, true)
}

// R6-A: a steer that is a prompt template (Pi queues the expanded text) never
// leaves pending; with c7308b0 the next agent_start claims it as the user turn.
func TestR6TemplateSteerLeaksPending(t *testing.T) {
	runTemplateCase(t, runtime.WhenSteer, "steer")
}

// R6-A': same for a follow-up (pre-existing path, openTurn case WhenAfterTurn).
func TestR6TemplateFollowUpLeaksPending(t *testing.T) {
	runTemplateCase(t, runtime.WhenAfterTurn, "followUp")
}

// R6-B: Interrupt sets awaitingClear before clear_queue reaches Pi. If Pi takes the
// queued follow-up in that window, its queue_update is read as the clear: the
// client is told QueueCancelled, the turn is not split and the follow-up lands in
// the old turn as an anonymous interjection.
func TestR6InterruptRacesFollowUpTake(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	n := 0
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdPrompt:
			n++
			text, _ := cmd["message"].(string)
			if n == 1 {
				tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
				for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("calling", "toolUse"), toolStartFrame} {
					tr.PushStdoutLine(f)
				}
				return
			}
			tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":["later"]}`)
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
		case cmdClearQueue:
			// Pi took the follow-up just before the clear arrived.
			for _, f := range []string{toolEndFrame, r5ToolResultMsg("start"), r5ToolResultMsg("end"), turnEnd("toolUse"),
				frameTurnStart, assistantStart(), assistantEnd("done", "stop"), turnEnd("stop"),
				frameTurnStart, `{"type":"queue_update","steering":[],"followUp":[]}`, userStart("later"), userEnd("later")} {
				tr.PushStdoutLine(f)
			}
			tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
			tr.PushStdoutLine(resp(cmdClearQueue, id, `{"steering":[],"followUp":[]}`))
		case cmdAbort:
			for _, f := range []string{assistantStart(), assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd, frameSettledAbort} {
				tr.PushStdoutLine(f)
			}
			tr.PushStdoutLine(resp(cmdAbort, id, ""))
		}
	})
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.ToolStartedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "later", When: runtime.WhenAfterTurn, ClientMsgID: "c2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	evs := drainEvents(r.Events(), 300*time.Millisecond)
	var starts []runtime.TurnStartedEvent
	cancelled := false
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			starts = append(starts, e)
		case runtime.QueueEvent:
			t.Logf("queue %s client=%s", e.State, e.ClientMsgID)
			if e.State == runtime.QueueCancelled && e.ClientMsgID == "c2" {
				cancelled = true
			}
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				t.Logf("user item turn=%s client=%q interjection=%v %q", e.TurnID, e.ClientMsgID, e.Interjection, e.Text)
			}
		}
	}
	if cancelled {
		t.Errorf("client told the follow-up was cancelled, but Pi ran it")
	}
	if len(starts) != 1 || starts[0].ClientMsgID != "c2" {
		t.Errorf("follow-up Pi took did not open its own turn: %+v", starts)
	}
	_ = r.Close(ctx, true)
}

// R6-C: a continuation turn (agent-initiated run with no user message) shares
// PromptUserIndex with the next user turn. Fork by anchor/prompt then uses the
// continuation's end position and drops the user turn from its own fork.
func TestR6ForkByAnchorAfterContinuationTurn(t *testing.T) {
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
		if n == 1 {
			appendRaw(t, file, userEntry("u1", "", text), asstEntry("a1", "u1", "ok", "stop"))
		} else {
			appendRaw(t, file, userEntry("u2", "c1", text), asstEntry("a3", "u2", "ok", "stop"))
		}
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
			tr.PushStdoutLine(f)
		}
	})
	host := p3Host(t, tr)
	r, err := New().Open(context.Background(), host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	runTurns(t, r, "first")
	// An extension's sendMessage(triggerTurn) starts a run with a custom message only.
	appendRaw(t, file,
		`{"type":"custom_message","id":"c1","parentId":"a1","timestamp":"2026-11-24T12:00:02.000Z","customType":"ping","content":"tick","display":true}`)
	for _, f := range []string{frameAgentStart, frameTurnStart, assistantStart(), assistantEnd("pong", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
		tr.PushStdoutLine(f)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	runTurns(t, r, "second")
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	for _, rec := range st.Turns {
		t.Logf("record %+v", rec)
	}
	if _, err := r.Fork(context.Background(), runtime.TurnRef{Anchor: "u2"}); err != nil {
		t.Fatalf("Fork(anchor u2): %v", err)
	}
	got := entryIDs(onlyForkNextTo(t, file).Entries)
	if !slices.Equal(got, []string{"u1", "a1", "c1", "u2", "a3"}) {
		t.Errorf("Fork(anchor of the last turn) copied %v, want the whole branch", got)
	}
}

// R6-D: the commit says the sidecar "is touched on load"; loading never refreshes
// its mtime, so a session resumed without settling a turn keeps aging toward pruning.
func TestR6SidecarTouchedOnLoad(t *testing.T) {
	file := newSessionFile(t)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	r1 := openOnHost(t, host, file, "holder-1", false, "")
	runTurns(t, r1, "one")
	_ = r1.Close(context.Background(), true)
	matches, _ := filepath.Glob(filepath.Join(host.StateDir(), "pi-turns-*.json"))
	if len(matches) != 1 {
		t.Fatalf("sidecars = %v", matches)
	}
	old := time.Now().Add(-80 * 24 * time.Hour)
	_ = os.Chtimes(matches[0], old, old)
	r2 := openOnHost(t, host, file, "holder-2", true, "")
	defer r2.Close(context.Background(), true)
	st, _ := os.Stat(matches[0])
	if st.ModTime().Before(time.Now().Add(-time.Hour)) {
		t.Errorf("sidecar mtime %v not refreshed by handshake load", st.ModTime())
	}
}

// R6-F: a record whose prompt no longer verifies (the session was branched in a
// terminal Pi) falls back to Prompt matching, but turnEndIndex still uses the stale
// record's EndUserIndex by TurnID - here it cuts at the matched prompt itself.
func TestR6StaleRecordEndAfterPromptFallback(t *testing.T) {
	file := newSessionFile(t)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	r1 := openOnHost(t, host, file, "holder-1", false, "")
	runTurns(t, r1, "a", "b", "c")
	ids := turnIDsOf(t, r1)
	_ = r1.Close(context.Background(), true)
	// Terminal Pi: /tree back to a1, then "x" and "b" on a new branch.
	appendRaw(t, file,
		userEntry("x2", "a1", "x"), asstEntry("y2", "x2", "ok", "stop"),
		userEntry("x3", "y2", "b"), asstEntry("y3", "x3", "ok", "stop"))
	r2 := openOnHost(t, host, file, "holder-2", true, "")
	defer r2.Close(context.Background(), true)
	before, _ := os.ReadDir(filepath.Dir(file))
	if _, err := r2.Fork(context.Background(), runtime.TurnRef{TurnID: ids[1], Prompt: "b"}); err != nil {
		t.Fatalf("Fork: %v", err)
	}
	after, _ := os.ReadDir(filepath.Dir(file))
	var got []string
	for _, a := range after {
		if !slices.ContainsFunc(before, func(b os.DirEntry) bool { return b.Name() == a.Name() }) && strings.HasSuffix(a.Name(), ".jsonl") {
			es, _ := readSessionEntries(filepath.Join(filepath.Dir(file), a.Name()))
			got = entryIDs(es)
		}
	}
	if !slices.Contains(got, "x3") {
		t.Errorf("Fork(turn 'b') copied %v: the matched turn's own prompt x3 is missing", got)
	}
}

// R6-G: round 5 #2 asked to drop the "user after toolResult starts a turn" rule
// for unrecorded turns. branchTurns still has it, so Fork(Prompt "one") resolves
// "one" with promptTurns (steer inside) and then cuts at that very steer.
func TestR6UnrecordedSteerAfterToolByPrompt(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	writeSessionFile(t, file, sessionID, testCwd, []string{
		userEntry("u1", "", "one"), r5ToolUseEntry("a1", "u1"), toolResultEntry("r1", "a1"),
		userEntry("u2", "r1", "steer"), asstEntry("a2", "u2", "ok", "stop"),
		userEntry("u3", "a2", "next"), asstEntry("a3", "u3", "ok", "stop"),
	})
	r, _, _ := openWithFile(t, file)
	if _, err := r.Fork(context.Background(), runtime.TurnRef{TurnID: "imported", Prompt: "one"}); err != nil {
		t.Fatalf("Fork: %v", err)
	}
	got := entryIDs(onlyForkNextTo(t, file).Entries)
	if !slices.Equal(got, []string{"u1", "a1", "r1", "u2", "a2"}) {
		t.Errorf("Fork(prompt 'one') copied %v, want the turn with its steer [u1 a1 r1 u2 a2]", got)
	}
}

// R6-H: during a turn the checkpoint still carries the full prompt (turnState.Prompt)
// and pending text, so a 50 KB prompt makes every per-frame checkpoint >50 KB.
func TestR6CheckpointDuringBigTurn(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), textDelta("x")} {
			tr.PushStdoutLine(f)
		}
	})
	r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx, true)
	big := strings.Repeat("y", 50<<10)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: big, ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	maxSize := 0
	deadline := time.After(time.Second)
	for done := false; !done; {
		select {
		case ev := <-r.Events():
			if cp, ok := ev.(runtime.CheckpointEvent); ok && len(cp.State.AdapterState) > maxSize {
				maxSize = len(cp.State.AdapterState)
			}
			if _, ok := ev.(runtime.TextDeltaEvent); ok {
				done = true
			}
		case <-deadline:
			done = true
		}
	}
	time.Sleep(50 * time.Millisecond)
	for _, ev := range drainEvents(r.Events(), 50*time.Millisecond) {
		if cp, ok := ev.(runtime.CheckpointEvent); ok && len(cp.State.AdapterState) > maxSize {
			maxSize = len(cp.State.AdapterState)
		}
	}
	if maxSize > 8<<10 {
		t.Errorf("checkpoints during the turn reach %d bytes (soft limit ~8 KiB)", maxSize)
	}
}

// R6-I: the 2-client race seen in the simulator, reduced: two deferred follow-ups
// (Pi was emitting agent_settled) whose writes reach Pi in the opposite order of
// their pending registration. Each deferred prompt becomes its own run; openTurn
// claims pending[0], so the turns swap client ids and prompts.
func TestR6ConcurrentDeferredSendsSwap(t *testing.T) {
	failed := 0
	for seed := int64(1); seed <= 150; seed++ {
		p, r, res := simRound(t, seed, 8, false)
		for _, pr := range simCheck(p, r, res) {
			if strings.Contains(pr, "carries client") {
				failed++
				break
			}
		}
		_ = r.Close(context.Background(), true)
	}
	if failed > 0 {
		t.Errorf("%d/150 rounds with two concurrent clients misattributed a turn", failed)
	}
}

// R6-J: Pi writes custom/custom_message entries as {type, customType, data|content,
// details, id, parentId, ...}: the extension payload comes before the top-level
// parentId. rawFieldValue takes the first "parentId": key in the line, so a nested
// parentId in the payload is the one that gets rewritten.
func TestR6ForkPatchesNestedParentID(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	custom := `{"type":"custom","customType":"plan","data":{"items":[{"id":"t7","parentId":"t1","title":"x"}]},"id":"c1","parentId":"a1","timestamp":"2026-11-24T12:00:02.000Z"}`
	writeSessionFile(t, file, sessionID, testCwd, []string{
		userEntry("u1", "", "one"), asstEntry("a1", "u1", "ok", "stop"),
		custom,
		userEntry("u2", "c1", "two"), asstEntry("a2", "u2", "ok", "stop"),
	})
	path, _, err := writeForkFile(file, "", true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), custom) {
		var line string
		for _, l := range strings.Split(string(raw), "\n") {
			if strings.Contains(l, `"customType":"plan"`) {
				line = l
			}
		}
		t.Errorf("custom entry changed in the clone:\n got  %s\n want %s", line, custom)
	}
}

// R6-J': a nested non-string parentId makes the patched line invalid JSON (Pi's
// loader skips malformed lines, so the entry and every child's chain are lost).
func TestR6ForkPatchesNestedObjectParentID(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	custom := `{"type":"custom_message","customType":"sub","content":"done","display":true,"details":{"parentId":{"session":"s1"}},"id":"c1","parentId":"a1","timestamp":"2026-11-24T12:00:02.000Z"}`
	writeSessionFile(t, file, sessionID, testCwd, []string{
		userEntry("u1", "", "one"), asstEntry("a1", "u1", "ok", "stop"),
		custom,
		userEntry("u2", "c1", "two"), asstEntry("a2", "u2", "ok", "stop"),
	})
	path, _, err := writeForkFile(file, "", true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if !json.Valid([]byte(l)) {
			t.Errorf("fork wrote an invalid JSON line: %s", l)
		}
	}
}
