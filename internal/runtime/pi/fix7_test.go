package pi

// Round-7 fixes: tests beyond the reviewer's repros (review7_test.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// anchorFrom keeps the next cursor short of what came after the turn (m held
// message entries) on every path: the leaf moved to another branch, and a
// whole-session read where everything on the walk came after the turn.
func TestAnchorFromCursorStopsBeforeHeldOnEveryPath(t *testing.T) {
	entries := rawEntries(t,
		userEntry("u1", "c0", "one"), asstEntry("a1", "u1", "ok", "stop"),
		userEntry("u2", "a1", "two"), asstEntry("a2", "u2", "ok", "stop"),
	)
	for _, tc := range []struct {
		name         string
		in           []sessionEntry
		since        string
		full         bool
		k, m         int
		anchor, next string
		ok           bool
	}{
		{"other branch, nothing held", entries, "zz", false, 1, 0, "", "a2", true},
		{"other branch, the next turn held", entries, "zz", false, 1, 2, "", "a1", true},
		{"other branch, all of it held", entries[2:], "zz", false, 1, 2, "", "", false},
		{"other branch, more held than walked", entries[2:], "zz", false, 1, 5, "", "", false},
		{"whole session, all of it held", entries[2:], "", true, 1, 2, "", "", true},
		{"whole session, extension turn, next held", entries, "", true, 0, 2, "", "a1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			anchor, next, ok := anchorFrom(tc.in, "a2", tc.since, tc.full, tc.k, tc.m)
			if anchor != tc.anchor || next != tc.next || ok != tc.ok {
				t.Errorf("anchorFrom = %q, %q, %v; want %q, %q, %v", anchor, next, ok, tc.anchor, tc.next, tc.ok)
			}
		})
	}
}

// leftoverPi runs one prompt that never finishes on its own, takes steers into
// Pi's queue ("queued", echoed as Pi's expansion of a template), answers lookups
// from the file and clear_queue with onClear (nil: Pi's own order, the clear's
// queue_update then the answer listing what it dropped).
type leftoverPi struct {
	t       *testing.T
	file    string
	mu      sync.Mutex
	steers  []string // Pi's queue, as Pi reports it
	onClear func(id string, tr *runtimetest.ReplayTransport)
}

func (p *leftoverPi) handle(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
	id, _ := cmd["id"].(string)
	switch cmd["type"] {
	case cmdPrompt:
		text, _ := cmd["message"].(string)
		if cmd["streamingBehavior"] == "steer" {
			p.mu.Lock()
			p.steers = append(p.steers, strings.Replace(text, "/tpl ", "EXPANDED ", 1))
			b, _ := json.Marshal(map[string]any{"type": "queue_update", "steering": p.steers, "followUp": []string{}})
			p.mu.Unlock()
			tr.PushStdoutLine(string(b))
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
			return true
		}
		appendRaw(p.t, p.file, userEntry("u1", "", text))
		for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart()} {
			tr.PushStdoutLine(f)
		}
		return true
	case cmdClearQueue:
		if p.onClear != nil {
			p.onClear(id, tr)
			return true
		}
		p.mu.Lock()
		b, _ := json.Marshal(map[string]any{"steering": p.steers, "followUp": []string{}})
		p.steers = nil
		p.mu.Unlock()
		tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
		tr.PushStdoutLine(resp(cmdClearQueue, id, string(b)))
		return true
	}
	return false
}

// abort ends the run the way an extension's abort does: Pi keeps its queue.
func (p *leftoverPi) abort(tr *runtimetest.ReplayTransport) {
	appendRaw(p.t, p.file, asstEntry("a1", "u1", "", "aborted"))
	for _, f := range []string{assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd, frameSettledAbort} {
		tr.PushStdoutLine(f)
	}
}

func steerLeftOver(t *testing.T, p *leftoverPi, r runtime.Runner, text string) {
	t.Helper()
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	res, err := r.Send(context.Background(), runtime.TurnInput{Text: text, ClientMsgID: "c-steer", When: runtime.WhenSteer})
	if err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer: %+v %v", res, err)
	}
}

