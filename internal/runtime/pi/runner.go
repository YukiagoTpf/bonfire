package pi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// crcTable checksums streamed tool output (Castagnoli is hardware-accelerated).
var crcTable = crc32.MakeTable(crc32.Castagnoli)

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
	// Prompt is only needed for TurnStarted, which goes out when the turn opens; it
	// stays out of checkpoints so a pasted log does not ride along every frame.
	Prompt        string `json:"-"`
	TriggerMsgID  string `json:"trigger_msg_id"`
	AssistantItem string `json:"assistant_item"`
	// ExpectPrompt is set when the turn was opened for a message Bonfire knows (a
	// claimed command or a follow-up Pi took): its first user message is that
	// prompt. A continuation turn has no such message.
	ExpectPrompt   bool                `json:"expect_prompt,omitempty"`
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
	ToolSnapshot   map[string]toolSnap `json:"tool_snapshot,omitempty"`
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
	// NoPrompt marks a turn without a user message of its own: an extension
	// started it (sendMessage with triggerTurn). PromptUserIndex is then where the
	// turn began, which is also where the next user turn's prompt lands, so the
	// record is never matched by that index. PrevHash fingerprints the user message
	// before it, to check the record still describes the branch.
	NoPrompt bool   `json:"no_prompt,omitempty"`
	PrevHash string `json:"prev_hash,omitempty"`
	// Msg* are positions among the branch's message entries ("message" and
	// "custom_message", the entries Pi reports with message events): where the
	// turn began, its prompt, and where the next turn begins. They place a cut
	// exactly at a turn boundary even when no user message sits there (a turn an
	// extension started). HasMsg is false for records from older runners.
	HasMsg    bool `json:"has_msg,omitempty"`
	StartMsg  int  `json:"start_msg,omitempty"`
	PromptMsg int  `json:"prompt_msg,omitempty"`
	EndMsg    int  `json:"end_msg,omitempty"`
}

// maxTurnRecords bounds the turn history kept in AdapterState; the per-session
// sidecar keeps the full map for other holders.
const (
	maxTurnRecords       = 256
	maxInlineTurnRecords = 16
)

// maxPersistedText bounds message text stored in checkpoints. Longer texts keep
// only their fingerprint; the full text lives in memory for the events that need
// it, so a runner attached after a restart reports such a text as empty.
const maxPersistedText = 2048

// Command states of a pendingPrompt.
const (
	// cmdWaiting: written, Pi has not answered yet.
	cmdWaiting = ""
	// cmdStarted: Pi answered "started"; the next agent_start opens its turn.
	cmdStarted = "started"
	// cmdBound: a queue item was tied to it before Pi's answer arrived (Pi took
	// or cleared the item first); the answer only retires the command.
	cmdBound = "bound"
)

// pendingPrompt is one prompt command written to Pi whose outcome is not settled.
// Turns and queue items are claimed by CmdID, the wire id Pi echoes in its answer;
// the text is only a cross-check (Pi rewrites templates, skills and input-hook
// edits, so the text it reports can differ from what was sent).
type pendingPrompt struct {
	ID          string           `json:"id"` // Bonfire message id returned by Send
	CmdID       string           `json:"cmd_id,omitempty"`
	ClientMsgID string           `json:"client_msg_id"`
	Text        string           `json:"text"`
	TextHash    string           `json:"text_hash,omitempty"`
	When        runtime.TurnWhen `json:"when"`
	State       string           `json:"state,omitempty"`
}

