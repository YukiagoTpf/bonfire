package codex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Tests for the fix4 + reload review (round 5). Each fails when its fix is
// undone. Codex behaviour noted here was recorded on 0.172.

// v5steerThenEnd steers s1 into turn-1, runs stop, then ends turn-1 with
// status and returns s1's states.
func v5steerThenEnd(t *testing.T, onWrite func(p []byte, x *runtimetest.ReplayTransport), stop func(r runtime.Runner, tr *runtimetest.ReplayTransport), status string) []runtime.QueueState {
	t.Helper()
	r, tr := v4busy(t, func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/steer" {
			x.PushStdoutLine(v4steerResult(p, "turn-1"))
			return
		}
		if onWrite != nil {
			onWrite(p, x)
		}
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "a", When: runtime.WhenSteer, ClientMsgID: "s1"}); err != nil {
		t.Fatal(err)
	}
	stop(r, tr)
	tr.PushStdoutLine(f3done("turn-1", status))
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	return v4queueStates(evs, "s1")
}

// C24: Codex refuses turn/interrupt, or it is never written: the interrupt
// did not happen, so a steer the turn then leaves unread is handed back.
func TestFix5InterruptNotTakenKeepsHandBack(t *testing.T) {
	refuse := func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/interrupt" {
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"no active turn to interrupt"}}`)
		}
	}
	got := v5steerThenEnd(t, refuse, func(r runtime.Runner, _ *runtimetest.ReplayTransport) {
		if _, err := r.Interrupt(context.Background()); err == nil {
			t.Fatal("refused interrupt reported success")
		}
	}, "completed")
	if !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueDiscarded}) {
		t.Fatalf("refused interrupt: s1 states = %v", got)
	}
	got = v5steerThenEnd(t, nil, func(r runtime.Runner, tr *runtimetest.ReplayTransport) {
		tr.FailNextWrite(errors.New("holder gone"))
		if _, err := r.Interrupt(context.Background()); err == nil {
			t.Fatal("unwritten interrupt reported success")
		}
	}, "completed")
	if !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueDiscarded}) {
		t.Fatalf("unwritten interrupt: s1 states = %v", got)
	}
}

// Rewind on a running turn: 0.172 ends that turn (interrupted) before it
// reverts. The user asked for it, so the turn's unread steers are cancelled;
// a refused revert leaves them to be handed back.
func TestFix5RewindCancelsRunningTurnSteers(t *testing.T) {
	revert := func(ok bool) func(p []byte, x *runtimetest.ReplayTransport) {
		return func(p []byte, x *runtimetest.ReplayTransport) {
			if methodOf(p) != "thread/revert" {
				return
			}
			if !ok {
				x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"cannot revert"}}`)
				return
			}
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		}
	}
	rewind := func(r runtime.Runner, _ *runtimetest.ReplayTransport) {
		_, _ = r.Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{Anchor: "turn-0"}})
	}
	if got := v5steerThenEnd(t, revert(true), rewind, "interrupted"); !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueCancelled}) {
		t.Fatalf("rewind: s1 states = %v", got)
	}
	if got := v5steerThenEnd(t, revert(false), rewind, "completed"); !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueDiscarded}) {
		t.Fatalf("refused rewind: s1 states = %v", got)
	}
}

// 0.172 sends thread/reverted after thread/revert; it is not conversation.
func TestFix5ThreadRevertedIsNoise(t *testing.T) {
	_, r, tr, _ := openScript(t, context.Background(), nil)
	collectFor(t, r, 30*time.Millisecond)
	tr.PushStdoutLine(`{"method":"thread/reverted","params":{"threadId":"thr-1"}}`)
	for _, ev := range collectFor(t, r, 50*time.Millisecond) {
		if raw, ok := ev.(runtime.RawEvent); ok && raw.Visible {
			t.Fatalf("thread/reverted on the timeline: %+v", raw)
		}
	}
}

