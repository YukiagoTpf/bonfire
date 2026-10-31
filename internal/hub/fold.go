package hub

import (
	"fmt"
	"slices"
	"strings"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// folder folds a session's items into turns (docs/protocol.md §6.1). It
// keeps only the latest turn open; earlier turns are final.
type folder struct {
	cur *pb.Turn
}

// apply folds items (seq already assigned) and returns the turns that
// changed, oldest first, and whether any turn ended.
func (f *folder) apply(items []*pb.Item) (changed []*pb.Turn, ended bool) {
	mark := func(t *pb.Turn) {
		if len(changed) == 0 || changed[len(changed)-1] != t {
			changed = append(changed, t)
		}
	}
	for _, it := range items {
		if queueMarker(it) {
			// The queue lives on the session summary (applyQueue).
			if f.cur != nil {
				f.cur.SeqTo = it.Seq
			}
			continue
		}
		if it.TurnStart || f.cur == nil {
			if f.cur != nil && f.cur.State == pb.TurnState_TURN_STATE_RUNNING {
				// Superseded (e.g. a queued prompt): the old turn is over.
				f.cur.State = pb.TurnState_TURN_STATE_DONE
				f.cur.EndedAtMs = lastTS(f.cur)
				mark(f.cur)
				ended = true
			}
			f.cur = &pb.Turn{
				TurnId:      fmt.Sprintf("t%d", it.Seq),
				SeqFrom:     it.Seq,
				SeqTo:       it.Seq,
				State:       pb.TurnState_TURN_STATE_RUNNING,
				StartedAtMs: it.TsMs,
				Stats:       &pb.TurnStats{},
			}
			// A user prompt opens the turn; a wake-up notice opens it with
			// no prompt and shows as its first step.
			if it.TurnStart && it.Kind == pb.ItemKind_ITEM_KIND_TEXT {
				f.cur.Prompt = it.Text
				f.cur.Rev++
				mark(f.cur)
				continue
			}
		}
		t := f.cur
		t.SeqTo = it.Seq
		t.Rev++
		addStep(t, it)
		switch {
		case it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_ASSISTANT:
			t.Answer = it.Text
		case it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER && it.Queued:
			// Typed while the agent worked and taken in mid-turn.
			t.Interjections = append(t.Interjections, it.Text)
		case it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER && t.Prompt == "" && len(t.Steps) == 0:
			// A turn opened by a marker (Codex) takes the first user text
			// as its prompt.
			t.Prompt = it.Text
		case it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE:
			t.Stats.Tools++
		case it.Kind == pb.ItemKind_ITEM_KIND_THINKING:
			t.Stats.Thinking++
		}
		if it.TurnEnd && t.State == pb.TurnState_TURN_STATE_RUNNING {
			t.State = pb.TurnState_TURN_STATE_DONE
			if it.NoticeKind == "interrupted" {
				t.State = pb.TurnState_TURN_STATE_INTERRUPTED
			}
			t.EndedAtMs = it.TsMs
			ended = true
		}
		if it.TsMs > 0 && t.StartedAtMs > 0 {
			end := it.TsMs
			if t.EndedAtMs > 0 {
				end = t.EndedAtMs
			}
			t.Stats.DurationMs = end - t.StartedAtMs
		}
		mark(t)
	}
	return changed, ended
}

// addStep extends the last step or starts a new one. Consecutive tool calls
// with their results form one step; so do consecutive thoughts.
func addStep(t *pb.Turn, it *pb.Item) {
	var kind pb.StepKind
	switch it.Kind {
	case pb.ItemKind_ITEM_KIND_TOOL_USE, pb.ItemKind_ITEM_KIND_TOOL_RESULT, pb.ItemKind_ITEM_KIND_IMAGE:
		kind = pb.StepKind_STEP_KIND_TOOLS
	case pb.ItemKind_ITEM_KIND_THINKING:
		kind = pb.StepKind_STEP_KIND_THINKING
	case pb.ItemKind_ITEM_KIND_TEXT:
		if it.Role != pb.Role_ROLE_ASSISTANT {
			return
		}
		kind = pb.StepKind_STEP_KIND_TEXT
	case pb.ItemKind_ITEM_KIND_NOTICE:
		kind = pb.StepKind_STEP_KIND_NOTICE
	default:
		return // markers
	}
	var last *pb.Step
	if n := len(t.Steps); n > 0 {
		last = t.Steps[n-1]
	}
	if last == nil || last.Kind != kind || kind == pb.StepKind_STEP_KIND_TEXT || kind == pb.StepKind_STEP_KIND_NOTICE {
		last = &pb.Step{Kind: kind, SeqFrom: it.Seq}
		t.Steps = append(t.Steps, last)
	}
	last.SeqTo = it.Seq
	if kind == pb.StepKind_STEP_KIND_NOTICE {
		last.Label = it.NoticeKind
	}
	if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE || kind == pb.StepKind_STEP_KIND_THINKING || kind == pb.StepKind_STEP_KIND_TEXT || kind == pb.StepKind_STEP_KIND_NOTICE {
		last.Count++
	}
	if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE && it.ToolName != "" {
		names := strings.Split(last.Label, ", ")
		if last.Label == "" {
			names = nil
		}
		if !slices.Contains(names, it.ToolName) {
			last.Label = strings.Join(append(names, it.ToolName), ", ")
		}
	}
}

func lastTS(t *pb.Turn) int64 {
	return t.StartedAtMs + t.GetStats().GetDurationMs()
}

// state computes the unified session state (docs/architecture.md §6.3).
func state(s *pb.SessionSummary, envOnline bool) pb.SessionState {
	if !envOnline || s.HostStatus == pb.HostStatus_HOST_STATUS_NOT_RUNNING {
		return pb.SessionState_SESSION_STATE_OFFLINE
	}
	if s.PendingInteractions > 0 || s.HostStatus == pb.HostStatus_HOST_STATUS_BLOCKED {
		return pb.SessionState_SESSION_STATE_NEEDS_YOU
	}
	switch s.HostStatus {
	case pb.HostStatus_HOST_STATUS_WORKING:
		return pb.SessionState_SESSION_STATE_WORKING
	case pb.HostStatus_HOST_STATUS_DONE:
		if s.LastTurnEndedAtMs > 0 && s.SeenAtMs >= s.LastTurnEndedAtMs {
			return pb.SessionState_SESSION_STATE_IDLE
		}
		return pb.SessionState_SESSION_STATE_UNREAD
	case pb.HostStatus_HOST_STATUS_IDLE:
		return pb.SessionState_SESSION_STATE_IDLE
	}
	return pb.SessionState_SESSION_STATE_UNKNOWN
}

// Limits on what a session summary carries of its queue.
const (
	maxQueued     = 20
	maxQueuedText = 500 // runes
)

func queueMarker(it *pb.Item) bool {
	return it.Kind == pb.ItemKind_ITEM_KIND_MARKER && (it.NoticeKind == "queue_add" || it.NoticeKind == "queue_take")
}

// applyQueue follows the agent's input queue through a batch of items
// (docs/protocol.md §6.5). A take that matches nothing is ignored, so a
// queue picked up midway cannot go wrong for long.
func applyQueue(q []string, items []*pb.Item) []string {
	for _, it := range items {
		if !queueMarker(it) {
			continue
		}
		text := clipRunes(it.Text, maxQueuedText)
		switch it.NoticeKind {
		case "queue_add":
			if len(q) < maxQueued {
				q = append(q, text)
			}
		case "queue_take":
			if i := slices.Index(q, text); i >= 0 {
				q = slices.Delete(slices.Clone(q), i, i+1)
			}
		}
	}
	if len(q) == 0 {
		return nil
	}
	return q
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// lastText is the first 200 characters of an answer.
func lastText(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 200 {
		return string(r[:200])
	}
	return s
}
