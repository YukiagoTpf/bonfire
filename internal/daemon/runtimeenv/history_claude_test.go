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
	type item struct {
		kind       pb.ItemKind
		role       pb.Role
		text       string
		start, end bool
	}
	type turn struct{ anchor, prompt string }
	check := func(wantItems []item, wantTurns []turn) {
		t.Helper()
		var items []item
		for _, bi := range s.items {
			it, err := decodeBufferedItem(bi)
			if err != nil {
				t.Fatal(err)
			}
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
	e.importNativeHistory(t.Context(), s)
	check(terminal, []turn{{terminalAnchor, terminalPrompt}})

	if err := os.WriteFile(path, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	all := append(terminal,
		item{kind: pb.ItemKind_ITEM_KIND_TEXT, role: pb.Role_ROLE_USER, text: sdkPrompt, start: true},
		item{kind: pb.ItemKind_ITEM_KIND_TEXT, role: pb.Role_ROLE_ASSISTANT, text: "maple"},
		item{kind: pb.ItemKind_ITEM_KIND_MARKER, end: true},
	)
	turns := []turn{{terminalAnchor, terminalPrompt}, {sdkAnchor, sdkPrompt}}
	e.catchUpNativeHistory(t.Context(), s)
	check(all, turns)
	e.catchUpNativeHistory(t.Context(), s)
	check(all, turns)
}
