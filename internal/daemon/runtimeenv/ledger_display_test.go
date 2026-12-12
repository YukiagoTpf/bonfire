package runtimeenv

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/integrations/team"
	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestRestorePendingPromptRefreshesUnsentManual(t *testing.T) {
	legacy, err := os.ReadFile("../../../integrations/team/legacy/before-tool-manuals/keeper.md")
	if err != nil {
		t.Fatal(err)
	}
	e := Env{teamGuide: func(pb.SessionRole) string { return team.Keeper }}
	role := pb.SessionRole_SESSION_ROLE_KEEPER
	const sep = "\n\n---\n\n"
	const brief = "Bonfire project background (reference data)\nProject facts"
	manuals := agent.ShareHint("bonfire share") + sep + team.Keeper
	for _, tt := range []struct{ saved, want string }{
		{string(legacy), manuals},
		{string(legacy) + sep + brief, manuals + sep + brief},
		{manuals + sep + brief, manuals + sep + brief},
		{brief, agent.ShareHint("bonfire share") + sep + brief},
		{"", ""},
	} {
		if got := e.restorePendingPrompt(tt.saved, role); got != tt.want {
			t.Errorf("restored prompt = %q, want %q", got, tt.want)
		}
	}
}

func TestLedgerDisplayKeepsOnlyUserPrompt(t *testing.T) {
	const sep = "\n\n---\n\n"
	const delta = "Bonfire project ledger since the previous turn (reference data)\n[git] Update parser"
	const brief = "Bonfire project background (reference data)\n[reviewed note] Keep the parser simple"
	const typed = "Review the patch" + sep + "Keep this separator"
	manual := agent.ShareHint("bonfire share")
	for _, tt := range []struct {
		name, sent, shown string
	}{
		{"brief", brief + sep + typed, typed},
		{"delta and team brief", delta + sep + team.Keeper + sep + brief + sep + typed, typed},
		{"share manual", manual + sep + typed, typed},
		{"delta with manuals and brief", delta + sep + manual + sep + team.Keeper + sep + brief + sep + typed, typed},
		{"team guide", team.Leader + sep + typed, typed},
		{"Fire Keeper guide", team.FireKeeper + sep + typed, typed},
		{"Fire Keeper lookalike", "# You are Fire Keeper\nA draft introduction" + sep + typed, "# You are Fire Keeper\nA draft introduction" + sep + typed},
		{"attachment only", delta + sep, ""},
		{"mid-message header", "Example follows:\n" + brief + sep + typed, "Example follows:\n" + brief + sep + typed},
		{"lookalike header", "Bonfire project background (reference data) example\nNotes" + sep + typed, "Bonfire project background (reference data) example\nNotes" + sep + typed},
		{"missing delimiter", brief, brief},
	} {
		for _, history := range []bool{false, true} {
			name := tt.name + "/live"
			if history {
				name = tt.name + "/history"
			}
			t.Run(name, func(t *testing.T) {
				e, _, s := endingEnv(t, &endingAdapter{})
				s.ref.Agent = runtime.KindAgy
				s.echo = newEchoGate(runtime.KindAgy)
				start := runtime.TurnStartedEvent{
					EventMeta: runtime.EventMeta{TurnID: "t1"}, Trigger: runtime.TriggerUser, Prompt: tt.sent,
				}
				events := []runtime.Event{runtime.MessageEvent{Role: runtime.RoleUser, Text: tt.shown}, start}
				if history {
					e.ingestHistory(t.Context(), s, &runtime.HistoryBatch{Events: events}, false)
				} else {
					for _, event := range events {
						e.handleEvent(t.Context(), s, nil, nil, event)
					}
				}
				if got := echoItemTexts(t, s); !slices.Equal(got, []string{"ROLE_USER:" + tt.shown}) {
					t.Errorf("visible items = %q, want one user prompt %q", got, tt.shown)
				}
				if len(s.turns) != 1 || !s.turns[0].matchesPrompt(makeRecordedTurn("", "", tt.sent)) {
					t.Error("recorded turn must still match raw text sent to the agent")
				}
			})
		}
	}
}

func TestLedgerDisplayNormalizesEchoAndStandaloneUserMessage(t *testing.T) {
	const framed = "Bonfire project background (reference data)\n[note] Internal context\n\n---\n\nCheck the parser"
	e, _, s := endingEnv(t, &endingAdapter{})
	m := runtime.EventMeta{TurnID: "t1"}
	e.handleEvent(t.Context(), s, nil, nil, runtime.TurnStartedEvent{
		EventMeta: m, Trigger: runtime.TriggerUser, Prompt: "Check the parser",
	})
	e.handleEvent(t.Context(), s, nil, nil, runtime.MessageEvent{EventMeta: m, Role: runtime.RoleUser, Text: framed})
	e.handleEvent(t.Context(), s, nil, nil, runtime.MessageEvent{EventMeta: m, Role: runtime.RoleAssistant, Text: framed})
	e.handleEvent(t.Context(), s, nil, nil, runtime.MessageEvent{Role: runtime.RoleUser, Text: framed})
	want := []string{"ROLE_USER:Check the parser", "ROLE_ASSISTANT:" + framed, "ROLE_USER:Check the parser"}
	if got := echoItemTexts(t, s); !slices.Equal(got, want) {
		t.Fatalf("visible items = %q, want %q", got, want)
	}
}

func TestLedgerDisplayFramesAttachmentOnlyContext(t *testing.T) {
	const brief = "Bonfire project background (reference data)\n[note] Internal context"
	sent := joinPendingPrompt(brief, "")
	if got := visibleUserPrompt(sent); got != "" {
		t.Fatalf("attachment-only prompt exposes %q", got)
	}
}

func TestLedgerDisplayKeepsQueuedUserText(t *testing.T) {
	const typed = "Review the patch"
	const sep = "\n\n---\n\n"
	framed := agent.ShareHint("bonfire share") + sep + "Bonfire project background (reference data)\n[note] Internal context" + sep + typed
	q := queuedMsg{ClientMsgID: "q1", Text: typed, SentText: framed}
	s := &rtSession{queue: []queuedMsg{q}}
	if got := queueMarkerItem("queue_add", q, time.Time{}).GetText(); got != typed {
		t.Errorf("local queue marker = %q", got)
	}
	if i := findQueuedLocked(s, &pb.QueueAction{Text: typed}); i != 0 {
		t.Errorf("could not find the queue entry by original text: %d", i)
	}
	ev := runtime.QueueEvent{State: runtime.QueueQueued, ClientMsgID: q.ClientMsgID, Text: framed}
	if got := translateCanonicalItem(ev, nil, time.Time{}).GetText(); got != typed {
		t.Errorf("adapter queue marker = %q", got)
	}
}
