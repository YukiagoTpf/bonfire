package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Contract v4: random turn ids, late anchors, steer-only busy delivery, anchors
// for Rewind/Fork, Resolution.Cancel.

func rawEntries(t *testing.T, lines ...string) []sessionEntry {
	t.Helper()
	var out []sessionEntry
	for _, l := range lines {
		var e sessionEntry
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func customEntry(id, parent string) string {
	return fmt.Sprintf(`{"type":"custom_message","customType":"ping","content":"tick","display":true,"details":{"parentId":"x"},"id":%q,"parentId":%q,"timestamp":"2026-11-24T12:00:00.000Z"}`, id, parent)
}

// anchorFrom: the turn's first user entry; the next cursor stops before what Pi
// wrote after the turn (m message entries, their events still held), including a
// run an extension started with a custom message.
func TestAnchorFromWalk(t *testing.T) {
	entries := rawEntries(t,
		userEntry("u1", "c0", "one"), r5ToolUseEntry("a1", "u1"), toolResultEntry("r1", "a1"),
		userEntry("s1", "r1", "steer"), asstEntry("a2", "s1", "ok", "stop"),
		customEntry("x1", "a2"), asstEntry("a3", "x1", "pong", "stop"),
	)
	for _, tc := range []struct {
		name         string
		since        string
		full         bool
		k, m         int
		anchor, next string
	}{
		{"turn only", "c0", false, 2, 0, "u1", "a3"},
		{"extension run already written", "c0", false, 2, 2, "u1", "a2"},
		{"count does not fit: k+1 fallback", "c0", false, 1, 9, "u1", "r1"},
		{"extension turn itself", "a2", false, 0, 0, "x1", "a3"},
		{"no cursor: last k users", "", true, 2, 2, "u1", "a2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := entries
			if tc.since == "a2" {
				in = entries[5:]
			}
			anchor, next, ok := anchorFrom(in, "a3", tc.since, tc.full, tc.k, tc.m)
			if anchor != tc.anchor || next != tc.next || !ok {
				t.Errorf("anchorFrom = %q, %q, %v; want %q, %q", anchor, next, ok, tc.anchor, tc.next)
			}
		})
	}
	// The leaf moved to a branch that does not grow from the cursor.
	if anchor, next, ok := anchorFrom(entries[3:], "a3", "zz", false, 1, 0); anchor != "" || next != "a3" || !ok {
		t.Errorf("unrelated branch: %q %q %v, want no anchor and the leaf as cursor", anchor, next, ok)
	}
}

// v4Runner opens a runner whose fake Pi writes prompts to file and answers
// get_entries through answer (nil: from the file).
func v4Runner(t *testing.T, file string, onCmd func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	return v4RunnerOn(t, file, onCmd, nil)
}

// v4RunnerOn is v4Runner whose runner talks to wrap(tr) when wrap is set.
func v4RunnerOn(t *testing.T, file string, onCmd func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool,
	wrap func(*runtimetest.ReplayTransport) runtime.Transport) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	tr := script(handshakeWithFile(file))
	var spawned runtime.Transport = tr
	if wrap != nil {
		spawned = wrap(tr)
	}
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		if onCmd != nil && onCmd(cmd, tr) {
			return
		}
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdGetEntries:
			since, _ := cmd["since"].(string)
			tr.PushStdoutLine(entriesAnswer(file, id, since))
		case cmdPrompt:
			text, _ := cmd["message"].(string)
			appendSessionTurn(t, file, text)
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
			for _, f := range []string{frameAgentStart, frameTurnStart, userStart(text), userEnd(text), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled} {
				tr.PushStdoutLine(f)
			}
		}
	})
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: spawned, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(context.Background(), host, openReq(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(context.Background(), true) })
	return r, tr
}

// Each turn's anchor is its own prompt entry, and the lookups go after a cursor
// (the second one does not fetch the first turn again).
func TestLateAnchorPerTurn(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	for i, want := range []string{"u1", "u2"} {
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: fmt.Sprintf("p%d", i)}); err != nil {
			t.Fatal(err)
		}
		started := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
		ended := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }).(runtime.TurnEndedEvent)
		if started.NativeAnchor != "" || ended.TurnID != started.TurnID || ended.NativeAnchor != want {
			t.Fatalf("turn %d: started anchor %q, ended %+v; want late anchor %s", i, started.NativeAnchor, ended, want)
		}
	}
	var lookups []string
	for _, w := range tr.WriteLines() {
		if strings.Contains(w, `"get_entries"`) {
			lookups = append(lookups, w)
		}
	}
	if len(lookups) != 2 || strings.Contains(lookups[0], "since") || !strings.Contains(lookups[1], `"since":"a1"`) {
		t.Fatalf("lookups = %v, want the whole (empty) session, then after a1", lookups)
	}
}

