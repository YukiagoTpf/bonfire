package pi

// Round-12 fixes: tests beyond the reviewer's repros (review12_test.go,
// gap12_test.go).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Only a ctx that ended while the holder had the input, or an answer lost behind
// output, may have delivered a failed write; refusals and anything else did not.
func TestWriteMaybeDelivered(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{context.Canceled, true},
		{context.DeadlineExceeded, true},
		{fmt.Errorf("wrapped: %w", context.DeadlineExceeded), true},
		{holderclient.ErrAnswerBehindOutput, true},
		{fmt.Errorf("%w: %w", holderclient.ErrNotSent, context.Canceled), false},
		{fmt.Errorf("%w: %w", holderclient.ErrNotSent, net.ErrClosed), false},
		{&holderclient.WriteError{Kind: protocol.ErrorInputQueueOverflow, WriteID: 1}, false},
		{&holderclient.WriteError{Kind: protocol.ErrorStdinClosed, WriteID: 2}, false},
		{runtime.ErrSessionClosed, false},
		{errors.New("simulated transport write failure"), false},
		{fmt.Errorf("write unix ->holder.sock: %w", syscall.EPIPE), false},
	} {
		if got := writeMaybeDelivered(tc.err); got != tc.want {
			t.Errorf("writeMaybeDelivered(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

// lateErrTransport delivers a write and then reports an error for it: the
// caller's ctx ended while the holder already had the input.
type lateErrTransport struct {
	*runtimetest.ReplayTransport
	mu   sync.Mutex
	next error
}

func (l *lateErrTransport) failAfterNextWrite(err error) {
	l.mu.Lock()
	l.next = err
	l.mu.Unlock()
}

func (l *lateErrTransport) Write(ctx context.Context, p []byte) error {
	if err := l.ReplayTransport.Write(ctx, p); err != nil {
		return err
	}
	l.mu.Lock()
	err := l.next
	l.next = nil
	l.mu.Unlock()
	return err
}

// writtenPrompts returns the command ids of the prompts written so far.
func writtenPrompts(tr *runtimetest.ReplayTransport) []string {
	var ids []string
	for _, w := range tr.Writes() {
		var cmd map[string]any
		if json.Unmarshal(w, &cmd) == nil && cmd["type"] == cmdPrompt {
			id, _ := cmd["id"].(string)
			ids = append(ids, id)
		}
	}
	return ids
}

// A prompt whose write fails after the holder took it (ctx ended) keeps its
// registration: Pi's answer and turn are still the Send's (its client id), and
// the next command does not reuse its id. (low 6)
func TestMaybeDeliveredPromptKeepsRegistration(t *testing.T) {
	file := newSessionFile(t)
	var lt *lateErrTransport
	r, _ := v4RunnerOn(t, file, nil, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	lt.failAfterNextWrite(context.DeadlineExceeded)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-late"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Send err = %v, want the ctx error", err)
	}
	started := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	if started.ClientMsgID != "c-late" || started.AgentInitiated {
		t.Fatalf("turn started %+v, want the Send's turn (c-late)", started)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "p2", ClientMsgID: "c-next"}); err != nil {
		t.Fatal(err)
	}
	ids := writtenPrompts(lt.ReplayTransport)
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("prompt command ids %v, want two distinct ids", ids)
	}
}

// A prompt whose write fails before it reaches the holder (or for an unknown
// reason) rolls back as before: the runner is idle and the retry reuses the id.
func TestFailedPromptWriteRollsBack(t *testing.T) {
	for _, werr := range []error{
		errors.New("simulated transport write failure"),
		fmt.Errorf("%w: %w", holderclient.ErrNotSent, context.Canceled),
	} {
		file := newSessionFile(t)
		r, tr := v4Runner(t, file, nil)
		tr.FailNextWrite(werr)
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-fail"}); err == nil {
			t.Fatalf("%v: Send succeeded", werr)
		}
		if ok, why := r.CanIdleRelease(); !ok {
			t.Fatalf("%v: runner busy after a failed write (%s)", werr, why)
		}
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-retry"}); err != nil {
			t.Fatalf("%v: retry: %v", werr, err)
		}
		started := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
		if started.ClientMsgID != "c-retry" {
			t.Fatalf("%v: turn started for %q, want c-retry", werr, started.ClientMsgID)
		}
	}
}

