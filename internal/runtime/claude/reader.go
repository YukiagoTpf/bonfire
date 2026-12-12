package claude

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// stderrKeep bounds the stderr tail kept for handshake and crash diagnostics.
const stderrKeep = 8 << 10

func (r *runner) readLoop() {
	for f := range r.tr.Frames() {
		if r.handleFrame(f) {
			return
		}
	}
	// Frames closed without an exit frame: the transport was detached (daemon restart or
	// update) or the holder connection dropped. The agent may still be running in its
	// holder, so nothing is settled; the session just closes on this side.
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.mu.Lock()
	r.detached = true
	closed := runtime.SessionClosedEvent{EventMeta: r.meta(r.host.Now(), ""), Reason: runtime.CloseDetached}
	r.mu.Unlock()
	r.deliver([]runtime.Event{closed})
	r.closeEvents()
	close(r.exited)
}

// handleFrame processes one frame and reports whether the session ended.
func (r *runner) handleFrame(f runtime.Frame) bool {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.mu.Lock()
	if f.Seq != 0 && f.Seq <= r.lastSeq {
		// Already processed before a daemon restart (holder replays from its last ack).
		r.mu.Unlock()
		return false
	}
	if f.Seq != 0 {
		r.lastSeq = f.Seq
	}
	var evs []runtime.Event
	var writes [][]byte
	var exit *runtime.ExitPayload
	switch f.Stream {
	case runtime.StreamStdout:
		data := append(slices.Clip(r.s.Tail), f.Data...)
		for {
			i := bytes.IndexByte(data, '\n')
			if i < 0 {
				break
			}
			ln := bytes.TrimSpace(data[:i])
			data = data[i+1:]
			if len(ln) == 0 {
				continue
			}
			e, w := r.handleLine(ln, f)
			evs = append(evs, e...)
			writes = append(writes, w...)
		}
		r.s.Tail = bytes.Clone(data)
		if len(r.s.Tail) == 0 {
			r.s.Tail = nil
		}
	case runtime.StreamStderr:
		r.stderr = append(r.stderr, f.Data...)
		if len(r.stderr) > stderrKeep {
			r.stderr = r.stderr[len(r.stderr)-stderrKeep:]
		}
		// Known noise: CLI diagnostics. Kept for logs, never shown in the conversation.
		raw := runtime.NewRawEvent(r.meta(f.At, ""), "claude:stderr", "", bytes.TrimSpace(f.Data))
		raw.Visible = false
		evs = append(evs, raw)
	case runtime.StreamExit:
		exit = &runtime.ExitPayload{}
		_ = json.Unmarshal(f.Data, exit)
		evs = append(evs, r.settleExit(*exit, f.At)...)
		r.s.Exit = r.exitRecordLocked(*exit)
	}
	r.mu.Unlock()
	for _, w := range writes {
		_ = r.tr.Write(context.Background(), w)
	}
	r.deliver(evs)
	r.sinceCheckpoint++
	if exit == nil {
		// One checkpoint per burst: when no further frame is waiting, or after a long run.
		if len(r.tr.Frames()) == 0 || r.sinceCheckpoint >= checkpointEvery {
			r.dispatched()
		}
		return false
	}
	r.dispatched() // the final checkpoint covers the exit frame and records the exit
	removeFile(staticPath(r.host, r.s.StaticKey))
	r.closeAfterExit(f.At)
	return true
}

// closeAfterExit sends the session-closed event recorded in the state and ends the
// event stream. Caller holds emitMu.
func (r *runner) closeAfterExit(at time.Time) {
	r.mu.Lock()
	x := r.s.Exit
	closed := runtime.SessionClosedEvent{EventMeta: r.meta(at, ""), Reason: x.Reason, ExitCode: x.Code, Err: x.Err, LostTasks: x.LostTasks}
	r.mu.Unlock()
	r.deliver([]runtime.Event{closed})
	r.closeEvents()
	close(r.exited)
}

// finishExited ends a runner attached from a checkpoint taken after the process exited:
// the exit frame was handled already, so nothing is settled again. A checkpoint first
// lets runtimeenv ack the exit frame and release the holder.
func (r *runner) finishExited() {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.mu.Lock()
	r.exitInfo = &runtime.ExitPayload{ExitCode: r.s.Exit.Code, Error: r.s.Exit.Err}
	r.mu.Unlock()
	removeFile(staticPath(r.host, r.s.StaticKey))
	r.dispatched()
	r.closeAfterExit(r.host.Now())
}

// checkpointEvery bounds how many frames a burst may cover before a checkpoint.
const checkpointEvery = 64

// handleLine maps one stdout line to canonical events. Caller holds mu.
func (r *runner) handleLine(raw []byte, f runtime.Frame) (evs []runtime.Event, writes [][]byte) {
	var l line
	if err := json.Unmarshal(raw, &l); err != nil || strings.TrimSpace(l.Type) == "" {
		return []runtime.Event{runtime.NewRawEvent(r.meta(f.At, ""), "claude:unparsed", "unparsed stdout line", raw)}, nil
	}
	at := f.At
	switch l.Type {
	case "control_response":
		var body controlResponseBody
		_ = json.Unmarshal(l.Response, &body)
		if ch, ok := r.waiters[body.RequestID]; ok {
			select {
			case ch <- body:
			default:
			}
		}
		// Anything else is the CLI echoing a response we wrote; nothing to show.
		return nil, nil
	case "control_request":
		return r.handleControlRequest(l, raw, at)
	case "control_cancel_request":
		for id, p := range r.s.Pending {
			if p.RequestID == l.RequestID {
				delete(r.s.Pending, id)
				return []runtime.Event{runtime.InteractionClosedEvent{EventMeta: r.meta(at, ""), ID: id, Reason: runtime.IxCancelled}}, nil
			}
		}
		return nil, nil
	case "keep_alive", "tool_progress", "tool_use_summary":
		return nil, nil // known noise
	case "command_lifecycle":
		return r.handleLifecycle(l, at), nil
	case "system":
		return r.handleSystem(l, raw, at), nil
	case "stream_event":
		return r.handleStream(l, at), nil
	case "assistant":
		return r.handleAssistant(l, raw, at), nil
	case "user":
		return r.handleUser(l, at), nil
	case "result":
		return r.handleResult(l, at), nil
	case "prompt_suggestion":
		return []runtime.Event{runtime.PromptSuggestionEvent{EventMeta: r.meta(at, ""), Text: l.Suggestion}}, nil
	case "rate_limit_event":
		if q, ok := quotaFrom(l.RateLimitInfo); ok {
			return []runtime.Event{runtime.SessionMetaEvent{EventMeta: r.meta(at, ""), Quotas: []runtime.Quota{q}}}, nil
		}
	case "conversation_reset":
		// /clear: the next system/init names the new session id.
		return nil, nil
	}
	return []runtime.Event{runtime.NewRawEvent(r.meta(at, l.ParentToolUseID), "claude:"+l.Type, clip(firstLine(l.Type), 120), raw)}, nil
}

func quotaFrom(info *rateLimitInfo) (runtime.Quota, bool) {
	if info == nil || info.Utilization == nil {
		return runtime.Quota{}, false
	}
	q := runtime.Quota{Agent: string(runtime.KindClaude), UsedPercent: *info.Utilization * 100}
	switch info.RateLimitType {
	case "five_hour":
		q.WindowMinutes = 300
	case "seven_day", "seven_day_opus", "seven_day_sonnet", "seven_day_overage_included":
		q.WindowMinutes = 7 * 24 * 60
	}
	if info.ResetsAt > 0 {
		q.ResetsAt = time.Unix(info.ResetsAt, 0).UTC()
	}
	return q, true
}

// --- turns ---