// A steer Pi queued but never injected is cleared and handed back before the
// turn ends: QueueDiscarded with the Send's ids and the text it sent, written as
// clear_queue ahead of the lookup, and the session can be released afterwards.
func TestLeftoverSteerIsClearedAndHandedBack(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "/tpl and the tests")
	p.abort(tr)
	var order []string
	var discarded runtime.QueueEvent
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			order = append(order, string(e.State))
			if e.State == runtime.QueueDiscarded {
				discarded = e
			}
		case runtime.TurnEndedEvent:
			order = append(order, "ended")
		}
	}
	if strings.Join(order, " ") != "queued discarded ended" {
		t.Fatalf("events = %v, want the steer queued, then discarded before the turn ended", order)
	}
	if discarded.ClientMsgID != "c-steer" || discarded.MessageID == "" || discarded.Text != "/tpl and the tests" || discarded.When != runtime.WhenSteer {
		t.Fatalf("discarded = %+v, want the Send's ids and the text it sent", discarded)
	}
	var kinds []string
	for _, w := range tr.WriteLines() {
		var cmd map[string]any
		_ = json.Unmarshal([]byte(w), &cmd)
		kinds = append(kinds, fmt.Sprint(cmd["type"]))
	}
	if i, j := slices.Index(kinds, cmdClearQueue), slices.Index(kinds, cmdGetEntries); i < 0 || j < i {
		t.Fatalf("writes %v: want clear_queue before the lookup", kinds)
	}
	for _, ev := range drainEvents(r.Events(), 100*time.Millisecond) {
		if q, ok := ev.(runtime.QueueEvent); ok {
			t.Fatalf("queue event after the hand-back: %+v", q)
		}
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("CanIdleRelease = false (%s) after the hand-back", why)
	}
}

// A run that started right after the settle took the steer before Pi read the
// clear: the clear's answer names nothing, so nothing is handed back, and the
// steer is that run's interjection with its client id.
func TestLeftoverSteerTakenBeforeTheClear(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		p.mu.Lock()
		text := p.steers[0]
		p.steers = nil
		p.mu.Unlock()
		appendRaw(t, file, customEntry("x1", "a1"), userEntry("s1", "x1", text), asstEntry("a2", "s1", "ok", "stop"))
		for _, f := range []string{frameAgentStart, frameTurnStart,
			`{"type":"message_start","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
			`{"type":"message_end","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
			`{"type":"queue_update","steering":[],"followUp":[]}`, userStart(text), userEnd(text),
			// Pi reads the clear here: nothing is left.
			`{"type":"queue_update","steering":[],"followUp":[]}`, resp(cmdClearQueue, id, `{"steering":[],"followUp":[]}`),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	ends := 0
	var states []runtime.QueueState
	var inj *runtime.MessageEvent
	collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent:
			ends++
		case runtime.QueueEvent:
			states = append(states, e.State)
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser && e.Interjection {
				inj = &e
			}
		}
		return ends == 2
	})
	if slices.Contains(states, runtime.QueueDiscarded) || slices.Contains(states, runtime.QueueCancelled) {
		t.Fatalf("queue states %v: the steer was taken, not cleared", states)
	}
	if inj == nil || inj.ClientMsgID != "c-steer" {
		t.Fatalf("interjection = %+v, want the steer with its client id", inj)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("CanIdleRelease = false (%s)", why)
	}
}

// An extension's steer in the queue too: clear_queue would drop it, so nothing is
// cleared (the extension's items are the agent's own).
func TestLeftoverSteerNextToExtensionItemIsNotCleared(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "mine")
	p.mu.Lock()
	p.steers = append(p.steers, "an extension's")
	tr.PushStdoutLine(`{"type":"queue_update","steering":["mine","an extension's"],"followUp":[]}`)
	p.mu.Unlock()
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 2 })
	p.abort(tr)
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueDiscarded {
			t.Fatalf("discarded %+v next to an extension's item", q)
		}
	}
	for _, w := range tr.WriteLines() {
		if strings.Contains(w, cmdClearQueue) {
			t.Fatalf("wrote %s next to an extension's item", w)
		}
	}
}

