package runtimeenv_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Found running the real agents: a report that went out before the agent
// named its session left the hub's stream under the provisional history.
// The hub then answered every later report with a resync naming that
// history, which the daemon dropped as stale, so the session never showed
// an item. A resync from a foreign history now replaces the hub's stream.
func TestE2EResyncFromForeignHistoryRewrites(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: tmp + "/runtime",
		Holders:  holders,
		Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindCodex)},
		Files:    daemon.NewFiles(tmp),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "codex"}}})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "hi"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "ok"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	evs := up.waitFor(t, "items reported", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid && ir.Cursor == "3" {
				return true
			}
		}
		return false
	})
	var hist string
	for _, ev := range evs {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
			hist = ir.History
		}
	}
	if hist == "" || hist == "provisional-ns" {
		t.Fatalf("history = %q", hist)
	}
	before := len(up.snapshot())

	// A plain ack from another history is stale: nothing is sent.
	env.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: &pb.ItemsAck{
		EnvId: "runtime", SessionId: sid, History: "provisional-ns", Cursor: "",
	}}})
	time.Sleep(50 * time.Millisecond)
	for _, ev := range up.snapshot()[before:] {
		if ev.GetItemsReport() != nil {
			t.Fatalf("stale ack answered with %v", ev)
		}
	}

	// A resync from it: the whole stream again, as a rewrite under the
	// session's history.
	env.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: &pb.ItemsAck{
		EnvId: "runtime", SessionId: sid, History: "provisional-ns", Cursor: "", Resync: true, NextSeq: 1,
	}}})
	evs = up.waitFor(t, "rewrite", func(evs []*pb.Envelope) bool {
		for _, ev := range evs[before:] {
			if ir := ev.GetItemsReport(); ir != nil && ir.Rewritten {
				return true
			}
		}
		return false
	})
	for _, ev := range evs[before:] {
		ir := ev.GetItemsReport()
		if ir == nil || !ir.Rewritten {
			continue
		}
		if ir.History != hist || ir.PrevCursor != "" || ir.Cursor != "3" || len(ir.Items) != 3 || ir.Items[1].Text != "ok" {
			t.Fatalf("rewrite = %v", ir)
		}
	}
}

// Found running the real Codex: the agent echoes the prompt as the turn's
// first user message, and every prompt showed twice, once as the turn's
// start and once as that echo. The echo is dropped; interjections and user
// messages that are not the prompt stay.
func TestE2EPromptEchoShownOnce(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: tmp + "/runtime",
		Holders:  holders,
		Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindCodex)},
		Files:    daemon.NewFiles(tmp),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "codex"}}})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()
	// By ClientMsgID, even when the agent expanded the words (Pi templates).
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "/fix it", ClientMsgID: "c1"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "user", Text: "expanded fix it", ClientMsgID: "c1"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "user", Text: "steer", ClientMsgID: "c2", Interjection: true})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "done"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	// By words, without ids; a second user message is not the echo.
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t2", Prompt: "hi"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t2", Role: "user", Text: "hi"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t2", Role: "user", Text: "hi"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t2", Status: "completed"})
	evs := up.waitFor(t, "both turns", func(evs []*pb.Envelope) bool {
		n := 0
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.TurnEnd {
					n++
				}
			}
		}
		return n == 2
	})
	var got []string
	for _, ev := range evs {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
			for _, it := range ir.Items {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT {
					got = append(got, it.Role.String()+":"+it.Text)
				}
			}
		}
	}
	want := []string{"ROLE_USER:/fix it", "ROLE_USER:steer", "ROLE_ASSISTANT:done", "ROLE_USER:hi", "ROLE_USER:hi"}
	if len(got) != len(want) {
		t.Fatalf("texts = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("texts = %q, want %q", got, want)
		}
	}
}

// Attachment placeholders, Pi template expansion, and an ACP user message
// that arrives before TurnStarted are still the prompt, shown once. A
// different user message is kept.
func TestE2EPromptEchoFallbacks(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: tmp + "/runtime",
		Holders:  holders,
		Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindCodex)},
		Files:    daemon.NewFiles(tmp),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "codex"}}})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "look at this"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "user", Text: "[Image #1] look at this"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t2", Prompt: "/review the patch"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t2", Role: "user", Text: "Review the diff carefully. the patch"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t2", Role: "user", Text: "and also this"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t2", Status: "completed"})
	pushWire(h.tr, wireMsg{Type: "message", Role: "user", Text: "early hi"})
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t3", Prompt: "early hi"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t3", Status: "completed"})
	evs := up.waitFor(t, "three turns", func(evs []*pb.Envelope) bool {
		n := 0
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.TurnEnd {
					n++
				}
			}
		}
		return n == 3
	})
	var got []string
	for _, ev := range evs {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
			for _, it := range ir.Items {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT {
					got = append(got, it.Role.String()+":"+it.Text)
				}
			}
		}
	}
	want := []string{"ROLE_USER:look at this", "ROLE_USER:/review the patch", "ROLE_USER:and also this", "ROLE_USER:early hi"}
	if len(got) != len(want) {
		t.Fatalf("texts = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("texts = %q, want %q", got, want)
		}
	}
}