// startTurnLocked opens the current turn and returns its TurnStartedEvent.
func (r *runner) startTurnLocked(t *turnState, at time.Time, ev runtime.TurnStartedEvent) runtime.Event {
	r.s.Turn = t
	r.s.AutoPending = false
	ev.EventMeta = r.meta(at, "")
	return ev
}

// startOpenerLocked starts the turn our message opens. Caller checked no turn runs.
func (r *runner) startOpenerLocked(m *sentMsg, at time.Time) runtime.Event {
	if r.s.OpenerPending == m.UUID {
		r.s.OpenerPending = ""
	}
	m.State = "started"
	t := &turnState{ID: m.UUID, Opener: m.UUID}
	trig := runtime.TriggerUser
	if m.Trigger != "" {
		trig = m.Trigger
	}
	t.Trigger = trig
	return r.startTurnLocked(t, at, runtime.TurnStartedEvent{
		Trigger:      trig,
		ClientMsgID:  m.ClientMsgID,
		Prompt:       m.Text,
		Attachments:  m.Attachments,
		FromTeam:     m.FromTeam,
		NativeAnchor: m.UUID,
	})
}

// ensureAutoTurnLocked opens a turn the CLI started on its own (background task
// notification, scheduled wake-up) before the first content of that turn is mapped.
func (r *runner) ensureAutoTurnLocked(at time.Time, prompt, anchor string) []runtime.Event {
	if !r.s.AutoPending || r.s.Turn != nil {
		return nil
	}
	trig := runtime.TriggerContinuation
	taskID := ""
	switch {
	case strings.HasPrefix(prompt, "<task-notification>") || r.s.WakeTaskID != "":
		trig = runtime.TriggerBackgroundWake
		taskID = firstNonEmpty(xmlTag(prompt, "task-id"), r.s.WakeTaskID)
		if t := r.agentOrTask(taskID); t != nil && t.Task.Kind == runtime.BgAgent {
			prompt = t.Task.Description
		} else if s := firstNonEmpty(xmlTag(prompt, "summary"), r.s.WakeSummary); s != "" {
			prompt = s
		}
	case prompt != "" && r.s.Crons > 0:
		trig = runtime.TriggerScheduled
	}
	id := anchor
	if id == "" {
		// The holder id makes it unique for the session across processes: a resumed or
		// reopened session starts counting again, the same holder after Attach does not.
		id = fmt.Sprintf("auto-%s-%d", r.holderID, r.s.AutoSeq)
	}
	r.s.WakeTaskID, r.s.WakeSummary = "", ""
	t := &turnState{ID: id, Trigger: trig}
	return []runtime.Event{r.startTurnLocked(t, at, runtime.TurnStartedEvent{
		Trigger:        trig,
		AgentInitiated: true,
		TriggerTaskID:  taskID,
		Prompt:         prompt,
		NativeAnchor:   anchor,
	})}
}

func xmlTag(s, tag string) string {
	open, closeTag := "<"+tag+">", "</"+tag+">"
	i := strings.Index(s, open)
	if i < 0 {
		return ""
	}
	rest := s[i+len(open):]
	j := strings.Index(rest, closeTag)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:j])
}

func (r *runner) handleLifecycle(l line, at time.Time) []runtime.Event {
	m := r.s.Sent[l.CommandUUID]
	if m == nil {
		return nil
	}
	var evs []runtime.Event
	queueEv := func(st runtime.QueueState) {
		if m.When == runtime.WhenNowIfIdle {
			return
		}
		evs = append(evs, runtime.QueueEvent{
			EventMeta: r.meta(at, ""), MessageID: m.UUID, ClientMsgID: m.ClientMsgID,
			When: m.When, State: st, Text: m.Text, Attachments: m.Attachments,
		})
	}
	switch l.State {
	case "queued":
		if m.State == "sent" {
			m.State = "queued"
			queueEv(runtime.QueueQueued)
		}
	case "started":
		if m.State == "started" {
			return nil
		}
		m.State = "started"
		switch {
		case r.s.Turn != nil:
			// Read into the running turn at a tool boundary (steer, merged queue, or an
			// opener the CLI folded into a turn it had opened itself).
			if r.s.OpenerPending == m.UUID {
				r.s.OpenerPending = ""
			}
			queueEv(runtime.QueueStarted)
			evs = append(evs, runtime.MessageEvent{
				EventMeta: r.meta(at, ""), ItemID: m.UUID, Role: runtime.RoleUser, Text: m.Text,
				Attachments: m.Attachments, ClientMsgID: m.ClientMsgID, Interjection: true,
			})
		case r.s.OpenerPending == m.UUID:
			evs = append(evs, r.startOpenerLocked(m, at))
		default:
			// A steer that came after the turn's last tool boundary: the CLI opens a turn of
			// its own for it. It is the user's message, in a turn the agent opened.
			queueEv(runtime.QueueStarted)
			trig := runtime.TriggerUser
			nt := &turnState{ID: m.UUID, Opener: m.UUID, Trigger: trig}
			evs = append(evs, r.startTurnLocked(nt, at, runtime.TurnStartedEvent{
				Trigger: trig, AgentInitiated: true,
				ClientMsgID: m.ClientMsgID, Prompt: m.Text, Attachments: m.Attachments,
				FromTeam: m.FromTeam, NativeAnchor: m.UUID,
			}))
		}
	case "completed":
		if m.State == "started" {
			queueEv(runtime.QueueCompleted)
		}
		r.forgetSentLocked(m.UUID)
	case "cancelled", "discarded", "refused":
		prev := m.State
		r.forgetSentLocked(m.UUID)
		if r.s.OpenerPending == m.UUID {
			// Withdrawn before the CLI began reading it (stop right after send). The turn
			// Send promised is reported as cancelled, unless another turn is running.
			r.s.OpenerPending = ""
			if r.s.Turn == nil {
				evs = append(evs, r.startOpenerLocked(m, at))
				evs = append(evs, r.endTurnLocked(at, runtime.TurnCancelled, nil, nil)...)
			}
			return evs
		}
		if prev != "started" {
			queueEv(runtime.QueueState(l.State))
		}
	}
	return evs
}

func (r *runner) forgetSentLocked(uuid string) {
	delete(r.s.Sent, uuid)
	r.s.SentOrder = slices.DeleteFunc(r.s.SentOrder, func(s string) bool { return s == uuid })
}

// survivesLocked reports whether a card outlives the end of the main turn: it was
// opened outside any turn, or it belongs to a subagent running in the background.
func (r *runner) survivesLocked(p *pendingIx) bool {
	if p.Survives {
		return true
	}
	if p.AgentID == "" {
		return false // the main conversation's own card
	}
	// Only a subagent known to belong to this turn ends with it. A background subagent,
	// one started inside background work, or one whose place is unknown (an agent a
	// workflow or teammate started) keeps the CLI waiting for the answer.
	t := r.s.Tasks[p.AgentID]
	if t == nil || t.Shown {
		return true
	}
	bg := r.backgroundRootsLocked()
	if r.ownedByTurnLocked(t.Task.ToolUseID, bg) {
		return false
	}
	// A foreground subagent outlives a main turn only inside background work. One whose
	// card was already kept past a turn end, when no background work runs any more,
	// has no launcher left to wait on it (its notification and the CLI's withdrawal of
	// the request both missing).
	return !t.KeptPast || len(bg) > 0
}

// closeCardsLocked closes the pending cards that match, in opening order.
func (r *runner) closeCardsLocked(at time.Time, reason runtime.InteractionCloseReason, match func(*pendingIx) bool) []runtime.Event {
	var ps []*pendingIx
	for _, p := range r.s.Pending {
		if match(p) {
			ps = append(ps, p)
		}
	}
	slices.SortFunc(ps, func(a, b *pendingIx) int { return cmp.Or(cmp.Compare(a.Opened, b.Opened), strings.Compare(a.ID, b.ID)) })
	evs := make([]runtime.Event, 0, len(ps))
	for _, p := range ps {
		delete(r.s.Pending, p.ID)
		evs = append(evs, runtime.InteractionClosedEvent{EventMeta: r.meta(at, ""), ID: p.ID, Reason: reason})
	}
	return evs
}