// A write whose ctx was over before it started writes nothing, whatever the
// transport returns: the prompt is not kept and the runner stays idle.
// (mutation M23)
func TestEndedCtxSendRollsBack(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	done, stop := context.WithCancel(context.Background())
	stop()
	if _, err := r.Send(done, runtime.TurnInput{Text: "p1", ClientMsgID: "c-ended"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Send err = %v, want context.Canceled", err)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("runner busy after a Send whose ctx was over (%s)", why)
	}
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-next"}); err != nil {
		t.Fatal(err)
	}
	if ids := writtenPrompts(tr); len(ids) != 1 {
		t.Fatalf("prompts written %v, want only the second", ids)
	}
}

// call with a ctx already over gives its command id back. (mutation M26)
func TestEndedCtxCallKeepsCommandID(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	rr := r.(*Runner)
	rr.mu.Lock()
	before := rr.nextCmdID
	rr.mu.Unlock()
	done, stop := context.WithCancel(context.Background())
	stop()
	if _, err := rr.call(done, cmdGetState, nil, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("call err = %v, want context.Canceled", err)
	}
	rr.mu.Lock()
	after := rr.nextCmdID
	rr.mu.Unlock()
	if after != before {
		t.Fatalf("command id %d -> %d, want it given back", before, after)
	}
}

// A prompt kept after a write that may have been delivered is checkpointed at
// once: a daemon restarting before Pi answers still knows it. (mutation M22)
func TestMaybeDeliveredPromptIsCheckpointed(t *testing.T) {
	file := newSessionFile(t)
	var lt *lateErrTransport
	r, _ := v4RunnerOn(t, file, func(cmd map[string]any, _ *runtimetest.ReplayTransport) bool {
		return cmd["type"] == cmdPrompt // Pi has not answered yet
	}, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	drainEvents(r.Events(), 50*time.Millisecond)
	lt.failAfterNextWrite(context.DeadlineExceeded)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-late"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Send err = %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(cp.State.AdapterState, &st)
		return slices.ContainsFunc(st.Pending, func(p pendingPrompt) bool { return p.ClientMsgID == "c-late" })
	})
}

// A steer already handed back (QueueDiscarded) is RuntimeEnv's again, which may
// send it again under the same client id: the user's Interrupt does not record
// it. (mutation M7)
func TestInterruptSkipsHandedSteer(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	var mu sync.Mutex
	cleared := make(chan struct{})
	r, _ := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdClearQueue {
			mu.Lock()
			defer mu.Unlock()
			select {
			case <-cleared:
			default:
				close(cleared)
			}
			return true // not answered
		}
		return p.handle(cmd, tr)
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	rr := r.(*Runner)
	hash, _ := echoFingerprint("h")
	rr.mu.Lock()
	rr.queue = append(rr.queue, queuedItem{ID: "m90", When: runtime.WhenSteer, Text: "h", TextHash: hash, ClientMsgID: "c-h", Bound: true, Handed: true})
	rr.mu.Unlock()
	go func() { _, _ = r.Interrupt(context.Background()) }() // abort not answered
	select {
	case <-cleared: // Interrupt has recorded what it cancels
	case <-time.After(2 * time.Second):
		t.Fatal("Interrupt wrote no clear")
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if slices.Contains(rr.userCancelled, "c-h") {
		t.Fatalf("userCancelled %v records a handed-back steer", rr.userCancelled)
	}
}

// What the user's Interrupt records is checkpointed even when it writes no
// clear: here the only steer is parked behind an earlier clear. (mutation M20)
func TestInterruptRecordingParkedSteerIsCheckpointed(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, _ := v4Runner(t, file, p.handle)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	rr := r.(*Runner)
	hash, _ := echoFingerprint("y")
	rr.mu.Lock()
	rr.limbo = append(rr.limbo, queuedItem{ID: "m91", When: runtime.WhenSteer, Text: "y", TextHash: hash, ClientMsgID: "c-y", Bound: true})
	rr.clearCmds = append(rr.clearCmds, "bonfire-earlier") // a user clear Pi has not answered
	rr.mu.Unlock()
	drainEvents(r.Events(), 50*time.Millisecond)
	go func() { _, _ = r.Interrupt(context.Background()) }() // abort not answered
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(cp.State.AdapterState, &st)
		return slices.Contains(st.UserCancelledIDs, "c-y")
	})
}