// History: a compaction turn is a compaction, not a wake-up; a user turn's
// local images are its attachments.
func TestFix5HistoryCompactionAndAttachments(t *testing.T) {
	batch := historyBatch("thr-1", []historyTurn{
		{ID: "turn-c", Status: "completed", Items: []json.RawMessage{json.RawMessage(`{"type":"contextCompaction","id":"cc1"}`)}},
		{ID: "turn-u", Status: "completed", Items: []json.RawMessage{json.RawMessage(`{"type":"userMessage","id":"u1","clientId":"c1","content":[{"type":"text","text":"look","text_elements":[]},{"type":"localImage","path":"/home/me/inbox/shot.png"},{"type":"image","url":"https://example.com/x.png"},{"type":"mention","name":"notes","path":"/home/me/project/notes.md"}]}`)}},
	}, "", "", time.Time{})
	want := []runtime.Attachment{{Name: "shot.png", Mime: "image/png", Path: "/home/me/inbox/shot.png"}}
	var sawMsg bool
	for _, ev := range batch.Events {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			switch e.TurnID {
			case "turn-c":
				if e.Trigger != runtime.TriggerCompaction || !e.AgentInitiated {
					t.Fatalf("compaction turn = %+v", e)
				}
			case "turn-u":
				if e.Trigger != runtime.TriggerUser || e.Prompt != "look" || !slices.Equal(e.Attachments, want) {
					t.Fatalf("user turn = %+v", e)
				}
			}
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				sawMsg = true
				if !slices.Equal(e.Attachments, want) {
					t.Fatalf("user message attachments = %+v", e.Attachments)
				}
			}
		}
	}
	if !sawMsg {
		t.Fatal("no user message")
	}
}

