package pi

// Round-13 fixes: tests beyond the reviewer's repros (review13_test.go).

import (
	"context"
	"slices"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func isKept(rr *Runner, id string) bool {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	return slices.Contains(rr.keptCmds, id)
}

// Frames read do not restart a kept command's clock: a trickle of output on an
// idle session (an extension's status line) does not keep it forever. fix 14
// (R14-2): this test asserted the opposite, the rule that starved the expiry;
// it now asserts the new rule. (mutation M2 is gone with the old rule.)
func TestKeptExpiresDespiteFrameTrickle(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	rr := r.(*Runner)
	rr.mu.Lock()
	rr.keptWait = 200 * time.Millisecond
	rr.keptCmds = []string{"bonfire-k1"}
	rr.pending = []pendingPrompt{{ID: "m110", CmdID: "bonfire-k1", ClientMsgID: "c-k", Text: "k", When: runtime.WhenSteer}}
	read := rr.framesRead
	rr.mu.Unlock()
	go rr.expireKept("bonfire-k1", false, read)
	expired := false
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end) && !expired; time.Sleep(40 * time.Millisecond) {
		tr.PushStdoutLine(`{"type":"extension_status","status":"busy"}`)
		expired = !isKept(rr, "bonfire-k1")
	}
	if !expired {
		t.Fatal("kept command still kept after 7x keptWait of a trickle the read loop kept up with")
	}
}

// framesStub is a transport whose Frames channel the test fills.
type framesStub struct {
	*runtimetest.ReplayTransport
	ch chan runtime.Frame
}

func (f *framesStub) Frames() <-chan runtime.Frame { return f.ch }

// The read loop has caught up only when no frame waits in Frames and Pi's
// answer is not held back. (mutations M3, M25)
func TestKeptQuiet(t *testing.T) {
	stub := &framesStub{ReplayTransport: runtimetest.NewReplayTransport(), ch: make(chan runtime.Frame, 1)}
	r := &Runner{tr: stub}
	if !r.keptQuietLocked("bonfire-k1") {
		t.Fatal("quiet stream not caught up")
	}
	stub.ch <- runtime.Frame{Seq: 8, Stream: runtime.StreamStdout}
	if r.keptQuietLocked("bonfire-k1") {
		t.Fatal("caught up though a frame waits in Frames")
	}
	<-stub.ch
	r.held = [][]byte{[]byte(resp(cmdPrompt, "bonfire-k1", `{"disposition":"queued"}`))}
	if r.keptQuietLocked("bonfire-k1") {
		t.Fatal("caught up though the answer is held back")
	}
}

// Idle goes out only when the expiry left the runner with nothing to do: here
// another prompt is still waiting for its answer. (mutation M8)
func TestKeptExpiryNotIdleWhileBusy(t *testing.T) {
	rr, r := keptRun(t, "bonfire-k1", func(rr *Runner) {
		rr.pending = []pendingPrompt{
			{ID: "m111", CmdID: "bonfire-k1", ClientMsgID: "c-k", Text: "k", When: runtime.WhenSteer},
			{ID: "m112", CmdID: "bonfire-k2", ClientMsgID: "c-other", Text: "o", When: runtime.WhenNowIfIdle},
		}
	})
	evs := drainEvents(r.Events(), 600*time.Millisecond)
	if isKept(rr, "bonfire-k1") {
		t.Fatal("kept command did not expire")
	}
	for _, ev := range evs {
		if m, ok := ev.(runtime.SessionMetaEvent); ok && m.Idle != nil && *m.Idle {
			t.Fatal("Idle reported while another prompt waits for its answer")
		}
	}
	rr.mu.Lock()
	rr.pending = nil
	rr.mu.Unlock()
}

// A kept command answered in time leaves no trace, its "behind" mark included.
// (mutation M9)
func TestKeptBehindAnsweredLeavesNoMark(t *testing.T) {
	file := newSessionFile(t)
	var lt *lateErrTransport
	r, _ := v4RunnerOn(t, file, nil, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	lt.failAfterNextWrite(holderclient.ErrAnswerBehindOutput)
	_, _ = r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-late"})
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	rr := r.(*Runner)
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.keptCmds) != 0 || len(rr.keptBehind) != 0 {
		t.Fatalf("kept %v behind %v after Pi answered", rr.keptCmds, rr.keptBehind)
	}
}