// A clear's answer drops a parked steer the user cancelled: it ends cancelled
// even when the clear is a settle clear the Interrupt did not mark (the per-item
// check runs before userCancelled is pruned). (low 5, mutation M19)
func TestSettleClearDropsUserCancelledSteer(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	rr := r.(*Runner)
	hash, _ := echoFingerprint("x")
	rr.mu.Lock()
	rr.limbo = []queuedItem{{ID: "m92", When: runtime.WhenSteer, Text: "x", TextHash: hash, ClientMsgID: "c-steer", Bound: true}}
	rr.clearCmds = []string{"bonfire-settle"}
	rr.settleClears = []string{"bonfire-settle"}
	rr.clearMeta = map[string]clearMeta{"bonfire-settle": {}}
	rr.userCancelled = []string{"c-steer"}
	rr.mu.Unlock()
	go func() { // as the read loop does; its events are read below
		rr.frameMu.Lock()
		defer rr.frameMu.Unlock()
		rr.clearAnswered(responseMsg{Type: "response", ID: "bonfire-settle", Command: cmdClearQueue, Success: true, Data: json.RawMessage(`{"steering":["x"],"followUp":[]}`)})
	}()
	got, seq := gapOutcome(t, r.Events(), nil, 2*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("outcomes %v, want cancelled (%s)", got, seq)
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.userCancelled) != 0 {
		t.Fatalf("userCancelled %v after the steer settled", rr.userCancelled)
	}
}

// 070e0a7 recorded item ids: Attach turns them into the items' client ids.
// (mutation M12)
func TestRebuildUserCancelledFromItemIDs(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	rr := r.(*Runner)
	rr.mu.Lock()
	defer rr.mu.Unlock()
	rr.limbo = []queuedItem{{ID: "m93", When: runtime.WhenSteer, Text: "z", ClientMsgID: "c-z", Bound: true}}
	rr.rebuildUserCancelled(adapterState{UserCancelledIDs: []string{"m93", "q-stale"}})
	if !slices.Equal(rr.userCancelled, []string{"c-z"}) {
		t.Fatalf("userCancelled %v, want [c-z]", rr.userCancelled)
	}
}

// The same through a settle clear that is never answered: on expiry the parked
// steer the user cancelled ends cancelled and leaves userCancelled.
// (low 5, mutation M31)
func TestExpiredSettleClearDropsUserCancelledSteer(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	setAnchorWait(r, 50*time.Millisecond)
	drainEvents(r.Events(), 50*time.Millisecond)
	rr := r.(*Runner)
	hash, _ := echoFingerprint("x")
	rr.mu.Lock()
	rr.limbo = []queuedItem{{ID: "m94", When: runtime.WhenSteer, Text: "x", TextHash: hash, ClientMsgID: "c-steer", Bound: true}}
	rr.clearCmds = []string{"bonfire-settle"}
	rr.settleClears = []string{"bonfire-settle"}
	rr.clearMeta = map[string]clearMeta{"bonfire-settle": {Items: []string{"m94"}}}
	rr.userCancelled = []string{"c-steer"}
	rr.mu.Unlock()
	go rr.expireClear("bonfire-settle")
	got, seq := gapOutcome(t, r.Events(), nil, 3*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("outcomes %v, want cancelled (%s)", got, seq)
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.userCancelled) != 0 {
		t.Fatalf("userCancelled %v after the steer settled", rr.userCancelled)
	}
}

func setKeptWait(r runtime.Runner, d time.Duration) {
	pr := r.(*Runner)
	pr.mu.Lock()
	pr.keptWait = d
	pr.mu.Unlock()
}

func keptCmds(r runtime.Runner) []string {
	pr := r.(*Runner)
	pr.mu.Lock()
	defer pr.mu.Unlock()
	return append([]string(nil), pr.keptCmds...)
}