// What Pi sends while the lookup is out (here a run an extension started right
// after the settle) is held back: the next turn starts after this one ended, and
// its anchor is its own first entry.
func TestLateAnchorHoldsTheNextTurn(t *testing.T) {
	file := newSessionFile(t)
	lookups := 0
	r, _ := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] != cmdGetEntries {
			return false
		}
		lookups++
		if lookups == 1 {
			// The extension's run began before Pi read the lookup.
			appendRaw(t, file, customEntry("x1", "a1"), asstEntry("a2", "x1", "pong", "stop"))
			for _, f := range customMessageFrames {
				tr.PushStdoutLine(f)
			}
		}
		id, _ := cmd["id"].(string)
		since, _ := cmd["since"].(string)
		tr.PushStdoutLine(entriesAnswer(file, id, since))
		return true
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	var order []string
	for len(order) < 4 {
		ev := waitFor(t, r.Events(), func(ev runtime.Event) bool {
			switch ev.(type) {
			case runtime.TurnStartedEvent, runtime.TurnEndedEvent:
				return true
			}
			return false
		})
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			order = append(order, "start:"+string(e.Trigger))
		case runtime.TurnEndedEvent:
			order = append(order, "end:"+e.NativeAnchor)
		}
	}
	want := []string{"start:user", "end:u1", "start:continuation", "end:x1"}
	if strings.Join(order, " ") != strings.Join(want, " ") {
		t.Fatalf("events = %v, want %v", order, want)
	}
}

// Pi no longer knows the cursor (the session was switched under the runner): the
// whole session is read instead, and the turn's prompt is still found. A Pi
// without get_entries ends turns without anchors and is not asked again.
func TestLateAnchorRefetchAndOldPi(t *testing.T) {
	t.Run("entry not found", func(t *testing.T) {
		file := writeSessionWithUsers(t, "a")
		calls := 0
		r, _ := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
			if cmd["type"] != cmdGetEntries {
				return false
			}
			calls++
			id, _ := cmd["id"].(string)
			since, _ := cmd["since"].(string)
			if since != "" {
				since = "gone"
			}
			tr.PushStdoutLine(entriesAnswer(file, id, since))
			return true
		})
		runTurns(t, r, "b")
		if calls != 2 {
			t.Fatalf("lookups = %d, want the cursor try and the whole-session try", calls)
		}
		var st adapterState
		_ = json.Unmarshal(r.State().AdapterState, &st)
		if !st.CursorOK || st.Cursor != "a2" {
			t.Fatalf("cursor = %q (%v), want a2", st.Cursor, st.CursorOK)
		}
	})
	t.Run("unknown command", func(t *testing.T) {
		file := newSessionFile(t)
		calls := 0
		r, _ := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
			if cmd["type"] != cmdGetEntries {
				return false
			}
			calls++
			id, _ := cmd["id"].(string)
			tr.PushStdoutLine(failResp(cmdGetEntries, id, "Unknown command: get_entries"))
			return true
		})
		for _, p := range []string{"a", "b"} {
			if _, err := r.Send(context.Background(), runtime.TurnInput{Text: p}); err != nil {
				t.Fatal(err)
			}
			ended := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }).(runtime.TurnEndedEvent)
			if ended.NativeAnchor != "" {
				t.Fatalf("anchor %q from a Pi without get_entries", ended.NativeAnchor)
			}
		}
		if calls != 1 {
			t.Fatalf("lookups = %d, want 1 (no more after Unknown command)", calls)
		}
	})
}

