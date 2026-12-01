package runtimeenv

import (
	"testing"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func TestRuntimeRawNoticeText(t *testing.T) {
	const payload = `{"event":"unknown","detail":"internal data"}`
	for _, summary := range []string{"", "Unknown event"} {
		ev := runtime.NewRawEvent(runtime.EventMeta{}, "unknown", summary, []byte(payload))
		it := translateCanonicalItem(ev, nil, time.Time{})
		if it.GetKind() != pb.ItemKind_ITEM_KIND_NOTICE || it.GetNoticeKind() != "raw:unknown" || it.GetText() != summary || it.GetRawJson() != payload {
			t.Errorf("summary %q: got %v", summary, it)
		}
	}
}

func TestRuntimeCompactionTurnShape(t *testing.T) {
	for _, mode := range []string{"live", "history"} {
		t.Run(mode, func(t *testing.T) {
			e, _, s := endingEnv(t, &endingAdapter{})
			s.holderID = ""
			m := runtime.EventMeta{TurnID: "compact"}
			events := []runtime.Event{
				runtime.TurnStartedEvent{EventMeta: m, Trigger: runtime.TriggerCompaction},
				runtime.NoticeEvent{EventMeta: m, NoticeKind: "compacted", Text: "context compacted", Compaction: &runtime.Compaction{TokensBefore: 100}},
				runtime.TurnEndedEvent{EventMeta: m, Status: runtime.TurnCompleted},
			}
			if mode == "live" {
				for _, ev := range events {
					e.handleEvent(t.Context(), s, nil, nil, ev)
				}
			} else {
				e.ingestHistory(t.Context(), s, &runtime.HistoryBatch{Events: events}, false)
			}
			if len(s.items) != 3 {
				t.Fatalf("got %d items, want prompt, notice, and end", len(s.items))
			}
			start, err := decodeBufferedItem(s.items[0])
			if err != nil || !start.GetTurnStart() || start.GetKind() != pb.ItemKind_ITEM_KIND_TEXT || start.GetRole() != pb.Role_ROLE_USER || start.GetText() != "/compact" {
				t.Errorf("opener = %v, err = %v", start, err)
			}
			notice, err := decodeBufferedItem(s.items[1])
			if err != nil || notice.GetTurnStart() || notice.GetNoticeKind() != "compacted" || notice.GetCompaction().GetTokensBefore() != 100 {
				t.Errorf("notice = %v, err = %v", notice, err)
			}
		})
	}
	start := translateTurnStarted(runtime.TurnStartedEvent{Trigger: runtime.TriggerCompaction, Prompt: "/compact keep the build logs"}, nil, time.Time{})
	if start.GetKind() != pb.ItemKind_ITEM_KIND_TEXT || start.GetText() != "/compact keep the build logs" {
		t.Errorf("Claude compaction prompt = %v", start)
	}
}

func TestRuntimeContinuationTurnShape(t *testing.T) {
	for _, tt := range []struct {
		trigger runtime.TurnTrigger
		kind    string
	}{
		{runtime.TriggerContinuation, ""},
		{runtime.TriggerScheduled, "wakeup"},
		{runtime.TriggerBackgroundWake, "wakeup"},
	} {
		it := translateTurnStarted(runtime.TurnStartedEvent{Trigger: tt.trigger, Prompt: "keep going"}, nil, time.Time{})
		if !it.GetTurnStart() || it.GetKind() != pb.ItemKind_ITEM_KIND_NOTICE || it.GetRole() != pb.Role_ROLE_SYSTEM || it.GetNoticeKind() != tt.kind || it.GetText() != "keep going" {
			t.Errorf("%s opener = %v", tt.trigger, it)
		}
	}
}

func TestRuntimeFailedTurnNotice(t *testing.T) {
	for _, tt := range []struct {
		apiError   *runtime.APIError
		kind, text string
	}{
		{nil, "error", "这一轮出错了"},
		{&runtime.APIError{Kind: "overloaded", Message: "Provider overloaded"}, "api_error", "Provider overloaded"},
	} {
		it := translateTurnEnded(runtime.TurnEndedEvent{Status: runtime.TurnFailed, Error: tt.apiError}, time.Time{})
		if !it.GetTurnEnd() || it.GetKind() != pb.ItemKind_ITEM_KIND_NOTICE || !it.GetIsError() || it.GetNoticeKind() != tt.kind || it.GetText() != tt.text || (it.GetApiError() == nil) != (tt.apiError == nil) {
			t.Errorf("failed turn with error %v: got %v", tt.apiError, it)
		}
	}
}
