package pi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

const (
	handshakeTimeout = 30 * time.Second
	callTimeout      = 60 * time.Second
	abortTimeout     = 90 * time.Second
	closeTimeout     = 20 * time.Second
	closeGrace       = 600 * time.Millisecond
	eventBuffer      = 512
)

// turnState tracks one Pi turn (one assistant response plus its tool calls).
// Fields are exported because the struct is serialized into AdapterState so an
// Attach in the middle of a turn keeps attribution and usage.
type turnState struct {
	ID             string              `json:"id"`
	Trigger        runtime.TurnTrigger `json:"trigger"`
	AgentInitiated bool                `json:"agent_initiated"`
	ClientMsgID    string              `json:"client_msg_id"`
	Prompt         string              `json:"prompt"`
	TriggerMsgID   string              `json:"trigger_msg_id"`
	AssistantItem  string              `json:"assistant_item"`
	AssistantCount int                 `json:"assistant_count"`
	FirstUserSeen  bool                `json:"first_user_seen"`
	InTokens       uint64              `json:"in_tokens"`
	CachedTokens   uint64              `json:"cached_tokens"`
	CacheWrite     uint64              `json:"cache_write"`
	OutTokens      uint64              `json:"out_tokens"`
	ReasonTokens   uint64              `json:"reason_tokens"`
	ContextTokens  uint64              `json:"context_tokens"`
	CostUSD        float64             `json:"cost_usd"`
	CostFromProv   bool                `json:"cost_from_provider"`
	StopReason     string              `json:"stop_reason"`
	ErrMessage     string              `json:"err_message"`
	ToolSnapshot   map[string]string   `json:"tool_snapshot,omitempty"`
	// PromptUserIndex is the 0-based index of this turn's prompt among the user
	// messages of the session; forks resolve turns to Pi entries by that index.
	PromptUserIndex int `json:"prompt_user_index"`
	// EchoHash/EchoLen fingerprint the prompt text Pi stored once the message was
	// persisted (templates are expanded by then); forks verify the branch against it.
	EchoHash string `json:"echo_hash,omitempty"`
	EchoLen  int    `json:"echo_len,omitempty"`
	// EndUserIndex is how many user messages the branch held when the turn
	// settled. Fork(that turn) copies everything before this position, so a steer
	// injected after the final answer stays inside the turn.
	EndUserIndex int `json:"end_user_index,omitempty"`
}

// turnRecord remembers where a finished turn started so a later Fork/Rewind can
// name its Pi entry. It is bounded by maxTurnRecords.
type turnRecord struct {
	ID              string `json:"id"`
	PromptUserIndex int    `json:"prompt_user_index"`
	// EchoHash/EchoLen fingerprint the prompt text Pi stored (templates are expanded
	// by then). A later fork/rewind checks the branch entry against them instead of
	// trusting a stale index; only the fingerprint is kept so checkpoints stay small.
	EchoHash string `json:"echo_hash,omitempty"`
	EchoLen  int    `json:"echo_len,omitempty"`
	// EndUserIndex is how many user messages the branch held when the turn
	// settled: Fork(that turn) copies everything before it, so a steer Pi injected
	// after the final answer stays inside the turn.
	EndUserIndex int `json:"end_user_index,omitempty"`
}

// maxTurnRecords bounds the turn history kept in AdapterState; the per-session
// sidecar keeps the full map for other holders.
const (
	maxTurnRecords       = 256
	maxInlineTurnRecords = 16
)

// pendingPrompt is one client message accepted but not yet reflected by a turn.
type pendingPrompt struct {
	ID          string           `json:"id"`
	ClientMsgID string           `json:"client_msg_id"`
	Text        string           `json:"text"`
	When        runtime.TurnWhen `json:"when"`
}

