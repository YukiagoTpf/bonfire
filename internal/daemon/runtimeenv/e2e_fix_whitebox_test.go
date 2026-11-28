package runtimeenv

import (
	"testing"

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
}