// unreadClearRun sets up a kept user clear (bonfire-5) with a steer parked
// behind it, plus whatever setup adds, on an idle runner.
func unreadClearRun(t *testing.T, setup func(rr *Runner)) (*Runner, runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	rr := r.(*Runner)
	hash, _ := echoFingerprint("p")
	rr.mu.Lock()
	rr.keptWait = time.Hour
	rr.keptCmds = []string{"bonfire-5"}
	rr.clearCmds = []string{"bonfire-5"}
	rr.limbo = []queuedItem{{ID: "m113", When: runtime.WhenSteer, Text: "p", TextHash: hash, ClientMsgID: "c-steer", Bound: true, Announced: true}}
	rr.userCancelled = []string{"c-steer"}
	// A steer written after the clear (writeTracked, so its id orders it).
	rr.pending = []pendingPrompt{{ID: "m115", CmdID: "bonfire-9", ClientMsgID: "c-later", Text: "later", When: runtime.WhenSteer}}
	if setup != nil {
		setup(rr)
	}
	rr.mu.Unlock()
	return rr, r, tr
}

// Pi answers a command written after a kept clear: it never read the clear.
// The clear is dropped and the steer parked behind it is a take (Pi took it
// out of its queue itself); it leaves userCancelled. (mutations M12, M13)
func TestUnreadKeptClearTurnsParkedIntoTakes(t *testing.T) {
	rr, r, tr := unreadClearRun(t, nil)
	tr.PushStdoutLine(resp(cmdPrompt, "bonfire-9", `{"disposition":"queued"}`))
	got, seq := gapOutcome(t, r.Events(), nil, 2*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueStarted) {
		t.Fatalf("parked steer outcomes %v, want started (%s)", got, seq)
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.keptCmds) != 0 || len(rr.clearCmds) != 0 || len(rr.limbo) != 0 {
		t.Fatalf("kept %v clears %v limbo %v, want the unread clear gone", rr.keptCmds, rr.clearCmds, rr.limbo)
	}
	if slices.Contains(rr.userCancelled, "c-steer") {
		t.Fatalf("userCancelled %v after the steer was taken", rr.userCancelled)
	}
}

// With another clear still waiting for its answer, the steers parked behind the
// unread kept clear stay parked: that clear may have dropped them.
// (fix 14, mutation A16)
func TestUnreadKeptClearLeavesParkedToOtherClear(t *testing.T) {
	rr, r, tr := unreadClearRun(t, func(rr *Runner) {
		rr.clearCmds = append(rr.clearCmds, "bonfire-7")
	})
	tr.PushStdoutLine(resp(cmdPrompt, "bonfire-9", `{"disposition":"queued"}`))
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CheckpointEvent); return ok })
	time.Sleep(50 * time.Millisecond)
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.keptCmds) != 0 || !slices.Equal(rr.clearCmds, []string{"bonfire-7"}) {
		t.Fatalf("kept %v clears %v, want only the unread kept clear gone", rr.keptCmds, rr.clearCmds)
	}
	if len(rr.limbo) != 1 || len(rr.steerTaken) != 0 {
		t.Fatalf("limbo %v taken %v, want the steer still parked behind bonfire-7", rr.limbo, rr.steerTaken)
	}
}

// An answer to call() (get_state here) does not count: its id is not ordered
// against the kept clear's write. (fix 14, R14-1)
func TestCallAnswerKeepsKeptClear(t *testing.T) {
	rr, _, tr := unreadClearRun(t, nil)
	tr.PushStdoutLine(resp(cmdGetState, "bonfire-11", `{}`))
	time.Sleep(200 * time.Millisecond)
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if !slices.Equal(rr.keptCmds, []string{"bonfire-5"}) || len(rr.limbo) != 1 {
		t.Fatalf("kept %v limbo %v, want the kept clear and its parked steer untouched", rr.keptCmds, rr.limbo)
	}
}

