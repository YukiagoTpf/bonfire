package runtimeenv

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/claude"
)

func TestClaudeTerminalThenRuntimeHistory(t *testing.T) {
	const (
		id             = "00000000-0000-4000-8000-000000000001"
		terminalAnchor = "00000000-0000-4000-8000-000000000002"
		sdkAnchor      = "00000000-0000-4000-8000-000000000009"
		terminalPrompt = "Remember the word maple."
		sdkPrompt      = "What was the word?"
	)
	fixture, err := os.ReadFile("testdata/claude-terminal-then-runtime.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	sdkStart := bytes.Index(fixture, []byte(`{"type":"user","entrypoint":"sdk-cli"`))
	if sdkStart < 0 {
		t.Fatal("fixture has no SDK continuation")
	}
	home := t.TempDir()
	config := filepath.Join(home, "claude-config")
	project := filepath.Join(config, "projects", "-home-me-project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, id+".jsonl")
	if err := os.WriteFile(path, fixture[:sdkStart], 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := New(Config{HomeDir: home})
	if err != nil {
		t.Fatal(err)
	}
	s := &rtSession{
		key:      "imported-claude-session",
		id:       "claude:" + id,
		ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: id},
		adapter:  claude.New(),
		launcher: runtime.LauncherConfig{Env: map[string]string{"CLAUDE_CONFIG_DIR": config}},
	}
	s.historyID = s.key
	e.sessions[s.id] = s
	up := &settingsReplayUplink{}
	e.uplink = up
	ctx := t.Context()
	type item struct {
		kind       pb.ItemKind
		role       pb.Role
		text       string
		start, end bool
	}
	type turn struct{ anchor, prompt string }
	check := func(gotItems []*pb.Item, wantItems []item, wantTurns []turn) {
		t.Helper()
		var items []item
		for _, it := range gotItems {
			items = append(items, item{it.Kind, it.Role, it.Text, it.TurnStart, it.TurnEnd})
		}
		if !slices.Equal(items, wantItems) {
			t.Fatalf("imported items = %+v, want %+v", items, wantItems)
		}
		var turns []turn
		for _, rt := range loadSessionTurns(e.stateDir, s.key, nil) {
			turns = append(turns, turn{rt.Anchor, rt.Prompt})
		}
		if !slices.Equal(turns, wantTurns) {
			t.Fatalf("persisted turns = %+v, want %+v", turns, wantTurns)
		}
	}
	terminal := []item{
		{kind: pb.ItemKind_ITEM_KIND_TEXT, role: pb.Role_ROLE_USER, text: terminalPrompt, start: true},
		{kind: pb.ItemKind_ITEM_KIND_THINKING, role: pb.Role_ROLE_ASSISTANT, text: "I should remember that word."},
		{kind: pb.ItemKind_ITEM_KIND_TEXT, role: pb.Role_ROLE_ASSISTANT, text: "I will remember it."},
		{kind: pb.ItemKind_ITEM_KIND_MARKER, end: true},
	}
	e.importNativeHistory(ctx, s)
	if len(up.reports) != 1 {
		t.Fatalf("initial import sent %d reports, want 1", len(up.reports))
	}
	initial := up.reports[0]
	check(initial.Items, terminal, []turn{{terminalAnchor, terminalPrompt}})
	// The hub acknowledges the imported items before Claude binds its native
	// history ID. A subsequent settings report triggers a resync and the
	// acknowledged items must be rebuilt from Claude's transcript.
	ack := &pb.ItemsAck{EnvId: e.id, SessionId: s.id, History: initial.History, Cursor: initial.Cursor, NextSeq: 5}
	e.handleItemsAck(ctx, ack)
	if len(s.items) != 0 {
		t.Fatal("acknowledged import still in buffer")
	}
	e.handleSessionBound(ctx, s, nil, runtime.SessionBoundEvent{Ref: s.ref, HistoryID: id}, e.now())
	e.handleSessionMeta(ctx, s, runtime.SessionMetaEvent{Model: "test-model"}, e.now())
	if len(up.reports) != 2 || up.reports[1].History != id {
		t.Fatal("expected a settings report with the native history ID")
	}
	ack.Resync = true
	e.handleItemsAck(ctx, ack)
	if len(up.reports) != 3 {
		t.Fatalf("history resync sent %d reports, want 3 total", len(up.reports))
	}
	replay := up.reports[2]
	if !replay.Rewritten || replay.History != id || replay.PrevCursor != "" || replay.Cursor != initial.Cursor {
		t.Fatalf("unexpected history rewrite: %v", replay)
	}
	check(replay.Items, terminal, []turn{{terminalAnchor, terminalPrompt}})

	if err := os.WriteFile(path, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	all := append(terminal,
		item{kind: pb.ItemKind_ITEM_KIND_TEXT, role: pb.Role_ROLE_USER, text: sdkPrompt, start: true},
		item{kind: pb.ItemKind_ITEM_KIND_TEXT, role: pb.Role_ROLE_ASSISTANT, text: "maple"},
		item{kind: pb.ItemKind_ITEM_KIND_MARKER, end: true},
	)
	turns := []turn{{terminalAnchor, terminalPrompt}, {sdkAnchor, sdkPrompt}}
	e.catchUpNativeHistory(ctx, s)
	if len(up.reports) != 4 || up.reports[3].Rewritten || up.reports[3].PrevCursor != replay.Cursor {
		t.Fatal("SDK turn did not append after the rewritten history")
	}
	check(slices.Concat(replay.Items, up.reports[3].Items), all, turns)
	e.catchUpNativeHistory(ctx, s)
	if len(up.reports) != 4 {
		t.Fatal("catch-up replayed the SDK turn twice")
	}
}
