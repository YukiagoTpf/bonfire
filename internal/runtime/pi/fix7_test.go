package pi

// Round-7 fixes: tests beyond the reviewer's repros (review7_test.go).

import (
	"context"
	"encoding/json"
	"errors"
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
	var oldConn *runtimetest.ReplayTransport
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		p.mu.Lock()
		lost := tr == oldConn && (cmd["type"] == cmdClearQueue || cmd["type"] == cmdGetEntries)
		p.mu.Unlock()
		if lost {
			return true // lost with the old holder connection
		}
		return p.handle(cmd, tr)
	})
	p.mu.Lock()
	oldConn = tr
	p.mu.Unlock()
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
	// The clear takes effect where its answer sits, among the lines held behind
	// the lookup and processed right after TurnEnded (review 8).
	waitForState(t, r2, func(st adapterState) bool { return len(st.Queue) == 0 && len(st.ClearCmds) == 0 })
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

// turnOrder collects TurnStarted/TurnEnded until n turns ended.
func turnOrder(t *testing.T, r runtime.Runner, n int) []string {
	t.Helper()
	var order []string
	ends := 0
	collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			order = append(order, "start:"+string(e.Trigger))
		case runtime.TurnEndedEvent:
			order = append(order, "end:"+e.NativeAnchor)
			ends++
		}
		return ends == n
	})
	return order
}

// Two follow-ups an extension queued, taken at once: the first ends the running
// turn, which then waits for its anchor; the second take waits with it, so no
// turn starts before that TurnEnded. (mutation M19)
func TestFollowUpsTakenTogetherWaitForTheAnchor(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	appendRaw(t, file, userEntry("u1", "", "hi"), asstEntry("a1", "u1", "ok", "stop"),
		userEntry("f1", "a1", "one"), userEntry("f2", "f1", "two"), asstEntry("a2", "f2", "ok", "stop"))
	for _, f := range []string{
		frameAgentStart, frameTurnStart, userStart("hi"), userEnd("hi"), assistantStart(),
		`{"type":"queue_update","steering":[],"followUp":["one","two"]}`,
		assistantEnd("ok", "stop"), turnEnd("stop"),
		`{"type":"queue_update","steering":[],"followUp":[]}`,
		frameTurnStart, userStart("one"), userEnd("one"), userStart("two"), userEnd("two"),
		assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
	} {
		tr.PushStdoutLine(f)
	}
	got := turnOrder(t, r, 2)
	if want := "start:continuation end:u1 start:continuation end:f1"; strings.Join(got, " ") != want {
		t.Fatalf("turns = %v, want %s", got, want)
	}
}

// A system message (Pi's system prompt snapshot) is one of the entries a held
// message_end reports. (mutation M21)
func TestHeldMessagesCountSystemMessages(t *testing.T) {
	held := [][]byte{
		[]byte(`{"type":"message_end","message":{"role":"system","content":"you are pi"}}`),
		[]byte(userEnd("two")),
		[]byte(`{"type":"entry_appended","entry":{"type":"custom_message"}}`),
		[]byte(frameTurnStart),
	}
	if n := heldMessages(held); n != 3 {
		t.Fatalf("heldMessages = %d, want 3 (system, user, custom message entry)", n)
	}
}

// Without a cursor the turn's user messages are the last k on the branch, not
// the first ones. (mutation M18)
func TestAnchorFromFullTakesTheLastUsers(t *testing.T) {
	entries := rawEntries(t,
		userEntry("u1", "", "one"), asstEntry("a1", "u1", "ok", "stop"),
		userEntry("u2", "a1", "two"), asstEntry("a2", "u2", "ok", "stop"),
	)
	if anchor, next, ok := anchorFrom(entries, "a2", "", true, 1, 0); anchor != "u2" || next != "a2" || !ok {
		t.Fatalf("anchorFrom = %q, %q, %v; want u2, a2", anchor, next, ok)
	}
}

// A run an extension started with sendUserMessage while Pi was idle: no command
// answer, so a continuation turn, and its user message is the turn's prompt, not
// an interjection. (mutation M22)
func TestExtensionUserRunMessageIsThePrompt(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	appendRaw(t, file, userEntry("e1", "", "from the extension"), asstEntry("a1", "e1", "ok", "stop"))
	for _, f := range []string{frameAgentStart, frameTurnStart, userStart("from the extension"), userEnd("from the extension"),
		assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
		tr.PushStdoutLine(f)
	}
	var user *runtime.MessageEvent
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser {
			user = &m
		}
	}
	ended := evs[len(evs)-1].(runtime.TurnEndedEvent)
	if user == nil || user.Interjection || user.Text != "from the extension" || ended.NativeAnchor != "e1" {
		t.Fatalf("user message %+v, anchor %q; want the turn's prompt anchored at e1", user, ended.NativeAnchor)
	}
}

