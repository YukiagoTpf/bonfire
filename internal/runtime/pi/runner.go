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
	"maps"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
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
	AssistantItem string `json:"assistant_item"`
	// ExpectPrompt is set when the turn was opened for a known message (a claimed
	// command, or a follow-up an extension queued that Pi took): its first user
	// message is that prompt. A continuation turn has no such message.
	ExpectPrompt bool `json:"expect_prompt,omitempty"`
	// UserCount is how many user messages the turn has reported (its prompt and
	// every steer Pi injected). The late anchor lookup uses it to tell where the
	// next turn begins when that turn already started (see anchorFrom).
	UserCount      int                 `json:"user_count,omitempty"`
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
}

// settlingTurn is a turn Pi settled whose TurnEndedEvent waits for its native
// anchor: the get_entries answer that names the turn's first entry (see
// anchor.go). Everything Pi sends meanwhile is held back so the next turn's
// events never come before this TurnEnded.
type settlingTurn struct {
	Turn   *turnState         `json:"turn"`
	Status runtime.TurnStatus `json:"status"`
	Err    *runtime.APIError  `json:"err,omitempty"`
	// Cmd is the get_entries command in flight; Full marks the second try without
	// a cursor after Pi no longer knew the cursor entry.
	Cmd  string `json:"cmd,omitempty"`
	Full bool   `json:"full,omitempty"`
	// Takes are queue items Pi took while the anchor was being looked up, in the
	// order Pi took them; they are reported after TurnEnded.
	Takes []queuedItem `json:"takes,omitempty"`
	// Leftover are this runner's steers still in Pi's queue when the run settled:
	// Pi will not inject them into this turn any more. Clears are the clear_queue
	// commands written for them (see leftoverSteers in anchor.go).
	Leftover []queuedItem `json:"leftover,omitempty"`
	// UserCancelled: the user interrupted before the turn ended; the leftovers
	// are reported cancelled, not handed back.
	UserCancelled bool     `json:"user_cancelled,omitempty"`
	Clears        []string `json:"clears,omitempty"`
	// clearDue asks the next lookup to write a clear_queue first.
	clearDue bool
	// done is closed when the turn is released, so the lookup's timer stops.
	done chan struct{}
}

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
	Version    int                `json:"version"`
	Ref        runtime.SessionRef `json:"ref"`
	HistoryID  string             `json:"history_id"`
	EventSeq   uint64             `json:"event_seq"`
	CmdID      int                `json:"cmd_id"`
	LocalID    int                `json:"local_id"`
	Title      string             `json:"title"`
	Model      *modelInfo         `json:"model,omitempty"`
	Effort     string             `json:"effort"`
	ContextWin uint64             `json:"context_window"`
	RunActive  bool               `json:"run_active"`
	// AwaitingTurn is derived (a prompt command is unanswered or waits for its
	// agent_start) and only kept for diagnostics; Attach rebuilds it from Pending.
	AwaitingTurn bool              `json:"awaiting_turn"`
	Turn         *turnState        `json:"turn,omitempty"`
	Pending      []pendingPrompt   `json:"pending,omitempty"`
	Queue        []queuedItem      `json:"queue,omitempty"`
	Interactions []openInteraction `json:"interactions,omitempty"`
	PendingLine  []byte            `json:"pending_line,omitempty"`
	// DropLine: the stream continues inside a line nobody needs (the answer to a
	// lookup an attached runner asks again); its bytes are skipped through the next
	// newline instead of being carried in every checkpoint.
	DropLine  bool     `json:"drop_line,omitempty"`
	OpenTools []string `json:"open_tools,omitempty"`
	ItemSeq   int      `json:"item_seq"`
	AsstSeq   int      `json:"asst_seq,omitempty"`
	// ItemPrefix starts every item id this process names (see nextUserItemLocked).
	ItemPrefix string       `json:"item_prefix,omitempty"`
	SteerTaken []queuedItem `json:"steer_taken,omitempty"`
	// ClearCmds are clear_queue commands Pi has not answered; Limbo holds items
	// that left the queue meanwhile, until the answer says which were cleared.
	ClearCmds []string `json:"clear_cmds,omitempty"`
	// SettleClears are the ClearCmds written for a settled turn's leftover steers
	// rather than by the user (Interrupt): what they drop was not cancelled.
	SettleClears []string `json:"settle_clears,omitempty"`
	// KeptCmds are commands whose write failed but may have reached Pi
	// (writeMaybeDelivered): their registration waits a bounded time for Pi's
	// answer (expireKept).
	KeptCmds []string `json:"kept_cmds,omitempty"`
	// KeptBehind are the KeptCmds whose write ended with
	// holderclient.ErrAnswerBehindOutput: output is still to come before Pi's
	// answer, so their wait starts only once some of it was read.
	KeptBehind []string `json:"kept_behind,omitempty"`
	// ClearMeta holds, per settle clear, the leftovers it was written for and
	// whether the user cancelled them meanwhile.
	ClearMeta map[string]clearMeta `json:"clear_meta,omitempty"`
	// UserCancelledIDs are the client ids of the steers the user's Interrupt
	// cancelled and that are not settled yet: a clear or Pi's exit ends them
	// cancelled. (070e0a7 wrote item ids here; Attach converts them.)
	UserCancelledIDs []string     `json:"user_cancelled_ids,omitempty"`
	Limbo            []queuedItem `json:"limbo,omitempty"`
	// Cursor is the entry the next turn's anchor lookup starts after; CursorOK is
	// false when it is unknown (the lookup then reads the whole session).
	Cursor   string `json:"cursor,omitempty"`
	CursorOK bool   `json:"cursor_ok,omitempty"`
	// NoEntries records that this Pi has no get_entries: turns end without anchors.
	NoEntries bool `json:"no_entries,omitempty"`
	// TurnEnds names the last entry of recent turns by anchor, so Fork(at) cuts
	// where the turn really ended (see Fork).
	TurnEnds []turnBound `json:"turn_ends,omitempty"`
	// Settling and Held are a turn waiting for its anchor and the stdout lines held
	// back meanwhile (in order, not processed yet).
	Settling   *settlingTurn `json:"settling,omitempty"`
	Held       [][]byte      `json:"held,omitempty"`
	RunEnded   bool          `json:"run_ended,omitempty"`
	Compacting bool          `json:"compacting,omitempty"`
	Handshaken bool          `json:"handshaken,omitempty"`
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
	// ClientMsgID are then that Send's, and SentText is the text it sent (before
	// Pi expanded templates).
	Bound    bool   `json:"bound,omitempty"`
	SentText string `json:"sent_text,omitempty"`
	// Announced is set once QueueQueued went out for the item.
	Announced bool `json:"announced,omitempty"`
	// Handed is set once the item went back to RuntimeEnv as QueueDiscarded
	// (discardLeftovers); its clear still has to be read, and reports nothing more.
	Handed bool `json:"handed,omitempty"`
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
	dropLine     bool // skip stdout through the next newline (see adapterState.DropLine)
	// ck is the stream position of the last checkpoint whose buffered bytes stayed
	// under maxCheckpointBuffered (see streamPosLocked).
	ck          streamPos
	ckOK        bool
	lastSeq     uint64
	skipThrough uint64
	closed      bool
	sawExit     bool
	exitForced  bool
	exitCode    int
	exitErr     string
	stderrRing  []string

	ref           runtime.SessionRef
	historyID     string
	title         string
	model         *modelInfo
	effort        string
	contextWindow uint64

	runActive  bool
	turn       *turnState
	pending    []pendingPrompt
	queue      []queuedItem
	steerTaken []queuedItem // steers Pi took from its queue whose message is still to come
	clearCmds  []string     // clear_queue commands Pi has not answered
	// settleClears are the clearCmds a settled turn wrote (see adapterState).
	settleClears []string
	keptCmds     []string      // see adapterState.KeptCmds
	keptBehind   []string      // see adapterState.KeptBehind
	framesRead   uint64        // frames the read loop has taken, for expireKept
	keptWait     time.Duration // how long a kept command waits for its answer
	// interruptMu runs one Interrupt at a time (a 1-slot semaphore, so a waiting
	// one still honours its ctx): a failed one undoes only its own marks, and no
	// other Interrupt's marks can be among them (round 16, M1).
	interruptMu chan struct{}
	clearMeta   map[string]clearMeta
	// userCancelled lists the client ids of steers the user's Interrupt cancelled
	// (see adapterState). A client id is stable: an item's own id changes when
	// Pi's answer binds it to its command.
	userCancelled []string
	limbo         []queuedItem // items that left the queue while a clear was unanswered
	// runEnded is set by the run's last agent_end (no retry follows): Pi can no
	// longer inject a steer into this turn. compacting is set between
	// compaction_start and compaction_end: Pi refuses every prompt then.
	runEnded   bool
	compacting bool
	// Late anchors (anchor.go).
	cursor     string
	cursorOK   bool
	noEntries  bool
	settling   *settlingTurn
	held       [][]byte
	turnEnds   []turnBound
	anchorWait time.Duration // anchorTimeout; shorter in tests
	// closeGap, when set (tests only), runs between the detach SessionClosed and
	// the runner being marked closed: the window frameMu keeps other emitters out of.
	closeGap      func()
	openTools     map[string]bool
	itemSeq       int
	asstSeq       int
	itemPrefix    string
	forkFileLate  bool
	ended         bool
	endReason     runtime.CloseReason
	endExit       int
	endErr        string
	handshakeDone bool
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
		itemPrefix:   itemPrefixFor(holderID, req.ResumeNativeID),
		anchorWait:   anchorTimeout,
		keptWait:     anchorTimeout,
		interruptMu:  make(chan struct{}, 1),
	}
	if req.ResumeNativeID != "" {
		r.ref = runtime.SessionRef{Agent: runtime.KindPi, NativeID: req.ResumeNativeID}
	}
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
		lastSeq:      state.LastSeq,
		skipThrough:  state.LastSeq,
		cmdPrefix:    "bonfire-" + attachNonce() + "-",
		anchorWait:   anchorTimeout,
		keptWait:     anchorTimeout,
		interruptMu:  make(chan struct{}, 1),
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
	r.settleClears = st.SettleClears
	r.clearMeta = st.ClearMeta
	if r.clearMeta == nil {
		// A checkpoint from before clear_meta (or with none): Interrupt writes to it.
		r.clearMeta = map[string]clearMeta{}
	}
	r.keptCmds, r.keptBehind = st.KeptCmds, st.KeptBehind
	r.limbo = st.Limbo
	r.cursor, r.cursorOK, r.noEntries = st.Cursor, st.CursorOK, st.NoEntries
	r.turnEnds = st.TurnEnds
	r.settling = st.Settling
	r.held = st.Held
	r.runEnded, r.compacting = st.RunEnded, st.Compacting
	r.itemSeq = st.ItemSeq
	r.asstSeq = st.AsstSeq
	r.itemPrefix = st.ItemPrefix
	r.forkFileLate = st.ForkFileLate
	r.rebuildUserCancelled(st) // after queue, limbo, pending, clearMeta and settling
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
	r.dropLine = st.DropLine
	r.ck = streamPos{Seq: state.LastSeq, Held: st.Held, Line: st.PendingLine, Drop: st.DropLine}
	r.ckOK = true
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
	// Every field is set and nothing else runs yet: what the goroutines below
	// need is read first. From the first goroutine on, the runner's state is only
	// touched under its locks.
	for _, id := range r.ixOrder {
		ix := r.interactions[id]
		r.announceInteraction(ix, ix.ExpiresAt)
	}
	var expiringClears []string
	for _, id := range r.settleClears {
		if slices.Contains(r.clearCmds, id) {
			expiringClears = append(expiringClears, id)
		}
	}
	type keptStart struct {
		id     string
		behind bool
	}
	var kept []keptStart
	for _, id := range r.keptCmds {
		kept = append(kept, keptStart{id, slices.Contains(r.keptBehind, id)})
	}
	go r.expiryLoop()
	for _, id := range expiringClears {
		go r.expireClear(id)
	}
	for _, k := range kept {
		go r.expireKept(k.id, k.behind, 0)
	}
	go r.readLoop()
	// The lookup the previous runner wrote may never be answered to this one (its
	// answer can be behind the checkpoint, or it was never written): ask again.
	// Whichever answer comes first settles the turn. The same goes for the clear
	// of leftover steers: a second one clears nothing if the first landed. The
	// read loop may have settled the turn already (a replayed answer): look under
	// the locks.
	r.frameMu.Lock()
	r.mu.Lock()
	settling := r.settling != nil
	if settling {
		r.settling.clearDue = len(r.settling.Leftover) > 0
	}
	r.mu.Unlock()
	if settling {
		r.lookupAnchorLocked()
	}
	r.frameMu.Unlock()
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
	return r.stateLocked(false)
}

