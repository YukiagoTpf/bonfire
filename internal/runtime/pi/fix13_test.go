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

// A kept command's clock restarts with every frame read: it expires only once
// the stream has been quiet for keptWait. (mutation M2)
func TestKeptWaitRestartsWhileFramesFlow(t *testing.T) {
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
	for end := time.Now().Add(700 * time.Millisecond); time.Now().Before(end); time.Sleep(40 * time.Millisecond) {
		tr.PushStdoutLine(`{"type":"extension_status","status":"busy"}`)
	}
	if !isKept(rr, "bonfire-k1") {
		t.Fatal("kept command expired while frames kept coming")
	}
	for end := time.Now().Add(2 * time.Second); isKept(rr, "bonfire-k1"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("kept command never expired once the stream went quiet")
		}
	}
}

// framesStub is a transport whose Frames channel the test fills.
type framesStub struct {
	*runtimetest.ReplayTransport
	ch chan runtime.Frame
}

func (f *framesStub) Frames() <-chan runtime.Frame { return f.ch }

// The read loop has caught up only when no frame was read since the last look,
// none waits in Frames and Pi's answer is not held back. (mutations M3, M5)
func TestKeptQuiet(t *testing.T) {
	stub := &framesStub{ReplayTransport: runtimetest.NewReplayTransport(), ch: make(chan runtime.Frame, 1)}
	r := &Runner{tr: stub, framesRead: 7}
	if !r.keptQuietLocked("bonfire-k1", 7) {
		t.Fatal("quiet stream not caught up")
	}
	if r.keptQuietLocked("bonfire-k1", 6) {
		t.Fatal("caught up though a frame was read since")
	}
	stub.ch <- runtime.Frame{Seq: 8, Stream: runtime.StreamStdout}
	if r.keptQuietLocked("bonfire-k1", 7) {
		t.Fatal("caught up though a frame waits in Frames")
	}
	<-stub.ch
	r.held = [][]byte{[]byte(resp(cmdPrompt, "bonfire-k1", `{"disposition":"queued"}`))}
	if r.keptQuietLocked("bonfire-k1", 7) {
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

// Pi answers a command written after a kept clear: it never read the clear.
// The clear is dropped and the steer parked behind it is a take (Pi took it
// out of its queue itself); it leaves userCancelled. (mutations M12, M13)
func TestUnreadKeptClearTurnsParkedIntoTakes(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	rr := r.(*Runner)
	rr.mu.Lock()
	rr.keptWait = time.Hour
	rr.keptCmds = []string{"bonfire-5"}
	rr.clearCmds = []string{"bonfire-5"}
	rr.limbo = []queuedItem{{ID: "m113", When: runtime.WhenSteer, Text: "p", ClientMsgID: "c-steer", Bound: true, Announced: true}}
	rr.userCancelled = []string{"c-steer"}
	rr.mu.Unlock()
	tr.PushStdoutLine(resp(cmdGetState, "bonfire-9", `{}`))
	got, seq := gapOutcome(t, r.Events(), nil, 2*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueStarted) {
		t.Fatalf("parked steer outcomes %v, want started (%s)", got, seq)
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.keptCmds) != 0 || len(rr.clearCmds) != 0 || len(rr.limbo) != 0 {
		t.Fatalf("kept %v clears %v limbo %v, want the unread clear gone", rr.keptCmds, rr.clearCmds, rr.limbo)
	}
	if len(rr.userCancelled) != 0 {
		t.Fatalf("userCancelled %v after the steer was taken", rr.userCancelled)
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

// A frame read between the last quiet tick and taking frameMu stops the expiry:
// the read loop was not caught up after all. (mutation M26)
func TestKeptExpiryRechecksUnderFrameLock(t *testing.T) {
	rr, _ := keptRun(t, "bonfire-k1", func(rr *Runner) {
		rr.pending = []pendingPrompt{{ID: "m114", CmdID: "bonfire-k1", ClientMsgID: "c-k", Text: "k", When: runtime.WhenSteer}}
	})
	rr.frameMu.Lock() // the read loop is in a frame
	time.Sleep(300 * time.Millisecond)
	rr.mu.Lock()
	rr.framesRead++ // that frame
	rr.mu.Unlock()
	rr.frameMu.Unlock()
	time.Sleep(60 * time.Millisecond)
	if !isKept(rr, "bonfire-k1") {
		t.Fatal("kept command expired though a frame was read while it waited for frameMu")
	}
}