// Lines held behind a lookup are part of the checkpoint: a runner attached from
// it processes them once the turn has its anchor. (mutation M23)
func TestHeldLinesSurviveAttach(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	lookups := 0
	var mu sync.Mutex
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] != cmdGetEntries {
			return false
		}
		mu.Lock()
		lookups++
		n := lookups
		mu.Unlock()
		if n > 1 {
			return false // the attached runner's lookups are answered
		}
		// The extension's run starts before Pi reads the lookup; this process never
		// gets the answer.
		appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "pong", "stop"))
		for _, f := range customMessageFrames {
			tr.PushStdoutLine(f)
		}
		return true
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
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
		if st.Settling != nil && len(st.Held) == len(customMessageFrames) {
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
	got := turnOrder(t, r2, 2)
	if want := "end:u1 start:continuation end:x1"; strings.Join(got, " ") != want {
		t.Fatalf("after Attach: %v, want %s", got, want)
	}
}

// Fork while a turn waits for its anchor: that turn is still running for the
// caller (no TurnEnded yet), so Fork(latest) stops before it and an anchor inside
// it is busy. (mutation M12)
func TestForkWhileSettling(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	lookups := 0
	r, _ := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] != cmdGetEntries {
			return false
		}
		lookups++
		return lookups > 1 // the second turn's lookup is never answered
	})
	runTurns(t, r, "one")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "two"}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return st.Settling != nil })
	if got := forkOnce(t, r, runtime.TurnRef{}, file); !slices.Equal(got, []string{"u1", "a1"}) {
		t.Fatalf("Fork(latest) while the second turn settles copied %v, want [u1 a1]", got)
	}
	if _, err := r.Fork(ctx, runtime.TurnRef{Anchor: "u2"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("Fork(the settling turn) = %v, want ErrTurnBusy", err)
	}
}

// While a clear is unanswered, Pi took an extension's follow-up and then a
// steer; the clear's answer shows neither was cleared, so both were takes. The
// follow-up ends the running turn, which waits for its anchor; the steer's take
// waits with it and is reported in the next turn, after the TurnEnded. (mutation
// M19)
func TestTakesBehindAClearWaitForTheAnchor(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdPrompt:
			text, _ := cmd["message"].(string)
			if cmd["streamingBehavior"] == "steer" {
				tr.PushStdoutLine(`{"type":"queue_update","steering":["more"],"followUp":["later"]}`)
				tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
				return true
			}
			appendRaw(t, file, userEntry("u1", "", text), asstEntry("a1", "u1", "ok", "stop"))
			for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
				assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"),
				`{"type":"queue_update","steering":[],"followUp":["later"]}`} {
				tr.PushStdoutLine(f)
			}
			return true
		case cmdClearQueue:
			// Both leave the queue before Pi reads the clear; their messages come
			// after its answer.
			tr.PushStdoutLine(`{"type":"queue_update","steering":["more"],"followUp":[]}`)
			tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
			tr.PushStdoutLine(resp(cmdClearQueue, id, `{"steering":[],"followUp":[]}`))
			return true
		case cmdAbort:
			appendRaw(t, file, userEntry("f1", "a1", "later"), userEntry("s1", "f1", "more"), asstEntry("a2", "s1", "ok", "stop"))
			for _, f := range []string{frameTurnStart, userStart("later"), userEnd("later"), userStart("more"), userEnd("more"),
				assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled, resp(cmdAbort, id, "")} {
				tr.PushStdoutLine(f)
			}
			return true
		}
		return false
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "more", ClientMsgID: "c-more", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	var order []string
	ends := 0
	collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			order = append(order, "start")
		case runtime.TurnEndedEvent:
			order = append(order, "end")
			ends++
		case runtime.QueueEvent:
			if e.ClientMsgID == "c-more" && e.State == runtime.QueueStarted {
				order = append(order, "steer started")
			}
		}
		return ends == 2
	})
	if want := "end start steer started end"; strings.Join(order, " ") != want {
		t.Fatalf("events = %v, want %s", order, want)
	}
}

