package pi

// Round-8 review repros (fixes after de4253b). Each TestR8* fails on 70486e7.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

const (
	r8CustomStart = `{"type":"message_start","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`
	r8CustomEnd   = `{"type":"message_end","message":{"role":"custom","customType":"ping","content":"tick","display":true,"timestamp":1795518445800}}`
)

// R8-1: the settle-time clear_queue reaches Pi after a run an extension started
// right after the settle queued a follow-up of its own (visible in queue_update,
// held behind the lookup). Pi's clear drops it, and the answer says so, but
// discardLeftovers only looks at the leftovers: when the held lines are processed
// the follow-up's disappearance (the clear's queue_update) reads as Pi taking it,
// so a turn opens for a message Pi never ran, and the extension's run is cut in
// two.
func TestR8SettleClearOfExtensionFollowUpOpensPhantomTurn(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		p.mu.Lock()
		text := p.steers[0]
		p.steers = nil
		p.mu.Unlock()
		appendRaw(t, file, customEntry("x1", "a1"), userEntry("s1", "x1", text), asstEntry("a2", "s1", "ok", "stop"))
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd,
			`{"type":"queue_update","steering":[],"followUp":[]}`, userStart(text), userEnd(text),
			// The extension queues a follow-up of its own in its run.
			`{"type":"queue_update","steering":[],"followUp":["ext follow-up"]}`,
			// Pi reads the clear here: it drops the extension's follow-up.
			`{"type":"queue_update","steering":[],"followUp":[]}`, resp(cmdClearQueue, id, `{"steering":[],"followUp":["ext follow-up"]}`),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	ends := 0
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == 2
	})
	evs = append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
	var prompts []string
	for _, ev := range evs {
		if s, ok := ev.(runtime.TurnStartedEvent); ok {
			prompts = append(prompts, s.Prompt)
		}
	}
	if slices.Contains(prompts, "ext follow-up") {
		t.Fatalf("turns started %q: a turn opened for the follow-up Pi's clear dropped", prompts)
	}
}

// R8-2: two leftover steers; the run an extension started right after the settle
// took the first (one-at-a-time), and the clear dropped the second. discardLeftovers
// removes the second from the mirror before the held lines run, so the held
// queue_update that reports the first take ([second] left) no longer lines up with
// the mirror ([first]): the take is missed, the injection comes without its queue
// item, and the first steer is reported Started only after the clear's
// queue_update, after its message, and stays in steerTaken.
func TestR8SettleClearAfterRunTookOneOfTwoLeftovers(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		p.mu.Lock()
		first, second := p.steers[0], p.steers[1]
		p.steers = nil
		p.mu.Unlock()
		appendRaw(t, file, customEntry("x1", "a1"), userEntry("s1", "x1", first), asstEntry("a2", "s1", "ok", "stop"))
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd,
			`{"type":"queue_update","steering":["` + second + `"],"followUp":[]}`, userStart(first), userEnd(first),
			`{"type":"queue_update","steering":[],"followUp":[]}`, resp(cmdClearQueue, id, `{"steering":["`+second+`"],"followUp":[]}`),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "first steer")
	res, err := r.Send(context.Background(), runtime.TurnInput{Text: "second steer", ClientMsgID: "c-second", When: runtime.WhenSteer})
	if err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("second steer: %+v %v", res, err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 2 })
	p.abort(tr)
	ends := 0
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == 2
	})
	evs = append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
	var seq []string
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			seq = append(seq, string(e.State)+":"+e.ClientMsgID)
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				seq = append(seq, "user:"+e.ClientMsgID+":"+e.Text+":"+map[bool]string{true: "inj", false: "prompt"}[e.Interjection])
			}
		case runtime.TurnStartedEvent:
			seq = append(seq, "turn:"+e.Prompt)
		case runtime.TurnEndedEvent:
			seq = append(seq, "end")
		}
	}
	got := strings.Join(seq, " ")
	t.Logf("%s", got)
	var st0 adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st0)
	ok0, why0 := r.CanIdleRelease()
	t.Logf("state after: steerTaken=%d queue=%d idle=%v %s", len(st0.SteerTaken), len(st0.Queue), ok0, why0)
	if !strings.Contains(got, "discarded:c-second") || !strings.Contains(got, "started:c-steer user:c-steer:first steer:inj") {
		t.Fatalf("events %q: want the second steer handed back and the first started then injected with its id", got)
	}
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	if len(st.SteerTaken) != 0 || len(st.Queue) != 0 {
		t.Fatalf("after the run: steerTaken=%+v queue=%+v, want both empty", st.SteerTaken, st.Queue)
	}
}

// R8-3: Pi exits while a partial line longer than maxCheckpointBuffered is
// buffered (killed in the middle of a large answer). The final checkpoint keeps
// the old stream position, so it does not cover StreamExit.Seq (contract: the
// final CheckpointEvent covers the exit frame so RuntimeEnv can Ack it before
// SessionClosed).
func TestR8FinalCheckpointCoversExitWithLongPartialLine(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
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
	line := assistantEnd(strings.Repeat("w", 300<<10), "stop")
	tr.SetMaxFrameBytes(32 << 10)
	tr.PushStdout([]byte(line[:len(line)/2]))
	exitSeq := tr.PushExit(137, "killed")
	var last runtime.CheckpointEvent
	collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		if c, ok := ev.(runtime.CheckpointEvent); ok {
			last = c
		}
		_, ok := ev.(runtime.SessionClosedEvent)
		return ok
	})
	if last.State.LastSeq != exitSeq {
		t.Fatalf("final checkpoint covers seq %d, the exit frame is %d", last.State.LastSeq, exitSeq)
	}
}

// R8-4: the holder refuses the clear_queue Write (its input queue was full; the
// contract lets a later Write through) and takes the lookup. writeLookup ignores
// the clear's error, Pi answers the lookup, there is no clear answer among the
// held lines and no run started, so discardLeftovers counts the steer as cleared
// and hands it back, while Pi still has it queued: RuntimeEnv sends it again and
// Pi injects the original at the start of that run too.
func TestR8RefusedClearStillHandsTheSteerBack(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "and the tests")
	tr.FailNextWrite(errors.New("holder input queue is full"))
	p.abort(tr)
	discarded := false
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueDiscarded {
			discarded = true
		}
	}
	p.mu.Lock()
	still := append([]string(nil), p.steers...)
	p.mu.Unlock()
	if discarded && len(still) > 0 {
		t.Fatalf("steer handed back (QueueDiscarded) while Pi still has it queued: %q", still)
	}
}
