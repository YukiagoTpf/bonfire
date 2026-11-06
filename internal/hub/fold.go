package hub

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Limits on what a turn carries.
const (
	maxStepText = 4 << 10 // bytes of an answer per text step
	maxEdits    = 200     // files listed per turn
	maxImages   = 20      // images shown with a turn
)

// folder folds a session's items into turns (docs/protocol.md §6.1). It
// keeps only the latest turn open; earlier turns are final.
type folder struct {
	cur *pb.Turn
	// In cur: tool calls still running, oldest first, and file edits that
	// count once their results show they went through. Not stored: after
	// a hub restart a running turn starts again from nothing here.
	open    []*pb.Item
	pending map[string]*pb.FileEdit
	// Background tasks started in the items of the latest apply.
	started []*pb.BackgroundTask
	// team, if set, tells a prompt or interjection the team put in
	// (team_words.go); set for one apply.
	team func(text string, prompt bool) bool
	// cur was ended by the hub, not by an item (stalled.go): what the
	// agent writes in it after all opens it again.
	guessed bool
}

// fromTeam asks team about a prompt or interjection.
func (f *folder) fromTeam(text string, prompt bool) bool {
	return f.team != nil && f.team(text, prompt)
}

func (f *folder) clone() *folder {
	c := &folder{open: slices.Clone(f.open), pending: maps.Clone(f.pending), guessed: f.guessed}
	if f.cur != nil {
		c.cur = proto.Clone(f.cur).(*pb.Turn)
	}
	return c
}