// A daemon restart while the lookup is out: the checkpoint keeps the turn
// unsettled with the lines held back, and the attached runner asks again.
func TestLateAnchorAcrossAttach(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	var hold bool
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdGetEntries && !hold {
			hold = true
			tr.PushStdoutLine(frameTurnStart) // held back behind the lookup
			return true                       // never answered by this process
		}
		return false
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	var cp runtime.CheckpointEvent
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		if st.Settling != nil && len(st.Held) == 1 {
			cp = c
			return true
		}
		return false
	})
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	host := runtimetest.NewFakeHost(t)
	r2, err := New().Attach(ctx, host, tr.ResumeFrom(cp.State.LastSeq), cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	ended := waitFor(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }).(runtime.TurnEndedEvent)
	if ended.NativeAnchor != "u1" || ended.TurnID != cp.State.ActiveTurnID && cp.State.ActiveTurnID != "" {
		t.Fatalf("turn after attach ended %+v, want anchor u1", ended)
	}
}

// Busy rule: a steer Pi can no longer inject (the run reported its last
// agent_end, or Pi compacts) is refused with ErrTurnBusy before anything is
// written; it never becomes a later turn behind the caller's back.
func TestSteerPiCannotInjectIsBusy(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		frames []string
		when   runtime.TurnWhen
	}{
		{"after the last agent_end", []string{assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd}, runtime.WhenSteer},
		{"while compacting", []string{simCompactStart}, runtime.WhenSteer},
		{"idle send while compacting", []string{assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled, simCompactStart}, runtime.WhenNowIfIdle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := newSessionFile(t)
			r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
				if cmd["type"] != cmdPrompt {
					return false
				}
				id, _ := cmd["id"].(string)
				appendSessionTurn(t, file, "go")
				for _, f := range append([]string{resp(cmdPrompt, id, `{"disposition":"started"}`), frameAgentStart, frameTurnStart, userStart("go"), userEnd("go"), assistantStart()}, tc.frames...) {
					tr.PushStdoutLine(f)
				}
				return true
			})
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
				t.Fatal(err)
			}
			last := tc.frames[len(tc.frames)-1]
			waitForState(t, r, func(st adapterState) bool {
				if last == simCompactStart {
					return st.Compacting
				}
				return st.RunEnded
			})
			tr.ResetWrites()
			_, err := r.Send(ctx, runtime.TurnInput{Text: "more", When: tc.when})
			if !errors.Is(err, runtime.ErrTurnBusy) {
				t.Fatalf("Send = %v, want ErrTurnBusy", err)
			}
			if w := tr.WriteLines(); len(w) != 0 {
				t.Fatalf("refused send wrote %v", w)
			}
		})
	}
}

func waitForState(t *testing.T, r runtime.Runner, pred func(adapterState) bool) {
	t.Helper()
	waitForCheckpoint(t, r, pred)
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	if !pred(st) {
		t.Fatalf("state never reached: %s", r.State().AdapterState)
	}
}

