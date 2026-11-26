package pi

// Round-9 fixes: tests beyond the reviewer's repros (review9_test.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// The lookup times out after a run started and before Pi answered the settle
// clear; the daemon restarts before the late answer. The attached runner still
// knows the clear was the settle's: the answer hands the steer back
// (QueueDiscarded, not QueueCancelled), once, and the clear is forgotten after
// it. (mutations N7, N8, N9)
func TestLateSettleClearAnswerAcrossAttach(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	var mu sync.Mutex
	clearID := ""
	var oldConn *runtimetest.ReplayTransport
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		mu.Lock()
		clearID = id
		mu.Unlock()
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd} {
			tr.PushStdoutLine(f)
		}
	}
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			mu.Lock()
			defer mu.Unlock()
			return tr == oldConn // the first process never gets the lookup answered
		}
		return p.handle(cmd, tr)
	})
	mu.Lock()
	oldConn = tr
	mu.Unlock()
	setAnchorWait(r, 300*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	cp := waitFor(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		return st.Settling == nil && len(st.SettleClears) == 1
	}).(runtime.CheckpointEvent)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	tr2 := tr.ResumeFrom(cp.State.LastSeq)
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr2, cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	mu.Lock()
	id := clearID
	mu.Unlock()
	appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "ok", "stop"))
	for _, f := range []string{`{"type":"queue_update","steering":[],"followUp":[]}`, resp(cmdClearQueue, id, `{"steering":["and the tests"],"followUp":[]}`),
		assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
		tr2.PushStdoutLine(f)
	}
	evs := collectUntil(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	evs = append(evs, drainEvents(r2.Events(), 100*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	if got := out["c-steer"]; len(got) != 1 || got[0] != string(runtime.QueueDiscarded) {
		t.Fatalf("c-steer outcomes %v (%s), want handed back once", got, seq)
	}
	var st adapterState
	_ = json.Unmarshal(r2.State().AdapterState, &st)
	if len(st.SettleClears) != 0 || len(st.ClearCmds) != 0 {
		t.Fatalf("after the answer: settle clears %v, clear commands %v; want none", st.SettleClears, st.ClearCmds)
	}
}

// A settle clear whose answer never comes is given up: it leaves the pending
// clears, what it parked counts as cleared and goes back, and the session can be
// released.
func TestUnansweredSettleClearExpires(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		// A run starts; Pi drops the steer but its answer is lost.
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd} {
			tr.PushStdoutLine(f)
		}
	}
	lookups := 0
	var mu sync.Mutex
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			mu.Lock()
			lookups++
			n := lookups
			mu.Unlock()
			return n == 1
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 200*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	// The clear's queue_update, then nothing.
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "ok", "stop"))
	for _, f := range []string{assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
		tr.PushStdoutLine(f)
	}
	var evs []runtime.Event
	deadline := time.After(3 * time.Second)
	for {
		if out, _ := r9Outcomes(evs); len(out["c-steer"]) > 0 {
			break
		}
		select {
		case ev := <-r.Events():
			evs = append(evs, ev)
		case <-deadline:
			_, seq := r9Outcomes(evs)
			t.Fatalf("no outcome for the steer: %s", seq)
		}
	}
	evs = append(evs, drainEvents(r.Events(), 300*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	if got := out["c-steer"]; len(got) != 1 || got[0] != string(runtime.QueueDiscarded) {
		t.Fatalf("c-steer outcomes %v (%s), want handed back once", got, seq)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("CanIdleRelease = false (%s)", why)
	}
}

// Only the holder's own refusal (by type) or a Write the holder client never sent
// counts as refused; any other failure (context, connection, socket write, an
// answer that may still come) may have delivered the input.
func TestWriteRefused(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{context.Canceled, false},
		{context.DeadlineExceeded, false},
		{runtime.ErrSessionClosed, false},
		{&netClosedErr{}, false},
		{holderclient.ErrAnswerBehindOutput, false},
		// The holder's refusals, by type (review 11), also when wrapped.
		{&holderclient.WriteError{Kind: protocol.ErrorInputQueueOverflow, WriteID: 3, Message: "queue full"}, true},
		{fmt.Errorf("pi: write clear: %w", &holderclient.WriteError{Kind: protocol.ErrorStdinClosed, WriteID: 4}), true},
		{&holderclient.WriteError{Kind: protocol.ErrorStdinWriteFailed, WriteID: 5}, false},
		// Text that looks like a refusal is not one.
		{refusalErr("holder write 3: input_queue_overflow: queue full"), false},
		// Never sent by the holder client (review 11).
		{fmt.Errorf("%w: %w", holderclient.ErrNotSent, net.ErrClosed), true},
		{fmt.Errorf("%w: %w", holderclient.ErrNotSent, context.Canceled), true},
		// The holder client's socket write failing (review 10): the input may be
		// partly or wholly at the holder, so it is not a refusal.
		{fmt.Errorf("write unix ->holder.sock: %w", syscall.EPIPE), false},
		{fmt.Errorf("write unix ->holder.sock: %w", syscall.ECONNRESET), false},
		{fmt.Errorf("write unix ->holder.sock: %w", os.ErrDeadlineExceeded), false},
		{refusalErr("holder input queue is full"), false},
	} {
		if got := writeRefused(tc.err); got != tc.want {
			t.Errorf("writeRefused(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

type refusalErr string

func (e refusalErr) Error() string { return string(e) }

// netClosedErr wraps net.ErrClosed the way a closed connection reports it.
type netClosedErr struct{}

func (*netClosedErr) Error() string { return "use of closed network connection" }
func (*netClosedErr) Unwrap() error { return net.ErrClosed }

// A steer handed back while its clear's answer is still held behind the next
// turn's lookup, and that lookup times out: the steer is neither cleared again
// nor handed back twice. (mutation N1, with leftoverSteersLocked skipping handed
// items)
func TestHandedSteerAcrossAnotherSettleThatTimesOut(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		p.mu.Lock()
		text := p.steers[0]
		p.steers = nil
		p.mu.Unlock()
		appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "ok", "stop"))
		// A whole run an extension started settles before Pi reads the clear.
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd,
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
			`{"type":"queue_update","steering":[],"followUp":[]}`, resp(cmdClearQueue, id, `{"steering":["`+text+`"],"followUp":[]}`),
		} {
			tr.PushStdoutLine(f)
		}
	}
	lookups := 0
	var mu sync.Mutex
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			mu.Lock()
			lookups++
			n := lookups
			mu.Unlock()
			return n == 2 // the extension run's lookup times out
		}
		return p.handle(cmd, tr)
	})
	setAnchorWait(r, 300*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	tr.ResetWrites()
	p.abort(tr)
	ends := 0
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			ends++
		}
		return ends == 2
	})
	evs = append(evs, drainEvents(r.Events(), 200*time.Millisecond)...)
	out, seq := r9Outcomes(evs)
	if got := out["c-steer"]; len(got) != 1 || got[0] != string(runtime.QueueDiscarded) {
		t.Fatalf("c-steer outcomes %v (%s), want handed back once", got, seq)
	}
	clears := 0
	for _, w := range tr.WriteLines() {
		if strings.Contains(w, `"clear_queue"`) {
			clears++
		}
	}
	if clears != 1 {
		t.Fatalf("%d clears written, want 1 (the handed steer is not cleared again)", clears)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("CanIdleRelease = false (%s)", why)
	}
}

