package runtimeenv

import (
	"context"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// The prompt echo rules behind TestE2EPromptEchoShownOnce, also used when
// reading history (ingestHistory).
func TestE2EPromptEchoRules(t *testing.T) {
	user := func(turn, id, text string) runtime.MessageEvent {
		return runtime.MessageEvent{EventMeta: runtime.EventMeta{TurnID: turn}, Role: runtime.RoleUser, ClientMsgID: id, Text: text}
	}
	start := func(trigger runtime.TurnTrigger, id, prompt string) runtime.TurnStartedEvent {
		return runtime.TurnStartedEvent{EventMeta: runtime.EventMeta{TurnID: "t1"}, Trigger: trigger, ClientMsgID: id, Prompt: prompt}
	}
	if newPromptEcho(start(runtime.TriggerScheduled, "", "wake")) != nil {
		t.Error("a scheduled turn shows no prompt to echo")
	}
	if newPromptEcho(start(runtime.TriggerUser, "", "")) != nil {
		t.Error("nothing to match")
	}
	p := newPromptEcho(start(runtime.TriggerUser, "c1", "/fix"))
	for _, c := range []struct {
		m    runtime.MessageEvent
		want bool
	}{
		{user("t1", "c1", "expanded"), true},
		{user("", "c1", "expanded"), true},
		{user("t2", "c1", "/fix"), false},
		{user("t1", "c2", "/fix"), false},
		{runtime.MessageEvent{EventMeta: runtime.EventMeta{TurnID: "t1"}, Role: runtime.RoleUser, ClientMsgID: "c1", Interjection: true}, false},
		{runtime.MessageEvent{EventMeta: runtime.EventMeta{TurnID: "t1"}, Role: runtime.RoleAssistant, ClientMsgID: "c1"}, false},
	} {
		if got := p.swallows(c.m); got != c.want {
			t.Errorf("swallows(%+v) = %v, want %v", c.m, got, c.want)
		}
	}
	q := newPromptEcho(start(runtime.TriggerUser, "", "hi"))
	if !q.swallows(user("t1", "", " hi ")) || q.swallows(user("t1", "", "hello")) {
		t.Error("without ids the words decide")
	}
	var none *promptEcho
	if none.swallows(user("t1", "c1", "hi")) {
		t.Error("nil echo swallows nothing")
	}

	att := newPromptEcho(start(runtime.TriggerUser, "", "look at this"))
	if !att.swallows(user("t1", "", "[Image #1] look at this")) {
		t.Error("attachment placeholders are the same prompt")
	}
	if !att.swallows(user("t1", "", "look at this [Image #1]")) {
		t.Error("a trailing placeholder is still the prompt")
	}
	if att.swallows(user("t1", "", "[Image #1] a different question")) {
		t.Error("a different prompt with a placeholder is not the echo")
	}

	pi := newPromptEcho(start(runtime.TriggerUser, "", "/review the patch"))
	if !pi.swallows(user("t1", "", "Review the diff carefully. the patch")) {
		t.Error("Pi /review expansion is the echo")
	}
	if pi.swallows(user("t1", "", "please review the patch")) {
		t.Error("a real user message that only shares the arguments is not the echo")
	}
	sub := runtime.MessageEvent{EventMeta: runtime.EventMeta{TurnID: "t1", ParentToolUseID: "tu1"}, Role: runtime.RoleUser, Text: "Review the diff carefully. the patch"}
	if pi.swallows(sub) {
		t.Error("a subagent message is never the echo")
	}
}

func TestE2EPromptEchoEarlyACPUserMessage(t *testing.T) {
	user := func(turn, text string) runtime.MessageEvent {
		return runtime.MessageEvent{EventMeta: runtime.EventMeta{TurnID: turn}, Role: runtime.RoleUser, Text: text}
	}
	start := func(id, prompt string) runtime.TurnStartedEvent {
		return runtime.TurnStartedEvent{EventMeta: runtime.EventMeta{TurnID: id}, Trigger: runtime.TriggerUser, Prompt: prompt}
	}
	g := echoGate{earlyOK: true}
	drop, leftover := g.message(user("", "hi"))
	if !drop || leftover != nil {
		t.Fatalf("early ACP user message drop=%v leftover=%v, want buffered", drop, leftover)
	}
	if leftover = g.start(start("t1", "hi")); leftover != nil {
		t.Fatalf("early message that is the prompt leftover=%v", leftover)
	}
	if g.echo != nil {
		t.Fatal("echo still waiting after the early message matched")
	}

	g = echoGate{earlyOK: true}
	g.message(user("", "steer later"))
	leftover = g.start(start("t2", "hi"))
	if leftover == nil || leftover.Text != "steer later" {
		t.Fatalf("a real early user message must still be shown, leftover=%v", leftover)
	}

	g = echoGate{earlyOK: true}
	g.message(user("", "hi"))
	drop, leftover = g.message(user("", "and this"))
	if !drop || leftover == nil || leftover.Text != "hi" {
		t.Fatalf("second early message drop=%v leftover=%v, want the first released and the second buffered", drop, leftover)
	}
	if g.start(start("t3", "and this")) != nil || g.echo != nil {
		t.Fatal("the second early message should match the prompt")
	}

	g = echoGate{earlyOK: true}
	interject := runtime.MessageEvent{Role: runtime.RoleUser, Text: "hi", Interjection: true}
	drop, leftover = g.message(interject)
	if drop || leftover != nil {
		t.Fatalf("an interjection must not be buffered, drop=%v leftover=%v", drop, leftover)
	}

	g = echoGate{}
	drop, leftover = g.message(user("", "typed on the computer"))
	if drop || leftover != nil {
		t.Fatalf("non-ACP must not buffer, drop=%v leftover=%v", drop, leftover)
	}
}

func echoItemTexts(t *testing.T, s *rtSession) []string {
	t.Helper()
	var got []string
	for _, bi := range s.items {
		it, err := decodeBufferedItem(bi)
		if err != nil {
			t.Fatal(err)
		}
		if it.Kind == pb.ItemKind_ITEM_KIND_TEXT || it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE {
			got = append(got, it.Role.String()+":"+it.Text+it.GetToolSummary())
		}
	}
	return got
}

// R1: a history batch that ends with an ACP user message (empty TurnID)
// must still include it. echo.early was only released on a later
// TurnStarted / TurnEnded / message, so a trailing one was dropped.
func TestIngestHistoryKeepsTrailingEarlyUserMessage(t *testing.T) {
	e, _, s := endingEnv(t, &endingAdapter{})
	s.ref.Agent = runtime.KindAgy
	e.ingestHistory(context.Background(), s, &runtime.HistoryBatch{Events: []runtime.Event{
		runtime.MessageEvent{Role: runtime.RoleUser, Text: "typed later"},
	}}, true)
	got := echoItemTexts(t, s)
	if len(got) != 1 || got[0] != "ROLE_USER:typed later" {
		t.Fatalf("history items = %q, want the trailing user message", got)
	}
}

// R2: Claude (and Codex, Pi) emit a RoleUser message with empty TurnID
// outside a turn. That is a real message, not an ACP echo: show it now.
func TestEchoGateDoesNotBufferNonACPUserMessage(t *testing.T) {
	e, _, s := endingEnv(t, &endingAdapter{})
	s.ref.Agent = runtime.KindClaude
	e.handleEvent(context.Background(), s, nil, nil, runtime.MessageEvent{Role: runtime.RoleUser, Text: "typed on the computer"})
	got := echoItemTexts(t, s)
	if len(got) != 1 || got[0] != "ROLE_USER:typed on the computer" {
		t.Fatalf("items = %q, want the user message shown at once", got)
	}
}

// ACP: a tool start while an early user message is held emits the user
// message first, so it is not ordered after the tool or dropped.
func TestACPEarlyUserMessageFlushedBeforeTool(t *testing.T) {
	e, _, s := endingEnv(t, &endingAdapter{})
	s.ref.Agent = runtime.KindAgy
	s.echo = newEchoGate(runtime.KindAgy)
	ctx := context.Background()
	e.handleEvent(ctx, s, nil, nil, runtime.MessageEvent{Role: runtime.RoleUser, Text: "early hi"})
	e.handleEvent(ctx, s, nil, nil, runtime.ToolStartedEvent{ToolUseID: "c1", ToolName: "Bash", Summary: "run"})
	got := echoItemTexts(t, s)
	if len(got) != 2 || got[0] != "ROLE_USER:early hi" || got[1] != "ROLE_ASSISTANT:run" {
		t.Fatalf("items = %q, want the early user message then the tool", got)
	}
}

// ACP: an assistant message while an early user message is held emits the
// user message first.
func TestACPEarlyUserMessageFlushedBeforeAssistantMessage(t *testing.T) {
	e, _, s := endingEnv(t, &endingAdapter{})
	s.ref.Agent = runtime.KindAgy
	s.echo = newEchoGate(runtime.KindAgy)
	ctx := context.Background()
	e.handleEvent(ctx, s, nil, nil, runtime.MessageEvent{Role: runtime.RoleUser, Text: "early hi"})
	e.handleEvent(ctx, s, nil, nil, runtime.MessageEvent{Role: runtime.RoleAssistant, Text: "hello"})
	got := echoItemTexts(t, s)
	if len(got) != 2 || got[0] != "ROLE_USER:early hi" || got[1] != "ROLE_ASSISTANT:hello" {
		t.Fatalf("items = %q, want the early user message then the reply", got)
	}
}