// Command ids order the writes, an attached runner's (new prefix) after the
// ones before it. (mutations M14, M15, M16)
func TestWrittenBefore(t *testing.T) {
	r := &Runner{cmdPrefix: "bonfire-new-"}
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"bonfire-new-3", "bonfire-new-4", true},
		{"bonfire-new-4", "bonfire-new-4", false},
		{"bonfire-new-5", "bonfire-new-4", false},
		{"bonfire-old-9", "bonfire-new-1", true},
		{"bonfire-new-1", "bonfire-old-9", false},
		{"bonfire-old-1", "bonfire-older-2", false},
		{"no-number", "bonfire-new-1", false},
	} {
		if got := r.writtenBefore(tc.a, tc.b); got != tc.want {
			t.Errorf("writtenBefore(%s, %s) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

// The behind mark survives Attach: after a restart the kept command still waits
// for output before its clock starts. (mutations M17, M18)
func TestKeptBehindSurvivesAttach(t *testing.T) {
	file := newSessionFile(t)
	var lt *lateErrTransport
	r, tr := v4RunnerOn(t, file, func(cmd map[string]any, _ *runtimetest.ReplayTransport) bool {
		return cmd["type"] == cmdPrompt // the answer lies behind output
	}, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	lt.failAfterNextWrite(holderclient.ErrAnswerBehindOutput)
	_, _ = r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-behind"})
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptBehind) == 1 })
	r2, tr2 := r12Attach(t, tr, r.State())
	rr2 := r2.(*Runner)
	setKeptWait(r2, 100*time.Millisecond)
	id := keptCmds(r2)
	if len(id) != 1 {
		t.Fatalf("kept after Attach %v", id)
	}
	time.Sleep(500 * time.Millisecond) // no output yet: no clock
	if !isKept(rr2, id[0]) {
		t.Fatal("behind command expired after Attach before any output was read")
	}
	tr2.PushStdoutLine(`{"type":"extension_status","status":"busy"}`)
	for end := time.Now().Add(2 * time.Second); isKept(rr2, id[0]); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("behind command never expired once output came and went quiet")
		}
	}
}

// An extension's steer leaving Pi's queue is not tied to a kept steer Pi may
// never have read: it is not reported as the user's. (mutation M23)
func TestLeavingItemNotBoundToKeptSteer(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file, lost: map[string]bool{"mine": true}}
	r, tr, lt, evs := r13Run(t, p)
	setKeptWait(r, time.Hour)
	tr.PushStdoutLine(queueUpdate([]string{"ext"}))
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 })
	lt.failAfterNextWrite(context.DeadlineExceeded)
	_, _ = r.Send(context.Background(), runtime.TurnInput{Text: "mine", ClientMsgID: "c-kept", When: runtime.WhenSteer})
	tr.PushStdoutLine(queueUpdate(nil))
	tr.PushStdoutLine(userStart("ext"))
	tr.PushStdoutLine(userEnd("ext"))
	time.Sleep(200 * time.Millisecond)
	for _, ev := range evs.all() {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			if e.ClientMsgID == "c-kept" {
				t.Fatalf("extension's steer reported as the kept steer: %+v", e)
			}
		case runtime.MessageEvent:
			if e.ClientMsgID == "c-kept" {
				t.Fatalf("extension's message tagged with the kept steer: %+v", e)
			}
		}
	}
}

