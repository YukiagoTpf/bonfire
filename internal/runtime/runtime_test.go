package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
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

func TestResolutionCancelIsExplicit(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  Resolution
		want error
	}{
		{"empty answers are not a cancel", Resolution{Kind: InteractionQuestion, Answers: []QuestionAnswer{}}, nil},
		{"question dismissed", Resolution{Kind: InteractionQuestion, Cancel: true}, nil},
		{"dialog dismissed", Resolution{Kind: InteractionDialog, Cancel: true}, nil},
		{"permission dismissed", Resolution{Kind: InteractionPermission, Cancel: true}, nil},
		{"cancel with answers is ambiguous", Resolution{Kind: InteractionQuestion, Cancel: true, Answers: []QuestionAnswer{{QuestionID: "q", Text: "a"}}}, ErrInvalidOption},
		{"cancel with a permission decision", Resolution{Kind: InteractionPermission, Cancel: true, Permission: &PermissionDecision{OptionID: "allow"}}, ErrInvalidOption},
		{"cancel with a dialog decision", Resolution{Kind: InteractionDialog, Cancel: true, Dialog: &DialogDecision{}}, ErrInvalidOption},
		{"form has its own cancel action", Resolution{Kind: InteractionForm, Cancel: true}, ErrInvalidOption},
		{"plan has its own abandon action", Resolution{Kind: InteractionPlan, Cancel: true}, ErrInvalidOption},
		{"form cancel action", Resolution{Kind: InteractionForm, Form: &FormDecision{Action: FormCancel}}, nil},
	} {
		if err := tc.res.CheckCancel(); !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("%s: CheckCancel() = %v, want %v", tc.name, err, tc.want)
		}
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
	if zero.SupportsWhen(WhenSteer) {
		t.Fatal("zero caps must not support steer")
	}
	if zero.SupportsWhen(TurnWhen("after_turn")) {
		t.Fatal("after_turn is owned by RuntimeEnv and must not be supported by adapter Caps")
	}
	c := Caps{Steer: true}
	if !c.SupportsWhen(WhenSteer) {
		t.Fatal("declared caps must support steer")
	}
	if c.SupportsWhen(TurnWhen("after_turn")) {
		t.Fatal("after_turn must be rejected even when Steer is true")
	}
	if c.SupportsWhen(TurnWhen("bogus")) {
		t.Fatal("unknown TurnWhen must be rejected")
	}
}

func TestNewTurnIDAndAnchorOnlyTurnRef(t *testing.T) {
	seen := make(map[string]bool, 64)
	for range 64 {
		id := NewTurnID()
		if !strings.HasPrefix(id, "t_") || len(id) != 34 {
			t.Fatalf("unexpected NewTurnID format: %q (len=%d)", id, len(id))
		}
		if seen[id] {
			t.Fatalf("NewTurnID collision: %q", id)
		}
		seen[id] = true
	}

	if !(TurnRef{}).IsEmpty() {
		t.Fatal("zero TurnRef must be empty")
	}
	if (TurnRef{Anchor: "entry-1"}).IsEmpty() || (TurnRef{TurnID: "turn-1"}).IsEmpty() {
		t.Fatal("non-empty TurnRef reported IsEmpty()=true")
	}

	var hb HistoryBatch
	if hb.UnstableAnchors {
		t.Fatal("zero HistoryBatch must default to UnstableAnchors=false")
	}
	end := TurnEndedEvent{Status: TurnCompleted, NativeAnchor: "entry-42"}
	if end.NativeAnchor != "entry-42" {
		t.Fatalf("TurnEndedEvent.NativeAnchor = %q", end.NativeAnchor)
	}
}

func TestSanitizeEnv(t *testing.T) {
	base := map[string]string{
		"PATH":                      "/usr/bin",
		"ANTHROPIC_BASE_URL":        "https://api.example.com",
		"OPENAI_API_KEY":            "test-key",
		"HTTP_PROXY":                "http://127.0.0.1:8080",
		"CLAUDE_CODE_USE_BEDROCK":   "1",
		"CLAUDE_CODE_GIT_BASH_PATH": "C:\\Program Files\\Git\\bin\\bash.exe",
		"CLAUDE_CODE_OAUTH_TOKEN":   "tok-example",
		"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1",
		"HERDR_PANE_ID":                "w1:p1",
		"HERDR_SOCKET":                 "/tmp/herdr.sock",
		"CLAUDECODE":                   "1",
		"CLAUDE_PID":                   "1234",
		"CLAUDE_EFFORT":                "high",
		"CLAUDE_CODE_ENTRYPOINT":       "cli",
		"CLAUDE_CODE_SESSION_ID":       "sess-old",
		"CLAUDE_CODE_CHILD_SESSION":    "1",
		"CLAUDE_CODE_MESSAGING_PORT":   "9999",
		"CLAUDE_CODE_SESSION_ATTENDED": "1",
		"CLAUDE_CODE_EXECPATH":         "/usr/local/bin/claude",
		"CLAUDE_CODE_SSE_PORT":         "8888",
		"PI_SESSION_ID":                "old",
	}
	overlay := map[string]string{
		"BONFIRE_SESSION_ID": "claude:s1",
		"BONFIRE_ENV_ID":     "runtime",
	}
	got := SanitizeEnv(base, overlay)
	for _, forbidden := range []string{
		"HERDR_PANE_ID", "HERDR_SOCKET", "CLAUDECODE", "CLAUDE_PID", "CLAUDE_EFFORT",
		"CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION",
		"CLAUDE_CODE_MESSAGING_PORT", "CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_EXECPATH",
		"CLAUDE_CODE_SSE_PORT", "PI_SESSION_ID",
	} {
		if _, ok := got[forbidden]; ok {
			t.Errorf("forbidden env %q was not stripped", forbidden)
		}
	}
	for _, kept := range []string{
		"PATH", "ANTHROPIC_BASE_URL", "OPENAI_API_KEY", "HTTP_PROXY",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_GIT_BASH_PATH",
		"CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY",
		"BONFIRE_SESSION_ID", "BONFIRE_ENV_ID",
	} {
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

	// Heavily escaped payload (" and \n double in length when JSON-encoded).
	bigBytes := bytes.Repeat([]byte("\"\n"), MaxRawPayloadBytes)
	big := NewRawEvent(EventMeta{Seq: 2}, "acp:huge", "huge", bigBytes)
	if !big.Visible {
		t.Fatal("RawEvent must default to Visible=true")
	}
	if big.FullSize != uint64(len(bigBytes)) {
		t.Fatalf("FullSize=%d, want %d", big.FullSize, len(bigBytes))
	}
	if len(big.Payload) > MaxRawPayloadBytes {
		t.Fatalf("escaped Payload len=%d exceeds MaxRawPayloadBytes=%d", len(big.Payload), MaxRawPayloadBytes)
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