// apply folds items (seq already assigned) and returns the turns that
// changed, oldest first, and whether any turn ended.
func (f *folder) apply(items []*pb.Item) (changed []*pb.Turn, ended bool) {
	f.started = nil
	mark := func(t *pb.Turn) {
		if len(changed) == 0 || changed[len(changed)-1] != t {
			changed = append(changed, t)
		}
	}
	for _, it := range items {
		if queueMarker(it) || backgroundMarker(it) {
			// The queue and background tasks live on the session summary
			// (applyQueue, applyBackground).
			if f.cur != nil {
				f.cur.SeqTo = it.Seq
			}
			continue
		}
		if it.Kind == pb.ItemKind_ITEM_KIND_MARKER && it.NoticeKind == "branch" {
			continue // the hub marks the turns left behind (abandon)
		}
		if f.guessed && f.cur != nil && !it.TurnStart {
			f.cur.State, f.cur.EndedAtMs = pb.TurnState_TURN_STATE_RUNNING, 0
		}
		f.guessed = false
		if it.TurnStart || f.cur == nil {
			if f.cur != nil && f.cur.State == pb.TurnState_TURN_STATE_RUNNING {
				// Superseded (e.g. a queued prompt): the old turn is over.
				f.cur.State = pb.TurnState_TURN_STATE_DONE
				f.cur.EndedAtMs = lastTS(f.cur)
				mark(f.cur)
				ended = true
			}
			f.cur = &pb.Turn{
				TurnId:          fmt.Sprintf("t%d", it.Seq),
				SourceFrom:      it.Source,
				SeqFrom:         it.Seq,
				SeqTo:           it.Seq,
				State:           pb.TurnState_TURN_STATE_RUNNING,
				StartedAtMs:     it.TsMs,
				Stats:           &pb.TurnStats{},
				ActivitySinceMs: it.TsMs,
			}
			f.open, f.pending = nil, nil
			// A user prompt opens the turn; a wake-up notice opens it with
			// no prompt and shows as its first step.
			if it.TurnStart && it.Kind == pb.ItemKind_ITEM_KIND_TEXT {
				f.cur.Prompt = it.Text
				f.cur.PromptAttachments = append(f.cur.PromptAttachments, it.Attachments...)
				f.cur.FromTeam = f.fromTeam(it.Text, true)
				f.cur.Rev++
				mark(f.cur)
				continue
			}
		}
		t := f.cur
		t.SeqTo = it.Seq
		t.Rev++
		if userImage(t, it) {
			// Sent with the prompt: shown with it, not as a step.
			t.PromptAttachments = append(t.PromptAttachments, imageAttachment(it))
			mark(t)
			continue
		}
		if it.Kind == pb.ItemKind_ITEM_KIND_IMAGE && it.GetImage().GetBlobId() != "" && len(t.Images) < maxImages {
			t.Images = append(t.Images, imageAttachment(it))
		}
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_RESULT && len(t.Shared) < maxImages {
			// Sent with `bonfire share`, shown where it was sent.
			for _, a := range it.Attachments {
				a = proto.Clone(a).(*pb.Attachment)
				a.Seq = it.Seq
				t.Shared = append(t.Shared, a)
			}
		}
		addStep(t, it, lastTS(t))
		if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_RESULT && it.ToolUseId != "" {
			if i := slices.IndexFunc(f.open, func(c *pb.Item) bool { return c.ToolUseId == it.ToolUseId }); i >= 0 {
				if bg := backgroundStart(f.open[i], it); bg != nil {
					f.started = append(f.started, bg)
				}
			}
		}
		f.track(t, it)
		switch {
		case it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_ASSISTANT:
			t.Answer = it.Text
		case it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER && it.Queued:
			// Typed while the agent worked and taken in mid-turn.
			if f.fromTeam(it.Text, false) {
				t.TeamInterjections = append(t.TeamInterjections, uint32(len(t.Interjections)))
			}
			t.Interjections = append(t.Interjections, it.Text)
			t.InterjectionSeqs = append(t.InterjectionSeqs, it.Seq)
			for _, a := range it.Attachments {
				if len(t.InterjectionAttachments) < maxImages {
					a = proto.Clone(a).(*pb.Attachment)
					a.Seq = it.Seq
					t.InterjectionAttachments = append(t.InterjectionAttachments, a)
				}
			}
		case it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER && t.Prompt == "" && len(t.Steps) == 0:
			// A turn opened by a marker (Codex) takes the first user text
			// as its prompt.
			t.Prompt = it.Text
			t.PromptAttachments = append(t.PromptAttachments, it.Attachments...)
			t.FromTeam = f.fromTeam(it.Text, true)
		case it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE:
			t.Stats.Tools++
		case it.Kind == pb.ItemKind_ITEM_KIND_THINKING:
			t.Stats.Thinking++
		}
		if (it.TurnEnd || localCommandDone(t, it)) && t.State == pb.TurnState_TURN_STATE_RUNNING {
			t.State = pb.TurnState_TURN_STATE_DONE
			if it.NoticeKind == "interrupted" {
				t.State = pb.TurnState_TURN_STATE_INTERRUPTED
			}
			t.EndedAtMs = it.TsMs
			ended = true
			f.open, f.pending = nil, nil
			setActivity(t, nil, 0)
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

// userImage tells an image the user sent with the prompt: from the user,
// not a tool's, before the agent did anything.
func userImage(t *pb.Turn, it *pb.Item) bool {
	return it.Kind == pb.ItemKind_ITEM_KIND_IMAGE && it.Role == pb.Role_ROLE_USER && it.ToolUseId == "" && len(t.Steps) == 0
}

func imageAttachment(it *pb.Item) *pb.Attachment {
	img := it.GetImage()
	return &pb.Attachment{BlobId: img.GetBlobId(), Mime: img.GetMime(), Size: img.GetSize(), Width: img.GetWidth(), Height: img.GetHeight()}
}

// localCommandDone tells the output of a command the agent runs itself
// (/effort, /model, /context): it answers without the model and writes no
// end of turn, so its output ends a turn that is only such commands.
func localCommandDone(t *pb.Turn, it *pb.Item) bool {
	return it.Kind == pb.ItemKind_ITEM_KIND_NOTICE && (it.NoticeKind == "local_command" || it.NoticeKind == "unchanged") &&
		strings.HasPrefix(t.Prompt, "/") && t.Answer == "" && t.Stats.GetTools() == 0 && t.Stats.GetThinking() == 0
}

// track follows the tool calls in flight, for what the agent is doing now
// (Turn.activity), and the files it changed (Turn.edits).
func (f *folder) track(t *pb.Turn, it *pb.Item) {
	switch it.Kind {
	case pb.ItemKind_ITEM_KIND_TOOL_USE:
		f.open = append(f.open, it)
		if it.ToolKind == pb.ToolKind_TOOL_KIND_EDIT && it.FilePath != "" {
			e := &pb.FileEdit{Path: it.FilePath, LinesAdded: it.LinesAdded, LinesRemoved: it.LinesRemoved}
			if it.ToolUseId == "" {
				addEdit(t, e)
			} else {
				if f.pending == nil {
					f.pending = map[string]*pb.FileEdit{}
				}
				f.pending[it.ToolUseId] = e
			}
		}
	case pb.ItemKind_ITEM_KIND_TOOL_RESULT:
		// Calls without ids (a command typed into Pi) pair with the
		// latest such call.
		for i := len(f.open) - 1; i >= 0; i-- {
			if f.open[i].ToolUseId == it.ToolUseId {
				f.open = slices.Delete(f.open, i, i+1)
				break
			}
		}
		if e := f.pending[it.ToolUseId]; e != nil {
			delete(f.pending, it.ToolUseId)
			if !it.IsError {
				addEdit(t, e)
			}
		}
	case pb.ItemKind_ITEM_KIND_TEXT, pb.ItemKind_ITEM_KIND_THINKING:
	default:
		return
	}
	if n := len(f.open); n > 0 {
		setActivity(t, f.open[n-1], f.open[n-1].TsMs)
	} else {
		// Thinking or writing since this item.
		setActivity(t, nil, it.TsMs)
	}
}

// setActivity says the agent runs a tool call, or (nil) thinks or writes,
// since a time.
func setActivity(t *pb.Turn, call *pb.Item, since int64) {
	t.ActivityKind, t.Activity, t.ActivitySinceMs = pb.ToolKind_TOOL_KIND_UNSPECIFIED, "", since
	if call != nil {
		t.ActivityKind, t.Activity = call.ToolKind, call.ToolSummary
		if t.ActivityKind == pb.ToolKind_TOOL_KIND_UNSPECIFIED {
			t.ActivityKind = pb.ToolKind_TOOL_KIND_OTHER
		}
		if t.Activity == "" {
			t.Activity = call.ToolName
		}
	}
}

func addEdit(t *pb.Turn, e *pb.FileEdit) {
	for _, have := range t.Edits {
		if have.Path == e.Path {
			have.LinesAdded += e.LinesAdded
			have.LinesRemoved += e.LinesRemoved
			return
		}
	}
	if len(t.Edits) < maxEdits {
		t.Edits = append(t.Edits, e)
	}
}

// addStep extends the last step or starts a new one. Consecutive tool calls
// with their results form one step; so do consecutive thoughts. A new step
// starts when the one before ended (prev).
func addStep(t *pb.Turn, it *pb.Item, prev int64) {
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
	// A message taken in midway ends the step: what follows is its doing.
	split := last != nil && len(t.InterjectionSeqs) > 0 && t.InterjectionSeqs[len(t.InterjectionSeqs)-1] > last.SeqTo
	// Model errors in a row are one step, which counts them.
	errors := kind == pb.StepKind_STEP_KIND_NOTICE && it.NoticeKind == "api_error" && last != nil &&
		last.Kind == kind && last.Label == "api_error" && !split
	if !errors && (last == nil || last.Kind != kind || kind == pb.StepKind_STEP_KIND_TEXT || kind == pb.StepKind_STEP_KIND_NOTICE || split) {
		if prev == 0 {
			prev = it.TsMs
		}
		last = &pb.Step{Kind: kind, SeqFrom: it.Seq, StartedAtMs: prev}
		t.Steps = append(t.Steps, last)
	}
	last.SeqTo = it.Seq
	if it.TsMs > 0 {
		last.EndedAtMs = it.TsMs
	}
	switch kind {
	case pb.StepKind_STEP_KIND_NOTICE:
		last.Label, last.Compaction, last.ApiError = it.NoticeKind, it.Compaction, it.ApiError
		last.Text, last.TextFullSize = clipText(it.Text, maxStepText)
	case pb.StepKind_STEP_KIND_TEXT:
		last.Text, last.TextFullSize = clipText(it.Text, maxStepText)
	}
	if it.Kind == pb.ItemKind_ITEM_KIND_TOOL_USE {
		tally(last, it.ToolKind)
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

func tally(s *pb.Step, k pb.ToolKind) {
	if k == pb.ToolKind_TOOL_KIND_UNSPECIFIED {
		k = pb.ToolKind_TOOL_KIND_OTHER // from daemons that do not say
	}
	for _, c := range s.Tools {
		if c.Kind == k {
			c.Count++
			return
		}
	}
	s.Tools = append(s.Tools, &pb.ToolTally{Kind: k, Count: 1})
}

// clipText cuts s to at most n bytes on a character boundary, and says how
// long it was if cut.
func clipText(s string, n int) (string, uint32) {
	if len(s) <= n {
		return s, 0
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], uint32(len(s))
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