// A daemon restart while the turn waits for its anchor: the attached runner
// clears again (the first clear may never have reached Pi) and hands the steer
// back once.
func TestLeftoverSteerAcrossAttach(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	first := true
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		p.mu.Lock()
		lost := first && (cmd["type"] == cmdClearQueue || cmd["type"] == cmdGetEntries)
		if lost && cmd["type"] == cmdGetEntries {
			first = false
		}
		p.mu.Unlock()
		if lost {
			return true // lost with the old holder connection
		}
		return p.handle(cmd, tr)
	})
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	var cp runtime.CheckpointEvent
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		if st.Settling != nil && len(st.Settling.Leftover) == 1 && len(st.Settling.Clears) == 1 {
			cp = c
			return true
		}
		return false
	})
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	tr2 := tr.ResumeFrom(cp.State.LastSeq)
	tr2.ResetWrites()
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr2, cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	n := 0
	for _, ev := range collectUntil(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueDiscarded && q.ClientMsgID == "c-steer" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("discarded %d times after Attach, want once", n)
	}
	var clears int
	for _, w := range tr2.WriteLines() {
		if strings.Contains(w, `"clear_queue"`) {
			clears++
		}
	}
	if clears != 1 {
		t.Fatalf("attached runner wrote %d clears, want 1", clears)
	}
	if ok, why := r2.CanIdleRelease(); !ok {
		t.Fatalf("CanIdleRelease = false (%s)", why)
	}
}

// A daemon restart in the middle of a large lookup answer: the checkpoint does
// not carry the partial answer (Drop), the attached runner skips the rest of that
// line, asks again and ends the turn once, with nothing unparsed.
func TestLookupAnswerDroppedAcrossAttach(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	big := strings.Repeat("z", 1<<20)
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] != cmdPrompt {
			return false
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		appendRaw(t, file, userEntry("u1", "", text),
			fmt.Sprintf(`{"type":"message","id":"r1","parentId":"u1","timestamp":"2026-11-24T12:00:01.000Z","message":{"role":"toolResult","toolCallId":"c","toolName":"read","content":[{"type":"text","text":%q}],"isError":false}}`, big),
			asstEntry("a1", "r1", "ok", "stop"))
		for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
			tr.PushStdoutLine(f)
		}
		return true
	})
	tr.SetMaxFrameBytes(32 << 10)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "read it"}); err != nil {
		t.Fatal(err)
	}
	var cp runtime.CheckpointEvent
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		if st.Settling != nil && st.DropLine {
			if len(st.PendingLine) != 0 || len(c.State.AdapterState) > 64<<10 {
				t.Fatalf("checkpoint carries %d bytes of the lookup answer (%d in all)", len(st.PendingLine), len(c.State.AdapterState))
			}
			cp = c
			return true
		}
		return false
	})
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(cp.State.LastSeq), cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	evs := collectUntil(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, drainEvents(r2.Events(), 100*time.Millisecond)...)
	ends := 0
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent:
			ends++
			if e.NativeAnchor != "u1" {
				t.Fatalf("turn ended with anchor %q, want u1", e.NativeAnchor)
			}
		case runtime.RawEvent:
			if e.RawType == "pi:unparsed" {
				t.Fatalf("the rest of the dropped answer was parsed: %.80s", e.Summary)
			}
		}
	}
	if ends != 1 {
		t.Fatalf("%d TurnEnded after Attach, want 1", ends)
	}
}