// backgroundRootsLocked returns the tool calls that started background work still
// running (a background subagent's Agent call, a backgrounded command).
func (r *runner) backgroundRootsLocked() map[string]bool {
	roots := map[string]bool{}
	for _, t := range r.s.Tasks {
		if t.Running && t.Shown && t.Task.ToolUseID != "" {
			roots[t.Task.ToolUseID] = true
		}
	}
	return roots
}

// taskPlaceLocked places a task's own tool call when the task starts: under the call's
// parent when this runner saw the call, else under the Agent call of the subagent task
// that launched it (parent_task_id). Claude Code 2.1.325 forwards the messages of
// top-level subagents only, so calls a nested subagent makes (its own Agent calls and
// commands) are never seen and are placed through parent_task_id. With neither, the
// place is unknown: parent_task_id is absent for the main thread, but also for a
// teammate, an agent inside a workflow, or a launcher no longer tracked, and the main
// thread's own calls are always seen. spawn_depth and owned_by_subagent add nothing to
// this (they say whether a subagent launched it, not which one).
func (r *runner) taskPlaceLocked(l line) (parent string, linked bool) {
	if tc := r.s.Tools[l.ToolUseID]; tc != nil {
		return tc.Parent, true
	}
	if pt := r.s.Tasks[l.ParentTaskID]; l.ParentTaskID != "" && pt != nil && pt.Task.ToolUseID != "" {
		return pt.Task.ToolUseID, true
	}
	return "", false
}

// parentLocked returns the tool call id runs under ("" for the main conversation) and
// whether that is known: an open call's parent, or for a task's own call that already
// returned (or was never seen), the place recorded when the task started.
func (r *runner) parentLocked(id string) (string, bool) {
	if t := r.s.Tools[id]; t != nil {
		return t.Parent, true
	}
	if task := r.taskByToolLocked(id); task != nil && task.Linked {
		return task.Parent, true
	}
	return "", false
}

// firstOfLocked follows id and its parents and returns the first of roots it reaches,
// or "" when it reaches none (the main conversation, or a place not known).
func (r *runner) firstOfLocked(id string, roots map[string]bool) string {
	for i := 0; id != "" && i < 16; i++ {
		if roots[id] {
			return id
		}
		p, ok := r.parentLocked(id)
		if !ok {
			return ""
		}
		id = p
	}
	return ""
}

// underLocked reports whether tool call id is, or descends from, one of roots.
func (r *runner) underLocked(id string, roots map[string]bool) bool {
	return r.firstOfLocked(id, roots) != ""
}

// ownedByTurnLocked reports whether a tool call is part of the main turn: its parents
// reach the main conversation, through open calls and through the recorded places of
// subagent tasks whose calls returned. A call under background work, or under a parent
// whose place is not known, goes on after the turn.
func (r *runner) ownedByTurnLocked(id string, bg map[string]bool) bool {
	for i := 0; id != "" && i < 16; i++ {
		if bg[id] {
			return false
		}
		if r.s.Tools[id] == nil {
			if task := r.taskByToolLocked(id); task != nil && task.Shown {
				return false // background work
			}
		}
		parent, ok := r.parentLocked(id)
		if !ok {
			return false // never seen here and no launching task named: kept
		}
		if parent == "" {
			return true
		}
		id = parent
	}
	return false
}

// taskByToolLocked finds the task a tool call started.
func (r *runner) taskByToolLocked(toolUseID string) *taskState {
	for _, t := range r.s.Tasks {
		if t.Task.ToolUseID == toolUseID {
			return t
		}
	}
	return nil
}

// maxSettled is how many of the calls ended by this runner are kept at least, whatever
// the turn they ended in.
const maxSettled = 32

// settledLocked reports a tool call this runner ended itself and remembers it, so a
// result the CLI writes later is not a second completion. Claude Code 2.1.325 does
// write one for a stopped subagent's open calls it forwarded, after the subagent's
// task_notification (recorded); calls of nested subagents are never forwarded, and
// it fills in results for calls left open only when it rebuilds the conversation.
func (r *runner) settledLocked(at time.Time, id, output string) runtime.Event {
	parent := ""
	if t := r.s.Tools[id]; t != nil {
		parent = t.Parent
	}
	delete(r.s.Tools, id)
	r.s.Settled = append(r.s.Settled, id)
	return runtime.ToolCompletedEvent{EventMeta: r.meta(at, parent), ToolUseID: id, IsError: true, Output: output}
}

// settleRotateLocked runs at each turn end: calls ended before the previous turn end are
// forgotten (a late result comes within a turn), except the last maxSettled.
func (r *runner) settleRotateLocked() {
	drop := min(r.s.SettledPrev, max(0, len(r.s.Settled)-maxSettled))
	if drop > 0 {
		r.s.Settled = slices.Clone(r.s.Settled[drop:])
	}
	r.s.SettledPrev = len(r.s.Settled)
}

// settleTaskLocked ends what a finished task leaves behind: the open tool calls under
// its own call, and its foreground descendants (subagents and commands it launched,
// which cannot outlive it) with their cards. Background work it launched goes on.
func (r *runner) settleTaskLocked(at time.Time, task *taskState, output string) []runtime.Event {
	root := task.Task.ToolUseID
	if root == "" {
		return nil
	}
	stops := r.backgroundRootsLocked()
	stops[root] = true
	under := func(id string) bool { return r.firstOfLocked(id, stops) == root }
	var ids, descendants []string
	for id := range r.s.Tools {
		if id != root && under(id) {
			ids = append(ids, id)
		}
	}
	for id, t := range r.s.Tasks {
		if t != task && !t.Shown && t.Task.ToolUseID != "" && t.Task.ToolUseID != root && under(t.Task.ToolUseID) {
			descendants = append(descendants, id)
		}
	}
	sort.Strings(ids)
	sort.Strings(descendants)
	var evs []runtime.Event
	if len(descendants) > 0 {
		evs = append(evs, r.closeCardsLocked(at, runtime.IxExpired, func(p *pendingIx) bool { return slices.Contains(descendants, p.AgentID) })...)
	}
	for _, id := range ids {
		evs = append(evs, r.settledLocked(at, id, output))
	}
	for _, id := range descendants {
		if t := r.s.Tasks[id]; t.Task.Kind == runtime.BgAgent && t.Running {
			evs = append(evs, r.finishForegroundAgent(t, at, "", true))
		}
		r.forgetTaskLocked(id)
	}
	return evs
}