// Resolution.Cancel closes any of the four extension dialogs with Pi's own
// cancel, and so do DialogDecision.Cancelled and the card's cancel option; the
// card then closes as IxCancelled. Cancel together with a decision is refused
// before anything is written, and the card stays open. An empty answer stays an
// answer (and a confirm without consent stays an error).
func TestDialogCancel(t *testing.T) {
	ctx := context.Background()
	confirmed := true
	for _, kind := range []string{"select", "confirm", "input", "editor"} {
		for _, how := range []struct {
			name string
			res  runtime.Resolution
		}{
			{"cancel", runtime.Resolution{Kind: runtime.InteractionDialog, Cancel: true}},
			{"decision_cancelled", runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{Cancelled: true}}},
			{"cancel_option", runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{OptionKey: "cancel"}}},
		} {
			t.Run(kind+"/"+how.name, func(t *testing.T) {
				frame := fmt.Sprintf(`{"type":"extension_ui_request","id":"uuid-%s","method":%q,"title":"T","options":["a","b"]}`, kind, kind)
				tr := script(handshakeStep(frame))
				r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close(ctx, true)
				opened := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
				if kind == "confirm" {
					if err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{}}); !errors.Is(err, runtime.ErrInvalidOption) {
						t.Fatalf("empty confirm answer = %v, want ErrInvalidOption", err)
					}
				}
				tr.ResetWrites()
				// Cancel with a decision (even a cancelling one) is ambiguous: refused,
				// nothing written, the card stays open.
				for _, bad := range []*runtime.DialogDecision{{}, {Cancelled: true}, {OptionKey: "a", Confirmed: &confirmed}} {
					err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionDialog, Cancel: true, Dialog: bad})
					if !errors.Is(err, runtime.ErrInvalidOption) {
						t.Fatalf("Respond(Cancel+Dialog %+v) = %v, want ErrInvalidOption", *bad, err)
					}
				}
				if w := tr.WriteLines(); len(w) != 0 {
					t.Fatalf("refused cancel wrote %v", w)
				}
				if err := r.Respond(ctx, opened.ID, how.res); err != nil {
					t.Fatal(err)
				}
				w := tr.WriteLines()
				if len(w) != 1 || w[0] != `{"cancelled":true,"id":"uuid-`+kind+`","type":"extension_ui_response"}` {
					t.Fatalf("cancel wrote %v", w)
				}
				closed := waitFor(t, r.Events(), func(ev runtime.Event) bool {
					cl, ok := ev.(runtime.InteractionClosedEvent)
					return ok && cl.ID == opened.ID
				}).(runtime.InteractionClosedEvent)
				if closed.Reason != runtime.IxCancelled {
					t.Fatalf("cancelled card closed with %q, want %q", closed.Reason, runtime.IxCancelled)
				}
			})
		}
	}
	t.Run("select option named cancel is an answer", func(t *testing.T) {
		frame := `{"type":"extension_ui_request","id":"uuid-sel","method":"select","title":"T","options":["keep","cancel"]}`
		tr := script(handshakeStep(frame))
		r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close(ctx, true)
		opened := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
		tr.ResetWrites()
		if err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{OptionKey: "cancel"}}); err != nil {
			t.Fatal(err)
		}
		if w := tr.WriteLines(); len(w) != 1 || !strings.Contains(w[0], `"value":"cancel"`) || strings.Contains(w[0], "cancelled") {
			t.Fatalf("select of the option \"cancel\" wrote %v", w)
		}
		closed := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionClosedEvent); return ok }).(runtime.InteractionClosedEvent)
		if closed.Reason != runtime.IxResolved {
			t.Fatalf("answered card closed with %q", closed.Reason)
		}
	})
	t.Run("empty input answer is an answer", func(t *testing.T) {
		frame := `{"type":"extension_ui_request","id":"uuid-in","method":"input","title":"T"}`
		tr := script(handshakeStep(frame))
		r, err := New().Open(ctx, p3Host(t, tr), openReq(t))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close(ctx, true)
		opened := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
		tr.ResetWrites()
		if err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{}}); err != nil {
			t.Fatal(err)
		}
		if w := tr.WriteLines(); len(w) != 1 || !strings.Contains(w[0], `"value":""`) || strings.Contains(w[0], "cancelled") {
			t.Fatalf("empty answer wrote %v", w)
		}
	})
}

