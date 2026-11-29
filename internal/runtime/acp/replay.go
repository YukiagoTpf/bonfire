package acp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// History turn identity (runtime contract v4). Live TurnIDs are random
// (runtime.NewTurnID) and never match history; ReadHistory derives its own:
//
//	TurnID = "h:<promptId>" when the replayed turn carries a native promptId
//	(Grok), with NativeAnchor = promptId; otherwise "h:#<n>", n being the turn's
//	position in the replay (Agy has no per-turn ids), and the batch sets
//	HistoryBatch.UnstableAnchors so catch-up reloads the whole transcript.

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
	case isGrokWakePromptID(promptID):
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

// replayGrouper partitions replayed frames into turns.
//
// Turn boundaries:
//   - The first chunk of a user message closes any open turn (explicitEnd=true)
//     and opens a user turn, unless the message is a Grok interjection
//     (_meta.interjection) and a turn is open: then it is merged into that turn.
//     Agy replays its steers as plain user messages, so in history they open
//     turns of their own.
//   - A synthetic prompt closes any open turn and opens an autonomous turn.
//   - agent_message_chunk / agent_thought_chunk / tool_call / tool_call_update
//     with no open turn opens an autonomous turn.
//   - turn_completed closes the open turn with its stop_reason.
//   - hook_execution carries the promptId of the next turn when none is open.
type replayGrouper struct {
	fallbackNow    time.Time
	groups         []replayTurnGroup
	curIdx         int
	inUserRun      bool
	runClass       replayMsgKind // classification of the current user message
	runKind        replayMsgKind // effective kind (steers merged into a turn)
	pendingHookPID string
}

func newReplayGrouper(fallbackNow time.Time) *replayGrouper {
	return &replayGrouper{fallbackNow: fallbackNow, curIdx: -1}
}

func (g *replayGrouper) closeCurrent(status runtime.TurnStatus, at time.Time) {
	if g.curIdx < 0 {
		return
	}
	g.groups[g.curIdx].explicitEnd = true
	g.groups[g.curIdx].endStatus = status
	g.groups[g.curIdx].endAt = at
}

func (g *replayGrouper) open(isUser bool, promptID string) {
	if promptID == "" {
		promptID = g.pendingHookPID
	}
	g.pendingHookPID = ""
	g.groups = append(g.groups, replayTurnGroup{isUser: isUser, promptID: promptID})
	g.curIdx = len(g.groups) - 1
}

func (g *replayGrouper) appendFrame(pf replayParsedFrame) {
	if g.curIdx >= 0 {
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
	at := extractReplayTimestamp(env, g.fallbackNow)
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
				g.open(false, effPID)
			default:
				if class == replayMsgSteer && g.curIdx >= 0 {
					kind = replayMsgSteer
				} else {
					kind = replayMsgUser
					g.closeCurrent(runtime.TurnCompleted, at)
					g.open(true, effPID)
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
			g.open(false, pid)
		} else if pid != "" && g.groups[g.curIdx].promptID == "" {
			g.groups[g.curIdx].promptID = pid
		}
		g.appendFrame(replayParsedFrame{updateKind: hdr.SessionUpdate, env: env, at: at})
	}
}

// groupReplayTurns partitions replayed frames into turns (see replayGrouper).
func groupReplayTurns(frames []rpcMessage, fallbackNow time.Time) []replayTurnGroup {
	g := newReplayGrouper(fallbackNow)
	for _, msg := range frames {
		g.add(msg)
	}
	return g.groups
}

// coalesceReplayEvents is coalesceReplayHistory without the anchor flag.
func coalesceReplayEvents(frames []rpcMessage, fallbackNow time.Time) []runtime.Event {
	events, _ := coalesceReplayHistory(frames, fallbackNow)
	return events
}

// coalesceReplayHistory normalizes replayed frames into canonical
// TurnStarted/Message/Thinking/Tool/TurnEnded events.
//
// Turn identity (see the top of this file): "h:<promptId>" with NativeAnchor =
// promptId, else positional "h:#<n>". unstable reports that at least one turn has
// no promptId of its own (or repeats one), so positions identify it: the caller
// sets HistoryBatch.UnstableAnchors. Steers merged into a turn become
// MessageEvent{Interjection: true}. A TurnEndedEvent is emitted ONLY when the
// turn was closed by a following user turn or an explicit turn_completed, never
// for the trailing turn, so incremental ReadHistory cursors stay append-stable.
func coalesceReplayHistory(frames []rpcMessage, fallbackNow time.Time) (events []runtime.Event, unstable bool) {
	groups := groupReplayTurns(frames, fallbackNow)
	var seq uint64
	seenPID := make(map[string]bool, len(groups))

	for gi, g := range groups {
		var turnID, nativeAnchor string
		if g.promptID != "" && !seenPID[g.promptID] {
			seenPID[g.promptID] = true
			turnID, nativeAnchor = "h:"+g.promptID, g.promptID
		} else {
			turnID = fmt.Sprintf("h:#%d", gi+1)
			unstable = true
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
			toolStarts  = map[string]int{}
			closedTools = map[string]bool{}
		)

		startTool := func(ev runtime.ToolStartedEvent) {
			toolStarts[ev.ToolUseID] = len(events)
			events = append(events, ev)
		}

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
			if !g.isUser && trigger == runtime.TriggerContinuation && isGrokWakePromptID(g.promptID) {
				// A wake replayed as agent output only: the same turn live is a wake.
				trigger = grokWakeTurn(g.promptID, "").Trigger
			}
			ev.Trigger = trigger
			// As live: every turn the agent opened itself is AgentInitiated,
			// continuations and Grok's steer fallback turns (Trigger user) included.
			if trigger != runtime.TriggerUser || isGrokSteerFallback(g.promptID) {
				ev.AgentInitiated = true
				ev.TriggerTaskID = grokWakeTurn(g.promptID, "").TaskID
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
				// Same classification as the live turn (grokWakeTurn).
				ensureStarted(grokWakeTurn(g.promptID, "").Trigger, txt, at)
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
				startTool(runtime.ToolStartedEvent{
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
					delete(toolStarts, u.ToolCallID)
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
				before := prev
				prev = prev.withUpdate(u, fp, diff, added, removed)
				if !exists {
					startTool(runtime.ToolStartedEvent{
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
				} else if prev != before {
					// History cursors are event offsets. Enrich the start
					// in place so old cursors still point to the same item.
					i := toolStarts[u.ToolCallID]
					start := events[i].(runtime.ToolStartedEvent)
					start.ToolKind, start.Summary, start.FilePath = prev.ToolKind, prev.Summary, prev.FilePath
					start.Diff, start.LinesAdded, start.LinesRemoved = prev.Diff, prev.Added, prev.Removed
					events[i] = start
				}
				if u.Status == "completed" || u.Status == "failed" {
					delete(openTools, u.ToolCallID)
					delete(toolStarts, u.ToolCallID)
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
	return events, unstable
}