// toolSnap remembers how much of a tool's partial result was already streamed:
// Pi sends the whole snapshot every time, and only its length and checksum are
// needed to turn the next one into a delta.
type toolSnap struct {
	Len int    `json:"len"`
	CRC uint32 `json:"crc"`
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
	Version     int                `json:"version"`
	Ref         runtime.SessionRef `json:"ref"`
	HistoryID   string             `json:"history_id"`
	EventSeq    uint64             `json:"event_seq"`
	CmdID       int                `json:"cmd_id"`
	LocalID     int                `json:"local_id"`
	TurnOrdinal int                `json:"turn_ordinal"`
	Title       string             `json:"title"`
	Model       *modelInfo         `json:"model,omitempty"`
	Effort      string             `json:"effort"`
	ContextWin  uint64             `json:"context_window"`
	RunActive   bool               `json:"run_active"`
	// AwaitingTurn is derived (a prompt command is unanswered or waits for its
	// agent_start) and only kept for diagnostics; Attach rebuilds it from Pending.
	AwaitingTurn bool              `json:"awaiting_turn"`
	Turn         *turnState        `json:"turn,omitempty"`
	Pending      []pendingPrompt   `json:"pending,omitempty"`
	Queue        []queuedItem      `json:"queue,omitempty"`
	Interactions []openInteraction `json:"interactions,omitempty"`
	PendingLine  []byte            `json:"pending_line,omitempty"`
	OpenTools    []string          `json:"open_tools,omitempty"`
	UserItemSeq  int               `json:"user_item_seq"`
	ItemSeq      int               `json:"item_seq"`
	SteerTaken   []queuedItem      `json:"steer_taken,omitempty"`
	// ClearCmds are clear_queue commands Pi has not answered; Limbo holds items
	// that left the queue meanwhile, until the answer says which were cleared.
	ClearCmds    []string     `json:"clear_cmds,omitempty"`
	Limbo        []queuedItem `json:"limbo,omitempty"`
	LastUserHash string       `json:"last_user_hash,omitempty"`
	MsgSeq       int          `json:"msg_seq,omitempty"`
	Turns        []turnRecord `json:"turns,omitempty"`
	Handshaken   bool         `json:"handshaken,omitempty"`
	// Ended records that the process already exited, so an Attach from the final
	// checkpoint reports the original close reason instead of a detach.
	Ended        bool                `json:"ended,omitempty"`
	EndReason    runtime.CloseReason `json:"end_reason,omitempty"`
	EndExit      int                 `json:"end_exit_code,omitempty"`
	EndErr       string              `json:"end_error,omitempty"`
	ForkFileLate bool                `json:"fork_file_pending,omitempty"`
}

