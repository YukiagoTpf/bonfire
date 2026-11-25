package acp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Turn numbering shared by live turns, ReadHistory, and session/load resume:
//
//	TurnID = "turn-<sessionID>-<n>", where n is the ordinal of the user message
//	that opened the turn among all user messages written to the agent (failed
//	writes are not counted). Mid-turn steers/interjections are user messages too:
//	they consume a number but open no turn. Agent-generated prompts (Grok
//	background or scheduled wakes, replayed with syntheticPrompt or a
//	"task-completed-" promptId) are not user messages: they get "turn-<promptId>".
//
// replayGrouper applies that rule to replayed frames. ReadHistory groups with
// it, and session/load resume counts with it, so the two can never drift.

// replayMsgKind classifies one replayed user message.
type replayMsgKind uint8

const (
	replayMsgUser      replayMsgKind = iota + 1 // opens a user turn
	replayMsgSteer                              // numbered, merged into the running turn
	replayMsgSynthetic                          // agent-generated prompt, opens an autonomous turn
)

type replayParsedFrame struct {
	updateKind string
	env        sessionUpdateEnvelope
	at         time.Time
	msgKind    replayMsgKind // user_message_chunk only
	msgStart   bool          // first chunk of a user message
}

type replayTurnGroup struct {
	isUser      bool
	userSeq     uint64 // native user-message ordinal of a user turn
	promptID    string
	explicitEnd bool
	endStatus   runtime.TurnStatus
	endAt       time.Time
	frames      []replayParsedFrame
}

// isReplayTranscriptFrame reports whether a frame received during session/load
// is replayed conversation content (as opposed to live session state that the
// agent sends while loading). Any frame flagged _meta.isReplay=true is. Grok
// marks every replayed frame (all grok 1.0.77 load recordings), so for it
// (marked) that flag is the only test: a live frame arriving during load (a
// re-armed loop firing, a subagent's output) is dispatched even if it is a
// chunk. Agy marks nothing, so for it user/agent/thought chunks and tool calls
// count as replay by type.
func isReplayTranscriptFrame(msg rpcMessage, marked bool) bool {
	if len(msg.Params) == 0 || msg.Method == "" {
		return false
	}
	var p struct {
		Update struct {
			SessionUpdate string `json:"sessionUpdate"`
		} `json:"update"`
		Meta map[string]any `json:"_meta"`
	}
	if json.Unmarshal(msg.Params, &p) != nil {
		return false
	}
	if b, _ := p.Meta["isReplay"].(bool); b {
		return true
	}
	if marked || msg.Method != "session/update" {
		return false
	}
	switch p.Update.SessionUpdate {
	case "user_message_chunk", "agent_message_chunk", "agent_thought_chunk", "tool_call", "tool_call_update":
		return true
	}
	return false
}

// isReplayGroupingFrame reports whether replayGrouper looks at msg.
func isReplayGroupingFrame(msg rpcMessage) bool {
	switch msg.Method {
	case "session/update", "_x.ai/session/update", "_x.ai/session_notification", "x.ai/session_notification":
		return true
	}
	return false
}

func metaFlag(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}

// classifyReplayUserChunk decides whether a replayed user_message_chunk is a
// user prompt, a mid-turn interjection, or an agent-generated prompt.
func classifyReplayUserChunk(env sessionUpdateEnvelope, promptID string) replayMsgKind {
	var u struct {
		Meta map[string]any `json:"_meta"`
	}
	_ = json.Unmarshal(env.Update, &u)
	switch {
	case metaFlag(u.Meta, "syntheticPrompt") || metaFlag(env.Meta, "syntheticPrompt"):
		return replayMsgSynthetic
	case strings.HasPrefix(promptID, "task-completed-"):
		return replayMsgSynthetic
	case metaFlag(u.Meta, "interjection") || metaFlag(env.Meta, "interjection"):
		return replayMsgSteer
	}
	return replayMsgUser
}

