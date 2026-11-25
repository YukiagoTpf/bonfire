package claude

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Checks against the shared adapter pitfall list (workers/adapter-pitfalls.md).

// openTransport opens a runner over any transport.
func openTransport(t *testing.T, tr runtime.Transport) runtime.Runner {
	t.Helper()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-test"}, nil
	}
	r, err := newTestAdapter().Open(ctx5(t), host, defaultReq())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = tr.Detach() })
	return r
}

// drainReady returns the events already waiting on the channel.
func drainReady(ch <-chan runtime.Event) []runtime.Event {
	var out []runtime.Event
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return out
			}
			out = append(out, ev)
		default:
			return out
		}
	}
}

func waitLastSeq(t *testing.T, r runtime.Runner, seq uint64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for r.State().LastSeq < seq {
		if time.Now().After(deadline) {
			t.Fatalf("frame %d never processed (last %d)", seq, r.State().LastSeq)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// semantic drops checkpoints and zeroes Seq and At: how many checkpoints a burst of
// frames gets depends on timing, so Seq numbers differ between runs.
func semantic(evs []runtime.Event) []runtime.Event {
	out := make([]runtime.Event, 0, len(evs))
	for _, ev := range evs {
		if _, ok := ev.(runtime.CheckpointEvent); ok {
			continue
		}
		v := reflect.New(reflect.TypeOf(ev)).Elem()
		v.Set(reflect.ValueOf(ev))
		if f := v.FieldByName("EventMeta"); f.IsValid() {
			f.FieldByName("At").Set(reflect.ValueOf(time.Time{}))
			f.FieldByName("Seq").SetUint(0)
		}
		out = append(out, v.Interface().(runtime.Event))
	}
	return out
}

func adapterState(t *testing.T, st runtime.RunnerState) sessState {
	t.Helper()
	var s sessState
	if err := json.Unmarshal(st.AdapterState, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// Pitfalls 1 and 2: a line cut across two holder frames survives State, Detach and
// Attach in between, with nothing lost or repeated, also when the holder replays the
// first half; and the adapter never acks.
func TestLineSplitAcrossFramesSurvivesAttach(t *testing.T) {
	es := load(t, "basic_turn.jsonl")
	var lines []string
	for _, e := range es[6:] {
		lines = append(lines, e.Line)
	}
	const long = 13 // the assistant line (index 19 in the recording), about 2 KB
	if !strings.Contains(lines[long], `"type":"assistant"`) {
		t.Fatalf("line %d is not the assistant line", long)
	}
	cutAt := len(lines[long]) / 2

	run := func(mode string) (before, after []runtime.Event, acked uint64) {
		ctx := ctx5(t)
		tr := runtimetest.NewReplayTransport(initEntries(t)...)
		ad, host, r := openOn(t, tr, defaultReq())
		send(t, ctx, r, runtime.TurnInput{Text: "hi"})
		for _, l := range lines[:long] {
			tr.PushStdoutLine(l)
		}
		half := tr.PushStdout([]byte(lines[long][:cutAt]))
		waitLastSeq(t, r, half)
		before = drainReady(r.Events())
		cur, rest := tr, []byte(lines[long][cutAt:]+"\n")
		if mode != "baseline" {
			st := r.State()
			if tail := adapterState(t, st).Tail; st.LastSeq != half || !strings.HasPrefix(string(tail), `{"type":"assistant"`) {
				t.Fatalf("state after the first half: last %d, tail %.40q", st.LastSeq, tail)
			}
			_ = tr.Detach()
			from := st.LastSeq
			if mode == "overlap" {
				from-- // crashed before the ack: the holder sends the first half again
			}
			cur = tr.ResumeFrom(from)
			t.Cleanup(func() { _ = cur.Detach() })
			r2, err := ad.Attach(ctx, host, cur, st)
			if err != nil {
				t.Fatal(err)
			}
			r = r2
		}
		cur.PushStdout(rest)
		for _, l := range lines[long+1:] {
			cur.PushStdoutLine(l)
		}
		after = until[runtime.TurnEndedEvent](t, ctx, r, nil)
		return semantic(before), semantic(after), max(tr.AckedSeq(), cur.AckedSeq())
	}

	b0, a0, ack := run("baseline")
	if ack != 0 {
		t.Errorf("adapter acked frame %d; only runtimeenv may ack", ack)
	}
	for _, ev := range a0 {
		if raw, ok := ev.(runtime.RawEvent); ok && raw.RawType == "claude:unparsed" {
			t.Fatalf("baseline has an unparsed line: %+v", raw)
		}
	}
	for _, mode := range []string{"attach", "overlap"} {
		b, a, ack := run(mode)
		if ack != 0 {
			t.Errorf("%s: adapter acked frame %d", mode, ack)
		}
		if !reflect.DeepEqual(b, b0) || !reflect.DeepEqual(a, a0) {
			t.Errorf("%s: events differ from the uninterrupted run\n got %v\nwant %v", mode, eventTypesOf(a), eventTypesOf(a0))
		}
	}
}

func eventTypesOf(evs []runtime.Event) []string {
	out := make([]string, len(evs))
	for i, ev := range evs {
		out[i] = strings.TrimPrefix(reflect.TypeOf(ev).String(), "runtime.")
	}
	return out
}

// Pitfall 3: events made on caller goroutines never race the read loop closing Events.
func TestCallerEventsRaceExit(t *testing.T) {
	ctx := ctx5(t)
	for i := 0; i < 25; i++ {
		sc := manualScenario(map[string]func(map[string]any) []string{"set_permission_mode": success(`{}`)})
		_, _, r := openOn(t, sc.Transport, defaultReq())
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _ = r.Reconfigure(ctx, runtime.SessionOptions{PermissionMode: []string{"acceptEdits", "default"}[j%2]})
			}
		}()
		sc.Transport.PushExit(0, "")
		evs := runtimetest.DrainAll(t, ctx, r.Events())
		wg.Wait()
		if _, ok := evs[len(evs)-1].(runtime.SessionClosedEvent); !ok {
			t.Fatalf("last event %T", evs[len(evs)-1])
		}
	}
}

// Pitfall 7: steering with no turn running writes nothing. After-turn queueing belongs
// to RuntimeEnv: refused unwritten, busy or not.
func TestBusyKindsWhenIdle(t *testing.T) {
	ctx := ctx5(t)
	sc := manualScenario(nil)
	_, _, r := openOn(t, sc.Transport, defaultReq())
	sc.Transport.ResetWrites()
	res, err := r.Send(ctx, runtime.TurnInput{Text: "later", When: runtime.WhenSteer})
	if err != nil || res.Disposition != runtime.DispositionNotThisTurn || res.MessageID != "" {
		t.Errorf("steer while idle: %+v %v", res, err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "later", When: "after_turn"}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("after_turn: %v, want ErrUnsupported", err)
	}
	if n := len(sc.Transport.Writes()); n != 0 {
		t.Errorf("idle steer / after_turn wrote %d lines", n)
	}
}

// failingWrites lets a test break the holder pipe on demand.
type failingWrites struct {
	*runtimetest.ReplayTransport
	fail atomic.Bool
}

func (f *failingWrites) Write(ctx context.Context, p []byte) error {
	if f.fail.Load() {
		return errors.New("holder pipe closed")
	}
	return f.ReplayTransport.Write(ctx, p)
}

// Pitfalls 8 and 12: an answer that could not be written leaves the card open for
// another try; an unknown option is refused, never taken as "allow".
func TestRespondRollsBackOnWriteFailure(t *testing.T) {
	ctx := ctx5(t)
	fw := &failingWrites{ReplayTransport: runtimetest.NewReplayTransport(without(load(t, "permission_bash.jsonl"), isUserWrite)...)}
	r := openTransport(t, fw)
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r, nil))[0]
	fw.ResetWrites()
	odd := runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: "allow_forever"}}
	if err := r.Respond(ctx, op.ID, odd); !errors.Is(err, runtime.ErrInvalidOption) || len(fw.Writes()) != 0 {
		t.Errorf("unknown option: %v, %d writes", err, len(fw.Writes()))
	}
	allow := runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}
	fw.fail.Store(true)
	if err := r.Respond(ctx, op.ID, allow); err == nil {
		t.Fatal("Respond succeeded over a broken pipe")
	}
	if evs := drainReady(r.Events()); len(find[runtime.InteractionClosedEvent](evs)) != 0 {
		t.Fatalf("card closed although the answer was not written: %v", eventTypesOf(evs))
	}
	if !strings.Contains(string(r.State().AdapterState), op.ID) {
		t.Error("card dropped from the saved state")
	}
	fw.fail.Store(false)
	if err := r.Respond(ctx, op.ID, allow); err != nil {
		t.Fatalf("retry: %v", err)
	}
	cl := find[runtime.InteractionClosedEvent](until[runtime.InteractionClosedEvent](t, ctx, r, nil))
	if len(cl) != 1 || cl[0].ID != op.ID || cl[0].Reason != runtime.IxResolved {
		t.Errorf("closed %+v", cl)
	}
}

