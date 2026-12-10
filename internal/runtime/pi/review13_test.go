package pi

// Round-13 review repros (fixes eba04c4, 60cdcae, 5312105). Each TestR13*
// fails on 5312105; TestCtl13* are passing controls.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// r13Events collects every event of a runner in the background.
type r13Events struct {
	mu  sync.Mutex
	evs []runtime.Event
}

func r13Collect(r runtime.Runner) *r13Events {
	c := &r13Events{}
	go func() {
		for ev := range r.Events() {
			c.mu.Lock()
			c.evs = append(c.evs, ev)
			c.mu.Unlock()
		}
	}()
	return c
}

func (c *r13Events) all() []runtime.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]runtime.Event(nil), c.evs...)
}

func (c *r13Events) wait(t *testing.T, d time.Duration, pred func(runtime.Event) bool) bool {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		for _, ev := range c.all() {
			if pred(ev) {
				return true
			}
		}
	}
	return false
}

func isTurnEnded(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }

// r13Pi is a fake Pi for one running turn ("go"). Steers listed in lost are
// never read by Pi (the holder refused the write after ctx ended); for the
// others, deferred holds back Pi's queue_update and answer (they are behind
// unread output) until release is called.
type r13Pi struct {
	t        *testing.T
	file     string
	mu       sync.Mutex
	steers   []string
	lost     map[string]bool
	deferred map[string]bool
	held     []func()
	clears   []string
	swallow  bool // clear_queue is never read
}