// replayUserChunkText returns the text a replayed user chunk should display:
// Grok wraps interjections and keeps the user's words in content._meta.displayText.
func replayUserChunkText(env sessionUpdateEnvelope) string {
	var u struct {
		Content struct {
			Text string         `json:"text"`
			Meta map[string]any `json:"_meta"`
		} `json:"content"`
	}
	if json.Unmarshal(env.Update, &u) != nil {
		return ""
	}
	if dt, ok := u.Content.Meta["displayText"].(string); ok && dt != "" {
		return dt
	}
	return u.Content.Text
}

// replayGrouper partitions replayed frames into turns using ONE shared rule.
//
// Turn boundaries:
//   - The first chunk of a user message closes any open turn (explicitEnd=true)
//     and opens a user turn, unless the message is a steer/interjection (Grok
//     _meta.interjection, or an ordinal recorded as a steer by the live adapter)
//     and a turn is open: then it is numbered but merged into that turn.
//   - A synthetic prompt closes any open turn and opens an autonomous turn.
//   - agent_message_chunk / agent_thought_chunk / tool_call / tool_call_update
//     with no open turn opens an autonomous turn.
//   - turn_completed closes the open turn with its stop_reason.
//   - hook_execution carries the promptId of the next turn when none is open.
type replayGrouper struct {
	fallbackNow    time.Time
	steers         map[uint64]bool
	hidden         map[uint64]bool
	keepFrames     bool
	groups         []replayTurnGroup
	curIdx         int
	inUserRun      bool
	runClass       replayMsgKind // classification of the current user message
	runKind        replayMsgKind // effective kind (steers merged into a turn)
	pendingHookPID string
	userSeq        uint64
}

// newReplayGrouper builds a grouper. rec is the live adapter's numbering record
// for the session (zero for sessions Bonfire never drove): its steer ordinals are
// merged into the running turn, and its hidden ordinals (messages the replay
// omits) are skipped when numbering the replayed messages.
func newReplayGrouper(fallbackNow time.Time, rec sessionTurnRecord, keepFrames bool) *replayGrouper {
	g := &replayGrouper{fallbackNow: fallbackNow, keepFrames: keepFrames, curIdx: -1}
	toSet := func(list []uint64) map[uint64]bool {
		if len(list) == 0 {
			return nil
		}
		m := make(map[uint64]bool, len(list))
		for _, n := range list {
			m[n] = true
		}
		return m
	}
	g.steers = toSet(rec.Steers)
	g.hidden = toSet(rec.Hidden)
	return g
}

// nextUserOrdinal numbers the next replayed user message, skipping ordinals of
// messages the replay is known to omit.
func (g *replayGrouper) nextUserOrdinal() uint64 {
	g.userSeq++
	for g.hidden[g.userSeq] {
		g.userSeq++
	}
	return g.userSeq
}

// userCount is the last native user-message ordinal: the replayed messages plus
// hidden ones recorded right after the last of them.
func (g *replayGrouper) userCount() uint64 {
	n := g.userSeq
	for g.hidden[n+1] {
		n++
	}
	return n
}

func (g *replayGrouper) closeCurrent(status runtime.TurnStatus, at time.Time) {
	if g.curIdx < 0 {
		return
	}
	g.groups[g.curIdx].explicitEnd = true
	g.groups[g.curIdx].endStatus = status
	g.groups[g.curIdx].endAt = at
}

func (g *replayGrouper) open(isUser bool, userSeq uint64, promptID string) {
	if promptID == "" {
		promptID = g.pendingHookPID
	}
	g.pendingHookPID = ""
	g.groups = append(g.groups, replayTurnGroup{isUser: isUser, userSeq: userSeq, promptID: promptID})
	g.curIdx = len(g.groups) - 1
}

func (g *replayGrouper) appendFrame(pf replayParsedFrame) {
	if g.keepFrames && g.curIdx >= 0 {
		g.groups[g.curIdx].frames = append(g.groups[g.curIdx].frames, pf)
	}
}