// Pi removes a queue item by text whenever a user message starts, so its queue
// can report steers taken in another order than it injects them: each injected
// steer keeps the client id of the taken item with its text.
func TestInjectedSteerMatchesTakenItemByText(t *testing.T) {
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	r, tr := v4Runner(t, file, p.handle)
	steerLeftOver(t, p, r, "other words")
	if res, err := r.Send(context.Background(), runtime.TurnInput{Text: "same words", ClientMsgID: "c-same", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("second steer: %+v %v", res, err)
	}
	waitForState(t, r, func(st adapterState) bool { return len(st.Queue) == 2 })
	for _, f := range []string{
		`{"type":"queue_update","steering":["other words"],"followUp":[]}`,
		`{"type":"queue_update","steering":[],"followUp":[]}`,
		userStart("other words"), userEnd("other words"), userStart("same words"), userEnd("same words"),
	} {
		tr.PushStdoutLine(f)
	}
	got := map[string]string{}
	collectUntil(t, r.Events(), func(ev runtime.Event) bool {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser && m.Interjection {
			got[m.Text] = m.ClientMsgID
		}
		return len(got) == 2
	})
	if got["other words"] != "c-steer" || got["same words"] != "c-same" {
		t.Fatalf("interjections tagged %v, want other words=c-steer, same words=c-same", got)
	}
}

// A settle clear still unanswered when the daemon restarts is given up by the
// attached runner too: the steer goes back and nothing waits for the clear.
// (mutation M59)
func TestUnansweredSettleClearExpiresAfterAttach(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	p := &leftoverPi{t: t, file: file}
	p.onClear = func(id string, tr *runtimetest.ReplayTransport) {
		for _, f := range []string{frameAgentStart, frameTurnStart, r8CustomStart, r8CustomEnd} {
			tr.PushStdoutLine(f)
		}
	}
	var mu sync.Mutex
	var oldConn *runtimetest.ReplayTransport
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries {
			mu.Lock()
			defer mu.Unlock()
			return tr == oldConn
		}
		return p.handle(cmd, tr)
	})
	mu.Lock()
	oldConn = tr
	mu.Unlock()
	setAnchorWait(r, 200*time.Millisecond)
	steerLeftOver(t, p, r, "and the tests")
	p.abort(tr)
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	cp := waitFor(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		return len(st.Limbo) == 1 && len(st.SettleClears) == 1
	}).(runtime.CheckpointEvent)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(cp.State.LastSeq), cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	setAnchorWait(r2, 200*time.Millisecond)
	ev := waitFor(t, r2.Events(), func(ev runtime.Event) bool {
		q, ok := ev.(runtime.QueueEvent)
		return ok && q.ClientMsgID == "c-steer"
	}).(runtime.QueueEvent)
	if ev.State != runtime.QueueDiscarded {
		t.Fatalf("after Attach the steer ended %s, want discarded", ev.State)
	}
	// The clear is gone and nothing waits for it (the extension's run is still on).
	waitForState(t, r2, func(st adapterState) bool {
		return len(st.ClearCmds) == 0 && len(st.SettleClears) == 0 && len(st.Queue) == 0 && len(st.Limbo) == 0
	})
}