// endTurnLocked settles every open tool and card of the turn, then ends it. Work that
// outlives the turn (background agents and their cards) is left open.
func (r *runner) endTurnLocked(at time.Time, status runtime.TurnStatus, apiErr *runtime.APIError, usage *runtime.TurnUsage) []runtime.Event {
	var evs []runtime.Event
	ids := make([]string, 0, len(r.s.Tools))
	for id := range r.s.Tools {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	bg := r.backgroundRootsLocked()
	// Decided before anything is settled: whether a card or task outlives the turn
	// depends on the tool calls still open.
	var retained, expire []string
	pids := make([]string, 0, len(r.s.Pending))
	for id := range r.s.Pending {
		pids = append(pids, id)
	}
	sort.Strings(pids)
	for _, id := range pids {
		if r.survivesLocked(r.s.Pending[id]) {
			retained = append(retained, id)
		} else {
			expire = append(expire, id)
		}
	}
	// A foreground command or subagent ends with the turn unless it is known to run
	// inside background work. Forgetting one is only bookkeeping (it shows nowhere and
	// does not hold the process; its cards are decided above, and its notification
	// names its call), so an unknown place does not keep it.
	// A task whose card is kept is kept with it, so its notification can still end it
	// (and what it launched) and the card is weighed again at the next turn end.
	var endTasks []string
	for _, id := range r.s.TaskOrder {
		t := r.s.Tasks[id]
		if t == nil || t.Shown || r.underLocked(t.Task.ToolUseID, bg) {
			continue
		}
		if slices.ContainsFunc(retained, func(c string) bool { return r.s.Pending[c].AgentID == id }) {
			t.KeptPast = true
			continue
		}
		endTasks = append(endTasks, id)
	}
	owned := map[string]bool{}
	for _, id := range ids {
		owned[id] = r.ownedByTurnLocked(id, bg)
	}
	for _, id := range ids {
		if !owned[id] {
			continue // keeps running after the turn
		}
		if t := r.taskByToolLocked(id); t != nil && t.Shown && t.Task.Kind == runtime.BgAgent {
			continue // a late report can settle the background Agent call
		}
		evs = append(evs, r.settledLocked(at, id, "interrupted: the turn ended before this tool reported a result"))
	}
	for _, id := range endTasks {
		t := r.s.Tasks[id]
		if t.Task.Kind == runtime.BgAgent && t.Running {
			evs = append(evs, r.finishForegroundAgent(t, at, "", true))
		}
		r.forgetTaskLocked(id)
	}
	for _, id := range expire {
		evs = append(evs, runtime.InteractionClosedEvent{EventMeta: r.meta(at, ""), ID: id, Reason: runtime.IxExpired})
		delete(r.s.Pending, id)
	}
	r.settleRotateLocked()
	touchStatic(r.host, r.s.StaticKey) // a live session's static file is never aged out
	evs = append(evs, runtime.TurnEndedEvent{EventMeta: r.meta(at, ""), Status: status, Error: apiErr, Usage: usage, RetainedInteractionIDs: retained})
	if r.s.NoLifecycle {
		// No "completed" lifecycle will come for messages the turn read.
		for _, id := range slices.Clone(r.s.SentOrder) {
			if m := r.s.Sent[id]; m != nil && m.State == "started" {
				r.forgetSentLocked(id)
			}
		}
	}
	r.s.Turn = nil
	r.s.AutoPending = false
	clear(r.s.Blocks)
	close(r.turnEnded)
	r.turnEnded = make(chan struct{})
	return evs
}

func (r *runner) handleResult(l line, at time.Time) []runtime.Event {
	if l.ParentToolUseID != "" {
		return nil
	}
	var evs []runtime.Event
	evs = append(evs, r.ensureAutoTurnLocked(at, "", "")...)
	if r.s.Turn == nil && r.s.OpenerPending != "" && r.s.NoLifecycle {
		// Without message lifecycles a result is the only sign our message ran.
		if m := r.s.Sent[r.s.OpenerPending]; m != nil {
			evs = append(evs, r.startOpenerLocked(m, at))
		}
	}
	costDelta := l.TotalCostUSD - r.s.CostTotal
	if costDelta < 0 {
		costDelta = 0
	}
	if l.TotalCostUSD > 0 {
		r.s.CostTotal = l.TotalCostUSD
	}
	for _, mu := range l.ModelUsage {
		if mu.ContextWindow > r.s.ContextWindow || r.s.ContextWindow == 0 {
			r.s.ContextWindow = mu.ContextWindow
		}
	}
	if r.s.Turn == nil {
		// A result with no turn of ours (e.g. after a withdrawn opener): usage only.
		if costDelta > 0 {
			evs = append(evs, runtime.SessionMetaEvent{EventMeta: r.meta(at, ""), CostUSDDelta: costDelta})
		}
		return evs
	}
	usage := &runtime.TurnUsage{
		ContextTokens:    r.s.ContextTokens,
		ContextWindow:    r.s.ContextWindow,
		CostUSD:          costDelta,
		CostFromProvider: true,
	}
	if u := l.Usage; u != nil {
		usage.InputTokens = u.InputTokens
		usage.CachedInputTokens = u.CacheReadInputTokens
		usage.CacheWriteTokens = u.CacheCreationInputTokens
		usage.OutputTokens = u.OutputTokens
		if u.OutputTokensDetails != nil {
			usage.ReasoningTokens = u.OutputTokensDetails.ThinkingTokens
		}
	}
	status, apiErr := resultStatus(l, r.s.Turn.InterruptRequested)
	evs = append(evs, runtime.SessionMetaEvent{
		EventMeta: r.meta(at, ""), ContextTokens: r.s.ContextTokens, ContextWindow: r.s.ContextWindow, CostUSDDelta: costDelta,
	})
	evs = append(evs, r.endTurnLocked(at, status, apiErr, usage)...)
	return evs
}

// resultStatus judges a turn by is_error and terminal_reason. result.subtype stays
// "success" even for API errors (2.1.325), so it is never consulted.
func resultStatus(l line, interrupted bool) (runtime.TurnStatus, *runtime.APIError) {
	switch l.TerminalReason {
	case "aborted_streaming", "aborted_tools":
		return runtime.TurnInterrupted, nil
	}
	if !l.IsError {
		return runtime.TurnCompleted, nil
	}
	if interrupted {
		return runtime.TurnInterrupted, nil
	}
	return runtime.TurnFailed, classifyAPIError(l)
}

func classifyAPIError(l line) *runtime.APIError {
	e := &runtime.APIError{Kind: "other", Message: l.Result, GaveUp: true}
	if l.APIErrorStatus != nil {
		e.Status = uint32(*l.APIErrorStatus)
	}
	msg := strings.ToLower(l.Result)
	switch {
	case l.TerminalReason == "prompt_too_long" || strings.Contains(msg, "prompt is too long"):
		e.Kind = "context"
	case l.TerminalReason == "budget_exhausted":
		e.Kind = "billing"
	case e.Status == 401 || e.Status == 403 || needsLogin(l.Result) || strings.Contains(msg, "authentication") || strings.Contains(msg, "/login"):
		e.Kind = "auth"
	case e.Status == 402 || strings.Contains(msg, "credit balance"):
		e.Kind = "billing"
	case e.Status == 429 || strings.Contains(msg, "rate limit") || strings.Contains(msg, "usage limit"):
		e.Kind, e.Temporary = "rate_limit", true
	case e.Status == 529 || strings.Contains(msg, "overloaded"):
		e.Kind, e.Temporary = "overloaded", true
	case e.Status >= 500:
		e.Kind, e.Temporary = "server", true
	case e.Status == 400 || e.Status == 404 || e.Status == 413:
		e.Kind = "request"
	case strings.Contains(msg, "connection") || strings.Contains(msg, "econn") || strings.Contains(msg, "network") || strings.Contains(msg, "fetch failed") || strings.Contains(msg, "timed out"):
		e.Kind, e.Temporary = "network", true
	}
	return e
}

// --- system lines ---

func (r *runner) handleSystem(l line, raw []byte, at time.Time) []runtime.Event {
	switch l.Subtype {
	case "init":
		return r.handleInit(l, at)
	case "status":
		var evs []runtime.Event
		meta := runtime.SessionMetaEvent{}
		changed := false
		if l.Status != nil && *l.Status == "compacting" {
			on := true
			meta.Compacting, changed = &on, true
		} else if l.CompactResult != "" {
			off := false
			meta.Compacting, changed = &off, true
		}
		if l.PermissionMode != "" && l.PermissionMode != r.s.PermissionMode {
			r.s.PermissionMode = l.PermissionMode
			meta.PermissionMode, changed = l.PermissionMode, true
		}
		if changed {
			meta.EventMeta = r.meta(at, "")
			evs = append(evs, meta)
		}
		return evs
	case "compact_boundary":
		c := &runtime.Compaction{}
		if md := l.CompactMetadata; md != nil {
			c.Manual = md.Trigger == "manual"
			c.TokensBefore, c.TokensAfter, c.DurationMs = md.PreTokens, md.PostTokens, md.DurationMs
		}
		return []runtime.Event{runtime.NoticeEvent{EventMeta: r.meta(at, ""), NoticeKind: "compacted", Text: "context compacted", Compaction: c}}
	case "api_retry":
		e := &runtime.APIError{Kind: "network", Temporary: true}
		if l.ErrorStatus != nil {
			e.Status = uint32(*l.ErrorStatus)
			e.Kind = "server"
			if e.Status == 429 {
				e.Kind = "rate_limit"
			}
		}
		e.Message = fmt.Sprintf("retrying API request (attempt %d of %d)", l.Attempt, l.MaxRetries)
		if l.RetryDelayMs > 0 {
			t := at.Add(time.Duration(l.RetryDelayMs) * time.Millisecond)
			e.ResetAt = &t
		}
		return []runtime.Event{runtime.NoticeEvent{EventMeta: r.meta(at, ""), NoticeKind: "api_error", Text: e.Message, APIError: e}}
	case "task_started", "task_progress", "task_updated", "task_notification", "background_tasks_changed":
		return r.handleTask(l, at)
	case "session_title_changed":
		return []runtime.Event{runtime.SessionMetaEvent{EventMeta: r.meta(at, ""), Title: l.Title}}
	case "hook_started", "hook_response", "hook_progress", "thinking_tokens", "control_request_progress":
		return nil // known noise
	}
	summary := firstNonEmpty(clip(firstLine(l.Subtype), 120), "system")
	return []runtime.Event{runtime.NewRawEvent(r.meta(at, l.ParentToolUseID), "claude:system/"+l.Subtype, summary, raw)}
}

func (r *runner) handleInit(l line, at time.Time) []runtime.Event {
	var evs []runtime.Event
	if l.SessionID != "" && l.SessionID != r.s.Ref.NativeID {
		old := r.s.Ref
		r.s.Ref = runtime.SessionRef{Agent: runtime.KindClaude, NativeID: l.SessionID}
		ev := runtime.SessionBoundEvent{EventMeta: r.meta(at, ""), Ref: r.s.Ref, HistoryID: l.SessionID}
		if old.NativeID != "" {
			ev.ContinuedFrom = old.SessionID()
		}
		evs = append(evs, ev)
	}
	if r.s.PendingForkFile != "" && l.SessionID == r.s.Ref.NativeID {
		// The fork now exists in the CLI's own store.
		removeFile(r.s.PendingForkFile)
		r.s.PendingForkFile = ""
	}
	if !r.s.CapsChecked && len(l.Capabilities) > 0 {
		r.s.CapsChecked = true
		r.s.QuestionDismiss = slices.Contains(l.Capabilities, "ask_user_question_unanswered_v1")
		if !slices.Contains(l.Capabilities, "msg_lifecycle_v1") {
			r.s.NoLifecycle = true
			// Without message lifecycles steered input cannot be tracked.
			c := r.s.Caps
			c.Steer, c.SteerWithAttachments = false, false
			r.s.Caps = c
			evs = append(evs,
				runtime.SessionMetaEvent{EventMeta: r.meta(at, ""), Caps: &c},
				runtime.NoticeEvent{EventMeta: r.meta(at, ""), NoticeKind: "warning", Text: "This Claude Code does not report message lifecycles; sending while busy is disabled. Update Claude Code."})
		}
	}
	meta := runtime.SessionMetaEvent{}
	changed := false
	if l.Model != "" && l.Model != r.s.Model {
		r.s.Model, meta.Model, changed = l.Model, l.Model, true
	}
	if l.PermissionMode != "" && l.PermissionMode != r.s.PermissionMode {
		r.s.PermissionMode, meta.PermissionMode, changed = l.PermissionMode, l.PermissionMode, true
	}
	mcp := make([]runtime.McpServerStatus, 0, len(l.McpServers))
	var sig strings.Builder
	for _, s := range l.McpServers {
		mcp = append(mcp, runtime.McpServerStatus{Name: s.Name, Status: s.Status})
		sig.WriteString(s.Name + "=" + s.Status + ";")
	}
	if sig.String() != r.s.McpSig {
		r.s.McpSig = sig.String()
		meta.McpServers, changed = mcp, true
	}
	if changed {
		meta.EventMeta = r.meta(at, "")
		evs = append(evs, meta)
	}
	if cmds := r.mergeCommands(l.SlashCommands, l.Skills); cmds != nil {
		evs = append(evs, runtime.CommandsUpdatedEvent{EventMeta: r.meta(at, ""), Commands: cmds})
	}
	// system/init opens every turn, after the lifecycle "started" of the message that
	// opened it. With no turn of ours running, the CLI opened this one itself (a
	// background task finished, a scheduled wake-up): it is announced with its first
	// content, even while a message of ours waits behind it.
	if r.s.Turn == nil && !r.s.AutoPending {
		if m := r.s.Sent[r.s.OpenerPending]; m != nil && r.s.NoLifecycle {
			evs = append(evs, r.startOpenerLocked(m, at))
		} else {
			r.s.AutoPending = true
			r.s.AutoSeq++
		}
	}
	return evs
}

// mergeCommands rebuilds the command list from system/init names and the descriptions
// the initialize answer carried; it returns nil when nothing changed.
func (r *runner) mergeCommands(slash, skills []string) []runtime.Command {
	if slash == nil && skills == nil {
		return nil
	}
	sig := strings.Join(slash, ",") + "|" + strings.Join(skills, ",")
	if sig == r.s.CommandsSig {
		return nil
	}
	r.s.CommandsSig = sig
	seen := map[string]bool{}
	var out []runtime.Command
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		c := runtime.Command{Name: name, Kind: "builtin"}
		if d, ok := r.static.CommandDesc[name]; ok {
			c.Description = d
			c.Kind = commandKind(d)
		}
		if slices.Contains(skills, name) {
			c.Kind = "skill"
		}
		out = append(out, c)
	}
	for _, n := range slash {
		add(n)
	}
	for _, n := range skills {
		add(n)
	}
	r.static.Commands = out
	saveStatic(r.host, r.s.StaticKey, r.static)
	return out
}

