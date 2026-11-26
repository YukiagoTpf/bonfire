package codex

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Contract v4: after-turn queueing is RuntimeEnv's, a steer Codex cannot take
// is refused unwritten, refs resolve by anchor only, and Resolution.Cancel maps
// to Codex's own cancel or is refused.

func v4steerResult(p []byte, turn string) string {
	return `{"id":` + itoa(rpcIDOf(p)) + `,"result":{"turnId":"` + turn + `"}}`
}

func v4userItem(turn, clientID, text string) string {
	return `{"method":"item/completed","params":{"threadId":"thr-1","turnId":"` + turn + `","item":{"type":"userMessage","id":"u-` + clientID + `","clientId":"` + clientID + `","content":[{"type":"text","text":"` + text + `"}]}}}`
}

func v4queueStates(evs []runtime.Event, id string) []runtime.QueueState {
	var out []runtime.QueueState
	for _, ev := range evs {
		if q, ok := ev.(runtime.QueueEvent); ok && q.MessageID == id {
			out = append(out, q.State)
		}
	}
	return out
}

// v4busy opens a runner with turn-1 running. onWrite answers further writes.
func v4busy(t *testing.T, onWrite func(p []byte, x *runtimetest.ReplayTransport)) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			x.PushStdoutLine(f3result(p, "turn-1"))
			x.PushStdoutLine(f3started("turn-1"))
			return
		}
		if onWrite != nil {
			onWrite(p, x)
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c-go"}); err != nil {
		t.Fatal(err)
	}
	collectFor(t, r, 30*time.Millisecond)
	tr.ResetWrites()
	return r, tr
}

func TestV4AfterTurnIsNotTheAdapters(t *testing.T) {
	ctx := context.Background()
	for _, busy := range []bool{false, true} {
		var r runtime.Runner
		var tr *runtimetest.ReplayTransport
		if busy {
			r, tr = v4busy(t, nil)
		} else {
			_, r, tr, _ = openScript(t, ctx, nil)
			collectFor(t, r, 30*time.Millisecond)
			tr.ResetWrites()
		}
		for _, when := range []runtime.TurnWhen{"after_turn", "later"} {
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: when}); !errors.Is(err, runtime.ErrUnsupported) {
				t.Fatalf("busy=%v Send(%s) err = %v", busy, when, err)
			}
		}
		if n := len(tr.WriteLines()); n != 0 {
			t.Fatalf("busy=%v: after-turn sends wrote %v", busy, tr.WriteLines())
		}
	}
	caps := baseCaps()
	if !caps.SupportsWhen(runtime.WhenSteer) || caps.SupportsWhen("after_turn") {
		t.Fatalf("caps SupportsWhen steer=%v after_turn=%v", caps.SupportsWhen(runtime.WhenSteer), caps.SupportsWhen("after_turn"))
	}
}