func (g *replayGrouper) add(msg rpcMessage) {
	if !isReplayGroupingFrame(msg) {
		return
	}
	var env sessionUpdateEnvelope
	if json.Unmarshal(msg.Params, &env) != nil {
		return
	}
	var hdr sessionUpdateHeader
	if json.Unmarshal(env.Update, &hdr) != nil || hdr.SessionUpdate == "" {
		return
	}
	var at time.Time
	if g.keepFrames {
		at = extractReplayTimestamp(env, g.fallbackNow)
	}
	pid := extractEnvelopePromptID(env)

	if msg.Method != "session/update" {
		switch hdr.SessionUpdate {
		case "hook_execution":
			if pid != "" {
				if g.curIdx < 0 {
					g.pendingHookPID = pid
				} else if g.groups[g.curIdx].promptID == "" {
					g.groups[g.curIdx].promptID = pid
				}
			}
		case "turn_completed":
			if g.curIdx >= 0 {
				var tc struct {
					StopReason string `json:"stop_reason"`
				}
				_ = json.Unmarshal(env.Update, &tc)
				if pid != "" && g.groups[g.curIdx].promptID == "" {
					g.groups[g.curIdx].promptID = pid
				}
				g.closeCurrent(mapStopReason(tc.StopReason), at)
				g.curIdx = -1
			}
			g.inUserRun = false
		}
		return
	}

	switch hdr.SessionUpdate {
	case "user_message_chunk":
		effPID := pid
		if effPID == "" && g.curIdx < 0 {
			effPID = g.pendingHookPID
		}
		class := classifyReplayUserChunk(env, effPID)
		start := !g.inUserRun || class != g.runClass
		if start {
			kind := class
			switch class {
			case replayMsgSynthetic:
				g.closeCurrent(runtime.TurnCompleted, at)
				g.open(false, 0, effPID)
			default:
				g.nextUserOrdinal()
				if (class == replayMsgSteer || g.steers[g.userSeq]) && g.curIdx >= 0 {
					kind = replayMsgSteer
				} else {
					kind = replayMsgUser
					g.closeCurrent(runtime.TurnCompleted, at)
					g.open(true, g.userSeq, effPID)
				}
			}
			g.inUserRun = true
			g.runClass = class
			g.runKind = kind
		} else if pid != "" && g.curIdx >= 0 && g.groups[g.curIdx].promptID == "" && g.runKind != replayMsgSteer {
			g.groups[g.curIdx].promptID = pid
		}
		g.appendFrame(replayParsedFrame{updateKind: hdr.SessionUpdate, env: env, at: at, msgKind: g.runKind, msgStart: start})

	case "agent_message_chunk", "agent_thought_chunk", "tool_call", "tool_call_update":
		if hdr.SessionUpdate == "agent_message_chunk" || hdr.SessionUpdate == "agent_thought_chunk" {
			var u chunkUpdate
			if json.Unmarshal(env.Update, &u) != nil || u.Content.Text == "" {
				return
			}
		}
		g.inUserRun = false
		if g.curIdx < 0 {
			g.open(false, 0, pid)
		} else if pid != "" && g.groups[g.curIdx].promptID == "" {
			g.groups[g.curIdx].promptID = pid
		}
		g.appendFrame(replayParsedFrame{updateKind: hdr.SessionUpdate, env: env, at: at})
	}
}

// groupReplayTurns partitions replayed frames into turns (see replayGrouper).
func groupReplayTurns(frames []rpcMessage, fallbackNow time.Time, rec sessionTurnRecord) []replayTurnGroup {
	g := newReplayGrouper(fallbackNow, rec, true)
	for _, msg := range frames {
		g.add(msg)
	}
	return g.groups
}

// countReplayUserTurns returns the number of user messages in a replay, i.e.
// the last native user-message ordinal, using the same rule as groupReplayTurns.
func countReplayUserTurns(frames []rpcMessage) uint64 {
	g := newReplayGrouper(time.Time{}, sessionTurnRecord{}, false)
	for _, msg := range frames {
		g.add(msg)
	}
	return g.userCount()
}

