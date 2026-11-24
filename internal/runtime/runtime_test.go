package runtime

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Compile-time check that every concrete event type satisfies Event.
var _ = []Event{
	SessionBoundEvent{},
	SessionMetaEvent{},
	CommandsUpdatedEvent{},
	SessionClosedEvent{},
	TurnStartedEvent{},
	TurnEndedEvent{},
	TextDeltaEvent{},
	ThinkingDeltaEvent{},
	ToolOutputDeltaEvent{},
	PromptSuggestionEvent{},
	MessageEvent{},
	ThinkingEvent{},
	ImageEvent{},
	ToolStartedEvent{},
	ToolUpdatedEvent{},
	ToolCompletedEvent{},
	TodoUpdatedEvent{},
	NoticeEvent{},
	HistoryRewrittenEvent{},
	QueueEvent{},
	InteractionOpenedEvent{},
	InteractionClosedEvent{},
	BackgroundTaskEvent{},
	RawEvent{},
}

func TestSessionRefID(t *testing.T) {
	if got := (SessionRef{Agent: KindClaude, NativeID: "abc"}).SessionID(); got != "claude:abc" {
		t.Fatalf("got %q, want claude:abc", got)
	}
	if got := (SessionRef{Agent: KindClaude}).SessionID(); got != "" {
		t.Fatalf("empty native id gave %q", got)
	}
}

func TestInteractionIDDeterministicAndHolderScoped(t *testing.T) {
	a := InteractionID("codex:t1", "holder-1", "item-0")
	b := InteractionID("codex:t1", "holder-1", "item-0")
	c := InteractionID("codex:t1", "holder-2", "item-0")
	if a != b {
		t.Fatalf("same inputs produced different ids: %q vs %q", a, b)
	}
	if a == c {
		t.Fatalf("different holders collided on %q", a)
	}
	if !strings.HasPrefix(a, "ix_") {
		t.Fatalf("unexpected prefix: %q", a)
	}
}

func TestCapsSupportsWhen(t *testing.T) {
	var zero Caps
	if !zero.SupportsWhen("") || !zero.SupportsWhen(WhenNowIfIdle) {
		t.Fatal("empty and now_if_idle must always be supported")
	}
	if zero.SupportsWhen(WhenSteer) || zero.SupportsWhen(WhenAfterTurn) {
		t.Fatal("zero caps must not support steer or after_turn")
	}
	c := Caps{Steer: true, QueueAfterTurn: true}
	if !c.SupportsWhen(WhenSteer) || !c.SupportsWhen(WhenAfterTurn) {
		t.Fatal("declared caps must support steer and after_turn")
	}
	if c.SupportsWhen(TurnWhen("bogus")) {
		t.Fatal("unknown TurnWhen must be rejected")
	}
}

func TestSanitizeEnv(t *testing.T) {
	base := map[string]string{
		"PATH":                   "/usr/bin",
		"ANTHROPIC_BASE_URL":     "https://api.example.com",
		"OPENAI_API_KEY":         "test-key",
		"HTTP_PROXY":             "http://127.0.0.1:8080",
		"HERDR_PANE_ID":          "w1:p1",
		"HERDR_SOCKET":           "/tmp/herdr.sock",
		"CLAUDECODE":             "1",
		"CLAUDE_CODE_ENTRYPOINT": "cli",
		"CLAUDE_PID":             "1234",
		"CLAUDE_EFFORT":          "high",
		"PI_SESSION_ID":          "old",
	}
	overlay := map[string]string{
		"BONFIRE_SESSION_ID": "claude:s1",
		"BONFIRE_ENV_ID":     "runtime",
	}
	got := SanitizeEnv(base, overlay)
	for _, forbidden := range []string{
		"HERDR_PANE_ID", "HERDR_SOCKET", "CLAUDECODE",
		"CLAUDE_CODE_ENTRYPOINT", "CLAUDE_PID", "CLAUDE_EFFORT", "PI_SESSION_ID",
	} {
		if _, ok := got[forbidden]; ok {
			t.Errorf("forbidden env %q was not stripped", forbidden)
		}
	}
	for _, kept := range []string{"PATH", "ANTHROPIC_BASE_URL", "OPENAI_API_KEY", "HTTP_PROXY", "BONFIRE_SESSION_ID", "BONFIRE_ENV_ID"} {
		if got[kept] == "" {
			t.Errorf("expected env %q to be preserved", kept)
		}
	}
}

func TestNewRawEventDefaultsVisibleAndTruncates(t *testing.T) {
	small := NewRawEvent(EventMeta{Seq: 1}, "acp:custom", "hello", []byte(`{"ok":true}`))
	if !small.Visible || small.FullSize != 0 || string(small.Payload) != `{"ok":true}` {
		t.Fatalf("unexpected small RawEvent: %+v", small)
	}

	bigBytes := bytes.Repeat([]byte("a"), MaxRawPayloadBytes+500)
	big := NewRawEvent(EventMeta{Seq: 2}, "acp:huge", "huge", bigBytes)
	if !big.Visible {
		t.Fatal("RawEvent must default to Visible=true")
	}
	if big.FullSize != uint64(len(bigBytes)) {
		t.Fatalf("FullSize=%d, want %d", big.FullSize, len(bigBytes))
	}
	if !json.Valid(big.Payload) {
		t.Fatal("truncated RawEvent.Payload must still be valid JSON")
	}
}

// TestRuntimeStdlibOnly guards the boundary that internal/runtime has zero
// third-party or internal repository dependencies.
func TestRuntimeStdlibOnly(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(".", e.Name()), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", e.Name(), err)
		}
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(p, ".") {
				t.Errorf("%s imports non-stdlib package %q", e.Name(), p)
			}
		}
	}
}