// Frames that come in between the last quiet tick and taking frameMu stop the
// expiry: the read loop was not caught up after all. (mutation M26)
func TestKeptExpiryRechecksUnderFrameLock(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	rr := r.(*Runner)
	rr.mu.Lock()
	rr.keptWait = 100 * time.Millisecond
	rr.keptCmds = []string{"bonfire-k1"}
	rr.pending = []pendingPrompt{{ID: "m114", CmdID: "bonfire-k1", ClientMsgID: "c-k", Text: "k", When: runtime.WhenSteer}}
	read := rr.framesRead
	rr.mu.Unlock()
	go rr.expireKept("bonfire-k1", false, read)
	go func() {
		for range r.Events() {
		}
	}()
	rr.frameMu.Lock()                  // the read loop is in a frame
	time.Sleep(300 * time.Millisecond) // the clock ran out: expireKept waits for frameMu
	for i := 0; i < 3; i++ {
		tr.PushStdoutLine(`{"type":"extension_status","status":"busy"}`)
	}
	time.Sleep(50 * time.Millisecond) // the read loop holds one, two wait in Frames
	rr.frameMu.Unlock()
	time.Sleep(30 * time.Millisecond)
	if !isKept(rr, "bonfire-k1") {
		t.Fatal("kept command expired though frames waited in Frames when it took frameMu")
	}
}

// fix 14: a kept user clear expires while its run goes on, with a steer parked
// behind it. Pi's user message for that steer then shows Pi took it: started,
// never handed back.
func TestKeptClearExpiryDuringRunLetsATakeSettle(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, lt, evs := r13Run(t, p)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "taken", ClientMsgID: "c-steer", When: runtime.WhenSteer}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	rr := r.(*Runner)
	lt.failAfterNextWrite(context.DeadlineExceeded) // the Interrupt's clear: never read
	go func() { _, _ = r.Interrupt(context.Background()) }()
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 1 })
	// The user's message goes out only after the Interrupt: not its cancel.
	rr.mu.Lock()
	rr.userCancelled = nil
	rr.mu.Unlock()
	tr.PushStdoutLine(queueUpdate(nil)) // Pi takes it: parked behind the kept clear
	waitForState(t, r, func(st adapterState) bool { return len(st.Limbo) == 1 })
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 0 }) // expired
	if out, _ := r9Outcomes(evs.all()); len(out["c-steer"]) != 0 {
		t.Fatalf("parked steer decided %v at expiry while its run goes on", out["c-steer"])
	}
	tr.PushStdoutLine(userStart("taken"))
	tr.PushStdoutLine(userEnd("taken"))
	if !evs.wait(t, 2*time.Second, func(ev runtime.Event) bool {
		q, ok := ev.(runtime.QueueEvent)
		return ok && q.ClientMsgID == "c-steer" && q.State == runtime.QueueStarted
	}) {
		out, seq := r9Outcomes(evs.all())
		t.Fatalf("taken steer outcomes %v, want started (%s)", out["c-steer"], seq)
	}
	endRun(p, tr, "stop")
	evs.wait(t, 2*time.Second, isTurnEnded)
	if out, seq := r9Outcomes(evs.all()); len(out["c-steer"]) != 1 {
		t.Fatalf("taken steer outcomes %v, want started only (%s)", out["c-steer"], seq)
	}
}

// fix 14 (R14-1): a take still waiting for its user message when the run ends
// never gets one; it does not lend its client id to the next user message read
// as a steer.
func TestStaleTakeDroppedAtRunEnd(t *testing.T) {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file}
	r, tr, _, evs := r13Run(t, p)
	rr := r.(*Runner)
	rr.mu.Lock()
	rr.steerTaken = []queuedItem{{ID: "m116", When: runtime.WhenSteer, Text: "same words", ClientMsgID: "c-stale", Bound: true, Announced: true}}
	rr.mu.Unlock()
	endRun(p, tr, "stop")
	if !evs.wait(t, 2*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	rr.mu.Lock()
	left := len(rr.steerTaken)
	rr.mu.Unlock()
	if left != 0 {
		t.Fatalf("steerTaken still holds %d take(s) after the run ended", left)
	}
	// The next run: an extension injects a message with the same words.
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "next", ClientMsgID: "c-next"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(userStart("same words"))
	tr.PushStdoutLine(userEnd("same words"))
	evs.wait(t, 2*time.Second, func(ev runtime.Event) bool {
		m, ok := ev.(runtime.MessageEvent)
		return ok && m.Text == "same words"
	})
	for _, ev := range evs.all() {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Text == "same words" && m.ClientMsgID == "c-stale" {
			t.Fatalf("message tagged with the stale take's client: %+v", m)
		}
	}
}