// A kept prompt Pi never answers (the holder refused it after ctx ended) is
// dropped after a bounded wait: the runner is idle again and takes the next
// prompt. (lead's condition on low 6)
func TestKeptPromptExpires(t *testing.T) {
	file := newSessionFile(t)
	swallow := true
	var mu sync.Mutex
	var lt *lateErrTransport
	r, _ := v4RunnerOn(t, file, func(cmd map[string]any, _ *runtimetest.ReplayTransport) bool {
		mu.Lock()
		defer mu.Unlock()
		return cmd["type"] == cmdPrompt && swallow
	}, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	setKeptWait(r, 200*time.Millisecond)
	lt.failAfterNextWrite(context.DeadlineExceeded)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-lost"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Send err = %v", err)
	}
	if ok, _ := r.CanIdleRelease(); ok {
		t.Fatal("kept prompt: runner idle at once, want it busy until the wait ends")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if ok, _ := r.CanIdleRelease(); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("runner still busy on a kept prompt Pi never answered")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if k := keptCmds(r); len(k) != 0 {
		t.Fatalf("kept commands %v after expiry", k)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Pending) == 0 && len(st.KeptCmds) == 0 })
	mu.Lock()
	swallow = false
	mu.Unlock()
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "p2", ClientMsgID: "c-next"}); err != nil {
		t.Fatal(err)
	}
	started := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	if started.ClientMsgID != "c-next" {
		t.Fatalf("turn started for %q, want c-next", started.ClientMsgID)
	}
	// Pi may still answer the kept command's id: the next one does not reuse it.
	if ids := writtenPrompts(lt.ReplayTransport); len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("prompt command ids %v, want two distinct ids", ids)
	}
}

// A kept command waits as long as a settle clear's answer does, on a new and an
// attached runner alike.
func TestKeptWaitIsAnchorTimeout(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	if got := r.(*Runner).keptWait; got != anchorTimeout {
		t.Fatalf("keptWait = %s, want %s", got, anchorTimeout)
	}
	r2, _ := r12Attach(t, tr, r.State())
	if got := r2.(*Runner).keptWait; got != anchorTimeout {
		t.Fatalf("attached keptWait = %s, want %s", got, anchorTimeout)
	}
}

