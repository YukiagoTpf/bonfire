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