// maxCheckpointBuffered bounds the stdout bytes a checkpoint carries that were
// read but not processed yet (the partial line and the lines held behind a
// lookup). Past it a checkpoint keeps the last stream position under the bound,
// and an attached runner reads the frames after it again, instead of every frame
// re-encoding a growing buffer.
const maxCheckpointBuffered = 64 << 10

// streamPos is a stream position a checkpoint can restart from: the last frame
// covered, the lines held back and the partial line at that point.
type streamPos struct {
	Seq  uint64
	Held [][]byte
	Line []byte
	Drop bool
}

// streamPosLocked returns the stream position for a checkpoint. A partial line
// that is the answer to the lookup in flight is never carried: an attached
// runner asks again, so it skips the rest of that line (Drop). The current
// position is used while the buffered bytes stay under maxCheckpointBuffered;
// past that, the last such position, which is consistent as long as nothing was
// processed since: only a partial line grew, or lines were held (lineProcessed
// forgets the position otherwise). record keeps the position for later; it is set
// for checkpoints taken at a frame boundary. The caller holds r.mu.
func (r *Runner) streamPosLocked(record bool) streamPos {
	pos := streamPos{Seq: r.lastSeq, Held: r.held, Line: r.lineBuf, Drop: r.dropLine}
	if r.sawExit {
		// The process is gone: the final checkpoint covers the exit frame, and the
		// rest of a line it never finished is of no use to anyone.
		pos.Line, pos.Drop = nil, false
		return pos
	}
	if s := r.settling; s != nil && s.Cmd != "" && isAnswerTo(pos.Line, s.Cmd) {
		pos.Line, pos.Drop = nil, true
	}
	n := len(pos.Line)
	for _, line := range pos.Held {
		n += len(line)
	}
	if n > maxCheckpointBuffered && r.ckOK {
		return r.ck
	}
	if record {
		r.ck = streamPos{
			Seq:  pos.Seq,
			Held: pos.Held[:len(pos.Held):len(pos.Held)],
			Line: append([]byte(nil), pos.Line...),
			Drop: pos.Drop,
		}
		r.ckOK = true
	}
	return pos
}