// Pitfall 9: when Frames closes without an exit frame the session closes as detached,
// last, with nothing settled: the agent may still be running in its holder.
func TestDetachClosesWithoutSettling(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(initEntries(t)...)
	_, _, r := openOn(t, tr, defaultReq())
	_ = tr.Detach()
	evs := runtimetest.DrainAll(t, ctx, r.Events())
	if c, ok := evs[len(evs)-1].(runtime.SessionClosedEvent); !ok || c.Reason != runtime.CloseDetached {
		t.Fatalf("idle detach ended with %+v", evs[len(evs)-1])
	}

	tr2 := runtimetest.NewReplayTransport(without(load(t, "permission_bash.jsonl"), isUserWrite)...)
	_, _, r2 := openOn(t, tr2, defaultReq())
	op := find[runtime.InteractionOpenedEvent](until[runtime.InteractionOpenedEvent](t, ctx, r2, nil))[0]
	_ = tr2.Detach()
	rest := runtimetest.DrainAll(t, ctx, r2.Events())
	for _, ev := range rest {
		switch ev.(type) {
		case runtime.TurnEndedEvent, runtime.ToolCompletedEvent, runtime.InteractionClosedEvent:
			t.Errorf("mid-turn detach settled %T", ev)
		}
	}
	if c, ok := rest[len(rest)-1].(runtime.SessionClosedEvent); !ok || c.Reason != runtime.CloseDetached {
		t.Fatalf("mid-turn detach ended with %+v", rest[len(rest)-1])
	}
	if tr2.StdinClosed() {
		t.Error("detach closed the agent's stdin")
	}
	if _, err := r2.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenSteer}); !errors.Is(err, runtime.ErrSessionClosed) {
		t.Errorf("Send after detach: %v", err)
	}
	if err := r2.Respond(ctx, op.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}); !errors.Is(err, runtime.ErrInteractionExpired) {
		t.Errorf("Respond after detach: %v", err)
	}
	if err := r2.Close(ctx, false); err != nil {
		t.Errorf("Close after detach: %v", err)
	}
	if _, term := tr2.Terminated(); term {
		t.Error("Close after detach terminated the agent")
	}
}

