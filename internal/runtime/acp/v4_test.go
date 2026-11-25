package acp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Contract v4: after-turn delivery belongs to RuntimeEnv; a steer the agent cannot take
// mid-turn (a command the agent advertised) is refused unwritten (ErrTurnBusy), never
// turned into a later turn. Text that only starts with "/" is an ordinary steer.
func TestV4SlashSteerRefusedUnwritten(t *testing.T) {
	for _, tc := range []struct {
		name string
		ad   func() *Adapter
		init string
		new  string
		sid  string
	}{
		{"agy", func() *Adapter { return NewAgyAdapter() }, agyInitResp, agyNewResp, "agy-sess-1"},
		{"grok", func() *Adapter { return NewGrokAdapter() }, grokInitResp, grokNewResp, gsid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tr := handshakeEntries(tc.init, tc.new)
			r := rev2Open(t, tc.ad(), tr, "h-v4-slash-"+tc.name)
			defer tr.Detach()
			tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + tc.sid + `","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact","description":"Compact"},{"name":"/review","description":"Review"}]}}}`)
			runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.CommandsUpdatedEvent); return ok })

			// Idle: nothing to steer, the caller decides (not_this_turn), nothing written.
			tr.ResetWrites()
			res, err := r.Send(ctx, runtime.TurnInput{Text: "/compact", When: runtime.WhenSteer, ClientMsgID: "c-idle"})
			if err != nil || res == nil || res.Disposition != runtime.DispositionNotThisTurn || len(tr.Writes()) != 0 {
				t.Fatalf("idle slash steer = %+v %v (writes %d), want not_this_turn unwritten", res, err, len(tr.Writes()))
			}

			if _, err := r.Send(ctx, runtime.TurnInput{Text: "work"}); err != nil {
				t.Fatal(err)
			}
			runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
			before := r.State()
			tr.ResetWrites()
			for _, text := range []string{"/compact", "  /review now"} {
				res, err := r.Send(ctx, runtime.TurnInput{Text: text, When: runtime.WhenSteer, ClientMsgID: "c-slash"})
				if !errors.Is(err, runtime.ErrTurnBusy) || res != nil {
					t.Fatalf("busy slash steer %q = %+v %v, want ErrTurnBusy", text, res, err)
				}
			}
			if res, err := r.Send(ctx, runtime.TurnInput{Text: "later", When: runtime.TurnWhen("after_turn")}); !errors.Is(err, runtime.ErrUnsupported) {
				t.Fatalf("after_turn = %+v %v, want ErrUnsupported", res, err)
			}
			if n := len(tr.Writes()); n != 0 {
				t.Fatalf("refused sends wrote %v", tr.WriteLines())
			}
			if after := r.State(); string(after.AdapterState) != string(before.AdapterState) {
				t.Fatal("refused sends changed the runner state")
			}
			// Plain steers still go through, including text that starts with "/" but
			// names no command.
			for _, text := range []string{"also this", "/home/me/proj is the wrong dir", "/nosuchcommand"} {
				if res, err := r.Send(ctx, runtime.TurnInput{Text: text, When: runtime.WhenSteer, ClientMsgID: "c-plain"}); err != nil || res.Disposition != runtime.DispositionSteered {
					t.Fatalf("steer %q = %+v %v, want steered", text, res, err)
				}
			}
		})
	}
}

// Agy history has no per-turn anchors: a cursor into an earlier load (catch-up after the
// session was continued elsewhere) reloads the whole transcript (Reset), and every batch
// says the anchors are positional. A page of the same load is still served in place.
func TestV4AgyHistoryCatchUpIsFullRewrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host := runtimetest.NewFakeHost(t)
	load := func(turns ...string) {
		entries := []runtimetest.RecordingEntry{
			{Dir: "out", Line: `{"method":"initialize"}`},
			{Dir: "in", Line: agyInitResp},
			{Dir: "out", Line: `{"method":"session/load"}`},
		}
		for _, u := range turns {
			entries = append(entries,
				runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"` + u + `"}}}}`},
				runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"re ` + u + `"}}}}`},
			)
		}
		entries = append(entries, runtimetest.RecordingEntry{Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"agy-sess-1"}}`})
		host.QueueExec(entries...)
	}
	ad := NewAgyAdapter()
	ref := runtime.SessionRef{Agent: runtime.KindAgy, NativeID: "agy-sess-1"}
	hid := encodeHistoryID("agy-sess-1", "/home/me/proj")

	load("u1", "u2")
	b1, err := ad.ReadHistory(ctx, host, ref, hid, "")
	if err != nil {
		t.Fatal(err)
	}
	if !b1.UnstableAnchors || b1.Reset || len(b1.Events) == 0 || b1.Cursor == "0" {
		t.Fatalf("first read: unstable=%v reset=%v events=%d cursor=%s", b1.UnstableAnchors, b1.Reset, len(b1.Events), b1.Cursor)
	}
	// Continued elsewhere; the cache of the first load has expired.
	ad.histMu.Lock()
	ad.histCache = nil
	ad.histMu.Unlock()
	load("u1", "u2", "u3")
	b2, err := ad.ReadHistory(ctx, host, ref, b1.HistoryID, b1.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !b2.Reset || !b2.UnstableAnchors {
		t.Fatalf("catch-up: reset=%v unstable=%v, want a full rewrite", b2.Reset, b2.UnstableAnchors)
	}
	var ids []string
	for _, ev := range b2.Events {
		if ts, ok := ev.(runtime.TurnStartedEvent); ok {
			ids = append(ids, ts.TurnID)
		}
	}
	if len(ids) != 3 || ids[0] != "h:#1" || ids[2] != "h:#3" {
		t.Fatalf("catch-up TurnIDs = %v, want the whole transcript [h:#1 h:#2 h:#3]", ids)
	}
}

// Grok late-binds the promptId on TurnEndedEvent also when the process exits mid-turn.
func TestV4GrokAnchorOnExitSettlement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-v4-exit")
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + gsid + `","entries":[],"runningPromptId":"p-exit","runningKind":"prompt","runningText":"go"}}`)
	evs := runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if ts := evs[len(evs)-1].(runtime.TurnStartedEvent); ts.NativeAnchor != "" {
		t.Fatalf("user turn started with anchor %q, want it late-bound", ts.NativeAnchor)
	}
	tr.PushExit(1, "killed")
	evs = runtimetest.CollectUntil(t, ctx, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if te := evs[len(evs)-1].(runtime.TurnEndedEvent); te.Status != runtime.TurnFailed || te.NativeAnchor != "p-exit" {
		t.Fatalf("exit settlement = %+v, want failed with anchor p-exit", te)
	}
	for range r.Events() {
	}
}

// Rewind and Fork resolve targets by native anchor only; no ACP flavor declares them.
func TestV4RewindForkUnsupported(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tr := handshakeEntries(grokInitResp, grokNewResp)
	r := rev2Open(t, NewGrokAdapter(), tr, "h-v4-rf")
	defer tr.Detach()
	if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: "t_x"}}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("Rewind = %v, want ErrUnsupported", err)
	}
	if _, err := r.Fork(ctx, runtime.TurnRef{TurnID: "t_x"}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Errorf("Fork(turn) = %v, want ErrUnsupported", err)
	}
}
