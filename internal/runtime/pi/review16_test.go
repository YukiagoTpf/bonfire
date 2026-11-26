package pi

// Round-16 review repros (bfbe4c7). TestR16* fail on bfbe4c7.

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// gateTransport lets a hook refuse (not deliver) or hold a write before it
// reaches the replay transport.
type gateTransport struct {
	*runtimetest.ReplayTransport
	mu   sync.Mutex
	hook func(p []byte) error
}

func (g *gateTransport) Write(ctx context.Context, p []byte) error {
	g.mu.Lock()
	h := g.hook
	g.mu.Unlock()
	if h != nil {
		if err := h(p); err != nil {
			return err
		}
	}
	return g.ReplayTransport.Write(ctx, p)
}

// r16TwoInterrupts: steer s1 is written and not answered yet (Pi runs its input
// hooks). Interrupt B runs while Interrupt A, whose clear and abort the holder
// both refuse, holds its abort write. A marked c-s1 first; B finds it marked
// and adds nothing. A then fails and undoes c-s1, although B's clear and abort
// reached Pi. Pi queues s1 after B's clear; the run ends aborted and the settle
// clear drops s1. B cancelled it: it must end cancelled, not be handed back.
func r16TwoInterrupts(t *testing.T, withA bool) []string {
	file := newSessionFile(t)
	p := &r13Pi{t: t, file: file, deferred: map[string]bool{"s1": true}}
	var gt *gateTransport
	r, tr := v4RunnerOn(t, file, p.handle, func(tr *runtimetest.ReplayTransport) runtime.Transport {
		gt = &gateTransport{ReplayTransport: tr}
		return gt
	})
	setKeptWait(r, 100*time.Millisecond)
	evs := r13Collect(r)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	if !evs.wait(t, 3*time.Second, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }) {
		t.Fatal("no turn")
	}
	go func() {
		_, _ = r.Send(context.Background(), runtime.TurnInput{Text: "s1", ClientMsgID: "c-s1", When: runtime.WhenSteer})
	}()
	waitForState(t, r, func(st adapterState) bool { return len(st.Pending) == 1 && st.Pending[0].ClientMsgID == "c-s1" })

	refused := &holderclient.WriteError{Kind: protocol.ErrorInputQueueOverflow, WriteID: 9, Message: "queue full"}
	gate := make(chan struct{})
	abortHeld := make(chan struct{})
	var hmu sync.Mutex
	clears, aborts := 0, 0
	var abortIDs []string
	gt.mu.Lock()
	gt.hook = func(b []byte) error {
		var cmd map[string]any
		_ = json.Unmarshal(b, &cmd)
		hmu.Lock()
		defer hmu.Unlock()
		switch cmd["type"] {
		case cmdClearQueue:
			clears++
			if withA && clears == 1 {
				return refused // A's clear
			}
		case cmdAbort:
			aborts++
			if withA && aborts == 1 {
				close(abortHeld)
				hmu.Unlock()
				<-gate
				hmu.Lock()
				return refused // A's abort
			}
			id, _ := cmd["id"].(string)
			abortIDs = append(abortIDs, id)
		}
		return nil
	}
	gt.mu.Unlock()

	aErr := make(chan error, 1)
	if withA {
		go func() { _, err := r.Interrupt(context.Background()); aErr <- err }()
		<-abortHeld // A marked c-s1, its clear was refused, its abort is held
	}
	bErr := make(chan error, 1)
	go func() { _, err := r.Interrupt(context.Background()); bErr <- err }()
	time.Sleep(150 * time.Millisecond) // B marks (nothing new when A ran) and waits on writeMu
	if withA {
		close(gate)
		if err := <-aErr; err == nil {
			t.Fatal("Interrupt A succeeded although both writes were refused")
		}
	}
	// B's clear reached Pi before s1 was queued: it drops nothing.
	var bClear string
	for end := time.Now().Add(3 * time.Second); bClear == ""; time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		if len(p.clears) > 0 {
			bClear = p.clears[0]
		}
		p.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("B's clear not written")
		}
	}
	tr.PushStdoutLine(resp(cmdClearQueue, bClear, `{"steering":[],"followUp":[]}`))
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		hmu.Lock()
		n := len(abortIDs)
		var id string
		if n > 0 {
			id = abortIDs[0]
		}
		hmu.Unlock()
		if n > 0 {
			tr.PushStdoutLine(resp(cmdAbort, id, ""))
			break
		}
		if time.Now().After(end) {
			t.Fatal("B's abort not written")
		}
	}
	if err := <-bErr; err != nil {
		t.Fatalf("Interrupt B: %v", err)
	}
	gt.mu.Lock()
	gt.hook = nil
	gt.mu.Unlock()
	p.release() // Pi queues s1 now
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 1 && st.Queue[0].Bound })
	endRun(p, tr, "aborted")
	var settleClear string
	for end := time.Now().Add(3 * time.Second); settleClear == ""; time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		if len(p.clears) > 1 {
			settleClear = p.clears[1]
		}
		p.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("no settle clear written")
		}
	}
	tr.PushStdoutLine(queueUpdate(nil))
	tr.PushStdoutLine(resp(cmdClearQueue, settleClear, `{"steering":["s1"],"followUp":[]}`))
	if !evs.wait(t, 3*time.Second, isTurnEnded) {
		t.Fatal("turn never ended")
	}
	time.Sleep(200 * time.Millisecond)
	out, seq := r9Outcomes(evs.all())
	t.Logf("withA=%v outcomes %v (%s)", withA, out["c-s1"], seq)
	return out["c-s1"]
}

func TestR16ConcurrentFailedInterruptUndoesTheOthersCancel(t *testing.T) {
	if got := r16TwoInterrupts(t, true); len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-s1 outcomes %v, want [cancelled]: Interrupt B reached Pi", got)
	}
}

func TestCtl16SingleInterruptCancels(t *testing.T) {
	if got := r16TwoInterrupts(t, false); len(got) != 1 || got[0] != string(runtime.QueueCancelled) {
		t.Fatalf("c-s1 outcomes %v, want [cancelled]", got)
	}
}