// C08, C09: Idle is only said when nothing is about to run. A refused
// turn/start while a compaction is asked for, or a failed compaction while a
// turn/start is out: Send stays busy for the other, so no Idle.
func TestFix5NoIdleWhileOtherWorkPending(t *testing.T) {
	ctx := context.Background()
	idleIn := func(evs []runtime.Event) bool {
		return slices.ContainsFunc(evs, func(ev runtime.Event) bool {
			m, ok := ev.(runtime.SessionMetaEvent)
			return ok && m.Idle != nil
		})
	}

	// C08: turn/start out, compaction requested, then turn/start refused.
	_, r, tr, _ := openScript(t, ctx, nil)
	start := make(chan []byte, 1)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/start":
			start <- append([]byte(nil), p...)
		case "thread/compact/start":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
			s := <-start
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(s)) + `,"error":{"code":-32603,"message":"failed to submit turn input: ActiveTurnNotSteerable { turn_kind: Compact }"}}`)
		}
	})
	go func() { _, _ = r.Send(ctx, runtime.TurnInput{Text: "go"}) }()
	for len(start) == 0 {
		time.Sleep(2 * time.Millisecond)
	}
	if err := r.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if idleIn(collectFor(t, r, 60*time.Millisecond)) {
		t.Fatal("Idle with a compaction about to run")
	}

	// C09: turn/start out (no answer), compaction fails.
	_, r, tr, _ = openScript(t, ctx, nil)
	written := make(chan struct{}, 1)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/start":
			written <- struct{}{}
		case "thread/compact/start":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"error":{"code":-32600,"message":"nothing to compact"}}`)
		}
	})
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _, _ = r.Send(sctx, runtime.TurnInput{Text: "go"}) }()
	<-written
	_ = r.Compact(ctx, "")
	if idleIn(collectFor(t, r, 60*time.Millisecond)) {
		t.Fatal("Idle with a turn/start out")
	}
}

// C11, C13: the user's turn/start is merged into a turn already announced (a
// compaction ran when it landed), and its user message came before the
// result: it was read, so Completed, not Discarded and sent again.
func TestFix5MergedStartSeenBeforeResult(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	start := make(chan []byte, 1)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/start":
			start <- append([]byte(nil), p...)
		case "thread/compact/start":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
			s := <-start
			x.PushStdoutLine(f3started("turn-c"))
			x.PushStdoutLine(v4userItem("turn-c", "c1", "go"))
			x.PushStdoutLine(f3result(s, "turn-c"))
			x.PushStdoutLine(f3done("turn-c", "completed"))
		}
	})
	sent := make(chan *runtime.SendResult, 1)
	go func() {
		res, _ := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"})
		sent <- res
	}()
	for len(start) == 0 {
		time.Sleep(2 * time.Millisecond)
	}
	if err := r.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if res := <-sent; res == nil || res.Disposition != runtime.DispositionSteered {
		t.Fatalf("send = %+v", res)
	}
	evs := collectFor(t, r, 100*time.Millisecond)
	if got := v4queueStates(evs, "c1"); !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueCompleted}) {
		t.Fatalf("merged start states = %v (%s)", got, eventBrief(evs))
	}
}

// C32: past maxSettledTools settled tools, only the oldest is forgotten: a
// late completion for a recent one is still dropped.
func TestFix5SettledToolsEvictOldestOnly(t *testing.T) {
	r, tr := v4busy(t, nil)
	n := maxSettledTools + 1
	for i := 0; i < n; i++ {
		tr.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"cmd-` + itoa(i) + `","command":"x","status":"inProgress"}}}`)
	}
	tr.PushStdoutLine(f3done("turn-1", "interrupted"))
	drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	tr.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"cmd-1","command":"x","status":"failed","exitCode":130}}}`)
	for _, ev := range collectFor(t, r, 80*time.Millisecond) {
		if c, ok := ev.(runtime.ToolCompletedEvent); ok && c.ToolUseID == "cmd-1" {
			t.Fatalf("cmd-1 completed twice: %+v", c)
		}
	}
}

// Open tools are persisted and settled in the order they started, so the
// settled list evicts the oldest tools, and only those: their late completion
// is emitted, a newer one's is dropped. Map order made all three random.
func TestSettleToolsInStartOrder(t *testing.T) {
	r, tr := v4busy(t, nil)
	n := maxSettledTools + 8
	var want []string
	for i := 0; i < n; i++ {
		id := "cmd-" + itoa(i)
		want = append(want, id)
		tr.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"` + id + `","command":"x","status":"inProgress"}}}`)
	}
	drainUntil(t, r, func(ev runtime.Event) bool {
		s, ok := ev.(runtime.ToolStartedEvent)
		return ok && s.ToolUseID == want[n-1]
	})
	var st storedState
	if err := json.Unmarshal(r.State().AdapterState, &st); err != nil {
		t.Fatal(err)
	}
	var stored []string
	for _, tool := range st.Tools {
		stored = append(stored, tool.ID)
	}
	if !slices.Equal(stored, want) {
		t.Fatalf("stored tools not in start order: %v", stored)
	}

	tr.PushStdoutLine(f3done("turn-1", "interrupted"))
	var settled []string
	for _, ev := range drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		if c, ok := ev.(runtime.ToolCompletedEvent); ok {
			settled = append(settled, c.ToolUseID)
		}
	}
	if !slices.Equal(settled, want) {
		t.Fatalf("settled not in start order: %v", settled)
	}

	// cmd-7 was evicted (oldest 8 of 72), cmd-8 is still remembered.
	for _, id := range []string{"cmd-7", "cmd-8"} {
		tr.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"` + id + `","command":"x","status":"failed","exitCode":130}}}`)
	}
	var late []string
	for _, ev := range collectFor(t, r, 80*time.Millisecond) {
		if c, ok := ev.(runtime.ToolCompletedEvent); ok {
			late = append(late, c.ToolUseID)
		}
	}
	if !slices.Equal(late, []string{"cmd-7"}) {
		t.Fatalf("late completions = %v, want only the evicted cmd-7", late)
	}
}

// Recorded on codex 0.172 with the owning app-server open: three turns, a
// revert before the third, then a revert while a command runs (Codex ends that
// turn interrupted first). The live stream carries FullRewrite and no replay;
// a short passive app-server reads the history after each revert at once.
func TestFix5RecordedRevertAndPassiveReload(t *testing.T) {
	ctx := context.Background()
	r, _ := openFixture(t, "revert_live.jsonl")
	var turns []string
	for _, text := range []string{"Reply only: ALPHA", "Reply only: BRAVO", "Reply only: CHARLIE"} {
		res, err := r.Send(ctx, runtime.TurnInput{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		turns = append(turns, res.MessageID)
		drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	}
	if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{Anchor: turns[2]}}); err != nil {
		t.Fatal(err)
	}
	evs := collectFor(t, r, 100*time.Millisecond)
	if !slices.ContainsFunc(evs, func(ev runtime.Event) bool { h, ok := ev.(runtime.HistoryRewrittenEvent); return ok && h.FullRewrite }) {
		t.Fatalf("no FullRewrite: %s", eventBrief(evs))
	}
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.MessageEvent, runtime.TurnStartedEvent:
			t.Fatalf("history replayed on the live stream: %s", eventBrief(evs))
		case runtime.RawEvent:
			if ev.(runtime.RawEvent).Visible {
				t.Fatalf("visible raw event after revert: %+v", ev)
			}
		}
	}

	if _, err := r.Send(ctx, runtime.TurnInput{Text: "Run the shell command `sleep 8`, then reply DONE."}); err != nil {
		t.Fatal(err)
	}
	drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.ToolStartedEvent); return ok })
	if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{Anchor: turns[1]}}); err != nil {
		t.Fatal(err)
	}
	evs = collectFor(t, r, 150*time.Millisecond)
	var ended, full bool
	completions := 0
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent:
			ended = e.Status == runtime.TurnInterrupted
		case runtime.ToolCompletedEvent:
			completions++
		case runtime.HistoryRewrittenEvent:
			full = e.FullRewrite && ended
		}
	}
	if !ended || !full || completions != 1 {
		t.Fatalf("revert while running: ended=%v full-after-end=%v tool completions=%d (%s)", ended, full, completions, eventBrief(evs))
	}

	for _, c := range []struct {
		file    string
		prompts []string
	}{
		{"revert_passive.jsonl", []string{"Reply only: ALPHA", "Reply only: BRAVO"}},
		{"revert_running_passive.jsonl", []string{"Reply only: ALPHA"}},
	} {
		entries, err := runtimetest.LoadRecording("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		host := runtimetest.NewFakeHost(t)
		host.QueueExec(entries...)
		batch, err := New().ReadHistory(ctx, host, r.Ref(), "", "")
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		var prompts []string
		for _, ev := range batch.Events {
			if s, ok := ev.(runtime.TurnStartedEvent); ok {
				prompts = append(prompts, s.Prompt)
				if s.NativeAnchor != s.TurnID {
					t.Fatalf("%s: unanchored turn %+v", c.file, s)
				}
			}
		}
		if !slices.Equal(prompts, c.prompts) {
			t.Fatalf("%s: turns read = %q, want %q", c.file, prompts, c.prompts)
		}
	}
}

// The recorded order when a revert lands on a running turn (codex 0.172): the
// turn ends interrupted, then the running command's own item/completed, then
// the revert result, then thread/reverted. The adapter turns that into one
// tool completion and TurnEnded before the FullRewrite, with thread/reverted
// off the timeline. The fixtures pass the strict sanitizer.
func TestFix5RecordedRevertWhileRunningOrder(t *testing.T) {
	for _, name := range []string{"revert_live.jsonl", "revert_passive.jsonl", "revert_running_passive.jsonl"} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if f := runtimetest.ScanBytes(name, data); len(f) > 0 {
			t.Fatalf("%s not sanitized: %v", name, f)
		}
	}

	entries, err := runtimetest.LoadRecording(filepath.Join("testdata", "revert_live.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	reverts, revertID := 0, ""
	for _, e := range entries {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Turn struct {
					Status string `json:"status"`
				} `json:"turn"`
				Item struct {
					Type string `json:"type"`
				} `json:"item"`
			} `json:"params"`
		}
		if err := json.Unmarshal([]byte(e.Line), &m); err != nil {
			t.Fatal(err)
		}
		if e.Dir == "out" && m.Method == "thread/revert" {
			reverts++
			revertID = string(m.ID)
			continue
		}
		if reverts != 2 || e.Dir != "in" {
			continue
		}
		switch {
		case m.Method == "turn/completed":
			order = append(order, "turn/completed "+m.Params.Turn.Status)
		case m.Method == "item/completed":
			order = append(order, "item/completed "+m.Params.Item.Type)
		case m.Method == "" && string(m.ID) == revertID:
			order = append(order, "revert result")
		case m.Method == "thread/reverted":
			order = append(order, "thread/reverted")
		}
	}
	want := []string{"turn/completed interrupted", "item/completed commandExecution", "revert result", "thread/reverted"}
	if !slices.Equal(order, want) {
		t.Fatalf("recorded order = %q, want %q", order, want)
	}

	ctx := context.Background()
	r, _ := openFixture(t, "revert_live.jsonl")
	var turns []string
	for _, text := range []string{"Reply only: ALPHA", "Reply only: BRAVO", "Reply only: CHARLIE"} {
		res, err := r.Send(ctx, runtime.TurnInput{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		turns = append(turns, res.MessageID)
		drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	}
	if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{Anchor: turns[2]}}); err != nil {
		t.Fatal(err)
	}
	collectFor(t, r, 80*time.Millisecond)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "Run the shell command `sleep 8`, then reply DONE."}); err != nil {
		t.Fatal(err)
	}
	drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.ToolStartedEvent); return ok })
	if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{Anchor: turns[1]}}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range collectFor(t, r, 150*time.Millisecond) {
		switch e := ev.(type) {
		case runtime.ToolCompletedEvent:
			got = append(got, "tool completed")
		case runtime.TurnEndedEvent:
			got = append(got, "turn ended "+string(e.Status))
		case runtime.HistoryRewrittenEvent:
			if e.FullRewrite {
				got = append(got, "full rewrite")
			}
		case runtime.RawEvent:
			if e.Visible {
				got = append(got, "visible "+e.RawType)
			}
		}
	}
	if want := []string{"tool completed", "turn ended interrupted", "full rewrite"}; !slices.Equal(got, want) {
		t.Fatalf("adapter order = %q, want %q", got, want)
	}
}

// Joint review 9, c08: thread/revert is out but Rewind's ctx ends before the
// answer. The revert may still land (Codex then ends the running turn), so
// the mark stays and the turn's unread steers are cancelled.
func TestFix5RewindCtxExpiryKeepsCancel(t *testing.T) {
	got := v5steerThenEnd(t, nil, func(r runtime.Runner, _ *runtimetest.ReplayTransport) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{Anchor: "turn-0"}}); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("rewind = %v, want the ctx's end", err)
		}
	}, "interrupted")
	if !slices.Equal(got, []runtime.QueueState{runtime.QueueQueued, runtime.QueueCancelled}) {
		t.Fatalf("s1 states = %v", got)
	}
}

// Joint review 9, c10: a localImage without a path is no attachment.
func TestFix5LocalImageWithoutPathSkipped(t *testing.T) {
	got := userAttachments(json.RawMessage(`[{"type":"localImage","path":""},{"type":"localImage","path":"/home/me/inbox/a.png"}]`))
	if len(got) != 1 || got[0].Path != "/home/me/inbox/a.png" {
		t.Fatalf("attachments = %+v", got)
	}
}