// Lines held behind a lookup past maxCheckpointBuffered (here a large answer of
// the run an extension started right after the settle): checkpoints stop at the
// last position under the bound instead of re-encoding the held lines every
// frame, and an attached runner reads the frames after it again, so every event
// comes exactly once.
func TestHeldLinesPastTheBoundReplayAfterAttach(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	big := strings.Repeat("y", 400<<10)
	answered := false
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] != cmdGetEntries || answered {
			return false
		}
		answered = true
		appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "big", "stop"))
		for _, f := range []string{frameAgentStart, frameTurnStart,
			`{"type":"message_start","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
			`{"type":"message_end","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
			assistantStart(), assistantEnd(big, "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
			tr.PushStdoutLine(f)
		}
		return true // this process never answers the lookup
	})
	tr.SetMaxFrameBytes(32 << 10)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return st.Settling != nil })
	var last runtime.CheckpointEvent
	biggest := 0
	for _, ev := range drainEvents(r.Events(), 300*time.Millisecond) {
		if c, ok := ev.(runtime.CheckpointEvent); ok {
			last = c
			biggest = max(biggest, len(c.State.AdapterState))
		}
	}
	if biggest > 4*maxCheckpointBuffered {
		t.Fatalf("a checkpoint carried %d bytes while lines were held", biggest)
	}
	if last.State.LastSeq >= tr.LastSeq() {
		t.Fatalf("last checkpoint covers seq %d of %d with the held lines past the bound", last.State.LastSeq, tr.LastSeq())
	}
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(last.State.LastSeq), last.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	ends, bigs := 0, 0
	var anchors []string
	collectUntil(t, r2.Events(), func(ev runtime.Event) bool {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent:
			ends++
			anchors = append(anchors, e.NativeAnchor)
		case runtime.MessageEvent:
			if e.Role == runtime.RoleAssistant && e.Text == big {
				bigs++
			}
		}
		return ends == 2
	})
	if bigs != 1 || strings.Join(anchors, " ") != "u1 x1" {
		t.Fatalf("after Attach: big answer %d times, anchors %v; want once, [u1 x1]", bigs, anchors)
	}
}

// A long line (a large answer) arriving over many frames: checkpoints stop at the
// position before it instead of carrying the growing partial line every frame,
// and a runner attached in the middle of it reads the line once.
func TestLongPartialLineCheckpointsStayBounded(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	big := strings.Repeat("w", 300<<10)
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] != cmdPrompt {
			return false
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		appendSessionTurn(t, file, text)
		for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart()} {
			tr.PushStdoutLine(f)
		}
		return true
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	line := assistantEnd(big, "stop")
	half := len(line) / 2
	tr.SetMaxFrameBytes(32 << 10)
	tr.PushStdout([]byte(line[:half]))
	var last runtime.CheckpointEvent
	biggest := 0
	for _, ev := range drainEvents(r.Events(), 200*time.Millisecond) {
		if c, ok := ev.(runtime.CheckpointEvent); ok {
			last = c
			biggest = max(biggest, len(c.State.AdapterState))
		}
	}
	if biggest > 4*maxCheckpointBuffered {
		t.Fatalf("a checkpoint carried %d bytes of a partial line", biggest)
	}
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	tr2 := tr.ResumeFrom(last.State.LastSeq)
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr2, last.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	tr2.PushStdout([]byte(line[half:] + "\n"))
	for _, f := range []string{turnEnd("stop"), frameAgentEnd, frameSettled} {
		tr2.PushStdoutLine(f)
	}
	n := 0
	collectUntil(t, r2.Events(), func(ev runtime.Event) bool {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleAssistant && m.Text == big {
			n++
		}
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})
	if n != 1 {
		t.Fatalf("the long answer arrived %d times after Attach, want once", n)
	}
}

// bashEntry is a bash execution Pi recorded: a message entry written without any
// event.
func bashEntry(id, parent string) string {
	return fmt.Sprintf(`{"type":"message","id":%q,"parentId":%q,"timestamp":"2026-11-24T12:00:02.000Z","message":{"role":"bashExecution","command":"ls","output":"a.txt","exitCode":0,"timestamp":1795518445900}}`, id, parent)
}