// A kept prompt answered in time is no longer kept.
func TestKeptPromptAnsweredIsNotKept(t *testing.T) {
	file := newSessionFile(t)
	var lt *lateErrTransport
	r, _ := v4RunnerOn(t, file, nil, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	lt.failAfterNextWrite(context.DeadlineExceeded)
	_, _ = r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-late"})
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if k := keptCmds(r); len(k) != 0 {
		t.Fatalf("kept commands %v after Pi answered", k)
	}
}

// The user's clear is kept (its write may have reached Pi) and never answered;
// Pi's queue_update took the steer out of the queue. After the bounded wait the
// clear is dropped; the run is still going, so the parked steer waits for its
// end (a take's user message could still come, fix 14), then ends cancelled.
func TestKeptUserClearExpiresAndCancelsParked(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(_ string, tr *runtimetest.ReplayTransport) {
		tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`) // no answer
	}
	var lt *lateErrTransport
	r, tr := v4RunnerOn(t, file, p.handle, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	setKeptWait(r, 200*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	lt.failAfterNextWrite(context.DeadlineExceeded)          // the Interrupt's clear
	go func() { _, _ = r.Interrupt(context.Background()) }() // abort not answered
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 1 && len(st.Limbo) == 1 })
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 0 && len(st.Limbo) == 1 })
	p.abort(tr) // the run ends: nothing can show a take any more
	got, seq := gapOutcome(t, r.Events(), nil, 3*time.Second)
	if len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("parked steer outcomes %v, want cancelled (%s)", got, seq)
	}
	waitForState(t, r, func(st adapterState) bool {
		return len(st.KeptCmds) == 0 && len(st.ClearCmds) == 0 && len(st.Limbo) == 0 && len(st.UserCancelledIDs) == 0
	})
}

// A kept command in a checkpoint still expires after Attach.
func TestKeptPromptExpiresAfterAttach(t *testing.T) {
	file := newSessionFile(t)
	var lt *lateErrTransport
	r, tr := v4RunnerOn(t, file, func(cmd map[string]any, _ *runtimetest.ReplayTransport) bool {
		return cmd["type"] == cmdPrompt
	}, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	lt.failAfterNextWrite(context.DeadlineExceeded)
	_, _ = r.Send(context.Background(), runtime.TurnInput{Text: "p1", ClientMsgID: "c-lost"})
	waitForState(t, r, func(st adapterState) bool { return len(st.KeptCmds) == 1 })
	r2, _ := r12Attach(t, tr, r.State())
	if k := keptCmds(r2); len(k) != 1 {
		t.Fatalf("kept commands after Attach %v, want the one", k)
	}
	setKeptWait(r2, 100*time.Millisecond)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if ok, _ := r2.CanIdleRelease(); ok && len(keptCmds(r2)) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("attached runner still busy on the kept prompt")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// keptRun is a runner with one kept command, id, set up by hand; expireKept is
// started on it.
func keptRun(t *testing.T, id string, setup func(rr *Runner)) (*Runner, runtime.Runner) {
	t.Helper()
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	drainEvents(r.Events(), 50*time.Millisecond)
	rr := r.(*Runner)
	rr.mu.Lock()
	rr.keptWait = 100 * time.Millisecond
	rr.keptCmds = []string{id}
	setup(rr)
	read := rr.framesRead
	rr.mu.Unlock()
	go rr.expireKept(id, false, read)
	return rr, r
}

// On expiry of a kept user clear, of the steers parked behind it the one the
// user cancelled ends cancelled and the one sent after the Interrupt goes back.
// (mutation M59)
func TestKeptClearExpiryDecidesPerItem(t *testing.T) {
	_, r := keptRun(t, "bonfire-k1", func(rr *Runner) {
		rr.clearCmds = []string{"bonfire-k1"}
		rr.limbo = []queuedItem{
			{ID: "m95", When: runtime.WhenSteer, Text: "a", ClientMsgID: "c-steer", Bound: true, Announced: true},
			{ID: "m96", When: runtime.WhenSteer, Text: "b", ClientMsgID: "c-after", Bound: true, Announced: true},
		}
		rr.userCancelled = []string{"c-steer"}
	})
	evs := drainEvents(r.Events(), time.Second)
	out, seq := r9Outcomes(evs)
	if !slices.Equal(out["c-steer"], []string{string(runtime.QueueCancelled)}) || !slices.Equal(out["c-after"], []string{string(runtime.QueueDiscarded)}) {
		t.Fatalf("outcomes %v, want c-steer cancelled and c-after handed back (%s)", out, seq)
	}
}

// With another clear still pending, a kept clear's expiry leaves the parked
// steers to it. (mutation M58)
func TestKeptClearExpiryLeavesParkedToOtherClear(t *testing.T) {
	rr, r := keptRun(t, "bonfire-k1", func(rr *Runner) {
		rr.clearCmds = []string{"bonfire-k1", "bonfire-k2"}
		rr.limbo = []queuedItem{{ID: "m97", When: runtime.WhenSteer, Text: "a", ClientMsgID: "c-steer", Bound: true, Announced: true}}
	})
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CheckpointEvent); return ok })
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.limbo) != 1 || !slices.Equal(rr.clearCmds, []string{"bonfire-k2"}) {
		t.Fatalf("limbo %v clears %v, want the steer still parked behind bonfire-k2", rr.limbo, rr.clearCmds)
	}
}

// A kept prompt is dropped on expiry whatever its state, a bound one too: only
// its "queued" answer would retire a bound command, and Pi may never send it
// (round 13, R13-1). The item keeps its binding.
func TestKeptBoundPromptIsDropped(t *testing.T) {
	rr, r := keptRun(t, "bonfire-k1", func(rr *Runner) {
		rr.pending = []pendingPrompt{{ID: "m98", CmdID: "bonfire-k1", ClientMsgID: "c-b", Text: "b", When: runtime.WhenSteer, State: cmdBound}}
		rr.queue = []queuedItem{{ID: "m98", When: runtime.WhenSteer, Text: "b", ClientMsgID: "c-b", Bound: true, Announced: true}}
	})
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CheckpointEvent); return ok })
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.pending) != 0 || len(rr.keptCmds) != 0 {
		t.Fatalf("pending %v kept %v, want the bound command dropped", rr.pending, rr.keptCmds)
	}
	if len(rr.queue) != 1 || rr.queue[0].ClientMsgID != "c-b" || !rr.queue[0].Bound {
		t.Fatalf("queue %+v, want the item still bound to c-b", rr.queue)
	}
}

// A kept prompt is checkpointed again once forgotten. (mutation M61)
func TestKeptPromptExpiryIsCheckpointed(t *testing.T) {
	_, r := keptRun(t, "bonfire-k1", func(rr *Runner) {
		rr.pending = []pendingPrompt{{ID: "m99", CmdID: "bonfire-k1", ClientMsgID: "c-p", Text: "p", When: runtime.WhenNowIfIdle}}
	})
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(cp.State.AdapterState, &st)
		return len(st.Pending) == 0 && len(st.KeptCmds) == 0
	})
}

// While the kept command's answer is held back (a settling turn), it is not
// forgotten. (mutation M56)
func TestKeptCommandWaitsForHeldAnswer(t *testing.T) {
	rr, _ := keptRun(t, "bonfire-k1", func(rr *Runner) {
		rr.pending = []pendingPrompt{{ID: "m100", CmdID: "bonfire-k1", ClientMsgID: "c-p", Text: "p", When: runtime.WhenSteer}}
		rr.held = [][]byte{[]byte(resp(cmdPrompt, "bonfire-k1", `{"disposition":"queued"}`))}
	})
	time.Sleep(400 * time.Millisecond) // four times keptWait
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if len(rr.keptCmds) != 1 || len(rr.pending) != 1 {
		t.Fatalf("kept %v pending %v, want them kept while the answer is held", rr.keptCmds, rr.pending)
	}
	rr.held = nil
}

// Round 13's surviving mutants.

// An afcc84e checkpoint: the user interrupted a settling turn with a leftover
// steer still queued, before any settle clear was marked; Attach records it
// from the settling turn, and Pi's exit ends it cancelled. (mutation U8)
func TestRebuildUserCancelledFromSettlingLeftover(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	rr := r.(*Runner)
	rr.mu.Lock()
	defer func() {
		rr.queue, rr.settling, rr.userCancelled = nil, nil, nil // hand-made state, not for Close
		rr.mu.Unlock()
	}()
	item := queuedItem{ID: "m101", When: runtime.WhenSteer, Text: "l", ClientMsgID: "c-l", Bound: true, Announced: true}
	rr.queue = []queuedItem{item}
	rr.settling = &settlingTurn{UserCancelled: true, Leftover: []queuedItem{item}}
	rr.rebuildUserCancelled(adapterState{})
	if !slices.Equal(rr.userCancelled, []string{"c-l"}) {
		t.Fatalf("userCancelled %v, want [c-l] from the settling turn", rr.userCancelled)
	}
	if !rr.userCancelledLocked(rr.queue[0]) {
		t.Fatal("the leftover is not taken for the user's cancel")
	}
}

// A steer the user cancelled while it was still waiting for Pi's answer stays
// recorded when another clear is answered meanwhile (the prune runs).
// (mutation U5b)
func TestPruneKeepsCancelOfSteerAwaitingAnswer(t *testing.T) {
	file := newSessionFile(t)
	r, _ := v4Runner(t, file, nil)
	rr := r.(*Runner)
	rr.mu.Lock()
	defer rr.mu.Unlock()
	rr.pending = []pendingPrompt{{ID: "m102", CmdID: "bonfire-w", ClientMsgID: "c-w", Text: "w", When: runtime.WhenSteer}}
	rr.userCancelled = []string{"c-w", "c-gone"}
	rr.pruneUserCancelledLocked()
	if !slices.Equal(rr.userCancelled, []string{"c-w"}) {
		t.Fatalf("userCancelled %v, want [c-w]: its steer still waits for its answer", rr.userCancelled)
	}
}

// call keeps its command id after a write that may have reached Pi: Pi may
// still answer that id. (mutation K13b)
func TestMaybeDeliveredCallKeepsCommandID(t *testing.T) {
	file := newSessionFile(t)
	var lt *lateErrTransport
	r, _ := v4RunnerOn(t, file, func(cmd map[string]any, _ *runtimetest.ReplayTransport) bool {
		return cmd["type"] == cmdGetState // not answered
	}, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		lt = &lateErrTransport{ReplayTransport: tr}
		return lt
	})
	rr := r.(*Runner)
	rr.mu.Lock()
	before := rr.nextCmdID
	rr.mu.Unlock()
	lt.failAfterNextWrite(context.DeadlineExceeded)
	if _, err := rr.call(context.Background(), cmdGetState, nil, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("call err = %v", err)
	}
	rr.mu.Lock()
	after := rr.nextCmdID
	rr.mu.Unlock()
	if after != before+1 {
		t.Fatalf("command id %d -> %d, want it kept used", before, after)
	}
}