// ReadHistory names turns after their first entry ("h:<id>", anchor = the id),
// cuts them where Fork does, and keeps a steer injected after a tool result in
// its turn as an interjection.
func TestHistoryTurnIDsFromAnchors(t *testing.T) {
	file := writeSessionWithUsers(t)
	appendRaw(t, file,
		userEntry("u1", "", "one"), r5ToolUseEntry("a1", "u1"), toolResultEntry("r1", "a1"),
		userEntry("s1", "r1", "steer"), asstEntry("a2", "s1", "ok", "stop"),
		userEntry("u2", "a2", "two"), asstEntry("a3", "u2", "ok", "stop"))
	batch, err := New().ReadHistory(context.Background(), runtimetest.NewFakeHost(t), runtime.SessionRef{Agent: runtime.KindPi, NativeID: sessionID}, file, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range batch.Events {
		switch e := ev.(type) {
		case runtime.TurnStartedEvent:
			got = append(got, "start "+e.TurnID+" "+e.NativeAnchor)
		case runtime.TurnEndedEvent:
			got = append(got, "end "+e.TurnID+" "+e.NativeAnchor)
		case runtime.MessageEvent:
			if e.Role == runtime.RoleUser {
				got = append(got, fmt.Sprintf("user %s %s interjection=%v", e.TurnID, e.Text, e.Interjection))
			}
		}
	}
	want := []string{
		"start h:u1 u1", "user h:u1 one interjection=false", "user h:u1 steer interjection=true", "end h:u1 u1",
		"start h:u2 u2", "user h:u2 two interjection=false", "end h:u2 u2",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("history turns:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A follow-up only an extension can have queued: the turn Pi opens for it is the
// agent's own, and no QueueEvent reports it (those are about steers).
func TestExtensionFollowUpOpensAgentTurn(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	for _, f := range []string{
		frameAgentStart, frameTurnStart, userStart("hi"), userEnd("hi"), assistantStart(),
		`{"type":"queue_update","steering":[],"followUp":["later"]}`,
		assistantEnd("ok", "stop"), turnEnd("stop"),
		`{"type":"queue_update","steering":[],"followUp":[]}`,
		frameTurnStart, userStart("later"), userEnd("later"), assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
	} {
		tr.PushStdoutLine(f)
	}
	var starts []runtime.TurnStartedEvent
	for len(starts) < 2 {
		ev := waitFor(t, r.Events(), func(ev runtime.Event) bool {
			switch ev.(type) {
			case runtime.TurnStartedEvent, runtime.QueueEvent:
				return true
			}
			return false
		})
		if q, ok := ev.(runtime.QueueEvent); ok {
			t.Fatalf("QueueEvent for an extension's follow-up: %+v", q)
		}
		starts = append(starts, ev.(runtime.TurnStartedEvent))
	}
	if !starts[1].AgentInitiated || starts[1].Trigger != runtime.TriggerContinuation || starts[1].Prompt != "later" {
		t.Fatalf("follow-up turn = %+v, want the agent's own", starts[1])
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
}

// Send accepts only now_if_idle and steer; after_turn belongs to RuntimeEnv.
func TestAfterTurnSendIsUnsupported(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, nil)
	tr.ResetWrites()
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "x", When: runtime.TurnWhen("after_turn")}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Fatalf("Send(after_turn) = %v, want ErrUnsupported", err)
	}
	if w := tr.WriteLines(); len(w) != 0 {
		t.Fatalf("wrote %v", w)
	}
}

// While a settled turn waits for its anchor it still counts as busy: a new
// prompt is refused without writing, and the session is not releasable.
func TestSettlingTurnIsBusy(t *testing.T) {
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) bool {
		return cmd["type"] == cmdGetEntries // never answered
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitForState(t, r, func(st adapterState) bool { return st.Settling != nil })
	// The anchor lookup is written after Settling is set: let it land first.
	deadline := time.Now().Add(5 * time.Second)
	for !slices.ContainsFunc(tr.WriteLines(), func(l string) bool { return strings.Contains(l, `"type":"`+cmdGetEntries+`"`) }) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s lookup written: %v", cmdGetEntries, tr.WriteLines())
		}
		time.Sleep(5 * time.Millisecond)
	}
	tr.ResetWrites()
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "next"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("Send while settling = %v, want ErrTurnBusy", err)
	}
	if w := tr.WriteLines(); len(w) != 0 {
		t.Fatalf("refused send wrote %v", w)
	}
	if ok, _ := r.CanIdleRelease(); ok {
		t.Fatal("releasable while a turn waits for its anchor")
	}
}

// A lookup whose write fails (a holder detaching under a daemon restart) does not
// end the turn without its anchor: the turn stays unsettled in the checkpoint, and
// the attached runner binds the anchor.
func TestFailedLookupWriteWaitsForAttach(t *testing.T) {
	ctx := context.Background()
	file := newSessionFile(t)
	r, tr := v4Runner(t, file, func(cmd map[string]any, rt *runtimetest.ReplayTransport) bool {
		if cmd["type"] == cmdPrompt {
			rt.FailNextWrite(errors.New("holder detached"))
		}
		return false
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	var cp runtime.CheckpointEvent
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		if !ok {
			return false
		}
		var st adapterState
		_ = json.Unmarshal(c.State.AdapterState, &st)
		if st.Settling != nil {
			cp = c
			return true
		}
		return false
	})
	for _, ev := range drainEvents(r.Events(), 300*time.Millisecond) {
		if e, ok := ev.(runtime.TurnEndedEvent); ok {
			t.Fatalf("turn ended (anchor %q) right after the lookup write failed", e.NativeAnchor)
		}
	}
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr.ResumeFrom(cp.State.LastSeq), cp.State)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close(ctx, true)
	ended := waitFor(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }).(runtime.TurnEndedEvent)
	if ended.NativeAnchor != "u1" {
		t.Fatalf("anchor after attach = %q, want u1", ended.NativeAnchor)
	}
}