func commandKind(desc string) string {
	switch {
	case strings.HasSuffix(desc, "(project)"), strings.HasSuffix(desc, "(user)"):
		return "custom"
	case strings.Contains(desc, "(plugin"):
		return "plugin"
	}
	return "builtin"
}

// --- background tasks ---

func taskKind(t string) runtime.BackgroundKind {
	switch t {
	case "local_agent":
		return runtime.BgAgent
	case "local_workflow":
		return runtime.BgWorkflow
	}
	return runtime.BgShell
}

func taskNoticeEnded(status, event string) bool {
	if status != "" {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(event), "[Monitor expired")
}

// taskEventText reads task_notification's event, a string (Monitor body). The
// same JSON key is an object on stream_event lines.
func taskEventText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func taskStatus(status string) (string, bool) {
	switch status {
	case "completed":
		return "completed", true
	case "failed", "error":
		return "failed", true
	case "killed", "stopped":
		return "stopped", true
	}
	return "running", false
}

func (r *runner) handleTask(l line, at time.Time) []runtime.Event {
	if l.Subtype == "background_tasks_changed" {
		return nil // derived from the per-task lines below
	}
	t := r.agentOrTask(l.TaskID)
	if l.ToolUseID != "" && l.TaskID != "" && l.TaskID != l.ToolUseID {
		if provisional := r.s.Tasks[l.ToolUseID]; provisional != nil && provisional.Task.Kind == runtime.BgAgent {
			r.forgetTaskLocked(l.ToolUseID)
			if t == nil {
				t = provisional
				r.s.Tasks[l.TaskID] = t
				r.s.TaskOrder = append(r.s.TaskOrder, l.TaskID)
			} else {
				t.Task.StartedAt = provisional.Task.StartedAt
				t.Task.Description = firstNonEmpty(t.Task.Description, provisional.Task.Description)
				t.Task.AgentType = firstNonEmpty(t.Task.AgentType, provisional.Task.AgentType)
				t.Task.AgentName = firstNonEmpty(t.Task.AgentName, provisional.Task.AgentName)
				t.Parent, t.Linked = provisional.Parent, provisional.Linked
			}
		}
	}
	if t == nil {
		if l.TaskID == "" {
			return nil
		}
		t = &taskState{TaskType: l.TaskType, Running: true}
		t.Task = runtime.BackgroundTask{TaskID: l.TaskID, Kind: taskKind(l.TaskType), State: "running", StartedAt: at}
		r.s.Tasks[l.TaskID] = t
		r.s.TaskOrder = append(r.s.TaskOrder, l.TaskID)
		r.trimTasksLocked()
	}
	if l.ToolUseID != "" {
		t.Task.ToolUseID = l.ToolUseID
	}
	t.Task.TaskID = l.TaskID
	t.Task.ParentTaskID = firstNonEmpty(l.ParentTaskID, t.Task.ParentTaskID)
	if l.Subtype == "task_progress" {
		t.Task.Progress = clip(l.Description, 512)
	} else if l.Description != "" {
		t.Task.Description = l.Description
	}
	if l.AgentType != "" {
		t.Task.AgentType = l.AgentType
	}
	if l.Usage != nil {
		t.Task.ToolUses = max(t.Task.ToolUses, l.Usage.ToolUses)
		t.Task.TotalTokens = max(t.Task.TotalTokens, l.Usage.TotalTokens)
	}
	hadReport := t.Task.Report != ""
	if t.Task.Kind == runtime.BgAgent && l.HandbackReport != nil && !hadReport {
		t.Task.Report = clip(l.HandbackReport.Text, 4<<10)
	}
	if t.Notified {
		evs := r.agentResult(t, at)
		if len(evs) != 0 || !hadReport && t.Task.Report != "" {
			return append(evs, runtime.BackgroundTaskEvent{EventMeta: r.meta(at, t.Parent), Task: t.taskUpdate()})
		}
		return nil
	}
	if len(l.WorkflowProgress) > 0 {
		t.Task.WorkflowProgress = workflowSteps(l.WorkflowProgress)
	}
	notify := false
	switch l.Subtype {
	case "task_started":
		// Where the task's own tool call sits: needed once that call has returned, or
		// when it was never seen.
		t.Parent, t.Linked = r.taskPlaceLocked(l)
		// A foreground command becomes a task after a few seconds; it is part of the turn,
		// not background work, until it is moved to the background.
		// A subagent run in the foreground (is_backgrounded false) belongs to its turn too.
		if l.IsBackgrounded != nil && *l.IsBackgrounded || l.IsBackgrounded == nil && t.TaskType != "local_bash" && t.TaskType != "" {
			t.Shown = true
		}
	case "task_updated":
		if p := l.Patch; p != nil {
			if p.IsBackgrounded != nil && *p.IsBackgrounded {
				t.Shown = true
			}
			if st, done := taskStatus(p.Status); done {
				t.Task.State, t.Running = st, false
				if p.EndTime > 0 {
					e := time.UnixMilli(p.EndTime).UTC()
					t.Task.EndedAt = &e
				}
			}
		}
	case "task_notification":
		if !taskNoticeEnded(l.statusText(), taskEventText(l.Event)) {
			// Intermediate Monitor event: keep the task running.
			if l.Summary != "" {
				t.Task.Summary = l.Summary
			}
			if t.Shown {
				return []runtime.Event{runtime.BackgroundTaskEvent{EventMeta: r.meta(at, l.ParentToolUseID), Task: t.taskUpdate()}}
			}
			return nil
		}
		st, _ := taskStatus(l.statusText())
		t.Task.State, t.Running = st, false
		if st == "running" {
			t.Task.State = "completed"
		}
		t.Task.IsError = t.Task.State == "failed"
		t.Task.Summary = firstNonEmpty(l.Summary, t.Task.Summary)
		if t.Task.EndedAt == nil {
			e := at
			t.Task.EndedAt = &e
		}
		notify = t.Shown && (t.Task.Kind != runtime.BgAgent || t.Task.Report == "" && t.Task.State != "completed")
		if t.Shown && (t.Task.Kind != runtime.BgAgent || !t.HandbackSeen) {
			// The CLI tells the model about it and may open a turn for it.
			r.s.WakeTaskID, r.s.WakeSummary = t.Task.TaskID, firstNonEmpty(l.Summary, t.Task.Description)
			if t.Task.Kind == runtime.BgAgent {
				r.s.WakeSummary = t.Task.Description
			}
		}
	}
	var evs []runtime.Event
	if r.s.PermissionMode == "bypassPermissions" && l.Subtype == "task_started" && l.TaskType == "local_bash" &&
		l.TaskID != "" && l.ToolUseID != "" {
		// A task is already executing. The tool_use proposal alone does not
		// establish that Claude went ahead without this answer.
		evs = r.closeCardsLocked(at, runtime.IxAnsweredLocally, func(p *pendingIx) bool {
			return p.Kind == runtime.InteractionPermission && p.AgentID == "" && p.ToolUseID == l.ToolUseID
		})
	}
	if l.Subtype == "task_notification" {
		// A subagent that finished no longer waits for any of its cards, and what it left
		// open ends with it, before the task itself is reported as ended (see
		// settledLocked, settleTaskLocked). Each task gets its own notification in
		// 2.1.325, nested ones included; this covers one that does not come. For a
		// stopped subagent's forwarded calls the CLI writes a generic rejection some
		// 15 ms after the notification (recorded); it is dropped, and the neutral text
		// below stands for it, with no timer in the reader.
		evs = append(evs, r.closeCardsLocked(at, runtime.IxExpired, func(p *pendingIx) bool { return p.AgentID == l.TaskID })...)
		if t.Task.ToolUseID == "" {
			t.Task.ToolUseID = l.ToolUseID
		}
		evs = append(evs, r.settleTaskLocked(at, t, "stopped with its subagent")...)
	}
	if t.Task.Kind == runtime.BgAgent {
		t.Task.Foreground = !t.Shown
		if !t.Running {
			evs = append(evs, r.agentResult(t, at)...)
		}
	}
	if t.Shown || t.Task.Kind == runtime.BgAgent {
		evs = append(evs, runtime.BackgroundTaskEvent{EventMeta: r.meta(at, l.ParentToolUseID), Task: t.taskUpdate(), NotifyInConversation: notify})
	}
	if l.Subtype == "task_notification" {
		// The notification is each task's last line (the status update comes before it),
		// so the task is forgotten here, shown or not.
		if t.Task.Kind == runtime.BgAgent {
			if t.Shown {
				delete(r.s.Tools, t.Task.ToolUseID)
			}
			t.Notified = true
			r.s.FinishedAgents = append(r.s.FinishedAgents, t)
			if len(r.s.FinishedAgents) > maxTasks {
				r.s.FinishedAgents = slices.Clone(r.s.FinishedAgents[1:])
			}
		}
		r.forgetTaskLocked(l.TaskID)
	}
	return evs
}