// queuedItem is one message Pi holds in its steering or follow-up queue. Text is
// the text Pi reports (templates already expanded).
type queuedItem struct {
	ID          string           `json:"id"`
	When        runtime.TurnWhen `json:"when"`
	Text        string           `json:"text"`
	TextHash    string           `json:"text_hash,omitempty"`
	ClientMsgID string           `json:"client_msg_id,omitempty"`
	// Bound is set once the item is tied to the Send that queued it; ID and
	// ClientMsgID are then that Send's.
	Bound bool `json:"bound,omitempty"`
	// Announced is set once QueueQueued went out for the item.
	Announced bool `json:"announced,omitempty"`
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

	mu        sync.Mutex
	nextCmdID int
	// cmdPrefix starts every command id. A runner attached after a restart gets
	// its own: commands the previous runner wrote after its last checkpoint (an
	// abort, a get_state) may still be answered, and their numbers are reused
	// here.
	cmdPrefix    string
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

	runActive   bool
	turn        *turnState
	turnOrdinal int
	pending     []pendingPrompt
	queue       []queuedItem
	steerTaken  []queuedItem // steers Pi took from its queue whose message is still to come
	clearCmds   []string     // clear_queue commands Pi has not answered
	limbo       []queuedItem // items that left the queue while a clear was unanswered
	// lastUserHash fingerprints the latest user message on the branch, so a
	// continuation turn can be checked against the branch later.
	lastUserHash string
	// msgSeq counts the branch's message entries (see turnRecord.HasMsg).
	msgSeq        int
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
		cmdPrefix:    "bonfire-",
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
		cmdPrefix:    "bonfire-" + attachNonce() + "-",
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
	r.turn = st.Turn
	r.pending = st.Pending
	r.queue = st.Queue
	r.steerTaken = st.SteerTaken
	r.clearCmds = st.ClearCmds
	r.limbo = st.Limbo
	r.lastUserHash = st.LastUserHash
	r.msgSeq = st.MsgSeq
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
		AwaitingTurn: r.awaitingStartLocked(),
		Turn:         r.turn,
		Pending:      clipPending(r.pending),
		Queue:        clipItems(r.queue),
		PendingLine:  append([]byte(nil), r.lineBuf...),
		Turns:        append([]turnRecord(nil), tailTurns(r.turns, maxInlineTurnRecords)...),
		Handshaken:   r.handshakeDone,
		Ended:        r.ended,
		EndReason:    r.endReason,
		EndExit:      r.endExit,
		EndErr:       r.endErr,
		UserItemSeq:  r.userItemSeq,
		ItemSeq:      r.itemSeq,
		SteerTaken:   clipItems(r.steerTaken),
		ClearCmds:    append([]string(nil), r.clearCmds...),
		Limbo:        clipItems(r.limbo),
		LastUserHash: r.lastUserHash,
		MsgSeq:       r.msgSeq,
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

// deliverResponse routes a command response to its caller. What the answer means
// for turns and the queue is applied first, here in the read loop: it is part of
// the stream, and the records after it must see it (an agent_start right after a
// "started" answer belongs to that command). The answer is applied from the
// runner's state, not from the waiting caller, so it also works for a command
// written by the process before a daemon restart.
func (r *Runner) deliverResponse(line []byte) bool {
	var resp responseMsg
	if err := json.Unmarshal(line, &resp); err != nil {
		return false
	}
	applied := r.applyResponse(resp)
	r.mu.Lock()
	ch, ok := r.pendingCalls[resp.ID]
	if ok {
		delete(r.pendingCalls, resp.ID)
	}
	r.mu.Unlock()
	if ok {
		ch <- resp
	}
	return ok || applied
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
	turn := r.turn
	r.turn = nil
	var orphan *pendingPrompt
	if turn == nil {
		orphan = r.takeStartedLocked()
	}
	r.mu.Unlock()

	switch {
	case turn != nil:
		r.settleTurn(turn, runtime.TurnInterrupted, &runtime.APIError{Kind: "network", Message: "pi exited before the turn finished", GaveUp: true})
	case orphan != nil:
		// Pi accepted the prompt ("started") but exited before its run began:
		// report the pair so the conversation is not left with an unmatched message.
		r.settleOrphan(*orphan, runtime.TurnFailed, &runtime.APIError{Kind: "network", Message: "pi exited before the turn started", GaveUp: true})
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
	id := r.cmdIDLocked(num)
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

// verifyRestoredTurn drops restored prompt commands that the frame stream can no
// longer settle: one without a command id (an older checkpoint), or one Pi already
// answered "started" for while no turn is open. Commands Pi has not answered yet
// stay: the answer is still to come on the stream, Pi answers every prompt. Asking
// Pi what it is actually doing avoids a session that reports ErrTurnBusy forever.
func (r *Runner) verifyRestoredTurn(ctx context.Context) {
	r.mu.Lock()
	suspect := r.turn == nil && r.hasUnsettlablePendingLocked()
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
	changed := false
	if r.turn == nil {
		kept := r.pending[:0]
		for _, p := range r.pending {
			if p.CmdID == "" || p.State == cmdStarted {
				changed = true
				continue
			}
			kept = append(kept, p)
		}
		r.pending = kept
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
	users := userMessagesOf(branch)
	last := ""
	if len(users) > 0 {
		last = userEntryHash(users[len(users)-1])
	}
	msgs := messageEntriesOf(branch)
	r.mu.Lock()
	n := len(users)
	r.userItemSeq = n
	r.lastUserHash = last
	r.msgSeq = len(msgs)
	// Item ids must not restart at u1 in a resumed session.
	if r.itemSeq < n {
		r.itemSeq = n
	}
	r.mu.Unlock()
}

// userEntryHash fingerprints the text of a user message entry.
func userEntryHash(e sessionEntry) string {
	var msg piMessage
	_ = json.Unmarshal(e.Message, &msg)
	hash, _ := echoFingerprint(msg.text())
	return hash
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
		r.mu.Unlock()
		// A retry, a compaction retry or a queued-message continuation re-enters
		// here with the turn still open; openTurn leaves an open turn alone.
		r.openTurn()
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
		// An extension's agent_before_settle hook can append a custom_message entry
		// this way, without message events; it still takes a message position.
		if t := rec.sub("entry").str("type"); t == "message" || t == "custom_message" {
			r.mu.Lock()
			r.msgSeq++
			r.mu.Unlock()
		}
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

// openTurn opens a hub turn for the run that just started, unless one is open.
//
// The turn belongs to the prompt command Pi answered "started" for: Pi sends that
// answer right before the run's agent_start, and only one run can be starting at a
// time. Without such a command the run is Pi's own (an extension's sendMessage
// with triggerTurn, or a run an extension started with sendUserMessage): a
// continuation turn. Nothing is claimed by position or by text.
//
// Pi reports several internal turns per run (turn_start/turn_end around every
// assistant response, including the tool-batch hop) and several agent_start
// records (retries, continuations); none of those opens another hub turn,
// otherwise one question looks like several and usage is split.
func (r *Runner) openTurn() {
	r.mu.Lock()
	if r.turn != nil {
		r.mu.Unlock()
		return
	}
	t := r.openTurnLocked(r.takeStartedLocked())
	r.mu.Unlock()
	r.emitTurnStarted(t)
}

// openTurnLocked makes t the open turn for a claimed command (nil for a
// continuation turn) and records it. The caller holds r.mu and emits TurnStarted.
func (r *Runner) openTurnLocked(claim *pendingPrompt) *turnState {
	t := &turnState{ID: r.nextTurnIDLocked(), Trigger: runtime.TriggerContinuation, AgentInitiated: true}
	if claim != nil {
		t.ExpectPrompt = true
		t.Prompt, t.ClientMsgID, t.TriggerMsgID = claim.Text, claim.ClientMsgID, claim.ID
		if claim.When == runtime.WhenAfterTurn {
			// A follow-up that reached Pi after the run settled runs as its own
			// run; it is still the queued message the user asked for.
			t.Trigger = runtime.TriggerQueuedMessage
		} else {
			// Includes a steer Pi turned into a new run because the old one had
			// settled by the time it arrived.
			t.Trigger = runtime.TriggerUser
			t.AgentInitiated = false
		}
	}
	t.PromptUserIndex = r.userItemSeq
	r.turn = t
	r.rememberTurnLocked(t.ID, t.PromptUserIndex, "")
	return t
}

// emitTurnStarted publishes the start of t.
func (r *Runner) emitTurnStarted(t *turnState) {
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
}

// takeStartedLocked removes and returns the prompt command Pi answered "started"
// for and whose run has not opened a turn yet. The caller holds r.mu.
func (r *Runner) takeStartedLocked() *pendingPrompt {
	for i, p := range r.pending {
		if p.State == cmdStarted {
			r.pending = append(r.pending[:i:i], r.pending[i+1:]...)
			return &p
		}
	}
	return nil
}

// claimStartedTurn opens the turn of a "started" command whose run reports
// messages without having sent agent_start: Pi's run failed before its first
// event and reports the failure as a message. The caller holds neither lock.
func (r *Runner) claimStartedTurn() {
	r.mu.Lock()
	if r.turn != nil {
		r.mu.Unlock()
		return
	}
	claim := r.takeStartedLocked()
	if claim == nil {
		r.mu.Unlock()
		return
	}
	r.runActive = true
	t := r.openTurnLocked(claim)
	r.mu.Unlock()
	r.emitTurnStarted(t)
}

// settleOrphan reports a command Pi accepted ("started") whose run never opened a
// turn, as a started-and-ended pair, so the user message is not left unmatched.
func (r *Runner) settleOrphan(p pendingPrompt, status runtime.TurnStatus, apiErr *runtime.APIError) {
	r.mu.Lock()
	t := r.openTurnLocked(&p)
	r.mu.Unlock()
	r.emitTurnStarted(t)
	r.settleTurn(t, status, apiErr)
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
	rec := turnRecord{ID: id, PromptUserIndex: promptUserIndex, PrevHash: r.lastUserHash, HasMsg: true, StartMsg: r.msgSeq}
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
	r.runActive = false
	var orphan *pendingPrompt
	if t == nil {
		// Pi answered "started" but its run never reported anything: the run was
		// aborted or failed before its first event.
		orphan = r.takeStartedLocked()
	}
	r.mu.Unlock()

	if orphan != nil {
		if aborted {
			r.settleOrphan(*orphan, runtime.TurnInterrupted, nil)
		} else {
			r.settleOrphan(*orphan, runtime.TurnFailed, classifyAPIError("pi settled before the turn started"))
		}
		return
	}
	if t == nil {
		return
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
	// A session in use keeps its turn map: pruning goes by modification time, and
	// a resumed session may not settle a turn (and rewrite the file) for a while.
	now := time.Now()
	_ = os.Chtimes(path, now, now)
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
	// Adapter-private: only the daemon's user reads it.
	if err := writeFileAtomic(path, data, 0o600); err != nil {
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

// cmdIDLocked renders the wire id of command number num; the caller holds r.mu.
func (r *Runner) cmdIDLocked(num int) string {
	return fmt.Sprintf("%s%d", r.cmdPrefix, num)
}

// attachNonce returns a short random tag that keeps an attached runner's command
// ids apart from every earlier runner's.
func attachNonce() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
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
		ExpectPrompt:    true,
		Prompt:          item.Text,
		TriggerMsgID:    item.ID,
		ClientMsgID:     item.ClientMsgID,
		PromptUserIndex: r.userItemSeq,
	}
	r.turn = next
	r.rememberTurnLocked(next.ID, next.PromptUserIndex, "")
	r.mu.Unlock()
	r.emitTurnStarted(next)
}

// logf records an adapter-side inconsistency that was resolved by rule (for
// example a queue item whose text differs from the command that queued it). It
// carries ids and fingerprints only, never message text.
func (r *Runner) logf(msg string, args ...any) {
	slog.Warn("pi: "+msg, append([]any{"holder", r.holderID}, args...)...)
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
			rec := &r.turns[i]
			rec.EndUserIndex = r.userItemSeq
			rec.EndMsg = r.msgSeq
			rec.NoPrompt = !t.FirstUserSeen
			if !rec.NoPrompt {
				// Only a turn without a prompt needs the message before it.
				rec.PrevHash = ""
			}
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
	if msg == nil {
		return
	}
	switch msg.Role {
	case "user":
		r.claimStartedTurn()
		// Pi takes a queued message by removing it right before this record; with
		// a clear_queue unanswered that removal was parked, and this is what
		// tells a take from the clear.
		r.resolveLimboTake(msg.text())
		return
	case "assistant":
		r.claimStartedTurn()
	default:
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
	case "system", "assistant", "toolResult", "custom":
		// Pi persists these as one entry each (user messages count in userMessage).
		r.mu.Lock()
		r.msgSeq++
		r.mu.Unlock()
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
	hash, _ := echoFingerprint(text)
	r.claimStartedTurn()
	r.mu.Lock()
	t := r.turn
	turnID := ""
	if t != nil {
		turnID = t.ID
	}
	// The prompt of a turn opened for a known message is its first user message,
	// whatever its text: Pi expands prompt templates and skill commands before
	// echoing them. A continuation turn has no such message: a user message there is
	// a steer Pi took from its queue (a leftover from an aborted run) or, when none
	// was taken, a message an extension sent to start the run.
	isPrompt := t != nil && !t.FirstUserSeen && (t.ExpectPrompt || len(r.steerTaken) == 0)
	if isPrompt {
		t.FirstUserSeen = true
		t.EchoHash, t.EchoLen = echoFingerprint(text)
		r.rememberTurnLocked(t.ID, t.PromptUserIndex, text)
		for i := range r.turns {
			if r.turns[i].ID == t.ID {
				r.turns[i].PromptMsg = r.msgSeq
				break
			}
		}
		clientMsgID := t.ClientMsgID
		r.userItemSeq++
		r.itemSeq++
		r.msgSeq++
		r.lastUserHash = hash
		itemID := fmt.Sprintf("u%d", r.itemSeq)
		r.mu.Unlock()
		r.emit(func(m runtime.EventMeta) runtime.Event {
			m.TurnID = turnID
			return runtime.MessageEvent{EventMeta: m, ItemID: itemID, Role: runtime.RoleUser, Text: text, ClientMsgID: clientMsgID}
		})
		return
	}
	// Anything else is a steer Pi injected (its queue_update came first) or a
	// message nobody registered.
	clientMsgID := ""
	if len(r.steerTaken) > 0 {
		taken := r.steerTaken[0]
		r.steerTaken = r.steerTaken[1:]
		clientMsgID = taken.ClientMsgID
		if !sameQueuedText(taken, text) {
			// The take decides, the text only cross-checks it.
			r.logf("injected steer does not match the queue item Pi took", "item", taken.ID, "item_hash", taken.TextHash, "message_hash", hash)
		}
	}
	r.userItemSeq++
	r.itemSeq++
	r.msgSeq++
	r.lastUserHash = hash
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
	var prev toolSnap
	grows := false
	if t != nil {
		if t.ToolSnapshot == nil {
			t.ToolSnapshot = map[string]toolSnap{}
		}
		prev = t.ToolSnapshot[toolUseID]
		next := toolSnap{Len: len(text)}
		if prev.Len <= len(text) {
			prefixCRC := crc32.Checksum([]byte(text[:prev.Len]), crcTable)
			grows = prefixCRC == prev.CRC && len(text) > prev.Len
			next.CRC = crc32.Update(prefixCRC, crcTable, []byte(text[prev.Len:]))
		} else {
			next.CRC = crc32.Checksum([]byte(text), crcTable)
		}
		t.ToolSnapshot[toolUseID] = next
	} else {
		grows = true
	}
	r.mu.Unlock()
	if grows {
		delta := text[prev.Len:]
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