// Pitfall 11: finished tasks are forgotten whether or not they were shown, and the
// status update that comes before a task's notification does not lose the notification.
func TestTaskTableBounded(t *testing.T) {
	ctx := ctx5(t)
	tr := runtimetest.NewReplayTransport(initEntries(t)...)
	_, _, r := openOn(t, tr, defaultReq())
	fixtureTask := func(id string) []runtimetest.RecordingEntry {
		var out []runtimetest.RecordingEntry
		for _, e := range load(t, "subagent_background.jsonl") {
			if e.Dir == "in" && strings.Contains(e.Line, `"task_id":"`+id+`"`) && strings.Contains(e.Line, `"subtype":"task_`) {
				out = append(out, e)
			}
		}
		return out
	}
	pushIn(tr, fixtureTask("b3sx2ctsq")) // foreground command: started, notification
	pushIn(tr, fixtureTask("bapkf13fb")) // background command: started, killed, notification
	evs := until[runtime.BackgroundTaskEvent](t, ctx, r, func(e runtime.BackgroundTaskEvent) bool { return e.NotifyInConversation })
	last := find[runtime.BackgroundTaskEvent](evs)
	for _, e := range last {
		if e.Task.TaskID == "b3sx2ctsq" {
			t.Errorf("foreground command shown as a background task: %+v", e.Task)
		}
	}
	if n := last[len(last)-1]; n.Task.TaskID != "bapkf13fb" || n.Task.State != "stopped" {
		t.Errorf("notification %+v", n.Task)
	}
	rr := r.(*runner)
	rr.mu.Lock()
	tasks, order := len(rr.s.Tasks), len(rr.s.TaskOrder)
	for i := 0; i < maxSent+10; i++ {
		id := uuidN(500 + i)
		rr.s.Sent[id] = &sentMsg{UUID: id, State: "started"}
		rr.s.SentOrder = append(rr.s.SentOrder, id)
	}
	rr.trimSentLocked()
	sent := len(rr.s.Sent)
	rr.mu.Unlock()
	if tasks != 0 || order != 0 {
		t.Errorf("finished tasks kept: %d (%d in order)", tasks, order)
	}
	if sent > maxSent {
		t.Errorf("sent table holds %d messages", sent)
	}
}
