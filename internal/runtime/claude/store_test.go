package claude

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestNativeHistoryTurnBoundaries(t *testing.T) {
	host := runtimetest.NewFakeHost(t)
	cfg := t.TempDir()
	env := host.AmbientEnvCopy()
	env["CLAUDE_CONFIG_DIR"] = cfg
	host.SetAmbientEnv(env)

	ref := runtime.SessionRef{Agent: runtime.KindClaude, NativeID: uuidN(80)}
	dir := filepath.Join(cfg, "projects", "project")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ref.NativeID+".jsonl")
	fixture, err := os.ReadFile("testdata/history-turns.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(string(fixture))
	ad := newTestAdapter()
	read := func(history, cursor string) *runtime.HistoryBatch {
		t.Helper()
		batch, err := ad.ReadHistory(t.Context(), host, ref, history, cursor)
		if err != nil {
			t.Fatal(err)
		}
		return batch
	}

	full := read("", "")
	starts := find[runtime.TurnStartedEvent](full.Events)
	ends := find[runtime.TurnEndedEvent](full.Events)
	if len(starts) != 4 || len(ends) != 4 {
		t.Fatalf("history has %d starts and %d ends, want 4 of each", len(starts), len(ends))
	}
	for i, id := range []string{"p1", "wake", "p2", "sdk"} {
		if starts[i].TurnID != id || starts[i].NativeAnchor != id || ends[i].TurnID != id || ends[i].Status != runtime.TurnCompleted {
			t.Fatalf("turn %d started as %+v and ended as %+v", i, starts[i], ends[i])
		}
	}
	if starts[1].Trigger != runtime.TriggerBackgroundWake || starts[1].TriggerTaskID != "task-a" ||
		!starts[1].AgentInitiated || starts[1].Prompt != "Task finished" {
		t.Fatalf("background wake = %+v", starts[1])
	}
	var interjections []string
	for _, msg := range find[runtime.MessageEvent](full.Events) {
		if msg.Role == runtime.RoleUser {
			if !msg.Interjection || msg.TurnID != "p1" {
				t.Fatalf("unexpected user message %+v", msg)
			}
			interjections = append(interjections, msg.Text)
		}
	}
	if !slices.Equal(interjections, []string{"Include the docs", "Mention the output path"}) {
		t.Fatalf("interjections = %q", interjections)
	}
	if !slices.ContainsFunc(find[runtime.ToolCompletedEvent](full.Events), func(tool runtime.ToolCompletedEvent) bool {
		return tool.TurnID == "p1" && tool.ToolUseID == "call-b" && tool.IsError
	}) {
		t.Fatal("the stop hook did not settle the unfinished tool")
	}

	sessions, err := ad.ListSessions(t.Context(), host, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 || sessions[0].Ref != ref || sessions[0].Title != "Run the build" {
		t.Fatalf("session discovery = %+v, %v", sessions, err)
	}
	if _, err := resolveTurn(path, runtime.TurnRef{Anchor: "steer"}); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("interjection resolved as a rewind anchor: %v", err)
	}
	if end, err := turnEnd(path, runtime.TurnRef{Anchor: "p1"}); err != nil || end != "a1" {
		t.Fatalf("fork end = %q, %v", end, err)
	}
	if cut, empty, err := cutPoint(path, runtime.TurnRef{Anchor: "p2"}); err != nil || cut != "a2" || empty {
		t.Fatalf("rewind cut = %q, empty=%t, %v", cut, empty, err)
	}
	if end, err := turnEnd(path, runtime.TurnRef{Anchor: "sdk"}); err != nil || end != "a4" {
		t.Fatalf("fork end before a parentless finish record = %q, %v", end, err)
	}

	lines := strings.SplitAfter(string(fixture), "\n")
	for split := 1; split < len(lines)-1; split++ {
		write(strings.Join(lines[:split], ""))
		first := read("", "")
		rebuild := slices.Contains([]int{10, 13, 16}, split)
		if rebuild {
			// A partial end record has not confirmed or invalidated EOF inference.
			write(strings.Join(lines[:split], "") + `{"type":"system"`)
			partial := read(first.HistoryID, first.Cursor)
			if partial.Reset || partial.Cursor != first.Cursor || len(partial.Events) != 0 {
				t.Fatalf("after line %d: partial record advanced the cursor", split)
			}
		}
		write(string(fixture))
		next := read(first.HistoryID, first.Cursor)
		events := next.Events
		if !next.Reset {
			events = append(first.Events, events...)
		}
		if next.Reset != rebuild || next.Cursor != full.Cursor || !reflect.DeepEqual(events, full.Events) {
			t.Fatalf("after line %d: resumed history differs from full history (cursors %q and %q)", split, next.Cursor, full.Cursor)
		}
	}
	if again := read(full.HistoryID, full.Cursor); again.Reset || again.Cursor != full.Cursor || len(again.Events) != 0 {
		t.Fatalf("rereading final cursor = %+v", again)
	}
	if upgraded := read(full.HistoryID, "1:open"); !upgraded.Reset || !reflect.DeepEqual(upgraded.Events, full.Events) {
		t.Fatal("older cursor did not rebuild history with corrected boundaries")
	}
}
