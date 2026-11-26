package runtimeenv_test

// Review rtenv-11 repros.

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Pi hands a steer back as cleared (Discarded), RuntimeEnv queues it at the
// head, then Pi reports it took that very item (QueueStarted, no twin;
// pi/queue.go swapHandedLocked). The head stays queued and is sent again
// at the turn end: the agent gets the user's words twice.
func TestRV11PiLateStartAfterHandBackSentTwice(t *testing.T) {
	r := newV4Rig(t, runtime.KindPi, nil)
	r.turnStart("t0", "", "work")
	r.waitStatus(pb.HostStatus_HOST_STATUS_WORKING)
	if _, err := r.send("steer ss", "steer", "ss"); err != nil {
		t.Fatal(err)
	}
	r.waitUntil("kept", func() bool { return len(r.savedSentSteers()) == 1 })
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "ss", State: string(runtime.QueueQueued)})
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "ss", State: string(runtime.QueueDiscarded), Text: "steer ss"})
	r.waitUntil("requeued", func() bool { return len(r.queueFile()) == 1 })
	// Pi read it after all.
	pushWire(r.h.tr, wireMsg{Type: "queue", ClientMsgID: "ss", State: string(runtime.QueueStarted)})
	time.Sleep(200 * time.Millisecond)
	r.turnEnd("t0")
	time.Sleep(1500 * time.Millisecond)
	t.Logf("sends %v, queue %v, notices %v", r.sentIDs(), r.queueFile(), r.notices())
	if n := len(r.sendsOf("ss")); n != 1 {
		t.Fatalf("steer ss reached the adapter %d times; Pi already took it (QueueStarted) after the hand-back", n)
	}
}

// L-c reorder: Interrupt now runs before the reload is cancelled. While the
// reload reads (on the event loop), the running turn streams more events
// than the Codex runner's 512-event buffer: its read loop blocks on emit,
// the turn/interrupt answer is not read, and the interrupt waits for the
// reload to time out (reloadTimeout, 20 s). Cancelling first unblocked it.
func TestRV11CodexInterruptWaitsBehindReload(t *testing.T) {
	r := j10setup(t)
	r.srv.mu.Lock()
	r.srv.autoFinish = func(text string) bool { return text != "q3" && text != "q5" }
	r.srv.mu.Unlock()
	reading := make(chan struct{}, 4)
	var calls int
	var cmu sync.Mutex
	r.srv.beforeList = func(ctx context.Context) {
		cmu.Lock()
		calls++
		n := calls
		cmu.Unlock()
		if n == 1 {
			reading <- struct{}{}
			<-ctx.Done()
		}
	}
	if err := r.rewindTo("q2"); err != nil {
		t.Fatal(err)
	}
	<-reading
	r.mustUntil("q5 started", func() bool { return r.startedCount("q5") == 1 })
	time.Sleep(100 * time.Millisecond)
	r.srv.mu.Lock()
	tid := r.srv.run.id
	r.srv.mu.Unlock()
	for i := range 1200 {
		r.srv.push(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": r.srv.thread, "turnId": tid, "itemId": "m-" + tid, "delta": fmt.Sprintf("d%d ", i)}})
	}
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- r.interrupt() }()
	select {
	case err := <-done:
		t.Logf("interrupt returned after %v: %v", time.Since(start), err)
	case <-time.After(6 * time.Second):
		err := <-done
		t.Fatalf("interrupt took %v (err %v): it waited behind the reload", time.Since(start), err)
	}
}