// maxTasks bounds the task table in case a task never gets its notification.
const maxTasks = 64

func (r *runner) forgetTaskLocked(id string) {
	delete(r.s.Tasks, id)
	r.s.TaskOrder = slices.DeleteFunc(r.s.TaskOrder, func(s string) bool { return s == id })
}

// trimTasksLocked drops the oldest finished tasks when the table is full.
func (r *runner) trimTasksLocked() {
	for i := 0; len(r.s.TaskOrder) > maxTasks && i < len(r.s.TaskOrder); {
		id := r.s.TaskOrder[i]
		if t := r.s.Tasks[id]; t == nil || !t.Running {
			r.forgetTaskLocked(id)
			continue
		}
		i++
	}
}

// statusText reads task_notification's status, which shares the JSON key with system/status.
func (l line) statusText() string {
	if l.Status == nil {
		return ""
	}
	return *l.Status
}

func workflowSteps(raw []json.RawMessage) []runtime.WorkflowStep {
	var out []runtime.WorkflowStep
	for _, r := range raw {
		var e struct {
			Type          string `json:"type"`
			Index         int    `json:"index"`
			Label         string `json:"label"`
			Title         string `json:"title"`
			AgentID       string `json:"agentId"`
			State         string `json:"state"`
			PhaseTitle    string `json:"phaseTitle"`
			ResultPreview string `json:"resultPreview"`
		}
		if json.Unmarshal(r, &e) != nil || e.Type != "workflow_agent" {
			continue
		}
		st := "running"
		switch e.State {
		case "done", "completed":
			st = "completed"
		case "failed", "error":
			st = "failed"
		case "queued", "pending":
			st = "pending"
		case "skipped":
			st = "skipped"
		}
		out = append(out, runtime.WorkflowStep{
			ID:     firstNonEmpty(e.AgentID, fmt.Sprintf("agent-%d", e.Index)),
			Name:   firstNonEmpty(e.Label, e.Title),
			Status: st,
			Detail: firstNonEmpty(e.ResultPreview, e.PhaseTitle),
		})
	}
	return out
}