// lineProcessed forgets the kept stream position: a line was turned into events
// or state, so a checkpoint can no longer go back to a position before it.
func (r *Runner) lineProcessed() {
	r.mu.Lock()
	r.ckOK = false
	r.mu.Unlock()
}

// isAnswerTo reports whether a partial stdout line starts the response to command
// id. Pi writes compact JSON with the id and type ahead of the data.
func isAnswerTo(line []byte, id string) bool {
	head := line
	if len(head) > 256 {
		head = head[:256]
	}
	return bytes.Contains(head, []byte(`"type":"response"`)) && bytes.Contains(head, []byte(`"id":`+strconv.Quote(id)))
}

// stateLocked builds the checkpoint payload; the caller holds r.mu. record is
// set for checkpoints taken at a frame boundary (see streamPosLocked).
func (r *Runner) stateLocked(record bool) runtime.RunnerState {
	pos := r.streamPosLocked(record)
	st := adapterState{
		Version:          1,
		Ref:              r.ref,
		HistoryID:        r.historyID,
		EventSeq:         r.eventSeq,
		CmdID:            r.nextCmdID,
		LocalID:          r.nextLocalID,
		Title:            r.title,
		Model:            r.model,
		Effort:           r.effort,
		ContextWin:       r.contextWindow,
		RunActive:        r.runActive,
		AwaitingTurn:     r.awaitingStartLocked(),
		Turn:             r.turn,
		Pending:          clipPending(r.pending),
		Queue:            clipItems(r.queue),
		PendingLine:      append([]byte(nil), pos.Line...),
		DropLine:         pos.Drop,
		Handshaken:       r.handshakeDone,
		Ended:            r.ended,
		EndReason:        r.endReason,
		EndExit:          r.endExit,
		EndErr:           r.endErr,
		ItemSeq:          r.itemSeq,
		AsstSeq:          r.asstSeq,
		ItemPrefix:       r.itemPrefix,
		SteerTaken:       clipItems(r.steerTaken),
		ClearCmds:        append([]string(nil), r.clearCmds...),
		SettleClears:     append([]string(nil), r.settleClears...),
		KeptCmds:         append([]string(nil), r.keptCmds...),
		KeptBehind:       append([]string(nil), r.keptBehind...),
		ClearMeta:        maps.Clone(r.clearMeta),
		UserCancelledIDs: append([]string(nil), r.userCancelled...),
		Limbo:            clipItems(r.limbo),
		Cursor:           r.cursor,
		CursorOK:         r.cursorOK,
		NoEntries:        r.noEntries,
		TurnEnds:         append([]turnBound(nil), r.turnEnds...),
		Settling:         clipSettling(r.settling),
		Held:             append([][]byte(nil), pos.Held...),
		RunEnded:         r.runEnded,
		Compacting:       r.compacting,
		ForkFileLate:     r.forkFileLate,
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
	switch {
	case r.turn != nil:
		activeTurn = r.turn.ID
	case r.settling != nil:
		// Settled by Pi, but its TurnEnded still waits for the anchor.
		activeTurn = r.settling.Turn.ID
	}
	raw, _ := json.Marshal(st)
	return runtime.RunnerState{
		Version:      2,
		Ref:          r.ref,
		HolderID:     r.holderID,
		ActiveTurnID: activeTurn,
		LastSeq:      pos.Seq,
		HistoryID:    r.historyID,
		AdapterState: raw,
	}
}

// ---------------------------------------------------------------- read loop

func (r *Runner) readLoop() {
	defer close(r.readDone)
	defer r.closeOne.Do(func() {
		// Under frameMu, like a frame: a lookup giving up at this moment either
		// ends its turn before SessionClosed or finds the runner closed, never
		// emits after it.
		r.frameMu.Lock()
		defer r.frameMu.Unlock()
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
		r.mu.Lock()
		gap := r.closeGap
		r.mu.Unlock()
		if gap != nil {
			gap()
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
	r.framesRead++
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
	state := r.stateLocked(true)
	r.mu.Unlock()
	r.events <- runtime.CheckpointEvent{EventMeta: meta, State: state}
}

func (r *Runner) consumeStdout(data []byte) {
	r.mu.Lock()
	if r.dropLine {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			r.mu.Unlock()
			return
		}
		data = data[i+1:]
		r.dropLine = false
	}
	if bytes.IndexByte(data, '\n') < 0 {
		// Still inside one line: no copy and no rescan of what is buffered.
		r.lineBuf = append(r.lineBuf, data...)
		r.mu.Unlock()
		return
	}
	buf := append(r.lineBuf, data...)
	r.mu.Unlock()

	start := 0
	for {
		i := bytes.IndexByte(buf[start:], '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimSuffix(buf[start:start+i], []byte("\r"))
		start += i + 1
		if len(bytes.TrimSpace(line)) > 0 {
			r.handleLine(line)
		}
	}
	r.mu.Lock()
	r.lineBuf = append([]byte(nil), buf[start:]...)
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

// handleLine dispatches one complete stdout record. While a settled turn waits
// for its anchor, only the lookup's answer is processed; every other line is held
// back in order (see anchor.go).
func (r *Runner) handleLine(line []byte) {
	if r.holdLine(line) {
		return
	}
	r.lineProcessed()
	rec, err := decodeLine(line)
	if err != nil || strings.TrimSpace(rec.typ()) == "" {
		r.emitRaw("pi:unparsed", "unparsed stdout line", line)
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
	// Pi answers clear_queue as it reads it, before any later line's answer: an
	// answer to a command written after a kept clear means Pi never read that
	// clear. Only a command whose id orders it against the kept clear counts (see
	// dropUnreadKeptClears).
	r.mu.Lock()
	ordered := r.pendingIndexLocked(resp.ID) >= 0 || slices.Contains(r.clearCmds, resp.ID)
	r.mu.Unlock()
	if ordered {
		r.dropUnreadKeptClears(resp.ID)
	}
	applied := r.applyResponse(resp)
	r.mu.Lock()
	r.forgetKeptLocked(resp.ID)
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
	// A turn waiting for its anchor will not get one now: end it without, and let
	// what Pi wrote before exiting through first.
	r.releaseSettling("", "", false)
	// Steers still waiting in Pi's queue (or parked behind a clear) died with it.
	r.discardUnresolvedSteers()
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
	if err == nil {
		err = ctx.Err()
	}
	written := false
	if err == nil {
		r.writeMu.Lock()
		err = r.tr.Write(ctx, payload)
		r.writeMu.Unlock()
		written = true
	}
	if err != nil {
		r.mu.Lock()
		delete(r.pendingCalls, id)
		// A write that never landed must not consume a command id: the next command
		// reuses it, so a retry looks exactly like the first attempt on the wire.
		// One that may have reached Pi keeps it: Pi may answer that id.
		if r.nextCmdID == num && !(written && writeMaybeDelivered(err)) {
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
	r.seedFromFile()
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

// seedFromFile reads the session file once at startup: user item ids continue
// after the branch's user messages instead of restarting at u1, and the first
// anchor lookup starts after the file's last entry (Pi's leaf after loading a
// session is the last entry it read), so it does not fetch the whole session. A
// session without a file yet has no entries before the first turn.
func (r *Runner) seedFromFile() {
	file := r.historyFile()
	entries, err := readSessionEntries(file)
	if file == "" || os.IsNotExist(err) {
		r.mu.Lock()
		r.cursor, r.cursorOK = "", true
		r.mu.Unlock()
		return
	}
	if err != nil {
		return
	}
	n, answers := 0, 0
	for _, e := range activeBranch(entries) {
		if isUserEntry(e) {
			n++
		}
	}
	for _, e := range entries {
		if isEntryRole(e, "assistant") {
			answers++
		}
	}
	r.mu.Lock()
	if r.itemSeq < n {
		r.itemSeq = n
	}
	if r.asstSeq < answers {
		r.asstSeq = answers
	}
	r.cursor, r.cursorOK = lastEntryID(entries), true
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
	"pi:entry_appended":        true,
	"pi:setStatus":             true,
	"pi:setWidget":             true,
	"pi:setTitle":              true,
	"pi:set_editor_text":       true,
	"pi:session_closed":        true,
	"pi:" + evtExtensionUIResp: true,
}

// handleRecord maps one agent record onto canonical events.
func (r *Runner) handleRecord(rec record, raw []byte) {
	switch rec.typ() {
	case evtAgentStart:
		r.mu.Lock()
		r.runActive = true
		r.runEnded = false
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
		// Low-level run boundary; retries and queued turns may still follow. Without
		// a retry Pi will not inject another steer into this run.
		r.mu.Lock()
		r.runEnded = !rec.boolean("willRetry")
		// Pi delivers a steer it takes right after its queue_update, before the
		// run's agent_end, retried or not (Pi 1.6.0). A take still waiting for its
		// message now never gets one; left in place, it would lend its client id to
		// the next user message read as a steer.
		stale := r.steerTaken
		r.steerTaken = nil
		ended := r.runEnded
		r.mu.Unlock()
		for _, item := range stale {
			r.logf("taken steer never delivered by the end of its run", "item", item.ID, "item_hash", item.TextHash)
		}
		if ended {
			r.settleParkedAtRunEnd()
		}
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
		r.emitRaw("pi:"+rec.typ(), agent.Brief(rec.typ(), 120), raw)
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
	// Pi names no turn while it runs: the id is random (unique across processes,
	// resumes and Attach), the native anchor is bound when the turn ends.
	t := &turnState{ID: runtime.NewTurnID(), Trigger: runtime.TriggerContinuation, AgentInitiated: true}
	if claim != nil {
		// Includes a steer Pi turned into a new run because the old one had settled
		// by the time it arrived: Pi answered "started" for it.
		t.ExpectPrompt = true
		t.Prompt, t.ClientMsgID = claim.Text, claim.ClientMsgID
		t.Trigger = runtime.TriggerUser
		t.AgentInitiated = false
	}
	r.turn = t
	return t
}

// emitTurnStarted publishes the start of t.
func (r *Runner) emitTurnStarted(t *turnState) {
	r.emit(func(m runtime.EventMeta) runtime.Event {
		m.TurnID = t.ID
		return runtime.TurnStartedEvent{
			EventMeta:      m,
			Trigger:        t.Trigger,
			AgentInitiated: t.AgentInitiated,
			ClientMsgID:    t.ClientMsgID,
			Prompt:         t.Prompt,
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
	// Steers left parked by a kept clear that expired after agent_end are decided
	// now at the latest (settleParkedAtRunEnd ran at agent_end, before it).
	r.settleParkedAtRunEnd()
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
	r.settleWithAnchor(t, status, apiErr)
}

// historyFile returns the session file backing this runner, if any.
func (r *Runner) historyFile() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.historyID
}

// echoFingerprint hashes a message text so queue items stay small in every checkpoint.
func echoFingerprint(text string) (string, int) {
	if text == "" {
		return "", 0
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8]), len(text)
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

// nextAssistantItemLocked allocates an assistant item id. Item ids come from
// counters, not from the random turn id, so a runner attached after a restart
// names the items exactly as the uninterrupted one would (the prefix and the
// counters are in the checkpoint); the counter continues after the session's
// existing answers (seedFromFile). The caller holds r.mu.
func (r *Runner) nextAssistantItemLocked() string {
	r.asstSeq++
	return fmt.Sprintf("%sa%d", r.itemPrefix, r.asstSeq)
}

// itemPrefixFor names the item ids of one process. Item ids only have to be
// unique within the conversation, but the counters behind them are seeded from
// the session file, and after a Rewind the file holds only the kept branch: a
// resumed process would count again from below ids the conversation already
// used. The prefix comes from the holder's random 128-bit identity (a new one for
// every process, the same across Attach, which restores it from the checkpoint)
// and the session the process was opened on, so a new process never repeats an
// earlier one's ids, and a replay of the same process names them the same way.
func itemPrefixFor(holderID, resumeTarget string) string {
	sum := sha256.Sum256([]byte(holderID + "|" + resumeTarget))
	return hex.EncodeToString(sum[:4]) + "-"
}

// nextUserItemLocked allocates a user item id, like nextAssistantItemLocked. The
// caller holds r.mu.
func (r *Runner) nextUserItemLocked() string {
	r.itemSeq++
	return fmt.Sprintf("%su%d", r.itemPrefix, r.itemSeq)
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

// openTurnForQueued opens the next turn for a follow-up Pi just read in.
func (r *Runner) openTurnForQueued(item queuedItem) {
	r.mu.Lock()
	if r.turn != nil {
		r.mu.Unlock()
		return
	}
	// Only an extension queues follow-ups (Bonfire's own after-turn queue lives in
	// RuntimeEnv), so the turn is the agent's own.
	next := &turnState{
		ID:             runtime.NewTurnID(),
		Trigger:        runtime.TriggerContinuation,
		AgentInitiated: true,
		ExpectPrompt:   true,
		Prompt:         item.Text,
	}
	r.turn = next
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

// settleTurn settles the turn's tools and ends it at once, without an anchor: the
// process is gone, or the run never reached Pi's session.
func (r *Runner) settleTurn(t *turnState, status runtime.TurnStatus, apiErr *runtime.APIError) {
	r.closeTurn(t)
	r.emitTurnEnded(t, status, apiErr, "")
}

// closeTurn makes t no longer the open turn and settles its tools.
func (r *Runner) closeTurn(t *turnState) {
	openTools := map[string]bool{}
	r.mu.Lock()
	if r.turn != nil && r.turn.ID == t.ID {
		r.turn = nil
	}
	for id := range r.openTools {
		openTools[id] = true
		delete(r.openTools, id)
	}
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
}

// emitTurnEnded publishes the end of t with its native anchor ("" when unknown).
func (r *Runner) emitTurnEnded(t *turnState, status runtime.TurnStatus, apiErr *runtime.APIError, anchor string) {
	r.mu.Lock()
	retained := make([]string, 0, len(r.ixOrder))
	retained = append(retained, r.ixOrder...)
	ctxTokens := t.ContextTokens
	ctxWindow := r.contextWindow
	r.mu.Unlock()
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
	r.emit(func(m runtime.EventMeta) runtime.Event {
		m.TurnID = t.ID
		return runtime.TurnEndedEvent{
			EventMeta:              m,
			Status:                 status,
			Error:                  apiErr,
			Usage:                  usage,
			RetainedInteractionIDs: retained,
			NativeAnchor:           anchor,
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
	t.AssistantItem = r.nextAssistantItemLocked()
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
	if t != nil {
		t.UserCount++
	}
	if isPrompt {
		t.FirstUserSeen = true
		clientMsgID := t.ClientMsgID
		itemID := r.nextUserItemLocked()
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
		// Pi delivers taken steers in order, but it removes a queue item by text
		// when any user message starts, so a prompt with the same words as a queued
		// steer reads as that steer's take: prefer the taken item with this text.
		k := slices.IndexFunc(r.steerTaken, func(q queuedItem) bool { return sameQueuedText(q, text) })
		if k < 0 {
			k = 0
		}
		taken := r.steerTaken[k]
		r.steerTaken = slices.Delete(r.steerTaken, k, k+1)
		clientMsgID = taken.ClientMsgID
		if !sameQueuedText(taken, text) {
			// The take decides, the text only cross-checks it.
			r.logf("injected steer does not match the queue item Pi took", "item", taken.ID, "item_hash", taken.TextHash, "message_hash", hash)
		}
	}
	itemID := r.nextUserItemLocked()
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
			t.AssistantItem = r.nextAssistantItemLocked()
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
			IsError:   failedExit(msg.ExitCode),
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

// describeTool builds the call for both live RPC events and session history.
func describeTool(toolUseID, name, inputJSON string, args record) runtime.ToolStartedEvent {
	ev := runtime.ToolStartedEvent{
		ToolUseID: toolUseID,
		ToolName:  name,
		InputJSON: inputJSON,
	}
	for _, key := range []string{"path", "file_path", "filePath", "notebook_path"} {
		if path := args.str(key); path != "" {
			ev.FilePath = path
			break
		}
	}
	ev.Summary = args.str("command")
	if ev.Summary == "" {
		ev.Summary = ev.FilePath
	}
	switch name {
	case "read":
		ev.ToolKind = runtime.ToolRead
	case "write":
		ev.ToolKind = runtime.ToolEdit
		content := args.str("content")
		ev.LinesAdded, ev.Diff = agent.Lines(content), agent.AddedDiff(content)
	case "edit":
		ev.ToolKind = runtime.ToolEdit
		var diffs []string
		appendEdit := func(edit record) {
			oldText, newText := edit.str("oldText"), edit.str("newText")
			added, removed := agent.LineDelta(oldText, newText)
			ev.LinesAdded += added
			ev.LinesRemoved += removed
			diffs = append(diffs, agent.EditDiff(oldText, newText))
		}
		// Pi originally took one replacement, and now also accepts edits[].
		appendEdit(args)
		edits, _ := args["edits"].([]any)
		for _, edit := range edits {
			if fields, ok := edit.(map[string]any); ok {
				appendEdit(record(fields))
			}
		}
		ev.Diff = agent.JoinDiffs(diffs...)
	case "bash":
		ev.ToolKind = runtime.ToolRun
	case "grep", "find", "ls":
		ev.ToolKind = runtime.ToolSearch
	case "web_search", "web_fetch":
		ev.ToolKind = runtime.ToolWeb
	case "task", "agent":
		ev.ToolKind = runtime.ToolAgent
	default:
		ev.ToolKind = runtime.ToolOther
	}
	return ev
}

func (r *Runner) toolStarted(rec record) {
	toolUseID := rec.str("toolCallId")
	name := rec.str("toolName")
	args := rec.sub("args")
	argsJSON := ""
	if len(args) > 0 {
		if b, err := json.Marshal(map[string]any(args)); err == nil {
			argsJSON = string(b)
		}
	}
	r.mu.Lock()
	r.openTools[toolUseID] = true
	r.mu.Unlock()
	ev := describeTool(toolUseID, name, argsJSON, args)
	r.emit(func(m runtime.EventMeta) runtime.Event {
		ev.EventMeta = m
		return ev
	})
}

// toolUpdated forwards a partial result. Pi's partialResult is the latest
// snapshot rather than a delta. A revision replaces the live output.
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
	reset := true
	if t != nil {
		if t.ToolSnapshot == nil {
			t.ToolSnapshot = map[string]toolSnap{}
		}
		prev = t.ToolSnapshot[toolUseID]
		next := toolSnap{Len: len(text)}
		if prev.Len <= len(text) {
			prefixCRC := crc32.Checksum([]byte(text[:prev.Len]), crcTable)
			reset = prefixCRC != prev.CRC
			next.CRC = crc32.Update(prefixCRC, crcTable, []byte(text[prev.Len:]))
		} else {
			next.CRC = crc32.Checksum([]byte(text), crcTable)
		}
		t.ToolSnapshot[toolUseID] = next
	}
	r.mu.Unlock()
	delta := text
	if !reset {
		delta = text[prev.Len:]
		if delta == "" {
			return
		}
	}
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.ToolOutputDeltaEvent{EventMeta: m, ToolUseID: toolUseID, Stream: runtime.StreamStdout, Delta: delta, Reset: reset}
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
			IsError:   rec.boolean("isError") || failedExit(exitCode),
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

func failedExit(code *int) bool {
	return code != nil && *code != 0
}

// ---------------------------------------------------------------- compaction and retries

func (r *Runner) compactionStart(rec record) {
	r.mu.Lock()
	r.compacting = true
	r.mu.Unlock()
	r.emitMetaPatch(func(ev *runtime.SessionMetaEvent) {
		yes := true
		ev.Compacting = &yes
	})
}

func (r *Runner) compactionEnd(rec record) {
	r.mu.Lock()
	r.compacting = false
	r.mu.Unlock()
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