// Review of the foreign-history resync: the hub acked the first report
// while the session still had its provisional id, so the daemon pruned
// those items; then the agent named its session, the history changed with
// no rewrite, and the hub resynced naming the old history. The rewrite
// must still carry the first turn: items stay buffered until the session
// is named.
func TestE2EResyncFromForeignHistoryAfterAckKeepsFirstTurn(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindCodex)
	ad.overrideOpenRef = &runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "pending-1"}
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: tmp + "/runtime",
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
		Files:    daemon.NewFiles(tmp),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "codex"}}})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "hi"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "ok"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	evs := up.waitFor(t, "first turn reported", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid && ir.Cursor == "3" {
				return true
			}
		}
		return false
	})
	var oldHist string
	for _, ev := range evs {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
			oldHist = ir.History
		}
	}
	if oldHist == "" {
		t.Fatal("first report has no history")
	}
	// The hub takes the first turn under the provisional history.
	env.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: &pb.ItemsAck{
		EnvId: "runtime", SessionId: sid, History: oldHist, Cursor: "3", NextSeq: 4,
	}}})
	time.Sleep(50 * time.Millisecond)

	// The agent names its session: a new history, no rewrite.
	ad.mu.Lock()
	r := ad.activeRunner
	ad.mu.Unlock()
	r.emit(runtime.SessionBoundEvent{
		EventMeta:   r.nextMeta(""),
		Ref:         runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "named-1"},
		RenamedFrom: sid,
		HistoryID:   "hist-named",
	})
	const named = "codex:named-1"
	up.waitFor(t, "session named", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == named {
					return true
				}
			}
		}
		return false
	})
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t2", Prompt: "again"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t2", Role: "assistant", Text: "ok2"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t2", Status: "completed"})
	up.waitFor(t, "second turn reported", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == named && ir.Cursor == "6" {
				return true
			}
		}
		return false
	})
	before := len(up.snapshot())

	// That report does not follow the hub's stream: a resync naming the
	// provisional history.
	env.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_ItemsAck{ItemsAck: &pb.ItemsAck{
		EnvId: "runtime", SessionId: named, History: oldHist, Cursor: "3", Resync: true, NextSeq: 4,
	}}})
	evs = up.waitFor(t, "rewrite", func(evs []*pb.Envelope) bool {
		for _, ev := range evs[before:] {
			if ir := ev.GetItemsReport(); ir != nil && ir.Rewritten {
				return true
			}
		}
		return false
	})
	for _, ev := range evs[before:] {
		ir := ev.GetItemsReport()
		if ir == nil || !ir.Rewritten {
			continue
		}
		if ir.History != "hist-named" || ir.PrevCursor != "" || ir.Cursor != "6" || len(ir.Items) != 6 {
			t.Fatalf("rewrite = %v", ir)
		}
		if !ir.Items[0].TurnStart || ir.Items[0].Text != "hi" || ir.Items[1].Text != "ok" || !ir.Items[2].TurnEnd {
			t.Fatalf("rewrite lost the first turn: %v", ir.Items)
		}
	}
}

// Review of the prompt echo: a Claude subagent's user message with the
// turn's prompt as its words was taken for the echo and dropped. A message
// from a subagent (a parent tool use) is never the echo.
func TestE2EPromptEchoKeepsSubagentMessage(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: tmp + "/runtime",
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
		Files:    daemon.NewFiles(tmp),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()
	ad.mu.Lock()
	r := ad.activeRunner
	ad.mu.Unlock()
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "check it"})
	up.waitFor(t, "turn started", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.TurnStart {
					return true
				}
			}
		}
		return false
	})
	sub := r.nextMeta("t1")
	sub.ParentToolUseID = "task-1"
	r.emit(runtime.MessageEvent{EventMeta: sub, Role: runtime.RoleUser, Text: "check it"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "done"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	evs := up.waitFor(t, "turn ended", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.TurnEnd {
					return true
				}
			}
		}
		return false
	})
	var got []string
	for _, ev := range evs {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
			for _, it := range ir.Items {
				if it.Kind == pb.ItemKind_ITEM_KIND_TEXT {
					got = append(got, it.Role.String()+":"+it.ParentToolUseId+":"+it.Text)
				}
			}
		}
	}
	want := []string{"ROLE_USER::check it", "ROLE_USER:task-1:check it", "ROLE_ASSISTANT::done"}
	if !slices.Equal(got, want) {
		t.Fatalf("texts = %q, want %q", got, want)
	}
}