// --- model output ---

func (r *runner) handleStream(l line, at time.Time) []runtime.Event {
	var ev streamEvent
	if json.Unmarshal(l.Event, &ev) != nil || ev.Type != "content_block_delta" || ev.Delta == nil {
		return nil // message/block start and stop frames carry nothing new
	}
	var evs []runtime.Event
	if l.ParentToolUseID == "" {
		evs = r.ensureAutoTurnLocked(at, "", "")
	}
	itemID := fmt.Sprintf("%s:%d", l.APIMessageID, ev.Index)
	switch ev.Delta.Type {
	case "text_delta":
		if ev.Delta.Text != "" {
			evs = append(evs, runtime.TextDeltaEvent{EventMeta: r.meta(at, l.ParentToolUseID), ItemID: itemID, Delta: ev.Delta.Text})
		}
	case "thinking_delta":
		if ev.Delta.Thinking != "" {
			evs = append(evs, runtime.ThinkingDeltaEvent{EventMeta: r.meta(at, l.ParentToolUseID), ItemID: itemID, Delta: ev.Delta.Thinking})
		}
	}
	return evs
}

func (r *runner) handleAssistant(l line, raw []byte, at time.Time) []runtime.Event {
	msg := l.Message
	if msg == nil {
		return []runtime.Event{runtime.NewRawEvent(r.meta(at, l.ParentToolUseID), "claude:assistant", "assistant", raw)}
	}
	var evs []runtime.Event
	parent := l.ParentToolUseID
	if parent == "" {
		evs = r.ensureAutoTurnLocked(at, "", "")
	}
	_, bs := msg.blocks()
	if msg.Model == "<synthetic>" {
		// Local command output (/context, /usage) or a CLI-made error message. API errors
		// are reported once, on the turn's result.
		for _, b := range bs {
			if b.Type == "text" && b.Text != "" && !strings.HasPrefix(b.Text, "API Error") {
				evs = append(evs, runtime.NoticeEvent{EventMeta: r.meta(at, parent), NoticeKind: "local_command", Text: b.Text})
			}
		}
		return evs
	}
	if parent == "" {
		if msg.Model != "" && msg.Model != r.s.Model {
			// The CLI names the model that produced this message. Plan mode
			// runs that turn on Opus even when the session was started with
			// another model (testdata/plan_approve.jsonl); after ExitPlanMode
			// it goes back to the session model.
			r.s.Model = msg.Model
			evs = append(evs, runtime.SessionMetaEvent{EventMeta: r.meta(at, ""), Model: msg.Model})
		}
		if c := msg.Usage.contextTokens(); c > 0 {
			r.s.ContextTokens = c
		}
	}
	mk := func() runtime.EventMeta {
		m := r.meta(at, parent)
		m.Source = "claude:" + l.UUID
		return m
	}
	for _, b := range bs {
		idx := r.s.Blocks[msg.ID]
		r.s.Blocks[msg.ID] = idx + 1
		itemID := fmt.Sprintf("%s:%d", msg.ID, idx)
		switch b.Type {
		case "text":
			if strings.TrimSpace(b.Text) != "" {
				evs = append(evs, runtime.MessageEvent{EventMeta: mk(), ItemID: itemID, Role: runtime.RoleAssistant, Text: b.Text})
			}
		case "thinking":
			if strings.TrimSpace(b.Thinking) != "" {
				evs = append(evs, runtime.ThinkingEvent{EventMeta: mk(), ItemID: itemID, Text: b.Thinking})
			}
		case "redacted_thinking":
			// Encrypted reasoning: nothing to show.
		case "tool_use":
			r.s.Tools[b.ID] = &openTool{Name: b.Name, Parent: parent}
			evs = append(evs, toolStarted(mk(), b, r.cwd))
			if task, ok := agentTask(b, at); ok && r.taskByToolLocked(b.ID) == nil {
				r.s.Tasks[b.ID] = &taskState{Task: task, TaskType: "local_agent", Shown: !task.Foreground, Running: true, Parent: parent, Linked: true}
				r.s.TaskOrder = append(r.s.TaskOrder, b.ID)
				r.trimTasksLocked()
				evs = append(evs, runtime.BackgroundTaskEvent{EventMeta: mk(), Task: task})
			}
			if b.Name == "TodoWrite" {
				if items := todoItems(b.Input); items != nil {
					evs = append(evs, runtime.TodoUpdatedEvent{EventMeta: mk(), Items: items})
				}
			}
		default:
			bb, _ := json.Marshal(b)
			summary := firstNonEmpty(clip(firstLine(b.Type), 120), "assistant block")
			evs = append(evs, runtime.NewRawEvent(mk(), "claude:assistant/"+b.Type, summary, bb))
		}
	}
	return evs
}