// openInteraction is one live extension dialog awaiting a user answer. It is
// serialized into AdapterState so the card survives a daemon restart.
type openInteraction struct {
	ID       string            `json:"id"`
	NativeID string            `json:"native_id"`
	Kind     string            `json:"kind"` // select | confirm | input | editor
	Dialog   runtime.DialogReq `json:"dialog"`
	// Resolving marks an answer being written to Pi; duplicates are rejected
	// while it is set and it is cleared if the write fails.
	Resolving bool       `json:"resolving,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// adapterState is the Attach checkpoint stored in RunnerState.AdapterState.
type adapterState struct {
	Version      int                `json:"version"`
	Ref          runtime.SessionRef `json:"ref"`
	HistoryID    string             `json:"history_id"`
	EventSeq     uint64             `json:"event_seq"`
	CmdID        int                `json:"cmd_id"`
	LocalID      int                `json:"local_id"`
	TurnOrdinal  int                `json:"turn_ordinal"`
	Title        string             `json:"title"`
	Model        *modelInfo         `json:"model,omitempty"`
	Effort       string             `json:"effort"`
	ContextWin   uint64             `json:"context_window"`
	RunActive    bool               `json:"run_active"`
	AwaitingTurn bool               `json:"awaiting_turn"`
	Turn         *turnState         `json:"turn,omitempty"`
	Pending      []pendingPrompt    `json:"pending,omitempty"`
	Queue        []queuedItem       `json:"queue,omitempty"`
	Interactions []openInteraction  `json:"interactions,omitempty"`
	PendingLine  []byte             `json:"pending_line,omitempty"`
	OpenTools    []string           `json:"open_tools,omitempty"`
	UserItemSeq  int                `json:"user_item_seq"`
	ItemSeq      int                `json:"item_seq"`
	SteerTaken   []pendingPrompt    `json:"steer_taken,omitempty"`
	Turns        []turnRecord       `json:"turns,omitempty"`
	Handshaken   bool               `json:"handshaken,omitempty"`
	// Ended records that the process already exited, so an Attach from the final
	// checkpoint reports the original close reason instead of a detach.
	Ended        bool                `json:"ended,omitempty"`
	EndReason    runtime.CloseReason `json:"end_reason,omitempty"`
	EndExit      int                 `json:"end_exit_code,omitempty"`
	EndErr       string              `json:"end_error,omitempty"`
	ForkFileLate bool                `json:"fork_file_pending,omitempty"`
}

// queuedItem is one message Pi holds in its steering or follow-up queue.
type queuedItem struct {
	ID          string           `json:"id"`
	When        runtime.TurnWhen `json:"when"`
	Text        string           `json:"text"`
	ClientMsgID string           `json:"client_msg_id,omitempty"`
}

// Runner implements runtime.Runner for one Pi process.
type Runner struct {
	adapter  *Adapter
	host     runtime.Host
	tr       runtime.Transport
	holderID string
	// launcher and cwd are reused by helper processes (Fork) so they start the
	// same way this session did.
	launcher runtime.LauncherConfig
	cwd      string

	events   chan runtime.Event
	readDone chan struct{}

	writeMu  sync.Mutex
	sendMu   sync.Mutex // serializes event sequence assignment and delivery
	closeOne sync.Once
	// frameMu serializes whole-frame processing with out-of-band state changes
	// (Send, Respond, Reconfigure, Fork) and their checkpoints, so a checkpoint
	// never captures a half-applied frame.
	frameMu sync.Mutex

	mu           sync.Mutex
	nextCmdID    int
	nextLocalID  int
	pendingCalls map[string]chan responseMsg
	lineBuf      []byte
	lastSeq      uint64
	skipThrough  uint64
	closed       bool
	sawExit      bool
	exitForced   bool
	exitCode     int
	exitErr      string
	stderrRing   []string

	ref           runtime.SessionRef
	historyID     string
	title         string
	model         *modelInfo
	effort        string
	contextWindow uint64

	runActive     bool
	awaitingStart bool
	turn          *turnState
	turnOrdinal   int
	pending       []pendingPrompt
	queue         []queuedItem
	steerTaken    []pendingPrompt // steers injected into the running turn, in order
	awaitingClear bool
	openTools     map[string]bool
	userItemSeq   int
	itemSeq       int
	turnTag       string
	forkFileLate  bool
	ended         bool
	endReason     runtime.CloseReason
	endExit       int
	endErr        string
	handshakeDone bool
	turns         []turnRecord
	// deferredAnnounce holds cards that arrived while the handshake was still in
	// flight; they are announced once the session has a Ref.
	deferredAnnounce []string
	interactions     map[string]*openInteraction
	ixOrder          []string

	eventSeq uint64
}

func newRunner(a *Adapter, host runtime.Host, tr runtime.Transport, holderID string, req runtime.OpenReq) *Runner {
	r := &Runner{
		adapter:      a,
		host:         host,
		tr:           tr,
		holderID:     holderID,
		launcher:     req.Launcher,
		cwd:          req.Cwd,
		events:       make(chan runtime.Event, eventBuffer),
		readDone:     make(chan struct{}),
		pendingCalls: map[string]chan responseMsg{},
		interactions: map[string]*openInteraction{},
		openTools:    map[string]bool{},
	}
	if req.ResumeNativeID != "" {
		r.ref = runtime.SessionRef{Agent: runtime.KindPi, NativeID: req.ResumeNativeID}
	}
	r.turnTag = turnTagFor(holderID)
	return r
}

// restoreRunner rebuilds a Runner from a persisted checkpoint (Adapter.Attach).
func restoreRunner(a *Adapter, host runtime.Host, tr runtime.Transport, state runtime.RunnerState) (*Runner, error) {
	r := &Runner{
		adapter:      a,
		host:         host,
		tr:           tr,
		holderID:     state.HolderID,
		launcher:     state.Launcher,
		cwd:          state.Cwd,
		events:       make(chan runtime.Event, eventBuffer),
		readDone:     make(chan struct{}),
		pendingCalls: map[string]chan responseMsg{},
		interactions: map[string]*openInteraction{},
		openTools:    map[string]bool{},
		ref:          state.Ref,
		historyID:    state.HistoryID,
		turnTag:      turnTagFor(state.HolderID),
		lastSeq:      state.LastSeq,
		skipThrough:  state.LastSeq,
	}
	if len(state.AdapterState) == 0 {
		return nil, fmt.Errorf("pi: attach without adapter state: %w", runtime.ErrSessionClosed)
	}
	var st adapterState
	if err := json.Unmarshal(state.AdapterState, &st); err != nil {
		return nil, fmt.Errorf("pi: decode adapter state: %w", err)
	}
	r.eventSeq = st.EventSeq
	r.nextCmdID = st.CmdID
	r.nextLocalID = st.LocalID
	r.turnOrdinal = st.TurnOrdinal
	r.title = st.Title
	r.model = st.Model
	r.effort = st.Effort
	r.contextWindow = st.ContextWin
	r.runActive = st.RunActive
	r.awaitingStart = st.AwaitingTurn
	r.turn = st.Turn
	r.pending = st.Pending
	r.queue = st.Queue
	r.steerTaken = st.SteerTaken
	r.userItemSeq = st.UserItemSeq
	r.itemSeq = st.ItemSeq
	r.forkFileLate = st.ForkFileLate
	for _, id := range st.OpenTools {
		r.openTools[id] = true
	}
	if st.Ref.NativeID != "" {
		r.ref = st.Ref
	}
	if st.HistoryID != "" {
		r.historyID = st.HistoryID
	}
	if len(st.PendingLine) > 0 {
		r.lineBuf = append([]byte(nil), st.PendingLine...)
	}
	r.turns = st.Turns
	r.loadTurnSidecar()
	r.ended = st.Ended
	r.endReason = st.EndReason
	r.endExit = st.EndExit
	r.endErr = st.EndErr
	// An Attach only happens after a completed handshake.
	r.handshakeDone = true
	for i := range st.Interactions {
		ix := st.Interactions[i]
		ix.Resolving = false
		r.interactions[ix.ID] = &ix
		r.ixOrder = append(r.ixOrder, ix.ID)
	}
	if st.Ended {
		// The agent already exited before this daemon came back: report the original
		// close directly, without replaying settlements or reading frames.
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.SessionClosedEvent{EventMeta: m, Reason: st.EndReason, ExitCode: st.EndExit, Err: st.EndErr}
		})
		r.mu.Lock()
		// Mark closed before closing the channel: later Send/Fork calls must see a
		// closed runner, not a channel they could panic on.
		r.closed = true
		r.mu.Unlock()
		close(r.events)
		close(r.readDone)
		return r, nil
	}
	go r.expiryLoop()
	for _, id := range r.ixOrder {
		ix := r.interactions[id]
		r.announceInteraction(ix, ix.ExpiresAt)
	}
	go r.readLoop()
	return r, nil
}

// ---------------------------------------------------------------- interface

func (r *Runner) Ref() runtime.SessionRef {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ref
}

func (r *Runner) HolderID() string { return r.holderID }

func (r *Runner) Caps() runtime.Caps { return r.adapter.Caps() }

func (r *Runner) Events() <-chan runtime.Event { return r.events }

// State snapshots everything Attach needs. LastSeq is the highest frame seq
// whose bytes were turned into events.
func (r *Runner) State() runtime.RunnerState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stateLocked()
}

// stateLocked builds the checkpoint payload; the caller holds r.mu.
func (r *Runner) stateLocked() runtime.RunnerState {
	st := adapterState{
		Version:      1,
		Ref:          r.ref,
		HistoryID:    r.historyID,
		EventSeq:     r.eventSeq,
		CmdID:        r.nextCmdID,
		LocalID:      r.nextLocalID,
		TurnOrdinal:  r.turnOrdinal,
		Title:        r.title,
		Model:        r.model,
		Effort:       r.effort,
		ContextWin:   r.contextWindow,
		RunActive:    r.runActive,
		AwaitingTurn: r.awaitingStart,
		Turn:         r.turn,
		Pending:      append([]pendingPrompt(nil), r.pending...),
		Queue:        append([]queuedItem(nil), r.queue...),
		PendingLine:  append([]byte(nil), r.lineBuf...),
		Turns:        append([]turnRecord(nil), tailTurns(r.turns, maxInlineTurnRecords)...),
		Handshaken:   r.handshakeDone,
		Ended:        r.ended,
		EndReason:    r.endReason,
		EndExit:      r.endExit,
		EndErr:       r.endErr,
		UserItemSeq:  r.userItemSeq,
		ItemSeq:      r.itemSeq,
		SteerTaken:   append([]pendingPrompt(nil), r.steerTaken...),
		ForkFileLate: r.forkFileLate,
	}
	for id := range r.openTools {
		st.OpenTools = append(st.OpenTools, id)
	}
	sort.Strings(st.OpenTools)
	for _, id := range r.ixOrder {
		if ix, ok := r.interactions[id]; ok {
			st.Interactions = append(st.Interactions, *ix)
		}
	}
	activeTurn := ""
	if r.turn != nil {
		activeTurn = r.turn.ID
	}
	raw, _ := json.Marshal(st)
	return runtime.RunnerState{
		Version:      2,
		Ref:          r.ref,
		HolderID:     r.holderID,
		ActiveTurnID: activeTurn,
		LastSeq:      r.lastSeq,
		HistoryID:    r.historyID,
		AdapterState: raw,
	}
}

// ---------------------------------------------------------------- read loop

func (r *Runner) readLoop() {
	defer close(r.readDone)
	defer r.closeOne.Do(func() {
		r.mu.Lock()
		sawExit := r.sawExit
		r.mu.Unlock()
		if !sawExit {
			// The holder detached (daemon shutdown/update) or the connection
			// dropped: the agent may still be running. Nothing is settled and no
			// failure is invented; RuntimeEnv re-attaches from the last checkpoint.
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.SessionClosedEvent{EventMeta: m, Reason: runtime.CloseDetached}
			})
		}
		// Closing events under sendMu guarantees no emitter is mid-send.
		r.sendMu.Lock()
		r.mu.Lock()
		r.closed = true
		r.mu.Unlock()
		close(r.events)
		r.sendMu.Unlock()
	})

	for frame := range r.tr.Frames() {
		r.frameMu.Lock()
		r.handleFrame(frame)
		r.frameMu.Unlock()
	}
}

// handleFrame dispatches one holder frame. The caller holds frameMu for the whole
// frame, so a checkpoint emitted here covers a complete frame and an out-of-band
// checkpoint cannot interleave with one.
func (r *Runner) handleFrame(f runtime.Frame) {
	r.mu.Lock()
	skip := f.Seq <= r.skipThrough
	r.mu.Unlock()
	if skip {
		if f.Stream == runtime.StreamExit {
			// Replayed exit frame: the agent did exit, this runner just already
			// processed it. Report the close instead of falling through to detach.
			var payload runtime.ExitPayload
			if len(f.Data) > 0 {
				_ = json.Unmarshal(f.Data, &payload)
			}
			r.mu.Lock()
			r.sawExit = true
			r.mu.Unlock()
			r.emitClosedForReplay(payload)
		}
		return
	}

	switch f.Stream {
	case runtime.StreamStdout:
		r.consumeStdout(f.Data)
	case runtime.StreamStderr:
		r.appendStderr(string(f.Data))
	case runtime.StreamExit:
		// The final checkpoint covers the exit frame itself so RuntimeEnv can Ack
		// it before the session is reported closed.
		r.mu.Lock()
		r.sawExit = true
		if f.Seq > r.lastSeq {
			r.lastSeq = f.Seq
		}
		r.mu.Unlock()
		var payload runtime.ExitPayload
		if len(f.Data) > 0 {
			_ = json.Unmarshal(f.Data, &payload)
		}
		r.handleExit(payload)
		return
	}

	r.frameDispatched(f.Stream, f.Seq)
}

// frameDispatched closes out one frame after every event it produced has been
// queued. LastSeq only moves here, so a checkpoint taken concurrently still
// replays that frame instead of losing its tail.
//
// Every frame that produced events gets its own CheckpointEvent, which is what
// RuntimeEnv persists and acks; the exit frame's checkpoint is emitted by
// handleExit right before SessionClosedEvent.
func (r *Runner) frameDispatched(stream runtime.StreamID, seq uint64) {
	r.mu.Lock()
	if seq > r.lastSeq {
		r.lastSeq = seq
	}
	r.mu.Unlock()
	if stream == runtime.StreamExit {
		return
	}
	r.mu.Lock()
	ready := r.handshakeDone
	r.mu.Unlock()
	if !ready {
		// Frames that only feed the handshake are covered by the startup
		// checkpoint emitted at the end of handshake(), which already has the Ref.
		return
	}
	r.emitCheckpoint()
}

// emitClosedForReplay reports a close for an exit frame that was already processed
// before this runner attached; it never re-runs settlement.
func (r *Runner) emitClosedForReplay(payload runtime.ExitPayload) {
	reason := runtime.CloseCrashed
	switch {
	case payload.ExitCode == 0:
		reason = runtime.CloseNormal
	case payload.Error == "killed":
		reason = runtime.CloseKilled
	}
	r.mu.Lock()
	r.ended = true
	r.endReason = reason
	r.endExit = payload.ExitCode
	errText := payload.Error
	r.endErr = errText
	r.mu.Unlock()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionClosedEvent{EventMeta: m, Reason: reason, ExitCode: payload.ExitCode, Err: errText}
	})
}

// checkpoint serializes with frame processing and publishes a snapshot after an
// out-of-band state change (Send, Respond, Reconfigure, Rewind).
func (r *Runner) checkpoint() {
	r.frameMu.Lock()
	r.emitCheckpoint()
	r.frameMu.Unlock()
}

// emitCheckpoint publishes an immutable snapshot after all events of the frames
// it covers have been queued. The sequence number is assigned before the snapshot
// so State.EventSeq includes the checkpoint itself: a runner resumed from it then
// continues at the next number instead of reusing this one.
func (r *Runner) emitCheckpoint() {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.eventSeq++
	meta := runtime.EventMeta{Seq: r.eventSeq, At: r.host.Now()}
	state := r.stateLocked()
	r.mu.Unlock()
	r.events <- runtime.CheckpointEvent{EventMeta: meta, State: state}
}

func (r *Runner) consumeStdout(data []byte) {
	r.mu.Lock()
	buf := append(r.lineBuf, data...)
	r.mu.Unlock()

	for {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimSuffix(buf[:i], []byte("\r"))
		buf = buf[i+1:]
		if len(bytes.TrimSpace(line)) > 0 {
			r.handleLine(line)
		}
	}
	r.mu.Lock()
	r.lineBuf = append([]byte(nil), buf...)
	r.mu.Unlock()
}

func (r *Runner) appendStderr(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		if line == "" {
			continue
		}
		r.stderrRing = append(r.stderrRing, line)
		if len(r.stderrRing) > 50 {
			r.stderrRing = r.stderrRing[len(r.stderrRing)-50:]
		}
	}
}

// waitStderr waits briefly for stderr output: a Pi startup failure (for example
// an extension that fails to load) is reported as plain text, not as a record.
func (r *Runner) waitStderr(d time.Duration) string {
	deadline := time.After(d)
	for {
		if tail := r.stderrTail(); tail != "" {
			return tail
		}
		select {
		case <-r.readDone:
			return r.stderrTail()
		case <-deadline:
			return r.stderrTail()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (r *Runner) stderrTail() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.stderrRing, "\n")
}

// handleLine dispatches one complete stdout record.
func (r *Runner) handleLine(line []byte) {
	rec, err := decodeLine(line)
	if err != nil {
		r.emitRaw("pi:unparsed", string(line), line)
		return
	}
	if rec.typ() == "response" {
		if !r.deliverResponse(line) {
			r.handleStrayResponse(rec)
		}
		return
	}
	r.handleRecord(rec, line)
}

// deliverResponse routes a command response to its caller.
func (r *Runner) deliverResponse(line []byte) bool {
	var resp responseMsg
	if err := json.Unmarshal(line, &resp); err != nil {
		return false
	}
	r.mu.Lock()
	ch, ok := r.pendingCalls[resp.ID]
	if ok {
		delete(r.pendingCalls, resp.ID)
	}
	r.mu.Unlock()
	if !ok {
		return false
	}
	ch <- resp
	return true
}

// handleStrayResponse surfaces agent-side protocol complaints (a parse failure
// carries no request id, so it never reaches a pending call).
func (r *Runner) handleStrayResponse(rec record) {
	if rec.str("command") == "parse" && !rec.boolean("success") {
		r.emitNotice("warning", "Pi could not parse a command: "+rec.str("error"), true)
	}
}

func (r *Runner) handleExit(payload runtime.ExitPayload) {
	reason := runtime.CloseCrashed
	switch {
	case payload.ExitCode == 0:
		reason = runtime.CloseNormal
	case payload.Error == "killed":
		reason = runtime.CloseKilled
	}
	r.mu.Lock()
	// A Close(true) request marks the exit as intentional.
	if r.exitForced {
		reason = runtime.CloseKilled
	}
	r.exitCode = payload.ExitCode
	if payload.Error != "" && r.exitErr == "" {
		r.exitErr = payload.Error
	}
	if tail := strings.Join(r.stderrRing, "\n"); tail != "" && r.exitErr == "" && reason != runtime.CloseNormal {
		r.exitErr = tail
	}
	r.runActive = false
	hadPending := r.awaitingStart
	r.awaitingStart = false
	turn := r.turn
	r.turn = nil
	pendingText, pendingClientMsgID := "", ""
	if hadPending && turn == nil && len(r.pending) > 0 {
		pendingText = r.pending[0].Text
		pendingClientMsgID = r.pending[0].ClientMsgID
		r.pending = r.pending[1:]
	}
	r.mu.Unlock()

	switch {
	case turn != nil:
		r.settleTurn(turn, runtime.TurnInterrupted, &runtime.APIError{Kind: "network", Message: "pi exited before the turn finished", GaveUp: true})
	case hadPending:
		// The prompt was accepted but no turn started: report the pair so the
		// conversation is not left with an unmatched user message.
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.TurnStartedEvent{EventMeta: m, Trigger: runtime.TriggerUser, ClientMsgID: pendingClientMsgID, Prompt: pendingText}
		})
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.TurnEndedEvent{
				EventMeta: m,
				Status:    runtime.TurnFailed,
				Error:     &runtime.APIError{Kind: "network", Message: "pi exited before the turn started", GaveUp: true},
			}
		})
		r.settleOpenTools()
	default:
		r.settleOpenTools()
	}
	r.closeInteractions(runtime.IxSessionGone)
	r.mu.Lock()
	errText := r.exitErr
	r.ended = true
	r.endReason = reason
	r.endExit = payload.ExitCode
	r.endErr = errText
	r.mu.Unlock()
	r.emitCheckpoint()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionClosedEvent{
			EventMeta: m,
			Reason:    reason,
			ExitCode:  payload.ExitCode,
			Err:       errText,
		}
	})
}

// ---------------------------------------------------------------- commands

// call writes one command and waits for its response.
func (r *Runner) call(ctx context.Context, typ string, args map[string]any, timeout time.Duration) (json.RawMessage, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, runtime.ErrSessionClosed
	}
	r.nextCmdID++
	num := r.nextCmdID
	id := fmt.Sprintf("bonfire-%d", num)
	ch := make(chan responseMsg, 1)
	r.pendingCalls[id] = ch
	r.mu.Unlock()

	payload, err := command(id, typ, args)
	if err != nil {
		return nil, err
	}
	r.writeMu.Lock()
	err = r.tr.Write(ctx, payload)
	r.writeMu.Unlock()
	if err != nil {
		r.mu.Lock()
		delete(r.pendingCalls, id)
		// A write that never landed must not consume a command id: the next command
		// reuses it, so a retry looks exactly like the first attempt on the wire.
		if r.nextCmdID == num {
			r.nextCmdID--
		}
		r.mu.Unlock()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		if r.isClosed() {
			return nil, runtime.ErrSessionClosed
		}
		return nil, fmt.Errorf("pi: write %s: %w", typ, err)
	}
	if timeout <= 0 {
		timeout = callTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case resp := <-ch:
		if !resp.Success {
			return nil, fmt.Errorf("pi: %s: %s", typ, resp.Error)
		}
		return resp.Data, nil
	case <-r.readDone:
		return nil, fmt.Errorf("pi: %s: %w (%s)", typ, runtime.ErrSessionClosed, r.stderrTail())
	case <-ctx.Done():
		r.mu.Lock()
		delete(r.pendingCalls, id)
		r.mu.Unlock()
		return nil, ctx.Err()
	case <-timer.C:
		r.mu.Lock()
		delete(r.pendingCalls, id)
		r.mu.Unlock()
		return nil, fmt.Errorf("pi: %s timed out after %s", typ, timeout)
	}
}

func (r *Runner) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// handshake performs the synthetic handshake: Pi sends nothing on start, so the
// first command doubles as the readiness probe.
func (r *Runner) handshake(ctx context.Context) error {
	go r.expiryLoop()
	go r.readLoop()
	data, err := r.call(ctx, cmdGetState, nil, handshakeTimeout)
	if err != nil {
		// Startup failures arrive as plain-text stderr, so give the reader a
		// moment to collect it before reporting.
		if tail := r.waitStderr(300 * time.Millisecond); tail != "" {
			return fmt.Errorf("pi: handshake failed: %w; stderr: %s", err, tail)
		}
		return fmt.Errorf("pi: handshake failed: %w", err)
	}
	var st stateData
	if err := json.Unmarshal(data, &st); err != nil {
		return fmt.Errorf("pi: decode get_state: %w", err)
	}
	r.applyState(st)
	r.seedUserCounter()
	r.loadTurnSidecar()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.SessionBoundEvent{EventMeta: m, Ref: r.Ref(), HistoryID: r.historyID}
	})
	r.emit(func(m runtime.EventMeta) runtime.Event {
		meta := r.snapshotMeta()
		meta.EventMeta = m
		return meta
	})
	r.frameMu.Lock()
	r.mu.Lock()
	r.handshakeDone = true
	deferred := r.deferredAnnounce
	r.deferredAnnounce = nil
	r.mu.Unlock()
	for _, id := range deferred {
		if ix := r.interactionByID(id); ix != nil {
			r.announceInteraction(ix, ix.ExpiresAt)
		}
	}
	// Startup checkpoint: the handshake frame's events are all on the wire.
	r.emitCheckpoint()
	r.frameMu.Unlock()
	return nil
}

// verifyRestoredTurn clears a stale "a prompt was accepted" flag. A checkpoint can
// land between registering a Send and Pi starting the turn, or after a handled
// command; asking Pi what it is actually doing avoids a session that reports
// ErrTurnBusy forever.
func (r *Runner) verifyRestoredTurn(ctx context.Context) {
	r.mu.Lock()
	suspect := r.awaitingStart && r.turn == nil
	r.mu.Unlock()
	if !suspect {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	raw, err := r.call(probeCtx, cmdGetState, nil, handshakeTimeout)
	if err != nil {
		return
	}
	var st stateData
	if err := json.Unmarshal(raw, &st); err != nil {
		return
	}
	if st.IsStreaming {
		return
	}
	r.frameMu.Lock()
	r.mu.Lock()
	changed := r.awaitingStart && r.turn == nil
	if changed {
		r.awaitingStart = false
		r.pending = nil
	}
	r.mu.Unlock()
	if changed {
		r.emitCheckpoint()
	}
	r.frameMu.Unlock()
}

// seedUserCounter aligns the prompt counter with the branch that already exists,
// so a resumed (or imported) session resolves its turns against the right file
// positions instead of restarting at zero.
func (r *Runner) seedUserCounter() {
	branch, err := r.branch()
	if err != nil {
		return
	}
	r.mu.Lock()
	n := countUserMessages(branch)
	r.userItemSeq = n
	// Item ids must not restart at u1 in a resumed session.
	if r.itemSeq < n {
		r.itemSeq = n
	}
	r.mu.Unlock()
}

// applyState stores the parts of get_state Bonfire tracks.
func (r *Runner) applyState(st stateData) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st.SessionID != "" {
		r.ref = runtime.SessionRef{Agent: runtime.KindPi, NativeID: st.SessionID}
	}
	if st.SessionFile != "" {
		r.historyID = st.SessionFile
	}
	if st.SessionName != "" {
		r.title = st.SessionName
	}
	if st.Model != nil {
		r.model = st.Model
		r.contextWindow = st.Model.ContextWindow
	}
	if st.ThinkingLevel != "" {
		r.effort = st.ThinkingLevel
	}
	r.runActive = st.IsStreaming
	r.awaitingStart = st.IsStreaming
}

// snapshotMeta builds the current session metadata event payload.
func (r *Runner) snapshotMeta() runtime.SessionMetaEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	ev := runtime.SessionMetaEvent{Title: r.title, Effort: r.effort, ContextWindow: r.contextWindow}
	if r.model != nil {
		ev.Model = r.model.qualID()
		ev.Efforts = r.model.efforts()
	}
	return ev
}

// ---------------------------------------------------------------- emits

func (r *Runner) emit(build func(meta runtime.EventMeta) runtime.Event) {
	r.sendMu.Lock()
	defer r.sendMu.Unlock()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.eventSeq++
	meta := runtime.EventMeta{Seq: r.eventSeq, At: r.host.Now()}
	r.mu.Unlock()
	r.events <- build(meta)
}

func isTerminal(ev runtime.Event) bool {
	_, ok := ev.(runtime.SessionClosedEvent)
	return ok
}

// emitMetaPatch emits a SessionMetaEvent that starts from the current session
// snapshot and applies mutate, so an update to one field never blanks another.
func (r *Runner) emitMetaPatch(mutate func(*runtime.SessionMetaEvent)) {
	ev := r.snapshotMeta()
	mutate(&ev)
	r.emit(func(m runtime.EventMeta) runtime.Event {
		ev.EventMeta = m
		return ev
	})
}

func (r *Runner) emitNotice(kind, text string, isErr bool) {
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.NoticeEvent{EventMeta: m, NoticeKind: kind, Text: text, IsError: isErr}
	})
}

func (r *Runner) emitRaw(rawType, summary string, payload []byte) {
	r.emit(func(m runtime.EventMeta) runtime.Event {
		ev := runtime.NewRawEvent(m, rawType, summary, payload)
		return ev
	})
}

// emitRawNoise reports an explicitly known-noise record (never visible).
func (r *Runner) emitRawNoise(rawType string, payload []byte) {
	r.emit(func(m runtime.EventMeta) runtime.Event {
		ev := runtime.NewRawEvent(m, rawType, "", payload)
		ev.Visible = false
		return ev
	})
}

// ---------------------------------------------------------------- event mapping

// knownNoise lists wire records that carry no conversation state worth showing:
// extension UI chrome and Pi-internal bookkeeping.
var knownNoise = map[string]bool{
	"pi:entry_appended":  true,
	"pi:setStatus":       true,
	"pi:setWidget":       true,
	"pi:setTitle":        true,
	"pi:set_editor_text": true,
	"pi:session_closed":  true,
}

// handleRecord maps one agent record onto canonical events.
func (r *Runner) handleRecord(rec record, raw []byte) {
	switch rec.typ() {
	case evtAgentStart:
		r.mu.Lock()
		r.runActive = true
		open := r.turn == nil
		r.mu.Unlock()
		if open {
			// A retry re-enters here with the turn still open; that must not
			// produce a second TurnStarted.
			r.openTurn()
		}
	case evtTurnStart:
		// Internal Pi turn boundary (one assistant response plus its tool call);
		// the hub turn stays open until agent_settled.
	case evtTurnEnd:
		r.noteTurnProgress(r.recMessage(rec))
	case evtAgentEnd:
		// Low-level run boundary; retries and queued turns may still follow.
	case evtAgentSettled:
		r.settleAgent(rec.boolean("aborted"))
	case evtMessageStart:
		r.startMessage(r.recMessage(rec))
	case evtMessageUpdate:
		r.updateMessage(rec)
	case evtMessageEnd:
		r.endMessage(r.recMessage(rec))
	case evtToolStart:
		r.toolStarted(rec)
	case evtToolUpdate:
		r.toolUpdated(rec)
	case evtToolEnd:
		r.toolCompleted(rec)
	case evtQueueUpdate:
		r.queueChanged(rec.strings("steering"), rec.strings("followUp"))
	case evtSessionInfo:
		name := rec.str("name")
		r.mu.Lock()
		r.title = name
		r.mu.Unlock()
		r.emitMetaPatch(func(ev *runtime.SessionMetaEvent) { ev.Title = name })
	case evtThinkingLevel:
		level := rec.str("level")
		r.mu.Lock()
		r.effort = level
		r.mu.Unlock()
		r.emitMetaPatch(func(ev *runtime.SessionMetaEvent) { ev.Effort = level })
	case evtCompactionStart:
		r.compactionStart(rec)
	case evtCompactionEnd:
		r.compactionEnd(rec)
	case evtAutoRetryStart:
		r.autoRetry(rec, true)
	case evtAutoRetryEnd:
		r.autoRetry(rec, false)
	case evtExtensionError:
		r.emitNotice("extension", fmt.Sprintf("extension error in %s: %s", rec.str("event"), rec.str("error")), true)
	case evtExtensionUI:
		r.extensionUI(rec)
	case cmdBashUpdate:
		r.bashUpdate(rec)
	case evtEntryAppended:
		r.emitRawNoise("pi:entry_appended", raw)
	default:
		if knownNoise["pi:"+rec.typ()] {
			r.emitRawNoise("pi:"+rec.typ(), raw)
			return
		}
		r.emitRaw("pi:"+rec.typ(), "", raw)
	}
}

// recMessage decodes the "message" member of a record.
func (r *Runner) recMessage(rec record) *piMessage {
	raw, ok := rec["message"]
	if !ok {
		return nil
	}
	msg, err := decodeMessage(raw)
	if err != nil {
		return nil
	}
	return msg
}

// openTurn opens a hub turn for the run that just started (or for the follow-up
// boundary inside a run) and claims the prompt it belongs to.
//
// Pi reports several internal turns per run (turn_start/turn_end around every
// assistant response, including the tool-batch hop); those must not become hub
// turns, otherwise one question looks like several and usage is split.
func (r *Runner) openTurn() {
	r.mu.Lock()
	if r.turn != nil {
		r.mu.Unlock()
		return
	}
	t := &turnState{ID: r.nextTurnIDLocked()}
	t.Trigger = runtime.TriggerContinuation
	t.AgentInitiated = true
	var queuedStarted *queuedItem
	switch {
	case len(r.pending) > 0 && (r.pending[0].When == runtime.WhenNowIfIdle || r.pending[0].When == runtime.WhenSteer):
		// A steer that Pi queued is taken by its queue_update before the command
		// response, so a steer still pending here is one Pi turned into a new run
		// (it arrives during agent_settled and is deferred). It is a user turn.
		p := r.pending[0]
		r.pending = r.pending[1:]
		t.Trigger = runtime.TriggerUser
		t.AgentInitiated = false
		t.Prompt, t.ClientMsgID, t.TriggerMsgID = p.Text, p.ClientMsgID, p.ID
	case len(r.pending) > 0 && r.pending[0].When == runtime.WhenAfterTurn:
		p := r.pending[0]
		r.pending = r.pending[1:]
		t.Trigger = runtime.TriggerQueuedMessage
		t.Prompt, t.ClientMsgID, t.TriggerMsgID = p.Text, p.ClientMsgID, p.ID
	case len(r.queue) > 0:
		// Pi queued this message itself (an extension, or a restored session).
		item := r.queue[0]
		r.queue = r.queue[1:]
		t.Trigger = runtime.TriggerQueuedMessage
		t.Prompt, t.TriggerMsgID, t.ClientMsgID = item.Text, item.ID, item.ClientMsgID
		queuedStarted = &item
	}
	t.PromptUserIndex = r.userItemSeq
	r.turn = t
	r.awaitingStart = false
	r.rememberTurnLocked(t.ID, t.PromptUserIndex, "")
	r.mu.Unlock()

	r.emit(func(m runtime.EventMeta) runtime.Event {
		m.TurnID = t.ID
		return runtime.TurnStartedEvent{
			EventMeta:        m,
			Trigger:          t.Trigger,
			AgentInitiated:   t.AgentInitiated,
			TriggerMessageID: t.TriggerMsgID,
			ClientMsgID:      t.ClientMsgID,
			Prompt:           t.Prompt,
		}
	})
	if queuedStarted != nil {
		r.emitQueueEvent(*queuedStarted, runtime.QueueStarted)
	}
}

// rememberTurnLocked keeps a bounded turn→prompt-index map for Fork/Rewind.
func (r *Runner) rememberTurnLocked(id string, promptUserIndex int, echo string) {
	if id == "" {
		return
	}
	hash, length := echoFingerprint(echo)
	for i := range r.turns {
		if r.turns[i].ID == id {
			r.turns[i].PromptUserIndex = promptUserIndex
			if hash != "" {
				r.turns[i].EchoHash, r.turns[i].EchoLen = hash, length
			}
			return
		}
	}
	rec := turnRecord{ID: id, PromptUserIndex: promptUserIndex}
	if hash != "" {
		rec.EchoHash, rec.EchoLen = hash, length
	}
	r.turns = append(r.turns, rec)
	if len(r.turns) > maxTurnRecords {
		r.turns = append([]turnRecord(nil), r.turns[len(r.turns)-maxTurnRecords:]...)
	}
}

// noteTurnProgress records the latest assistant outcome of the open turn. It is
// called from message_end and turn_end; neither opens nor closes a hub turn.
func (r *Runner) noteTurnProgress(msg *piMessage) {
	if msg == nil {
		return
	}
	r.mu.Lock()
	if t := r.turn; t != nil {
		t.StopReason = msg.StopReason
		t.ErrMessage = msg.ErrorMessage
	}
	r.mu.Unlock()
}

// settleAgent handles agent_settled: Pi will not continue on its own, so this is
// where the hub turn ends (not at turn_end, and not at agent_end: a retry can
// still follow that).
func (r *Runner) settleAgent(aborted bool) {
	r.mu.Lock()
	t := r.turn
	pendingStart := r.awaitingStart && len(r.pending) > 0
	r.runActive = false
	r.awaitingStart = false
	synthetic := false
	if t == nil && aborted && pendingStart {
		// A prompt was accepted but the run never opened a turn before the abort.
		p := r.pending[0]
		r.pending = r.pending[1:]
		t = &turnState{
			ID:          r.nextTurnIDLocked(),
			Trigger:     runtime.TriggerUser,
			ClientMsgID: p.ClientMsgID,
			Prompt:      p.Text,
		}
		r.turn = t
		synthetic = true
	}
	r.mu.Unlock()

	if t == nil {
		return
	}
	if synthetic {
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.TurnStartedEvent{
				EventMeta:   m,
				Trigger:     t.Trigger,
				ClientMsgID: t.ClientMsgID,
				Prompt:      t.Prompt,
			}
		})
	}

	status := runtime.TurnCompleted
	var apiErr *runtime.APIError
	switch {
	case aborted:
		status = runtime.TurnInterrupted
	case t.StopReason == "aborted":
		status = runtime.TurnInterrupted
	case t.StopReason == "error":
		status = runtime.TurnFailed
		apiErr = classifyAPIError(t.ErrMessage)
	}
	r.settleTurn(t, status, apiErr)
}

// historyFile returns the session file backing this runner, if any.
func (r *Runner) historyFile() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.historyID
}

// turnSidecar is the per-session turn map, shared across holders so a resumed or
// restarted process can still resolve the TurnIDs runtimeenv remembers.
type turnSidecar struct {
	Version     int          `json:"version"`
	SessionFile string       `json:"session_file"`
	Turns       []turnRecord `json:"turns"`
}

// sidecarPath is the adapter-private sidecar for one session file.
func (r *Runner) sidecarPath() string {
	r.mu.Lock()
	file := r.historyID
	r.mu.Unlock()
	if file == "" {
		return ""
	}
	if r.host.StateDir() == "" {
		// No private directory: writing next to the process cwd would be worse than
		// losing the turn map.
		return ""
	}
	sum := sha256.Sum256([]byte(file))
	return filepath.Join(r.host.StateDir(), "pi-turns-"+hex.EncodeToString(sum[:8])+".json")
}

// loadTurnSidecar merges the persisted turn map into this runner. A different
// session file (or a missing sidecar) leaves the in-memory map alone.
func (r *Runner) loadTurnSidecar() {
	path := r.sidecarPath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var sc turnSidecar
	if err := json.Unmarshal(data, &sc); err != nil {
		return
	}
	r.mu.Lock()
	current := r.historyID
	if sc.SessionFile != current {
		r.mu.Unlock()
		return
	}
	merged := map[string]turnRecord{}
	order := make([]string, 0, len(r.turns)+len(sc.Turns))
	for _, rec := range append(append([]turnRecord(nil), sc.Turns...), r.turns...) {
		if rec.ID == "" {
			continue
		}
		if _, seen := merged[rec.ID]; !seen {
			order = append(order, rec.ID)
		}
		prev, seen := merged[rec.ID]
		if !seen || (prev.EchoHash == "" && rec.EchoHash != "") {
			merged[rec.ID] = rec
		}
	}
	turns := make([]turnRecord, 0, len(order))
	for _, id := range order {
		turns = append(turns, merged[id])
	}
	sort.SliceStable(turns, func(i, j int) bool { return turns[i].PromptUserIndex < turns[j].PromptUserIndex })
	if len(turns) > maxTurnRecords {
		turns = turns[len(turns)-maxTurnRecords:]
	}
	r.turns = turns
	r.mu.Unlock()
}

// tailTurns returns the last n records.
func tailTurns(turns []turnRecord, n int) []turnRecord {
	if len(turns) <= n {
		return turns
	}
	return turns[len(turns)-n:]
}

// persistTurns writes the turn map for other holders; it is best effort (a missing
// sidecar only costs the ability to name old turns).
func (r *Runner) persistTurns() {
	path := r.sidecarPath()
	if path == "" {
		return
	}
	r.mu.Lock()
	sc := turnSidecar{Version: 1, SessionFile: r.historyID, Turns: append([]turnRecord(nil), r.turns...)}
	r.mu.Unlock()
	data, err := json.Marshal(sc)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	if err := writeFileAtomic(path, data); err != nil {
		return
	}
	r.pruneOldSidecars()
}

// sidecarTTL is how long an untouched turn map is kept.
const sidecarTTL = 90 * 24 * time.Hour

// pruneOldSidecars removes turn maps for sessions nobody has touched in a while.
func (r *Runner) pruneOldSidecars() {
	dir := r.host.StateDir()
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-sidecarTTL)
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "pi-turns-") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

// echoFingerprint hashes a prompt so turn records stay small in every checkpoint.
func echoFingerprint(text string) (string, int) {
	if text == "" {
		return "", 0
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8]), len(text)
}

// turnTagFor derives the per-holder prefix of turn ids. Turn ids must not repeat
// within one session across processes (resume, idle release, daemon restart), so a
// fresh process never reuses "t1" from an earlier one.
func turnTagFor(holderID string) string {
	sum := sha256.Sum256([]byte(holderID))
	return hex.EncodeToString(sum[:8])
}

// nextTurnIDLocked allocates a turn id; the caller holds r.mu.
func (r *Runner) nextTurnIDLocked() string {
	r.turnOrdinal++
	tag := r.turnTag
	if tag == "" {
		tag = "x"
	}
	return fmt.Sprintf("%s-t%d", tag, r.turnOrdinal)
}

// interactionByID returns an open card by its Bonfire id.
func (r *Runner) interactionByID(id string) *openInteraction {
	r.mu.Lock()
	defer r.mu.Unlock()
	ix := r.interactions[id]
	if ix == nil {
		return nil
	}
	cp := *ix
	return &cp
}

// currentTurn returns a copy of the open turn, if any.
func (r *Runner) currentTurn() *turnState {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.turn == nil {
		return nil
	}
	cp := *r.turn
	return &cp
}

// openTurnForQueued opens the next turn for a follow-up Pi just read in. The item
// carries the client_msg_id of the Send that queued it, so the new turn stays
// attributable even when Pi sent the queue update before the command response.
func (r *Runner) openTurnForQueued(item queuedItem) {
	r.mu.Lock()
	if r.turn != nil {
		r.mu.Unlock()
		return
	}
	next := &turnState{
		ID:              r.nextTurnIDLocked(),
		Trigger:         runtime.TriggerQueuedMessage,
		AgentInitiated:  true,
		Prompt:          item.Text,
		TriggerMsgID:    item.ID,
		ClientMsgID:     item.ClientMsgID,
		PromptUserIndex: r.userItemSeq,
	}
	r.turn = next
	r.awaitingStart = false
	r.rememberTurnLocked(next.ID, next.PromptUserIndex, "")
	r.mu.Unlock()

	r.emit(func(m runtime.EventMeta) runtime.Event {
		m.TurnID = next.ID
		return runtime.TurnStartedEvent{
			EventMeta:        m,
			Trigger:          next.Trigger,
			AgentInitiated:   true,
			TriggerMessageID: next.TriggerMsgID,
			ClientMsgID:      next.ClientMsgID,
			Prompt:           next.Prompt,
		}
	})
}

func (r *Runner) settleOpenTools() {
	r.mu.Lock()
	ids := make([]string, 0, len(r.openTools))
	for id := range r.openTools {
		ids = append(ids, id)
		delete(r.openTools, id)
	}
	r.mu.Unlock()
	for _, id := range ids {
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.ToolCompletedEvent{
				EventMeta: m,
				ToolUseID: id,
				IsError:   true,
				Output:    "tool result missing: the session ended first",
			}
		})
	}
}

// settleTurn emits any remaining items, settles its tools, and ends the turn.
func (r *Runner) settleTurn(t *turnState, status runtime.TurnStatus, apiErr *runtime.APIError) {
	openTools := map[string]bool{}
	r.mu.Lock()
	if r.turn != nil && r.turn.ID == t.ID {
		r.turn = nil
	}
	for id := range r.openTools {
		openTools[id] = true
		delete(r.openTools, id)
	}
	// Remember where the turn ended on the branch: a later fork/rewind can then cut
	// by position instead of guessing from the file structure.
	for i := range r.turns {
		if r.turns[i].ID == t.ID {
			r.turns[i].EndUserIndex = r.userItemSeq
			break
		}
	}
	retained := make([]string, 0, len(r.ixOrder))
	for _, id := range r.ixOrder {
		retained = append(retained, id)
	}
	ctxTokens := t.ContextTokens
	ctxWindow := r.contextWindow
	r.mu.Unlock()

	for id := range openTools {
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.ToolCompletedEvent{
				EventMeta: m,
				ToolUseID: id,
				IsError:   true,
				Output:    "tool result missing: the turn ended first",
			}
		})
	}

	usage := &runtime.TurnUsage{
		InputTokens:       t.InTokens,
		CachedInputTokens: t.CachedTokens,
		CacheWriteTokens:  t.CacheWrite,
		OutputTokens:      t.OutTokens,
		ReasoningTokens:   t.ReasonTokens,
		ContextTokens:     ctxTokens,
		ContextWindow:     ctxWindow,
		CostUSD:           t.CostUSD,
		CostFromProvider:  t.CostFromProv,
	}
	r.persistTurns()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		m.TurnID = t.ID
		return runtime.TurnEndedEvent{
			EventMeta:              m,
			Status:                 status,
			Error:                  apiErr,
			Usage:                  usage,
			RetainedInteractionIDs: retained,
		}
	})
}

// startMessage handles message_start.
func (r *Runner) startMessage(msg *piMessage) {
	if msg == nil || msg.Role != "assistant" {
		return
	}
	r.mu.Lock()
	t := r.turn
	if t == nil {
		r.mu.Unlock()
		return
	}
	t.AssistantCount++
	t.AssistantItem = fmt.Sprintf("%s-a%d", t.ID, t.AssistantCount)
	r.mu.Unlock()
}

// updateMessage streams deltas for the running assistant response.
func (r *Runner) updateMessage(rec record) {
	inner := rec.sub("assistantMessageEvent")
	if inner == nil {
		return
	}
	r.mu.Lock()
	t := r.turn
	var itemID, turnID string
	if t != nil {
		itemID = t.AssistantItem
		turnID = t.ID
	}
	r.mu.Unlock()
	if t == nil || itemID == "" {
		return
	}
	switch inner.str("type") {
	case "text_delta":
		delta := inner.str("delta")
		if delta == "" {
			return
		}
		r.emit(func(m runtime.EventMeta) runtime.Event {
			m.TurnID = turnID
			return runtime.TextDeltaEvent{EventMeta: m, ItemID: itemID, Delta: delta}
		})
	case "thinking_delta":
		delta := inner.str("delta")
		if delta == "" {
			return
		}
		r.emit(func(m runtime.EventMeta) runtime.Event {
			m.TurnID = turnID
			return runtime.ThinkingDeltaEvent{EventMeta: m, ItemID: itemID + "-think", Delta: delta}
		})
	}
}

// endMessage finalizes one message.
func (r *Runner) endMessage(msg *piMessage) {
	if msg == nil {
		return
	}
	switch msg.Role {
	case "system":
		// Internal system prompt snapshot; never a conversation item.
		return
	case "user":
		r.mu.Lock()
		r.forkFileLate = false
		r.mu.Unlock()
		r.userMessage(msg)
	case "assistant":
		r.assistantMessage(msg)
	case "toolResult":
		// tool_execution_end already reported the result.
	case "bashExecution":
		r.bashMessage(msg)
	}
}

func (r *Runner) userMessage(msg *piMessage) {
	text := msg.text()
	r.mu.Lock()
	t := r.turn
	turnID := ""
	if t != nil {
		turnID = t.ID
	}
	if t != nil && !t.FirstUserSeen {
		// The first user message of a turn is its prompt, whatever its text:
		// Pi expands prompt templates and skill commands before echoing them.
		t.FirstUserSeen = true
		hash, length := echoFingerprint(text)
		t.EchoHash, t.EchoLen = hash, length
		r.rememberTurnLocked(t.ID, t.PromptUserIndex, text)
		clientMsgID := t.ClientMsgID
		r.userItemSeq++
		r.itemSeq++
		itemID := fmt.Sprintf("u%d", r.itemSeq)
		r.mu.Unlock()
		r.emit(func(m runtime.EventMeta) runtime.Event {
			m.TurnID = turnID
			return runtime.MessageEvent{EventMeta: m, ItemID: itemID, Role: runtime.RoleUser, Text: text, ClientMsgID: clientMsgID}
		})
		return
	}
	// Anything later is either a steer Pi injected or a message nobody registered.
	clientMsgID := ""
	if len(r.steerTaken) > 0 {
		clientMsgID = r.steerTaken[0].ClientMsgID
		r.steerTaken = r.steerTaken[1:]
	}
	r.userItemSeq++
	r.itemSeq++
	itemID := fmt.Sprintf("u%d", r.itemSeq)
	r.mu.Unlock()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		m.TurnID = turnID
		return runtime.MessageEvent{
			EventMeta:    m,
			ItemID:       itemID,
			Role:         runtime.RoleUser,
			Text:         text,
			ClientMsgID:  clientMsgID,
			Interjection: true,
		}
	})
}

func (r *Runner) assistantMessage(msg *piMessage) {
	r.mu.Lock()
	t := r.turn
	var itemID string
	if t != nil {
		itemID = t.AssistantItem
		if itemID == "" {
			t.AssistantCount++
			t.AssistantItem = fmt.Sprintf("%s-a%d", t.ID, t.AssistantCount)
			itemID = t.AssistantItem
		}
		t.StopReason = msg.StopReason
		t.ErrMessage = msg.ErrorMessage
		t.addUsage(msg.Usage)
	}
	r.mu.Unlock()
	if t == nil {
		return
	}

	turnID := ""
	if t != nil {
		turnID = t.ID
	}
	if think := msg.thinking(); think != "" {
		r.emit(func(m runtime.EventMeta) runtime.Event {
			m.TurnID = turnID
			return runtime.ThinkingEvent{EventMeta: m, ItemID: itemID + "-think", Text: think}
		})
	}
	if text := msg.text(); text != "" {
		r.emit(func(m runtime.EventMeta) runtime.Event {
			m.TurnID = turnID
			return runtime.MessageEvent{EventMeta: m, ItemID: itemID, Role: runtime.RoleAssistant, Text: text}
		})
	}
}

func (r *Runner) bashMessage(msg *piMessage) {
	id := fmt.Sprintf("bash-%d", msg.Timestamp)
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.ToolStartedEvent{
			EventMeta: m,
			ToolUseID: id,
			ToolName:  "bash",
			ToolKind:  runtime.ToolRun,
			Summary:   msg.Command,
			InputJSON: msg.Command,
		}
	})
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.ToolCompletedEvent{
			EventMeta: m,
			ToolUseID: id,
			Output:    msg.Output,
			ExitCode:  msg.ExitCode,
		}
	})
}

// addUsage accumulates one assistant message's usage into the turn totals.
func (t *turnState) addUsage(u *piUsage) {
	if u == nil {
		return
	}
	t.InTokens += u.Input
	t.CachedTokens += u.CacheRead
	t.CacheWrite += u.CacheWrite
	t.OutTokens += u.Output
	t.ReasonTokens += u.Reasoning
	if u.TotalTokens > 0 {
		t.ContextTokens = u.TotalTokens
	}
	if u.Cost != nil {
		t.CostUSD += u.Cost.Total
		t.CostFromProv = u.Cost.TotalFromProvider
	}
}

// ---------------------------------------------------------------- tools

type toolInfo struct {
	kind    runtime.ToolKind
	summary string
	path    string
}

// describeTool classifies a Pi tool call from its name and arguments.
func describeTool(name string, args map[string]any) toolInfo {
	path := ""
	for _, key := range []string{"path", "file_path", "filePath", "notebook_path"} {
		if v, ok := args[key].(string); ok && v != "" {
			path = v
			break
		}
	}
	summary := ""
	if cmd, ok := args["command"].(string); ok && cmd != "" {
		summary = cmd
	} else if path != "" {
		summary = path
	}
	var kind runtime.ToolKind
	switch name {
	case "read":
		kind = runtime.ToolRead
	case "write", "edit":
		kind = runtime.ToolEdit
	case "bash":
		kind = runtime.ToolRun
	case "grep", "find", "ls":
		kind = runtime.ToolSearch
	case "web_search", "web_fetch":
		kind = runtime.ToolWeb
	case "task", "agent":
		kind = runtime.ToolAgent
	default:
		kind = runtime.ToolOther
	}
	return toolInfo{kind: kind, summary: summary, path: path}
}

// toolStarted is the argument-map variant used by history conversion.
func toolStarted(name string, rawArgs json.RawMessage) toolInfo {
	args := map[string]any{}
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &args)
	}
	return describeTool(name, args)
}

func toolInputJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	return string(raw)
}

func (r *Runner) toolStarted(rec record) {
	toolUseID := rec.str("toolCallId")
	name := rec.str("toolName")
	args := rec.sub("args")
	info := describeTool(name, args)
	argsJSON := ""
	if len(args) > 0 {
		if b, err := json.Marshal(map[string]any(args)); err == nil {
			argsJSON = string(b)
		}
	}
	r.mu.Lock()
	r.openTools[toolUseID] = true
	if t := r.turn; t != nil {
		if t.ToolSnapshot == nil {
			t.ToolSnapshot = map[string]string{}
		}
	}
	r.mu.Unlock()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.ToolStartedEvent{
			EventMeta: m,
			ToolUseID: toolUseID,
			ToolName:  name,
			ToolKind:  info.kind,
			Summary:   info.summary,
			InputJSON: argsJSON,
			FilePath:  info.path,
		}
	})
}

// toolUpdated forwards a partial result. Pi's partialResult is the latest
// snapshot rather than a delta, so a growing snapshot becomes a tool-output
// delta and anything else becomes a title/summary update.
func (r *Runner) toolUpdated(rec record) {
	toolUseID := rec.str("toolCallId")
	partial := rec.sub("partialResult")
	text := toolResultText(partial)
	if text == "" {
		return
	}
	r.mu.Lock()
	t := r.turn
	var prev string
	if t != nil {
		if t.ToolSnapshot == nil {
			t.ToolSnapshot = map[string]string{}
		}
		prev = t.ToolSnapshot[toolUseID]
		t.ToolSnapshot[toolUseID] = text
	}
	r.mu.Unlock()
	if strings.HasPrefix(text, prev) && len(text) > len(prev) {
		delta := text[len(prev):]
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.ToolOutputDeltaEvent{EventMeta: m, ToolUseID: toolUseID, Stream: runtime.StreamStdout, Delta: delta}
		})
		return
	}
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.ToolUpdatedEvent{EventMeta: m, ToolUseID: toolUseID, Summary: firstLine(text)}
	})
}

func (r *Runner) toolCompleted(rec record) {
	toolUseID := rec.str("toolCallId")
	result := rec.sub("result")
	output := toolResultText(result)
	exitCode := exitCodeOf(result)
	r.mu.Lock()
	delete(r.openTools, toolUseID)
	if t := r.turn; t != nil {
		delete(t.ToolSnapshot, toolUseID)
	}
	r.mu.Unlock()
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.ToolCompletedEvent{
			EventMeta: m,
			ToolUseID: toolUseID,
			Output:    output,
			IsError:   rec.boolean("isError"),
			ExitCode:  exitCode,
		}
	})
}

// toolResultText flattens a Pi tool result/partialResult into text.
func toolResultText(result record) string {
	if result == nil {
		return ""
	}
	content, ok := result["content"].([]any)
	if !ok {
		if s, ok := result["output"].(string); ok {
			return s
		}
		return ""
	}
	var b strings.Builder
	for _, item := range content {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if t, ok := m["text"].(string); ok {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(t)
		}
	}
	return b.String()
}

func exitCodeOf(result record) *int {
	if result == nil {
		return nil
	}
	if v, ok := result["exitCode"]; ok {
		if f, ok := v.(json.Number); ok {
			if n, err := f.Int64(); err == nil {
				code := int(n)
				return &code
			}
		}
		if f, ok := v.(float64); ok {
			code := int(f)
			return &code
		}
	}
	return nil
}

// ---------------------------------------------------------------- compaction and retries

func (r *Runner) compactionStart(rec record) {
	r.emitMetaPatch(func(ev *runtime.SessionMetaEvent) {
		yes := true
		ev.Compacting = &yes
	})
}

func (r *Runner) compactionEnd(rec record) {
	r.emitMetaPatch(func(ev *runtime.SessionMetaEvent) {
		no := false
		ev.Compacting = &no
	})
	result := rec.sub("result")
	comp := &runtime.Compaction{}
	if rec.str("reason") == "manual" {
		comp.Manual = true
	}
	if result != nil {
		if v, ok := result.num("tokensBefore"); ok {
			comp.TokensBefore = v
		}
		if v, ok := result.num("estimatedTokensAfter"); ok {
			comp.TokensAfter = v
		}
	}
	errMsg := rec.str("errorMessage")
	if rec.boolean("aborted") {
		errMsg = "compaction aborted"
	}
	comp.Error = errMsg
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.NoticeEvent{
			EventMeta:  m,
			NoticeKind: "compacted",
			Text:       firstLine(errMsg),
			IsError:    errMsg != "",
			Compaction: comp,
		}
	})
}

func (r *Runner) autoRetry(rec record, started bool) {
	msg := rec.str("errorMessage")
	if !started {
		msg = rec.str("finalError")
	}
	if msg == "" {
		if started {
			msg = "retrying the request"
		} else {
			msg = "retry finished"
		}
	}
	apiErr := &runtime.APIError{
		Kind:      classifyErrorKind(msg),
		Temporary: started || rec.boolean("success"),
		GaveUp:    !started && !rec.boolean("success"),
		Message:   msg,
	}
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.NoticeEvent{
			EventMeta:  m,
			NoticeKind: "api_error",
			Text:       msg,
			IsError:    true,
			APIError:   apiErr,
		}
	})
}

var errorKinds = []struct {
	kind    string
	needles []string
}{
	{"auth", []string{"api key", "unauthorized", "401", "not logged in"}},
	{"billing", []string{"quota", "billing", "insufficient"}},
	{"rate_limit", []string{"rate limit", "429"}},
	{"overloaded", []string{"overloaded", "529"}},
	{"context", []string{"context length", "too many tokens", "context window"}},
	{"network", []string{"connection", "network", "econn", "timeout", "bad port", "socket"}},
	{"server", []string{"500", "502", "503", "server error"}},
}

func classifyErrorKind(msg string) string {
	lower := strings.ToLower(msg)
	for _, k := range errorKinds {
		for _, needle := range k.needles {
			if strings.Contains(lower, needle) {
				return k.kind
			}
		}
	}
	return "other"
}

func classifyAPIError(msg string) *runtime.APIError {
	if msg == "" {
		msg = "the model request failed"
	}
	return &runtime.APIError{Kind: classifyErrorKind(msg), Message: msg, GaveUp: true}
}

// ---------------------------------------------------------------- bash

func (r *Runner) bashUpdate(rec record) {
	delta := rec.str("delta")
	if delta == "" {
		return
	}
	id := rec.str("id")
	if id == "" {
		id = "bash"
	}
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.ToolOutputDeltaEvent{EventMeta: m, ToolUseID: id, Stream: runtime.StreamStdout, Delta: delta}
	})
}