// A bash execution's entry has no event, so the held count never includes it:
// anchorFrom leaves it out of its own count, or the cursor lands inside the next
// turn (here the next turn's prompt would be cut into this one).
func TestAnchorFromIgnoresBashEntries(t *testing.T) {
	entries := rawEntries(t,
		userEntry("u1", "", "one"), asstEntry("a1", "u1", "ok", "stop"),
		// The next turn, already written (two held message_end lines), and a bash
		// run Pi flushed at its end.
		userEntry("u2", "a1", "two"), asstEntry("a2", "u2", "ok", "stop"), bashEntry("b1", "a2"),
	)
	if anchor, next, ok := anchorFrom(entries, "b1", "", false, 1, 2); anchor != "u1" || next != "a1" || !ok {
		t.Fatalf("anchorFrom = %q, %q, %v; want u1, a1", anchor, next, ok)
	}
	// A bash run inside the turn stays in it.
	inTurn := rawEntries(t, userEntry("u1", "", "one"), bashEntry("b1", "u1"), asstEntry("a1", "b1", "ok", "stop"), userEntry("u2", "a1", "two"))
	if anchor, next, ok := anchorFrom(inTurn, "u2", "", false, 1, 1); anchor != "u1" || next != "a1" || !ok {
		t.Fatalf("anchorFrom = %q, %q, %v; want u1, a1", anchor, next, ok)
	}
}

// setAnchorWait shortens the lookup timeout of a live runner.
func setAnchorWait(r runtime.Runner, d time.Duration) {
	pr := r.(*Runner)
	pr.mu.Lock()
	pr.anchorWait = d
	pr.mu.Unlock()
}

// A lookup Pi never answers ends the turn without an anchor after the timeout,
// and the session is usable again. While it waits, the checkpoint names the
// settling turn as the active one.
func TestUnansweredLookupTimesOut(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		return cmd["type"] == cmdGetEntries // never answered
	})
	setAnchorWait(r, 300*time.Millisecond)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	started := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	cp := waitFor(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		return st.Settling != nil
	}).(runtime.CheckpointEvent)
	if cp.State.ActiveTurnID != started.TurnID {
		t.Fatalf("settling checkpoint ActiveTurnID = %q, want the settling turn %q", cp.State.ActiveTurnID, started.TurnID)
	}
	if ok, _ := r.CanIdleRelease(); ok {
		t.Fatal("CanIdleRelease while the turn settles")
	}
	ended := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }).(runtime.TurnEndedEvent)
	if ended.TurnID != started.TurnID || ended.NativeAnchor != "" {
		t.Fatalf("ended %+v, want the turn without an anchor", ended)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CheckpointEvent); return ok })
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("CanIdleRelease = false (%s) after the timeout", why)
	}
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	if st.CursorOK {
		t.Fatalf("cursor %q still trusted after a lookup that timed out", st.Cursor)
	}
}

// A lookup timing out while the holder detaches never emits after
// SessionClosed: the close is the last event.
func TestLookupTimeoutNeverFollowsSessionClosed(t *testing.T) {
	for i := 0; i < 30; i++ {
		file := newSessionFile(t)
		r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
			return cmd["type"] == cmdGetEntries
		})
		setAnchorWait(r, 15*time.Millisecond)
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go"}); err != nil {
			t.Fatal(err)
		}
		var evs []runtime.Event
		evs = append(evs, collectUntil(t, r.Events(), func(ev runtime.Event) bool {
			c, ok := ev.(runtime.CheckpointEvent)
			if !ok {
				return false
			}
			var st adapterState
			_ = json.Unmarshal(c.State.AdapterState, &st)
			return st.Settling != nil
		})...)
		time.Sleep(time.Duration(10+i%10) * time.Millisecond)
		if err := tr.Detach(); err != nil {
			t.Fatal(err)
		}
		timeout := time.After(5 * time.Second)
	drain:
		for {
			select {
			case ev, ok := <-r.Events():
				if !ok {
					break drain
				}
				evs = append(evs, ev)
			case <-timeout:
				t.Fatal("events never closed after Detach")
			}
		}
		if _, ok := evs[len(evs)-1].(runtime.SessionClosedEvent); !ok {
			t.Fatalf("round %d: last event %T, want SessionClosedEvent", i, evs[len(evs)-1])
		}
	}
}