func (p *r13Pi) handle(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
	id, _ := cmd["id"].(string)
	switch cmd["type"] {
	case cmdPrompt:
		text, _ := cmd["message"].(string)
		if cmd["streamingBehavior"] == "steer" {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.lost[text] {
				return true
			}
			push := func() {
				p.mu.Lock()
				p.steers = append(p.steers, text)
				b := queueUpdate(p.steers)
				p.mu.Unlock()
				tr.PushStdoutLine(b)
				tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"queued"}`))
			}
			if p.deferred[text] {
				p.held = append(p.held, push)
				return true
			}
			p.mu.Unlock()
			push()
			p.mu.Lock()
			return true
		}
		appendRaw(p.t, p.file, userEntry("u1", "", text))
		for _, f := range []string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart()} {
			tr.PushStdoutLine(f)
		}
		return true
	case cmdClearQueue:
		p.mu.Lock()
		p.clears = append(p.clears, id)
		p.mu.Unlock()
		return true // answered by hand, or never
	case cmdAbort:
		return true // not answered
	}
	return false
}

func (p *r13Pi) release() {
	p.mu.Lock()
	held := p.held
	p.held = nil
	p.mu.Unlock()
	for _, f := range held {
		f()
	}
}

func queueUpdate(steers []string) string {
	q := `{"type":"queue_update","steering":[`
	for i, s := range steers {
		if i > 0 {
			q += ","
		}
		q += `"` + s + `"`
	}
	return q + `],"followUp":[]}`
}

func r13Run(t *testing.T, p *r13Pi) (runtime.Runner, *runtimetest.ReplayTransport, *lateErrTransport, *r13Events) {
	t.Helper()
	var lt *lateErrTransport
	r, tr := v4RunnerOn(t, p.file, p.handle, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	setKeptWait(r, 100*time.Millisecond)
	evs := r13Collect(r)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	if !evs.wait(t, 3*time.Second, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }) {
		t.Fatal("no turn")
	}
	return r, tr, lt, evs
}

// endRun ends the running turn the way an extension's abort does (Pi keeps its
// queue).
func endRun(p *r13Pi, tr *runtimetest.ReplayTransport, stop string) {
	appendRaw(p.t, p.file, asstEntry("a1", "u1", "", stop))
	settled := frameSettled
	if stop == "aborted" {
		settled = frameSettledAbort
	}
	for _, f := range []string{assistantEnd("", stop), turnEnd(stop), frameAgentEnd, settled} {
		tr.PushStdoutLine(f)
	}
}

// R13-1: a kept steer Pi never read (the holder refused the write once ctx had
// ended) is still cmdWaiting when an extension's steer leaves Pi's queue (here
// Pi injects it). bindOnLeaveLocked ties that item to the oldest unanswered
// steer command: the kept one, which turns cmdBound. expireKept keeps a bound
// prompt ("Pi evidently read it"), and only a "queued" answer removes a bound
// prompt, which never comes: the runner stays busy until Pi exits. Every
// later Send (the user's next message, RuntimeEnv's drain) is ErrTurnBusy.
// (The extension's injected text is also reported as the user's c-kept.)
func TestR13KeptSteerBoundByAnotherItemStaysBusyForever(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file, lost: map[string]bool{"mine": true}}
	r, tr, lt, evs := r13Run(t, p)
	// An extension queued a steer of its own.
	tr.PushStdoutLine(queueUpdate([]string{"ext"}))
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 })
	lt.failAfterNextWrite(context.DeadlineExceeded)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "mine", ClientMsgID: "c-kept", When: runtime.WhenSteer}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("steer err = %v", err)
	}
	// Pi injects the extension's steer.
	tr.PushStdoutLine(queueUpdate(nil))
	tr.PushStdoutLine(userStart("ext"))
	tr.PushStdoutLine(userEnd("ext"))
	time.Sleep(500 * time.Millisecond) // five times keptWait
	endRun(p, tr, "stop")
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	ok := false
	why := ""
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok, why = r.CanIdleRelease(); ok {
			break
		}
	}
	out, seq := r9Outcomes(evs.all())
	t.Logf("outcomes %v (%s)", out, seq)
	if !ok {
		_, err := r.Send(context.Background(), runtime.TurnInput{Text: "next", ClientMsgID: "c-next"})
		t.Fatalf("runner still busy (%s) long after the kept steer's wait; next Send: %v", why, err)
	}
}

// R13-2: a steer whose write ends with ErrAnswerBehindOutput (the holder had it;
// its answer lies behind >= 48 MiB of output the read loop has not processed)
// is kept for keptWait of wall time, not of stream progress. The read loop is
// still behind when the wait ends (modelled by holding back Pi's queue_update
// and answer); expireKept forgets the command, and Pi's "queued" answer then
// finds nothing: the item stays unbound (an extension's, without a client id).
// The run ends with the steer left over: leftoverSteersLocked refuses to clear
// a queue holding an unbound item, so nothing is handed back; Pi exits and
// discardUnresolvedSteers skips unbound items. c-steer, which Pi queued and
// never ran, ends with no outcome at all.
func TestR13KeptSteerAnswerBehindBacklogEndsWithoutOutcome(t *testing.T) {
	got, seq := r13BacklogSteer(t, 500*time.Millisecond)
	if len(got) != 1 {
		t.Fatalf("c-steer outcomes %v, want exactly one (%s)", got, seq)
	}
}

// Control for R13-2: the answer is read within the wait: handed back once.
func TestCtl13KeptSteerAnsweredInTime(t *testing.T) {
	got, seq := r13BacklogSteer(t, 0)
	if len(got) != 1 || got[0] != string(runtime.QueueDiscarded) {
		t.Fatalf("c-steer outcomes %v, want [discarded] (%s)", got, seq)
	}
}

func r13BacklogSteer(t *testing.T, behind time.Duration) ([]string, string) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file, deferred: map[string]bool{"and the tests": true}}
	r, tr, lt, evs := r13Run(t, p)
	// Consume the initial prompt's frames before withholding the answer.
	// Otherwise these frames can arrive after the steer and start its
	// expiry clock, even though this fixture has not released any output.
	initialSeq := tr.LastSeq()
	if !evs.wait(t, 3*time.Second, func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		return ok && cp.State.LastSeq >= initialSeq
	}) {
		t.Fatalf("initial prompt checkpoint: want sequence %d, got %d", initialSeq, r.State().LastSeq)
	}
	lt.failAfterNextWrite(holderclient.ErrAnswerBehindOutput)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "and the tests", ClientMsgID: "c-steer", When: runtime.WhenSteer}); !errors.Is(err, holderclient.ErrAnswerBehindOutput) {
		t.Fatalf("steer err = %v", err)
	}
	time.Sleep(behind)
	p.release()
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 })
	endRun(p, tr, "aborted") // Pi keeps the steer queued
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	// The runner writes the clear before the lookup that ends the turn.
	p.mu.Lock()
	clears := append([]string(nil), p.clears...)
	p.mu.Unlock()
	for _, id := range clears {
		tr.PushStdoutLine(queueUpdate(nil))
		tr.PushStdoutLine(resp(cmdClearQueue, id, `{"steering":["and the tests"],"followUp":[]}`))
	}
	tr.PushExit(137, "killed")
	if !evs.wait(t, 3*time.Second, func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok }) {
		t.Fatalf("runner did not process exit (last checkpoint %d of %d)", r.State().LastSeq, tr.LastSeq())
	}
	out, seq := r9Outcomes(evs.all())
	return out["c-steer"], seq
}

// R13-3: the user's Interrupt clear is kept (ctx ended while the holder had it)
// and Pi never reads it. A steer sent after the Interrupt (not the user's
// cancel) is queued and then taken by Pi: the queue_update removing it parks it
// in limbo (a clear is pending), and the user message that delivers it is the
// next line, read in the next frame. expireKept runs between the two frames
// (here: the user message is held back past keptWait, as it is when the read
// loop works through a backlog and expireKept takes frameMu between frames):
// no clear is left, so it treats the parked steer as cleared and hands it back
// (QueueDiscarded). The user message then arrives: Pi ran the steer, and
// RuntimeEnv sends it again.
func TestR13KeptClearExpiryHandsBackASteerPiTook(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, lt, evs := r13Run(t, p)
	// An extension's item makes the Interrupt write a clear.
	tr.PushStdoutLine(queueUpdate([]string{"ext"}))
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 })
	p.mu.Lock()
	p.steers = []string{"ext"}
	p.mu.Unlock()
	lt.failAfterNextWrite(context.DeadlineExceeded) // the Interrupt's clear
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 1 && len(st.ClearCmds) == 1 })
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "later", ClientMsgID: "c-later", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 2 && st.Queue[1].Bound })
	// Pi takes both (steering mode "all"). fix 13: this setup check assumed the
	// old behaviour, where the queue_update parked them behind the kept clear.
	// Pi's answer to "later", written after the clear, already showed that Pi
	// never read the clear (dropUnreadKeptClears), so the queue_update is a
	// take: nothing is parked and no clear is kept. The final assertions are
	// unchanged.
	tr.PushStdoutLine(queueUpdate(nil))
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 0 && len(st.KeptCmds) == 0 })
	time.Sleep(400 * time.Millisecond) // past keptWait, before the next frame
	tr.PushStdoutLine(userStart("ext"))
	tr.PushStdoutLine(userEnd("ext"))
	tr.PushStdoutLine(userStart("later"))
	tr.PushStdoutLine(userEnd("later"))
	time.Sleep(300 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	inConv := strings.Contains(seq, "user:c-later:later") || strings.Contains(seq, "user::later")
	t.Logf("outcomes %v (%s)", out, seq)
	if slices13Contains(out["c-later"], string(runtime.QueueDiscarded)) && inConv {
		t.Fatalf("c-later handed back (%v) and run by Pi (%s)", out["c-later"], seq)
	}
	if len(out["c-later"]) != 1 {
		t.Fatalf("c-later outcomes %v, want exactly one (%s)", out["c-later"], seq)
	}
}

func slices13Contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// R13-4: a kept steer Pi never read keeps the runner busy for keptWait after its
// turn ended. RuntimeEnv's drain of the after-turn queue meets ErrTurnBusy then
// (it waits for "the next TurnEnded or answered card", or SessionMeta Idle).
// expireKept makes the runner idle again but only emits a checkpoint: no
// TurnEnded, no SessionMetaEvent{Idle: true}. The queued message waits until
// something unrelated wakes the drain.
func TestR13KeptExpiryDoesNotWakeTheDrain(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file, lost: map[string]bool{"mine": true}}
	r, tr, lt, evs := r13Run(t, p)
	setKeptWait(r, 400*time.Millisecond)
	lt.failAfterNextWrite(context.DeadlineExceeded)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "mine", ClientMsgID: "c-kept", When: runtime.WhenSteer}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("steer err = %v", err)
	}
	endRun(p, tr, "stop")
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	// RuntimeEnv drains its queue on TurnEnded.
	_, err := r.Send(context.Background(), runtime.TurnInput{Text: "queued", ClientMsgID: "c-q"})
	if !errors.Is(err, runtime.ErrTurnBusy) {
		t.Skipf("drain Send = %v, not ErrTurnBusy: nothing to wake", err)
	}
	n := len(evs.all())
	woke := evs.wait(t, 2*time.Second, func(ev runtime.Event) bool {
		switch e := ev.(type) {
		case runtime.SessionMetaEvent:
			return e.Idle != nil && *e.Idle
		case runtime.TurnEndedEvent:
			return false
		}
		return false
	})
	if ok, _ := r.CanIdleRelease(); !ok {
		t.Fatalf("runner still busy after the kept wait")
	}
	if !woke {
		t.Fatalf("runner went idle after the kept wait without SessionMetaEvent{Idle} (events since the refusal: %d); RuntimeEnv's drain is never retried", len(evs.all())-n)
	}
}

// R13-5: the user's Interrupt clear ends with ErrAnswerBehindOutput: Pi read it,
// and its queue_update and answer are behind output the read loop has not
// processed when keptWait (wall time) ends. expireKept forgets the clear; the
// queue_update then reads as a take (no clear pending) and the answer, naming
// the steer as cleared, is ignored. c-steer, which the user cancelled and Pi
// dropped, is reported started (injected into the turn) instead of cancelled.
func TestR13KeptClearLateAnswerReportsClearedSteerStarted(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, lt, evs := r13Run(t, p)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "and the tests", ClientMsgID: "c-steer", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	lt.failAfterNextWrite(holderclient.ErrAnswerBehindOutput) // the Interrupt's clear
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 1 && len(st.UserCancelledIDs) == 1 })
	time.Sleep(400 * time.Millisecond) // the read loop is still behind
	p.mu.Lock()
	clearID := p.clears[0]
	p.mu.Unlock()
	tr.PushStdoutLine(queueUpdate(nil))
	tr.PushStdoutLine(resp(cmdClearQueue, clearID, `{"steering":["and the tests"],"followUp":[]}`))
	time.Sleep(300 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	if !slices13Contains(out["c-steer"], string(runtime.QueueCancelled)) || len(out["c-steer"]) != 1 {
		t.Fatalf("c-steer outcomes %v, want [cancelled]: Pi cleared it (%s)", out["c-steer"], seq)
	}
}