func (r *runner) handleUser(l line, at time.Time) []runtime.Event {
	parent := l.ParentToolUseID
	text, bs := l.Message.blocks()
	if _, ours := r.s.Sent[l.UUID]; l.IsReplay && ours {
		return nil // lifecycle frames already placed this message
	}
	prompt := historyPromptText(l.Message)
	source, taskID := classifyUser(prompt, l.Origin, hasHandback(l.Handback), l.IsSynthetic || l.IsMeta, func(id string) bool {
		t := r.agentOrTask(id)
		return t != nil && t.Task.Kind == runtime.BgAgent
	})
	switch source {
	case userInjected:
		if text := localCommandOutput(prompt); r.s.Turn != nil && text != "" {
			return []runtime.Event{runtime.NoticeEvent{EventMeta: r.meta(at, parent), NoticeKind: "local_command", Text: text}}
		}
		return nil
	case userPeer:
		return r.handleHandback(l, taskID, prompt, at)
	case userTaskNotice:
		if evs := r.ensureAutoTurnLocked(at, prompt, l.UUID); evs != nil {
			return evs
		}
		if taskID == "" || taskID == r.s.WakeTaskID {
			r.s.WakeTaskID, r.s.WakeSummary = "", ""
		}
		return nil
	}
	if l.IsReplay && prompt != "" && parent == "" {
		if evs := r.ensureAutoTurnLocked(at, prompt, l.UUID); evs != nil {
			return evs
		}
		return []runtime.Event{runtime.MessageEvent{EventMeta: r.meta(at, parent), ItemID: l.UUID, Role: runtime.RoleUser, Text: prompt, Interjection: r.s.Turn != nil}}
	}
	var evs []runtime.Event
	if parent == "" && (text != "" || prompt != "") {
		evs = r.ensureAutoTurnLocked(at, "", "")
	}
	if text != "" {
		return evs
	}
	for _, b := range bs {
		switch b.Type {
		case "tool_result":
			if slices.Contains(r.s.Settled, b.ToolUseID) {
				// Already reported as ended by this runner; one completion per call.
				evs = append(evs, r.closeCardsLocked(at, runtime.IxResolved, func(p *pendingIx) bool { return p.ToolUseID == b.ToolUseID })...)
				continue
			}
			out, images := contentText(b.Content)
			ev := runtime.ToolCompletedEvent{EventMeta: r.meta(at, parent), ToolUseID: b.ToolUseID, Output: clip(out, maxToolOutput), IsError: b.IsError}
			ev.Source = "claude:" + l.UUID
			if t := r.s.Tools[b.ToolUseID]; t != nil {
				switch t.Name {
				case "CronCreate", "ScheduleWakeup":
					if !b.IsError {
						r.s.Crons++
					}
				case "CronDelete":
					if !b.IsError && r.s.Crons > 0 {
						r.s.Crons--
					}
				}
			}
			task := r.taskByToolLocked(b.ToolUseID)
			if task == nil {
				for _, t := range r.s.FinishedAgents {
					if t.Task.ToolUseID == b.ToolUseID {
						task = t
						break
					}
				}
			}
			applyToolResult(&ev, l.ToolUseResult)
			// The CLI only runs or rejects a tool once its card is settled; a card still
			// open here was answered before a restart (or by a hook).
			evs = append(evs, r.closeCardsLocked(at, runtime.IxResolved, func(p *pendingIx) bool { return p.ToolUseID == b.ToolUseID })...)
			if asyncAgentReceipt(ev, task != nil && task.Task.Kind == runtime.BgAgent) {
				id := firstNonEmpty(ev.StartedBackgroundTaskID, task.Task.TaskID)
				if id != "" && (task.Task.TaskID != id || !task.Shown) {
					bg := true
					evs = append(evs, r.handleTask(line{Subtype: "task_started", TaskID: id, ToolUseID: b.ToolUseID, IsBackgrounded: &bg}, at)...)
				} else if !task.Shown {
					task.Shown, task.Task.Foreground = true, false
					evs = append(evs, runtime.BackgroundTaskEvent{EventMeta: r.meta(at, parent), Task: task.taskUpdate()})
				}
				delete(r.s.Tools, b.ToolUseID) // the task owns the outstanding result
				continue
			}
			delete(r.s.Tools, b.ToolUseID)
			if task != nil && task.Task.Kind == runtime.BgAgent {
				if task.Shown && !b.IsError {
					task.Task.Report = firstNonEmpty(task.Task.Report, clip(out, 4<<10))
					evs = append(evs, r.agentResult(task, at)...)
					evs = append(evs, runtime.BackgroundTaskEvent{EventMeta: r.meta(at, task.Parent), Task: task.taskUpdate()})
					continue
				}
				task.ResultEmitted = true
				evs = append(evs, r.finishForegroundAgent(task, at, out, b.IsError))
			}
			evs = append(evs, ev)
			for _, img := range images {
				if ie, ok := r.imageEvent(img, b.ToolUseID, at, parent); ok {
					evs = append(evs, ie)
				}
			}
		case "image":
			if ie, ok := r.imageEvent(b, "", at, parent); ok {
				evs = append(evs, ie)
			}
		}
	}
	return evs
}

func (r *runner) imageEvent(b block, toolUseID string, at time.Time, parent string) (runtime.Event, bool) {
	if b.Source == nil || b.Source.Type != "base64" {
		return nil, false
	}
	data, err := base64.StdEncoding.DecodeString(b.Source.Data)
	if err != nil {
		return nil, false
	}
	id, err := r.host.StoreBlob(b.Source.MediaType, data)
	if err != nil {
		return nil, false
	}
	return runtime.ImageEvent{EventMeta: r.meta(at, parent), Role: runtime.RoleAssistant, ToolUseID: toolUseID, Mime: b.Source.MediaType, BlobID: id, Size: uint64(len(data))}, true
}

// --- exit ---

func (r *runner) settleExit(ep runtime.ExitPayload, at time.Time) []runtime.Event {
	r.exitInfo = &ep
	var evs []runtime.Event
	settle := func() {
		status := runtime.TurnFailed
		if r.closingLocked() {
			status = runtime.TurnInterrupted
		}
		var apiErr *runtime.APIError
		if status == runtime.TurnFailed {
			apiErr = &runtime.APIError{Kind: "other", Message: exitMessage(ep, r.stderr)}
		}
		evs = append(evs, r.endTurnLocked(at, status, apiErr, nil)...)
	}
	evs = append(evs, r.ensureAutoTurnLocked(at, "", "")...)
	if r.s.Turn != nil {
		settle()
	}
	if m := r.s.Sent[r.s.OpenerPending]; m != nil {
		// Send reported a turn for this message; it ends with the process.
		evs = append(evs, r.startOpenerLocked(m, at))
		settle()
	}
	r.s.OpenerPending = ""
	ids := make([]string, 0, len(r.s.Tools))
	for id := range r.s.Tools {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		evs = append(evs, runtime.ToolCompletedEvent{EventMeta: r.meta(at, r.s.Tools[id].Parent), ToolUseID: id, IsError: true, Output: "session ended"})
		delete(r.s.Tools, id)
	}
	pids := make([]string, 0, len(r.s.Pending))
	for id := range r.s.Pending {
		pids = append(pids, id)
	}
	sort.Strings(pids)
	for _, id := range pids {
		evs = append(evs, runtime.InteractionClosedEvent{EventMeta: r.meta(at, ""), ID: id, Reason: runtime.IxSessionGone})
		delete(r.s.Pending, id)
	}
	for _, id := range r.s.SentOrder {
		if m := r.s.Sent[id]; m != nil && m.When != runtime.WhenNowIfIdle && m.State != "started" {
			evs = append(evs, runtime.QueueEvent{EventMeta: r.meta(at, ""), MessageID: m.UUID, ClientMsgID: m.ClientMsgID, When: m.When, State: runtime.QueueDiscarded, Text: m.Text})
		}
	}
	clear(r.s.Sent)
	r.s.SentOrder = nil
	return evs
}

// closedEventLocked is the final event after the process exited.
// exitRecordLocked describes how the process ended for the closing event.
func (r *runner) exitRecordLocked(ep runtime.ExitPayload) *exitRecord {
	var lost []runtime.BackgroundTask
	for _, id := range r.s.TaskOrder {
		if t := r.s.Tasks[id]; t != nil && t.Running && t.Shown {
			lost = append(lost, t.Task)
		}
	}
	reason := runtime.CloseNormal
	switch {
	case r.forcedLocked():
		reason = runtime.CloseKilled
	case r.closingLocked():
		reason = runtime.CloseNormal
	case ep.ExitCode != 0 || ep.Error != "":
		reason = runtime.CloseCrashed
	}
	x := &exitRecord{Reason: reason, Code: ep.ExitCode, Err: ep.Error, LostTasks: lost}
	if reason == runtime.CloseCrashed {
		x.Err = exitMessage(ep, r.stderr)
	}
	return x
}

func exitMessage(ep runtime.ExitPayload, stderr []byte) string {
	msg := fmt.Sprintf("claude exited (code %d)", ep.ExitCode)
	if ep.Error != "" {
		msg += ": " + ep.Error
	}
	if tail := strings.TrimSpace(string(stderr)); tail != "" {
		msg += "\n" + clip(tail, 2048)
	}
	return msg
}