// A steer Codex cannot take is never written and never becomes a later turn.
// The refusal's shape is codex 0.172's own (a steer sent during /compact).
func TestV4SteerRefusedUnwritten(t *testing.T) {
	ctx := context.Background()

	t.Run("idle", func(t *testing.T) {
		_, r, tr, _ := openScript(t, ctx, nil)
		collectFor(t, r, 30*time.Millisecond)
		tr.ResetWrites()
		res, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenSteer})
		if err != nil || res.Disposition != runtime.DispositionNotThisTurn {
			t.Fatalf("idle steer = %+v, %v", res, err)
		}
		if n := len(tr.WriteLines()); n != 0 {
			t.Fatalf("idle steer wrote %v", tr.WriteLines())
		}
	})

	t.Run("start_in_flight", func(t *testing.T) {
		_, r, tr, _ := openScript(t, ctx, nil)
		collectFor(t, r, 30*time.Millisecond)
		// turn/start gets no result: the user's turn is on its way.
		go func() { _, _ = r.Send(ctx, runtime.TurnInput{Text: "go"}) }()
		deadline := time.Now().Add(2 * time.Second)
		for !strings.Contains(strings.Join(tr.WriteLines(), "\n"), "turn/start") {
			if time.Now().After(deadline) {
				t.Fatal("turn/start never written")
			}
			time.Sleep(5 * time.Millisecond)
		}
		tr.ResetWrites()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenSteer}); !errors.Is(err, runtime.ErrTurnBusy) {
			t.Fatalf("steer while turn/start is in flight: %v", err)
		}
		if n := len(tr.WriteLines()); n != 0 {
			t.Fatalf("steer while starting wrote %v", tr.WriteLines())
		}
	})

	t.Run("compaction", func(t *testing.T) {
		_, r, tr, _ := openScript(t, ctx, nil)
		tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
			if methodOf(p) == "thread/compact/start" {
				x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
				x.PushStdoutLine(f3started("turn-c"))
			}
		})
		if err := r.Compact(ctx, ""); err != nil {
			t.Fatal(err)
		}
		waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
		tr.ResetWrites()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenSteer}); !errors.Is(err, runtime.ErrTurnBusy) {
			t.Fatalf("steer into a compaction turn: %v", err)
		}
		if n := len(tr.WriteLines()); n != 0 {
			t.Fatalf("steer into a compaction wrote %v", tr.WriteLines())
		}
		// So it is after a daemon restart.
		r, tr = f3attach(t, tr, r.State())
		tr.ResetWrites()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenSteer}); !errors.Is(err, runtime.ErrTurnBusy) {
			t.Fatalf("steer into a compaction turn after Attach: %v", err)
		}
		if n := len(tr.WriteLines()); n != 0 {
			t.Fatalf("steer into a compaction after Attach wrote %v", tr.WriteLines())
		}
		// The compaction ends; the next turn takes steers again.
		tr.PushStdoutLine(f3done("turn-c", "completed"))
		waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
		tr.PushStdoutLine(f3started("turn-n"))
		waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
		tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
			if methodOf(p) == "turn/steer" {
				x.PushStdoutLine(v4steerResult(p, "turn-n"))
			}
		})
		if res, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenSteer}); err != nil || res.Disposition != runtime.DispositionSteered {
			t.Fatalf("steer after the compaction = %+v, %v", res, err)
		}
	})

	t.Run("server_not_steerable", func(t *testing.T) {
		r, _ := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
			if methodOf(p) == "turn/steer" {
				x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"cannot steer a review turn","data":{"message":"cannot steer a review turn","codexErrorInfo":{"activeTurnNotSteerable":{"turnKind":"review"}},"additionalDetails":null,"misalignment":null}}}`)
			}
		})
		_, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: runtime.WhenSteer, ClientMsgID: "s1"})
		if !errors.Is(err, runtime.ErrTurnBusy) {
			t.Fatalf("activeTurnNotSteerable err = %v", err)
		}
		if states := v4queueStates(collectFor(t, r, 50*time.Millisecond), "s1"); len(states) != 0 {
			t.Fatalf("refused steer reported %v", states)
		}
	})
}

// An accepted steer is QueueQueued, then QueueCompleted by its user message
// (matched by clientId), in stream order even when the item follows the
// result at once.
func TestV4SteerReadIsCompleted(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
			x.PushStdoutLine(v4userItem("turn-1", "s1", "more"))
		}
	})
	res, err := r.Send(ctx, runtime.TurnInput{Text: "more", When: runtime.WhenSteer, ClientMsgID: "s1"})
	if err != nil || res.Disposition != runtime.DispositionSteered || res.MessageID != "s1" {
		t.Fatalf("steer = %+v, %v", res, err)
	}
	if p := paramsOf(t, tr.WriteLines(), "turn/steer"); string(p["clientUserMessageId"]) != `"s1"` || string(p["expectedTurnId"]) != `"turn-1"` {
		t.Fatalf("turn/steer params = %v", p)
	}
	tr.PushStdoutLine(f3done("turn-1", "completed"))
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if got := v4queueStates(evs, "s1"); !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueCompleted}) {
		t.Fatalf("steer states = %v (%s)", got, eventBrief(evs))
	}
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok && m.Role == runtime.RoleUser && m.Text == "more" {
			if !m.Interjection || m.ClientMsgID != "s1" {
				t.Fatalf("steer message = %+v", m)
			}
		}
		if q, ok := ev.(runtime.QueueEvent); ok && (q.When != runtime.WhenSteer || q.ClientMsgID != "s1" || q.TurnID != "turn-1") {
			t.Fatalf("queue event = %+v", q)
		}
	}
}

// A steer without a ClientMsgID still gets an id on the wire, so its message
// is found, and the caller's empty ClientMsgID is kept.
func TestV4SteerWithoutClientID(t *testing.T) {
	ctx := context.Background()
	var sent string
	r, _ := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			sent = string(paramsOf(t, []string{string(p)}, "turn/steer")["clientUserMessageId"])
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	res, err := r.Send(ctx, runtime.TurnInput{Text: "more", When: runtime.WhenSteer})
	if err != nil || res.MessageID == "" || sent != `"`+res.MessageID+`"` {
		t.Fatalf("steer = %+v, %v; sent id %s", res, err, sent)
	}
}

// A steer still waiting when its turn ends was never read: QueueDiscarded,
// so RuntimeEnv puts it back at the head of its queue. Order is kept.
func TestV4SteerDiscardedAtTurnEnd(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	for _, id := range []string{"s1", "s2"} {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "text " + id, When: runtime.WhenSteer, ClientMsgID: id}); err != nil {
			t.Fatal(err)
		}
	}
	tr.PushStdoutLine(f3done("turn-1", "interrupted"))
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	var discarded []string
	for _, ev := range evs {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueDiscarded {
			if q.Text != "text "+q.MessageID {
				t.Fatalf("discarded steer lost its text: %+v", q)
			}
			discarded = append(discarded, q.MessageID)
		}
	}
	if !slices.Equal(discarded, []string{"s1", "s2"}) {
		t.Fatalf("discarded = %v (%s)", discarded, eventBrief(evs))
	}
	// Nothing of it is left to discard again or keep in the checkpoint.
	if st := string(r.State().AdapterState); strings.Contains(st, `"s1"`) {
		t.Fatalf("checkpoint keeps a settled steer: %s", st)
	}
}

// The process exits with a steer unread: it is discarded with the turn.
func TestV4SteerDiscardedOnExit(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "more", When: runtime.WhenSteer, ClientMsgID: "s1"}); err != nil {
		t.Fatal(err)
	}
	tr.PushExit(1, "killed")
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionClosedEvent); return ok })
	if got := v4queueStates(evs, "s1"); !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueDiscarded}) {
		t.Fatalf("steer states = %v", got)
	}
}

// A steer accepted before a daemon restart is in the checkpoint (ids only, not
// its text), and Attach still settles it.
func TestV4SteerSurvivesAttach(t *testing.T) {
	// The checkpoint keeps the steer's text, cut and marked when long, and its
	// attachments: a hand-back after Attach carries them (review 5).
	ctx := context.Background()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	long := strings.Repeat("长", 2000) // 6000 bytes, over maxStoredText
	att := []runtime.Attachment{{Name: "a.png", Mime: "image/png", Path: "/home/me/inbox/a.png"}}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: long, When: runtime.WhenSteer, ClientMsgID: "s1", Attachments: att}); err != nil {
		t.Fatal(err)
	}
	cp := waitEvent(t, r, func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		return ok && strings.Contains(string(c.State.AdapterState), `"s1"`)
	}).(runtime.CheckpointEvent)
	if n := len(cp.State.AdapterState); n > maxStoredText+2<<10 {
		t.Fatalf("AdapterState = %d bytes with one long steer", n)
	}
	r2, tr2 := f3attach(t, tr, cp.State)
	tr2.PushStdoutLine(f3done("turn-1", "completed"))
	evs := drainUntil(t, r2, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if got := v4queueStates(evs, "s1"); !slices.Equal(got, []runtime.QueueState{runtime.QueueDiscarded}) {
		t.Fatalf("after attach, steer states = %v", got)
	}
	for _, ev := range evs {
		q, ok := ev.(runtime.QueueEvent)
		if !ok {
			continue
		}
		if q.ClientMsgID != "s1" || q.When != runtime.WhenSteer || !strings.HasPrefix(q.Text, strings.Repeat("长", 1000)) || !strings.Contains(q.Text, "[cut: ") || !slices.Equal(q.Attachments, att) {
			t.Fatalf("after attach, steer event = %d bytes %q..., atts %v", len(q.Text), q.Text[len(q.Text)-30:], q.Attachments)
		}
	}
}

// Resolution.Cancel: a question has no native cancel in Codex, so it is
// refused unwritten and the card stays answerable. Approvals and forms carry
// their own refusal.
func TestV4ResolutionCancel(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name    string
		request string
		want    error
	}{
		{"question", `{"method":"item/tool/requestUserInput","id":8,"params":{"threadId":"thr-1","turnId":"turn-1","itemId":"q-1","questions":[{"id":"pick","header":"Pick","question":"Which?","isOther":false,"isSecret":false,"options":[{"label":"A","description":""}]}],"isBlocking":true,"autoResolutionMs":null}}`, runtime.ErrUnsupported},
		{"command", `{"method":"item/commandExecution/requestApproval","id":8,"params":{"threadId":"thr-1","turnId":"turn-1","itemId":"cmd-1","command":"ls","cwd":"/home/me/project"}}`, runtime.ErrInvalidOption},
		{"form", `{"id":8,"method":"mcpServer/elicitation/request","params":{"threadId":"thr-1","turnId":"turn-1","serverName":"docs","mode":"form","message":"need a name","requestedSchema":{"type":"object"}}}`, runtime.ErrInvalidOption},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, tr := v4busy(t, nil)
			tr.PushStdoutLine(c.request)
			opened := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
			tr.ResetWrites()
			err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: opened.Kind, Cancel: true})
			if !errors.Is(err, c.want) {
				t.Fatalf("Cancel err = %v, want %v", err, c.want)
			}
			if n := len(tr.WriteLines()); n != 0 {
				t.Fatalf("Cancel wrote %v", tr.WriteLines())
			}
			if c.name != "question" {
				return
			}
			// Still open: a real answer goes through.
			err = r.Respond(ctx, opened.ID, runtime.Resolution{
				Kind:    runtime.InteractionQuestion,
				Answers: []runtime.QuestionAnswer{{QuestionID: "pick", Selected: []string{"A"}}},
			})
			if err != nil {
				t.Fatalf("answer after a refused Cancel: %v", err)
			}
		})
	}
}

// ReadHistory names each turn by its Codex turn id and anchors it there,
// with the turn's own end status.
func TestV4HistoryTurnsAnchored(t *testing.T) {
	batch := historyBatch("thr-1", []historyTurn{
		{ID: "turn-a", Status: "completed", Items: nil},
		{ID: "turn-b", Status: "interrupted"},
		{ID: "turn-c", Status: "inProgress"},
	}, "", "", time.Time{})
	var got []string
	for _, ev := range batch.Events {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			if e.NativeAnchor != e.TurnID || !e.AgentInitiated || e.Trigger != runtime.TriggerContinuation {
				t.Fatalf("start = %+v", e)
			}
			got = append(got, "start "+e.TurnID)
		case runtime.TurnEndedEvent:
			if e.NativeAnchor != e.TurnID {
				t.Fatalf("end = %+v", e)
			}
			got = append(got, "end "+e.TurnID+" "+string(e.Status))
		}
	}
	want := []string{"start turn-a", "end turn-a completed", "start turn-b", "end turn-b interrupted"}
	if !slices.Equal(got, want) {
		t.Fatalf("history turns = %v", got)
	}
	if batch.Cursor != "after:turn-b" {
		t.Fatalf("cursor = %q", batch.Cursor)
	}
}

// Real codex 0.172, interrupted during a command: turn/completed comes first,
// then the command's own item/completed. The tool is completed once, at turn
// end, with that turn's id; nothing of the turn follows its TurnEnded.
func TestV4ToolCompletedOnceAfterInterrupt(t *testing.T) {
	r, tr := v4busy(t, nil)
	tr.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"cmd-1","command":"sleep 12","status":"inProgress"}}}`)
	tr.PushStdoutLine(f3done("turn-1", "interrupted"))
	tr.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"cmd-1","command":"sleep 12","status":"failed","exitCode":-1,"aggregatedOutput":""}}}`)
	evs := collectFor(t, r, 100*time.Millisecond)
	ended, done := false, 0
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent:
			ended = true
		case runtime.ToolCompletedEvent:
			done++
			if ended || e.TurnID != "turn-1" || e.ToolUseID != "cmd-1" {
				t.Fatalf("tool completion = %+v after end=%v", e, ended)
			}
		}
	}
	if !ended || done != 1 {
		t.Fatalf("ended=%v completions=%d: %s", ended, done, eventBrief(evs))
	}
}

// A steer whose result comes after its turn ended is reported and at once
// discarded: nothing will read it.
func TestV4SteerAcceptedAfterTurnEnd(t *testing.T) {
	ctx := context.Background()
	r, _ := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(f3done("turn-1", "completed"))
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "late", When: runtime.WhenSteer, ClientMsgID: "s1"}); err != nil {
		t.Fatal(err)
	}
	evs := collectFor(t, r, 100*time.Millisecond)
	if got := v4queueStates(evs, "s1"); !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueDiscarded}) {
		t.Fatalf("steer states = %v (%s)", got, eventBrief(evs))
	}
}

// The turn ends under a steer in flight. Codex's own refusal is "not this
// turn" (RuntimeEnv may start one); a failure that is not Codex's answer (here
// the caller's ctx) is returned as is, since the steer may have landed.
func TestV4SteerTurnGoneNotThisTurnOnlyOnRefusal(t *testing.T) {
	r, _ := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) != "turn/steer" {
			return
		}
		x.PushStdoutLine(f3done("turn-1", "completed"))
		if strings.Contains(string(p), `"refuse"`) {
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"expected active turn id turn-1 but found none"}}`)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	res, err := r.Send(ctx, runtime.TurnInput{Text: "lost", When: runtime.WhenSteer, ClientMsgID: "s1"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("steer with no answer = %+v, %v", res, err)
	}
	r2, _ := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(f3done("turn-1", "completed"))
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"expected active turn id turn-1 but found none"}}`)
		}
	})
	res, err = r2.Send(context.Background(), runtime.TurnInput{Text: "refuse", When: runtime.WhenSteer, ClientMsgID: "s2"})
	if err != nil || res.Disposition != runtime.DispositionNotThisTurn {
		t.Fatalf("refused steer for an ended turn = %+v, %v", res, err)
	}
}

// The compaction's no-steer mark goes with its turn, checkpoint included.
func TestV4CompactionMarkCleared(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "thread/compact/start" {
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
			x.PushStdoutLine(f3started("turn-c"))
			x.PushStdoutLine(f3done("turn-c", "completed"))
		}
	})
	if err := r.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	collectFor(t, r, 30*time.Millisecond)
	if st := string(r.State().AdapterState); strings.Contains(st, "no_steer_turn") {
		t.Fatalf("checkpoint keeps the ended compaction: %s", st)
	}
}

// Cancel with an answer is a misuse: ErrInvalidOption, nothing written, the
// card stays open (Resolution.CheckCancel, checked first).
func TestV4CancelWithAnswerRefused(t *testing.T) {
	ctx := context.Background()
	r, tr := v4busy(t, nil)
	tr.PushStdoutLine(`{"method":"item/tool/requestUserInput","id":8,"params":{"threadId":"thr-1","turnId":"turn-1","itemId":"q-1","questions":[{"id":"pick","header":"Pick","question":"Which?","isOther":false,"isSecret":false,"options":[{"label":"A","description":""}]}],"isBlocking":true,"autoResolutionMs":null}}`)
	opened := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	tr.ResetWrites()
	answer := []runtime.QuestionAnswer{{QuestionID: "pick", Selected: []string{"A"}}}
	err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionQuestion, Cancel: true, Answers: answer})
	if !errors.Is(err, runtime.ErrInvalidOption) {
		t.Fatalf("Cancel with Answers err = %v", err)
	}
	if n := len(tr.WriteLines()); n != 0 {
		t.Fatalf("Cancel with Answers wrote %v", tr.WriteLines())
	}
	if err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionQuestion, Answers: answer}); err != nil {
		t.Fatalf("answer after a refused Cancel: %v", err)
	}
}