func coalesceReplayEvents(frames []rpcMessage, fallbackNow time.Time) []runtime.Event {
	return coalesceReplayEventsForSession(frames, fallbackNow, "")
}

func coalesceReplayEventsForSession(frames []rpcMessage, fallbackNow time.Time, sessionID string) []runtime.Event {
	return coalesceReplayEventsWithRecord(frames, fallbackNow, sessionID, sessionTurnRecord{})
}

// coalesceReplayEventsWithRecord normalizes replayed frames into canonical
// TurnStarted/Message/Thinking/Tool/TurnEnded events.
//
// Turn identity and append stability:
//   - User turns use TurnID "turn-<sessionID>-<n>" (or "hist-turn-<n>" with no
//     sessionID), n being the native user-message ordinal (see replayGrouper).
//     NativeAnchor carries the native promptId when present.
//   - Autonomous turns (synthetic prompts, or agent output with no user message,
//     e.g. Grok wakes) use "turn-<promptId>" when the promptId is known.
//   - Steers/interjections merged into a turn become MessageEvent{Interjection: true}.
//   - A TurnEndedEvent is emitted ONLY when the turn was closed by a following
//     user turn or an explicit turn_completed, never for the trailing turn, so
//     incremental ReadHistory cursors stay append-stable.
//
// rec is the live adapter's numbering record for the session (see newReplayGrouper).
func coalesceReplayEventsWithRecord(frames []rpcMessage, fallbackNow time.Time, sessionID string, rec sessionTurnRecord) []runtime.Event {
	groups := groupReplayTurns(frames, fallbackNow, rec)
	var (
		events      []runtime.Event
		seq         uint64
		autoTurnSeq uint64
	)

	for _, g := range groups {
		var turnID string
		nativeAnchor := g.promptID
		if g.isUser {
			if sessionID != "" {
				turnID = fmt.Sprintf("turn-%s-%d", sessionID, g.userSeq)
			} else {
				turnID = fmt.Sprintf("hist-turn-%d", g.userSeq)
			}
		} else {
			autoTurnSeq++
			if g.promptID != "" {
				turnID = "turn-" + g.promptID
			} else if sessionID != "" {
				turnID = fmt.Sprintf("turn-%s-auto-%d", sessionID, autoTurnSeq)
			} else {
				turnID = fmt.Sprintf("hist-auto-%d", autoTurnSeq)
			}
		}

		nextMeta := func(at time.Time) runtime.EventMeta {
			if at.IsZero() {
				at = fallbackNow
			}
			seq++
			return runtime.EventMeta{Seq: seq, At: at, TurnID: turnID}
		}

		var (
			turnStarted bool
			curKind     string
			curText     strings.Builder
			curAt       time.Time
			lastAt      = fallbackNow
			openTools   = map[string]openToolState{}
			closedTools = map[string]bool{}
		)

		ensureStarted := func(trigger runtime.TurnTrigger, prompt string, at time.Time) {
			if turnStarted {
				return
			}
			turnStarted = true
			ev := runtime.TurnStartedEvent{
				EventMeta:    nextMeta(at),
				Trigger:      trigger,
				Prompt:       prompt,
				NativeAnchor: nativeAnchor,
			}
			if trigger != runtime.TriggerUser && trigger != runtime.TriggerContinuation {
				ev.AgentInitiated = true
				ev.TriggerMessageID = g.promptID
				if tid, ok := strings.CutPrefix(g.promptID, "task-completed-"); ok {
					ev.TriggerTaskID = tid
				}
			}
			events = append(events, ev)
		}

		flush := func() {
			kind := curKind
			txt := boundString(curText.String(), maxTextBytes)
			at := curAt
			if at.IsZero() {
				at = lastAt
			}
			curKind = ""
			curText.Reset()
			curAt = time.Time{}

			switch kind {
			case "user":
				// Attachment-only prompts have no text but still open the user turn.
				ensureStarted(runtime.TriggerUser, txt, at)
				if txt != "" {
					events = append(events, runtime.MessageEvent{
						EventMeta: nextMeta(at),
						Role:      runtime.RoleUser,
						Text:      txt,
					})
				}
			case "steer":
				ensureStarted(runtime.TriggerContinuation, "", at)
				if txt != "" {
					events = append(events, runtime.MessageEvent{
						EventMeta:    nextMeta(at),
						Role:         runtime.RoleUser,
						Text:         txt,
						Interjection: true,
					})
				}
			case "synthetic":
				trigger := runtime.TriggerScheduled
				if strings.HasPrefix(g.promptID, "task-completed-") {
					trigger = runtime.TriggerBackgroundWake
				}
				ensureStarted(trigger, txt, at)
			case "assistant":
				if txt == "" {
					return
				}
				ensureStarted(runtime.TriggerContinuation, "", at)
				events = append(events, runtime.MessageEvent{
					EventMeta: nextMeta(at),
					Role:      runtime.RoleAssistant,
					Text:      txt,
				})
			case "thought":
				if txt == "" {
					return
				}
				ensureStarted(runtime.TriggerContinuation, "", at)
				events = append(events, runtime.ThinkingEvent{
					EventMeta: nextMeta(at),
					Text:      txt,
				})
			}
		}

		begin := func(kind string, at time.Time) {
			if curKind != kind {
				flush()
				curKind = kind
				curAt = at
			}
		}

		for _, pf := range g.frames {
			lastAt = pf.at
			switch pf.updateKind {
			case "user_message_chunk":
				kind := "user"
				switch pf.msgKind {
				case replayMsgSteer:
					kind = "steer"
				case replayMsgSynthetic:
					kind = "synthetic"
				}
				if pf.msgStart {
					flush()
				}
				begin(kind, pf.at)
				curText.WriteString(replayUserChunkText(pf.env))
			case "agent_message_chunk":
				var u chunkUpdate
				if json.Unmarshal(pf.env.Update, &u) == nil && u.Content.Text != "" {
					begin("assistant", pf.at)
					curText.WriteString(u.Content.Text)
				}
			case "agent_thought_chunk":
				var u chunkUpdate
				if json.Unmarshal(pf.env.Update, &u) == nil && u.Content.Text != "" {
					begin("thought", pf.at)
					curText.WriteString(u.Content.Text)
				}
			case "tool_call":
				var u toolCallPayload
				if json.Unmarshal(pf.env.Update, &u) != nil || u.ToolCallID == "" {
					continue
				}
				flush()
				ensureStarted(runtime.TriggerContinuation, "", pf.at)
				name := u.Name
				if name == "" {
					name = u.Title
				}
				kind := mapToolKind(u.Kind, name)
				fp, added, removed, diff := extractDiff(u.Content)
				if fp == "" && len(u.Locations) > 0 {
					fp = u.Locations[0].Path
				}
				inputJSON := string(u.RawInput)
				if inputJSON == "" {
					inputJSON = string(u.Args)
				}
				st := openToolState{
					ToolUseID: u.ToolCallID,
					ToolName:  name,
					ToolKind:  kind,
					Summary:   u.Title,
					FilePath:  fp,
					Diff:      boundString(diff, maxDiffBytes),
					Added:     added,
					Removed:   removed,
				}
				openTools[u.ToolCallID] = st
				delete(closedTools, u.ToolCallID)
				events = append(events, runtime.ToolStartedEvent{
					EventMeta:    nextMeta(pf.at),
					ToolUseID:    st.ToolUseID,
					ToolName:     st.ToolName,
					ToolKind:     st.ToolKind,
					Summary:      st.Summary,
					InputJSON:    boundString(inputJSON, maxToolOutputBytes),
					FilePath:     st.FilePath,
					LinesAdded:   st.Added,
					LinesRemoved: st.Removed,
					Diff:         st.Diff,
				})
				if u.Status == "completed" || u.Status == "failed" {
					// Agy replays finished tools as one tool_call frame carrying the result.
					delete(openTools, u.ToolCallID)
					closedTools[u.ToolCallID] = true
					out, exitCode := extractToolOutput(u)
					isErr := u.Status == "failed" || (exitCode != nil && *exitCode != 0)
					events = append(events, runtime.ToolCompletedEvent{
						EventMeta:               nextMeta(pf.at),
						ToolUseID:               u.ToolCallID,
						Output:                  boundString(out, maxToolOutputBytes),
						IsError:                 isErr,
						ExitCode:                exitCode,
						FilePath:                st.FilePath,
						LinesAdded:              st.Added,
						LinesRemoved:            st.Removed,
						Diff:                    st.Diff,
						StartedBackgroundTaskID: extractStartedBackgroundTaskID(u.RawOutput),
					})
				}
			case "tool_call_update":
				var u toolCallPayload
				if json.Unmarshal(pf.env.Update, &u) != nil || u.ToolCallID == "" {
					continue
				}
				if _, isOpen := openTools[u.ToolCallID]; !isOpen && closedTools[u.ToolCallID] {
					continue
				}
				flush()
				ensureStarted(runtime.TriggerContinuation, "", pf.at)
				fp, added, removed, diff := extractDiff(u.Content)
				if fp == "" && len(u.Locations) > 0 {
					fp = u.Locations[0].Path
				}
				prev, exists := openTools[u.ToolCallID]
				if !exists {
					name := u.Name
					if name == "" {
						name = u.Title
					}
					prev = openToolState{
						ToolUseID: u.ToolCallID,
						ToolName:  name,
						ToolKind:  mapToolKind(u.Kind, name),
						Summary:   u.Title,
					}
				}
				if u.Title != "" {
					prev.Summary = u.Title
				}
				if fp != "" {
					prev.FilePath = fp
				}
				if diff != "" {
					prev.Diff = boundString(diff, maxDiffBytes)
					prev.Added = added
					prev.Removed = removed
				}
				if !exists {
					events = append(events, runtime.ToolStartedEvent{
						EventMeta:    nextMeta(pf.at),
						ToolUseID:    prev.ToolUseID,
						ToolName:     prev.ToolName,
						ToolKind:     prev.ToolKind,
						Summary:      prev.Summary,
						FilePath:     prev.FilePath,
						LinesAdded:   prev.Added,
						LinesRemoved: prev.Removed,
						Diff:         prev.Diff,
					})
				}
				if u.Status == "completed" || u.Status == "failed" {
					delete(openTools, u.ToolCallID)
					closedTools[u.ToolCallID] = true
					out, exitCode := extractToolOutput(u)
					isErr := u.Status == "failed" || (exitCode != nil && *exitCode != 0)
					events = append(events, runtime.ToolCompletedEvent{
						EventMeta:               nextMeta(pf.at),
						ToolUseID:               u.ToolCallID,
						Output:                  boundString(out, maxToolOutputBytes),
						IsError:                 isErr,
						ExitCode:                exitCode,
						FilePath:                prev.FilePath,
						LinesAdded:              prev.Added,
						LinesRemoved:            prev.Removed,
						Diff:                    prev.Diff,
						StartedBackgroundTaskID: extractStartedBackgroundTaskID(u.RawOutput),
					})
				} else {
					openTools[u.ToolCallID] = prev
				}
			}
		}
		flush()

		if turnStarted && g.explicitEnd {
			endAt := g.endAt
			if endAt.IsZero() {
				endAt = lastAt
			}
			if len(openTools) > 0 {
				ids := make([]string, 0, len(openTools))
				for id := range openTools {
					ids = append(ids, id)
				}
				slices.Sort(ids)
				for _, id := range ids {
					t := openTools[id]
					events = append(events, runtime.ToolCompletedEvent{
						EventMeta: nextMeta(endAt),
						ToolUseID: t.ToolUseID,
						IsError:   true,
						Output:    "tool incomplete in history",
					})
				}
			}
			status := g.endStatus
			if status == "" {
				status = runtime.TurnCompleted
			}
			events = append(events, runtime.TurnEndedEvent{
				EventMeta: nextMeta(endAt),
				Status:    status,
			})
		}
	}
	return events
}