// A turn's anchor arrives behind two runs an extension started, the second one
// large: releasing the turn processes the first run, whose settle holds the
// second again past the bound. That checkpoint must not go back to the position
// before the release (the first run's events are out by then): a runner attached
// from it reports every remaining event exactly once.
func TestCheckpointAfterReleaseDoesNotGoBack(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	big := strings.Repeat("v", 200<<10)
	first := true
	var mu sync.Mutex
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] != cmdGetEntries {
			return false
		}
		mu.Lock()
		was := first
		first = false
		mu.Unlock()
		if !was {
			return false
		}
		appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "pong", "stop"),
			customEntry("x2", "a2"), asstEntry("a3", "x2", "big", "stop"))
		frames := append([]string(nil), customMessageFrames...)
		frames = append(frames, frameAgentStart, frameTurnStart,
			`{"type":"message_start","message":{"role":"custom","customType":"ping","content":"tock","display":true,"timestamp":1795518445900}}`,
			`{"type":"message_end","message":{"role":"custom","customType":"ping","content":"tock","display":true,"timestamp":1795518445900}}`,
			assistantStart(), assistantEnd(big, "stop"), turnEnd("stop"), frameAgentEnd, frameSettled)
		for _, f := range frames {
			tr.PushStdoutLine(f)
		}
		id, _ := cmd["id"].(string)
		since, _ := cmd["since"].(string)
		tr.PushStdoutLine(entriesAnswer(file, id, since))
		return true
	})
	tr.SetMaxFrameBytes(32 << 10)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	// The first checkpoint after the first turn ended.
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	cp := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CheckpointEvent); return ok }).(runtime.CheckpointEvent)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(cp.State.LastSeq), cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	// Whatever the first runner had already reported after cp is reported again by
	// the attached one (RuntimeEnv persists only up to cp); nothing before cp is.
	got := turnOrder(t, r2, 2)
	if want := "end:x1 start:continuation end:x2"; strings.Join(got, " ") != want {
		t.Fatalf("after Attach: %v, want %s", got, want)
	}
}

// Fork of a turn from before this process (its end was never recorded) while a
// run an extension started is going: the file's next boundary lies inside that
// run, so the copy stops where the run begins instead. (review 7, L2)
func TestForkOfAnUnrecordedTurnStopsAtTheRunningTurn(t *testing.T) {
	file := newSessionFile(t)
	appendRaw(t, file, userEntry("u1", "", "one"), asstEntry("a1", "u1", "ok", "stop"))
	p := &r7Pi{t: t, cur: file, sid: sessionID}
	p.run = p.plainTurn
	r, tr := r7Open(t, p, true)
	appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "pong", "stop"), userEntry("u9", "a2", "ext steer"))
	for _, f := range []string{frameAgentStart, frameTurnStart,
		`{"type":"message_start","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
		`{"type":"message_end","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
		assistantStart(), assistantEnd("pong", "stop"), turnEnd("stop"), frameTurnStart, userStart("ext steer"), userEnd("ext steer"), assistantStart()} {
		tr.PushStdoutLine(f)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		m, ok := ev.(runtime.MessageEvent)
		return ok && m.Text == "ext steer"
	})
	if got := forkOnce(t, r, runtime.TurnRef{Anchor: "u1"}, file); !slices.Equal(got, []string{"u1", "a1"}) {
		t.Fatalf("Fork(u1) while the extension's run is running copied %v, want [u1 a1]", got)
	}
}

// One frame (larger than the holder's 32 KiB, so only as a safety net) that both
// finishes a turn and holds a large part of the next run behind the lookup: the
// checkpoint cannot go back to a position before the turn's lines were
// processed. A runner attached from it reports the rest once.
func TestCheckpointAfterProcessedLinesInOneFrame(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	big := strings.Repeat("u", 100<<10)
	var mu sync.Mutex
	var oldConn *runtimetest.ReplayTransport
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdPrompt:
			text, _ := cmd["message"].(string)
			appendRaw(t, file, userEntry("u1", "", text), asstEntry("a1", "u1", "ok", "stop"),
				customEntry("x1", "a1"), asstEntry("a2", "x1", "big", "stop"))
			var b strings.Builder
			for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
				assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
				frameAgentStart, frameTurnStart,
				`{"type":"message_start","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
				`{"type":"message_end","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`,
				assistantStart(), assistantEnd(big, "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
				b.WriteString(f + "\n")
			}
			tr.PushStdout([]byte(b.String()))
			return true
		case cmdGetEntries:
			mu.Lock()
			defer mu.Unlock()
			return tr == oldConn // the first process never gets the answer
		}
		return false
	})
	mu.Lock()
	oldConn = tr
	mu.Unlock()
	tr.SetMaxFrameBytes(1 << 20)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	cp := waitFor(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		return st.Settling != nil
	}).(runtime.CheckpointEvent)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(cp.State.LastSeq), cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	got := turnOrder(t, r2, 2)
	if want := "end:u1 start:continuation end:x1"; strings.Join(got, " ") != want {
		t.Fatalf("after Attach: %v, want %s", got, want)
	}
}
