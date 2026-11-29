package codex

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type pendingCall struct {
	ch     chan rpcResult
	method string
	steer  *steerMsg // turn/steer only
	send   *userSend // turn/start only
}

type rpcResult struct {
	raw json.RawMessage
	err error
}

// openTool is a started tool Codex has not completed. seq is its start order:
// settling and persisting go oldest first, so the settled list's eviction of
// its oldest entry is deterministic.
type openTool struct {
	turnID string
	seq    uint64
}

type openIx struct {
	id         string
	rpcID      json.RawMessage
	itemID     string
	approvalID string
	kind       runtime.InteractionKind
	detail     string // command | file | permissions | question | form
	turnID     string
	answering  bool
	payload    json.RawMessage
	card       runtime.InteractionOpenedEvent
}

// steerMsg is a steer Codex accepted into a running turn and has not yet put
// on the timeline as that turn's user message. text and atts are empty after
// Attach: they went out in the QueueQueued event.
type steerMsg struct {
	id       string // the clientUserMessageId sent; the QueueEvent's MessageID
	clientID string // the caller's ClientMsgID
	turnID   string
	text     string
	atts     []runtime.Attachment
	// seen: its user message arrived while the turn/steer result was still
	// on its way (both come on one stdout, from different tasks in Codex).
	seen bool
}

// userSend is the Send(WhenNowIfIdle) whose turn/start is in flight. It is
// claimed (turned into the user's TurnStarted) by whichever comes first in the
// read loop: the turn/start result, or turn/started for its turn.
//
// Once written it is in the checkpoint (rpcKey and the input's identity), so a
// turn it starts after a daemon restart is still the user's, and it stays
// registered when Send's ctx ends first: the request is out, its turn comes.
type userSend struct {
	in      runtime.TurnInput
	turnID  string // the result's turn id, set when another turn was still running
	rpcKey  string // the turn/start request id
	written bool
	// seen: its user message arrived before the result (merged turns only).
	seen bool
	// steer: Codex put the message into a turn already announced (turn/start
	// on a running turn is merged into it), so it is reported as a steer.
	steer *steerMsg
}

type runner struct {
	host     runtime.Host
	tr       runtime.Transport
	holderID string
	caps     runtime.Caps

	ref       runtime.SessionRef
	historyID string
	cwd       string
	launcher  runtime.LauncherConfig
	options   runtime.SessionOptions

	model  string
	effort string

	mu             sync.Mutex
	nextRPC        int
	eventSeq       uint64
	lastFrame      uint64
	skipSeq        uint64
	activeTurn     string
	send           *userSend
	expectCompact  bool
	holderDetached bool
	closing        bool
	forced         bool
	turnWait       chan struct{}
	planPending    bool
	questionsLive  bool
	explicitCollab string
	settingsRev    uint64
	granular       json.RawMessage
	sandboxes      map[string]json.RawMessage
	profile        string
	forking        int
	forkKids       map[string]struct{}
	partial        []byte
	userMsgs       map[string]int
	clientByText   map[string]string
	pending        map[string]pendingCall
	openIxs        map[string]*openIx
	openTools      map[string]openTool
	toolSeq        uint64
	settledTools   []string // settled at turn end or exit, before Codex completed them; oldest first
	fileNotes      map[string]string
	fileDeletes    map[string]string // item id -> a file its change deletes
	steers         []steerMsg        // accepted, not yet read; oldest first
	noSteerTurn    string            // the active turn is a compaction: Codex takes no steer
	interruptTurn  string            // the turn the user interrupted: its unread steers are cancelled
	turnUsage      map[string]*runtime.TurnUsage
	usageOrder     []string // turn ids, oldest first; snapshot keeps the newest
	turnDone       map[string]struct{}
	bgTasks        map[string]runtime.BackgroundTask
	mcpOrder       []string
	mcpStatus      map[string]runtime.McpServerStatus
	stderr         bytes.Buffer
	exited         bool
	closeReason    runtime.CloseReason
	exitCode       int
	exitErr        string

	events       chan runtime.Event
	eventsClosed bool
	// frameMu covers one whole frame plus its checkpoint. Off-frame checkpoints
	// (Respond, Reconfigure) take it too, and never while waiting on the agent.
	// Lock order is frameMu, then emitMu, then mu.
	frameMu sync.Mutex
	emitMu  sync.Mutex
	done    chan struct{}
	once    sync.Once
}

func newRunner(host runtime.Host, tr runtime.Transport, holderID string, req runtime.OpenReq) *runner {
	caps := baseCaps()
	// Questions are only delivered in plan collaboration mode.
	caps.Questions = false
	r := &runner{
		host:           host,
		tr:             tr,
		holderID:       holderID,
		caps:           caps,
		cwd:            req.Cwd,
		launcher:       req.Launcher,
		options:        req.Options,
		effort:         req.Options.Effort,
		explicitCollab: req.Options.CollaborationMode,
		nextRPC:        1,
		sandboxes:      map[string]json.RawMessage{},
		forkKids:       map[string]struct{}{},
		userMsgs:       map[string]int{},
		clientByText:   map[string]string{},
		pending:        map[string]pendingCall{},
		openIxs:        map[string]*openIx{},
		openTools:      map[string]openTool{},
		fileNotes:      map[string]string{},
		fileDeletes:    map[string]string{},
		turnUsage:      map[string]*runtime.TurnUsage{},
		turnDone:       map[string]struct{}{},
		bgTasks:        map[string]runtime.BackgroundTask{},
		mcpStatus:      map[string]runtime.McpServerStatus{},
		events:         make(chan runtime.Event, 512),
		done:           make(chan struct{}),
	}
	if r.explicitCollab == runtime.CollaborationPlan {
		r.questionsLive = true
		r.caps.Questions = true
	}
	r.permCapsLocked()
	return r
}

func (r *runner) Ref() runtime.SessionRef {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ref
}

func (r *runner) HolderID() string { return r.holderID }

func (r *runner) Caps() runtime.Caps {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.caps
}

func (r *runner) Events() <-chan runtime.Event { return r.events }

func (r *runner) State() runtime.RunnerState {
	r.emitMu.Lock()
	seq := r.eventSeq
	r.emitMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshotLocked(seq)
}

const (
	// maxStoredText bounds each text field of a pending card kept across a
	// daemon restart. The live card is never cut; a stored one that is says so.
	maxStoredText   = 4 << 10
	maxStoredSteers = 32
	maxSettledTools = 64
	maxStoredUsage  = 8
	maxStoredMcp    = 32
	maxStoredIxs    = 64
)

// cutText cuts s to at most n bytes on a rune boundary and says how much is gone.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	const markRoom = 40 // "\n[cut: N more bytes]"
	keep := max(n-markRoom, 0)
	for keep > 0 && !utf8.RuneStart(s[keep]) {
		keep--
	}
	return s[:keep] + fmt.Sprintf("\n[cut: %d more bytes]", len(s)-keep)
}

// prefixText cuts s to at most n bytes on a rune boundary.
func prefixText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// noteUsageLocked records id as the newest usage. Caller holds r.mu.
func (r *runner) noteUsageLocked(id string) {
	if id == "" {
		return
	}
	for i, e := range r.usageOrder {
		if e == id {
			r.usageOrder = append(r.usageOrder[:i], r.usageOrder[i+1:]...)
			break
		}
	}
	r.usageOrder = append(r.usageOrder, id)
}

// newestIDs returns the last n ids from order that are still in m. If order
// is empty, the map's keys are used (Attach of an older checkpoint).
func newestIDs[T any](order []string, m map[string]T, n int) []string {
	if n <= 0 {
		return nil
	}
	var ids []string
	if len(order) == 0 {
		for id := range m {
			ids = append(ids, id)
		}
		slices.Sort(ids)
	} else {
		seen := map[string]bool{}
		for _, id := range order {
			if _, ok := m[id]; !ok || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) > n {
		ids = ids[len(ids)-n:]
	}
	return ids
}

// storeCard is the pending card as the checkpoint keeps it. The command text
// is kept once: Summary repeats Input for commands and file changes, Input
// repeats the payload for permission requests, and an amendment option's
// native data repeats its id. loadCard puts all of it back.
func storeCard(card runtime.InteractionOpenedEvent, payload json.RawMessage) (runtime.InteractionOpenedEvent, storedCardText) {
	card.EventMeta = runtime.EventMeta{TurnID: card.TurnID}
	var text storedCardText
	if card.Permission == nil {
		return card, text
	}
	p := *card.Permission
	if p.Input != "" && p.Input == string(payload) {
		text.InputIsPayload = true
		p.Input = ""
	}
	if p.Summary != "" && p.Summary == card.Permission.Input {
		text.SummaryIsInput = true
		p.Summary = ""
	}
	p.Input = cutText(p.Input, maxStoredText)
	p.Summary = cutText(p.Summary, maxStoredText)
	p.Reason = cutText(p.Reason, maxStoredText)
	if len(p.Options) > 0 {
		opts := make([]runtime.PermissionOption, len(p.Options))
		for i, o := range p.Options {
			if o.ID == string(o.NativeData) {
				o.NativeData = nil
			}
			opts[i] = o
		}
		p.Options = opts
	}
	card.Permission = &p
	return card, text
}

// loadCard undoes storeCard.
func loadCard(card runtime.InteractionOpenedEvent, text storedCardText, payload json.RawMessage) runtime.InteractionOpenedEvent {
	if card.Permission == nil {
		return card
	}
	p := *card.Permission
	if text.InputIsPayload {
		p.Input = string(payload)
	}
	if text.SummaryIsInput {
		p.Summary = p.Input
	}
	if len(p.Options) > 0 {
		opts := make([]runtime.PermissionOption, len(p.Options))
		for i, o := range p.Options {
			stored := bytes.TrimSpace(o.NativeData)
			if (len(stored) == 0 || bytes.Equal(stored, []byte("null"))) && strings.HasPrefix(o.ID, "{") && json.Valid([]byte(o.ID)) {
				o.NativeData = json.RawMessage(o.ID)
			}
			opts[i] = o
		}
		p.Options = opts
	}
	card.Permission = &p
	return card
}

// snapshotLocked copies the checkpoint. Caller holds r.mu.
func (r *runner) snapshotLocked(eventSeq uint64) runtime.RunnerState {
	st := storedState{
		NextEventSeq:   eventSeq,
		NextRPC:        r.nextRPC,
		PlanPending:    r.planPending,
		Model:          r.model,
		Effort:         r.effort,
		QuestionsLive:  r.questionsLive,
		ExplicitCollab: r.explicitCollab,
		Granular:       r.granular,
		Profile:        r.profile,
		NoSteerTurn:    r.noSteerTurn,
		InterruptTurn:  r.interruptTurn,
		Settled:        append([]string(nil), r.settledTools...),
		Closing:        r.closing,
		Forced:         r.forced,
		PartialB64:     base64.StdEncoding.EncodeToString(r.partial),
		Exited:         r.exited,
		CloseReason:    string(r.closeReason),
		ExitCode:       r.exitCode,
		ExitErr:        r.exitErr,
	}
	if len(r.sandboxes) > 0 {
		st.Sandboxes = make(map[string]json.RawMessage, len(r.sandboxes))
		for mode, obj := range r.sandboxes {
			st.Sandboxes[mode] = obj
		}
	}
	for _, ix := range r.openIxs {
		card, text := storeCard(ix.card, ix.payload)
		st.Interactions = append(st.Interactions, storedIx{
			ID: ix.id, RPCID: string(ix.rpcID), ItemID: ix.itemID, ApprovalID: ix.approvalID,
			Kind: string(ix.kind), Detail: ix.detail, TurnID: ix.turnID,
			Payload: append(json.RawMessage(nil), ix.payload...),
			Card:    card,
			Text:    text,
		})
	}
	if s := r.send; s != nil && s.written {
		// The prompt is kept cut: what Attach needs is who sent it.
		st.Send = &storedSend{
			RPCKey: s.rpcKey, TurnID: s.turnID, ClientID: s.in.ClientMsgID,
			Text: cutText(s.in.Text, maxStoredText), FromTeam: s.in.FromTeam,
		}
	}
	for _, id := range newestIDs(r.usageOrder, r.turnUsage, maxStoredUsage) {
		u := r.turnUsage[id]
		if u == nil {
			continue
		}
		if st.Usage == nil {
			st.Usage = map[string]runtime.TurnUsage{}
		}
		st.Usage[id] = *u
		st.UsageOrder = append(st.UsageOrder, id)
	}
	// A steer's text went out in its QueueEvent; RuntimeEnv keeps it by ClientMsgID.
	for _, m := range r.steers {
		st.Steers = append(st.Steers, storedSteer{
			ID: m.id, ClientID: m.clientID, TurnID: m.turnID,
			Text: cutText(m.text, maxStoredText), Attachments: m.atts,
		})
		if len(st.Steers) >= maxStoredSteers {
			break
		}
	}
	for _, id := range r.openToolIDsLocked("") {
		st.Tools = append(st.Tools, storedTool{ID: id, TurnID: r.openTools[id].turnID})
	}
	var tasks []runtime.BackgroundTask
	for _, t := range r.bgTasks {
		if t.State == "completed" {
			continue
		}
		tasks = append(tasks, t)
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].StartedAt.Before(tasks[j].StartedAt) })
	if len(tasks) > 16 {
		tasks = tasks[len(tasks)-16:]
	}
	st.Tasks = tasks
	for _, name := range r.mcpOrder {
		s := r.mcpStatus[name]
		s.Error = prefixText(s.Error, 256)
		st.Mcp = append(st.Mcp, s)
		if len(st.Mcp) >= maxStoredMcp {
			break
		}
	}
	blob, _ := json.Marshal(st)
	return runtime.RunnerState{
		Version:      1,
		Ref:          r.ref,
		HolderID:     r.holderID,
		LastSeq:      r.lastFrame,
		Launcher:     r.launcher,
		Cwd:          r.cwd,
		Options:      r.options,
		HistoryID:    r.historyID,
		ActiveTurnID: r.activeTurn,
		AdapterState: blob,
	}
}

func (r *runner) handshake(ctx context.Context, req runtime.OpenReq) error {
	go r.loop()
	if _, err := r.call(ctx, "initialize", initializeParams()); err != nil {
		return fmt.Errorf("codex initialize: %w%s", err, r.stderrSuffix())
	}
	if err := r.notify(ctx, "initialized", nil); err != nil {
		return err
	}
	params := map[string]any{}
	method := "thread/start"
	if req.ResumeNativeID != "" {
		method = "thread/resume"
		params["threadId"] = req.ResumeNativeID
		params["excludeTurns"] = true
	} else {
		params["ephemeral"] = false
		var roots []string
		if req.Cwd != "" {
			roots = append(roots, req.Cwd)
		}
		roots = append(roots, req.ExtraReadDirs...)
		if len(req.ExtraReadDirs) > 0 {
			params["runtimeWorkspaceRoots"] = roots
		}
	}
	if req.Cwd != "" {
		params["cwd"] = req.Cwd
	}
	if req.Options.Model != "" {
		params["model"] = req.Options.Model
	}
	r.mu.Lock()
	approval := r.openApprovalLocked(req.Options.PermissionMode)
	r.mu.Unlock()
	if approval != nil {
		params["approvalPolicy"] = approval
	}
	if key, val := openSandbox(req.Options.SandboxMode); key != "" {
		params[key] = val
	}
	if req.Options.ServiceTier != "" {
		params["serviceTier"] = req.Options.ServiceTier
	}
	raw, err := r.call(ctx, method, params)
	if err != nil {
		return fmt.Errorf("codex %s: %w%s", method, err, r.stderrSuffix())
	}
	r.applyThread(raw, req.ResumeNativeID)
	if r.ref.NativeID == "" {
		return fmt.Errorf("codex %s: response missing thread id", method)
	}
	return nil
}

func (r *runner) applyThread(raw json.RawMessage, resumeID string) {
	var body struct {
		Thread struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"thread"`
		Model           string          `json:"model"`
		ReasoningEffort string          `json:"reasoningEffort"`
		ApprovalPolicy  json.RawMessage `json:"approvalPolicy"`
		Sandbox         json.RawMessage `json:"sandbox"`
		Profile         json.RawMessage `json:"activePermissionProfile"`
		ServiceTier     string          `json:"serviceTier"`
	}
	_ = json.Unmarshal(raw, &body)
	id := body.Thread.ID
	if id == "" {
		id = resumeID
	}
	r.mu.Lock()
	r.ref = runtime.SessionRef{Agent: runtime.KindCodex, NativeID: id}
	if body.Model != "" {
		r.model = body.Model
		r.options.Model = body.Model
	}
	if body.ReasoningEffort != "" && r.effort == "" {
		r.effort = body.ReasoningEffort
		r.options.Effort = body.ReasoningEffort
	}
	r.noteApprovalLocked(body.ApprovalPolicy)
	r.noteSandboxLocked(body.Sandbox, body.Profile)
	if body.ServiceTier != "" {
		r.options.ServiceTier = body.ServiceTier
	}
	r.historyID = id
	r.permCapsLocked()
	r.mu.Unlock()
	r.emit(runtime.SessionBoundEvent{
		EventMeta: r.meta(""),
		Ref:       r.ref,
		HistoryID: r.historyID,
	})
	r.emit(r.metaEvent(""))
	r.checkpoint()
}

func (r *runner) Send(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	switch in.EffectiveWhen() {
	case runtime.WhenNowIfIdle:
		r.mu.Lock()
		// A requested compaction is about to run, and Codex refuses a turn/start
		// during it (ActiveTurnNotSteerable): busy, nothing written.
		if r.activeTurn != "" || r.send != nil || r.expectCompact {
			r.mu.Unlock()
			return nil, runtime.ErrTurnBusy
		}
		s := &userSend{in: in}
		r.send = s
		r.mu.Unlock()
		res, err := r.startTurn(ctx, in, s)
		if err != nil {
			r.mu.Lock()
			// Not written: nothing announced this turn, so nothing ends it. A
			// request that went out stays registered (its turn is the user's);
			// Codex's own refusal unregisters it (deliver).
			if r.send == s && !s.written {
				r.send = nil
			}
			r.mu.Unlock()
			if notSteerable(err) {
				return nil, fmt.Errorf("%w: %v", runtime.ErrTurnBusy, err)
			}
		}
		return res, err
	case runtime.WhenSteer:
		if !r.caps.Steer {
			return nil, runtime.ErrUnsupported
		}
		return r.steer(ctx, in)
	default:
		// After-turn queueing is RuntimeEnv's (contract v4). Codex's own
		// thread/queue is not used: a message is never turned into a later turn here.
		return nil, runtime.ErrUnsupported
	}
}

// startTurn writes turn/start for the in-flight r.send. The read loop claims
// the turn when the result (or turn/started) arrives, before the result is
// handed back here, so the runner is busy by the time Send returns.
func (r *runner) startTurn(ctx context.Context, in runtime.TurnInput, s *userSend) (*runtime.SendResult, error) {
	threadID := r.Ref().NativeID
	if threadID == "" {
		return nil, runtime.ErrSessionClosed
	}
	input, err := r.userInput(ctx, in)
	if err != nil {
		return nil, err
	}
	params := map[string]any{
		"threadId": threadID,
		"input":    input,
	}
	if in.ClientMsgID != "" {
		params["clientUserMessageId"] = in.ClientMsgID
	}
	r.mu.Lock()
	if r.effort != "" {
		params["effort"] = r.effort
	}
	if r.options.ServiceTier != "" {
		params["serviceTier"] = r.options.ServiceTier
	}
	// A finished plan does not switch mode. Only an explicit signal does.
	if mode := r.explicitCollab; mode == "plan" || mode == "default" {
		params["collaborationMode"] = map[string]any{
			"mode": mode,
			"settings": map[string]any{
				"model":                  emptyAsNil(r.model),
				"reasoning_effort":       emptyAsNil(r.effort),
				"developer_instructions": nil,
			},
		}
	}
	clientText := ""
	if in.ClientMsgID != "" {
		clientText = in.Text
		r.clientByText[in.Text] = in.ClientMsgID
	}
	r.mu.Unlock()
	raw, err := r.callWith(ctx, "turn/start", params, nil, s)
	if err != nil {
		if clientText != "" {
			r.mu.Lock()
			if r.clientByText[clientText] == in.ClientMsgID {
				delete(r.clientByText, clientText)
			}
			r.mu.Unlock()
		}
		return nil, err
	}
	r.mu.Lock()
	if mode := r.explicitCollab; mode == runtime.CollaborationDefault {
		r.planPending = false
		r.questionsLive = false
		r.caps.Questions = false
	} else if mode == runtime.CollaborationPlan {
		r.questionsLive = true
		r.caps.Questions = true
	}
	merged := s.steer
	r.mu.Unlock()
	if merged != nil {
		// Codex put it into a turn already running: it went in as a steer.
		return &runtime.SendResult{MessageID: merged.id, Disposition: runtime.DispositionSteered}, nil
	}
	return &runtime.SendResult{MessageID: turnIDOf(raw), Disposition: runtime.DispositionStarted}, nil
}

// turnIDOf reads turn.id from a turn/start result or a turn notification.
func turnIDOf(raw json.RawMessage) string {
	var body struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(raw, &body)
	return body.Turn.ID
}

// steer joins the running turn with turn/steer. A steer Codex cannot take is
// refused before anything is written, never put off to a later turn:
//   - no turn running: DispositionNotThisTurn (RuntimeEnv may start one);
//   - a turn/start in flight, or a compaction turn (Codex refuses
//     activeTurnNotSteerable for it): ErrTurnBusy, so RuntimeEnv keeps it queued.
//
// Accepted, it is reported as QueueQueued, then QueueCompleted when Codex puts
// it in the turn as a user message, or QueueDiscarded if the turn ends first.
func (r *runner) steer(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	r.mu.Lock()
	turnID := r.activeTurn
	starting := r.send != nil
	noSteer := turnID != "" && r.noSteerTurn == turnID
	threadID := r.ref.NativeID
	r.mu.Unlock()
	switch {
	case turnID == "" && starting:
		return nil, runtime.ErrTurnBusy
	case turnID == "":
		return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
	case noSteer:
		return nil, fmt.Errorf("%w: codex takes no steer during compaction", runtime.ErrTurnBusy)
	case r.steersFull(turnID):
		// Every accepted steer is tracked to Completed, Discarded or Cancelled;
		// one more than the table holds is refused, not evicted.
		return nil, fmt.Errorf("%w: %d steers wait in this turn", runtime.ErrTurnBusy, maxStoredSteers)
	}
	input, err := r.userInput(ctx, in)
	if err != nil {
		return nil, err
	}
	// The id ties the turn's user message back to this steer.
	id := in.ClientMsgID
	if id == "" {
		id = "steer_" + strings.TrimPrefix(runtime.NewTurnID(), "t_")
	}
	params := map[string]any{
		"threadId":            threadID,
		"expectedTurnId":      turnID,
		"input":               input,
		"clientUserMessageId": id,
	}
	r.mu.Lock()
	r.clientByText[in.Text] = id
	r.mu.Unlock()
	// The read loop takes the steer in when the result arrives, in order
	// with the turn's own frames (acceptSteerLocked).
	m := &steerMsg{id: id, clientID: in.ClientMsgID, turnID: turnID, text: in.Text, atts: in.Attachments}
	if _, err := r.callWith(ctx, "turn/steer", params, m, nil); err != nil {
		r.mu.Lock()
		if r.clientByText[in.Text] == id {
			delete(r.clientByText, in.Text)
		}
		gone := r.activeTurn != turnID
		r.mu.Unlock()
		if notSteerable(err) {
			return nil, fmt.Errorf("%w: %v", runtime.ErrTurnBusy, err)
		}
		// Codex refused it because that turn is over ("no active turn to
		// steer", "expected active turn id ... but found ..."). Its answer may
		// come before the turn's turn/completed is read.
		if steerTurnOver(err) || (gone && isRPCError(err)) {
			return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
		}
		return nil, err
	}
	return &runtime.SendResult{MessageID: id, Disposition: runtime.DispositionSteered}, nil
}

func (r *runner) Interrupt(ctx context.Context) (*runtime.InterruptResult, error) {
	if !r.caps.Interrupt {
		return nil, runtime.ErrUnsupported
	}
	r.mu.Lock()
	turnID := r.activeTurn
	threadID := r.ref.NativeID
	r.mu.Unlock()
	if turnID == "" {
		return nil, runtime.ErrNoActiveTurn
	}
	// The user stops this turn: its unread steers are cancelled, not handed
	// back to be sent again (onTurnCompleted).
	r.mu.Lock()
	prev := r.interruptTurn
	r.interruptTurn = turnID
	r.mu.Unlock()
	r.cancelOpen(ctx, turnID)
	if _, written, err := r.callOut(ctx, "turn/interrupt", map[string]any{
		"threadId": threadID,
		"turnId":   turnID,
	}, nil, nil); err != nil {
		// Out and not refused (the caller's ctx ended first), it may still
		// stop the turn: the mark stays. Unwritten or refused, it is undone.
		if !written || isRPCError(err) {
			r.mu.Lock()
			if r.interruptTurn == turnID && r.activeTurn == turnID {
				r.interruptTurn = prev
			}
			r.mu.Unlock()
		}
		return nil, err
	}
	if !r.waitTurnEnd(ctx, turnID) {
		return &runtime.InterruptResult{Unconfirmed: true}, nil
	}
	return &runtime.InterruptResult{}, nil
}

// waitTurnEnd waits for turn/completed (or the process exit that settles the
// turn). A detached holder will not report either, so it stops waiting at once.
func (r *runner) waitTurnEnd(ctx context.Context, turnID string) bool {
	timer := time.NewTimer(runtime.DefaultInterruptConfirmTimeout)
	defer timer.Stop()
	for {
		r.mu.Lock()
		if r.activeTurn != turnID || r.exited {
			r.mu.Unlock()
			return true
		}
		if r.holderDetached {
			r.mu.Unlock()
			return false
		}
		ch := r.turnWait
		if ch == nil {
			ch = make(chan struct{})
			r.turnWait = ch
		}
		r.mu.Unlock()
		select {
		case <-ch:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// cancelReply is Codex's own "the user did not answer" for a pending request,
// sent when the turn is interrupted under it. Command and file approvals have
// a cancel decision, a permissions request is answered with an empty grant, a
// form with the cancel action. A question has no cancel in
// ToolRequestUserInputResponse, so ok is false.
func cancelReply(ix *openIx) (result any, ok bool) {
	switch ix.detail {
	case "form":
		return map[string]any{"action": "cancel", "content": nil, "_meta": nil}, true
	case "permissions":
		return map[string]any{"permissions": map[string]any{}, "scope": "turn"}, true
	case "question":
		return nil, false
	default:
		return map[string]any{"decision": "cancel"}, true
	}
}

// cancelUnanswered is Respond's answer to Resolution.Cancel; nothing is
// written. Codex has no native way to close a question unanswered:
// ToolRequestUserInputResponse is only answers, and an empty answer is not a
// dismissal. Approvals and permission requests carry their own refusal
// (decline), forms their own FormCancel action.
func cancelUnanswered(detail string, kind runtime.InteractionKind) error {
	if detail == "question" {
		return fmt.Errorf("codex: a question cannot be closed unanswered: %w", runtime.ErrUnsupported)
	}
	return fmt.Errorf("codex: a %s card is closed with its own answer, not Cancel: %w", kind, runtime.ErrInvalidOption)
}

func (r *runner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	// Cancel with an answer, or on a form: refused before anything else.
	if err := res.CheckCancel(); err != nil {
		return err
	}
	if res.Kind != runtime.InteractionPermission && res.Kind != runtime.InteractionQuestion && res.Kind != runtime.InteractionForm && res.Kind != "" {
		return runtime.ErrUnsupported
	}
	r.mu.Lock()
	ix := r.openIxs[interactionID]
	if ix == nil || ix.answering {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	if res.Cancel {
		detail, kind := ix.detail, ix.kind
		r.mu.Unlock()
		return cancelUnanswered(detail, kind)
	}
	ix.answering = true
	r.mu.Unlock()
	rollback := func() {
		r.mu.Lock()
		if cur := r.openIxs[interactionID]; cur != nil {
			cur.answering = false
		}
		r.mu.Unlock()
	}
	var result any
	switch ix.detail {
	case "permissions":
		if res.Permission == nil || res.Permission.OptionID == "" {
			rollback()
			return runtime.ErrInvalidOption
		}
		if res.Permission.OptionID == "decline" {
			result, _ = cancelReply(ix)
			break
		}
		scope := "turn"
		if res.Permission.OptionID == "session" {
			scope = "session"
		}
		result = map[string]any{"permissions": json.RawMessage(ix.payload), "scope": scope}
	case "form":
		action := "cancel"
		var content any
		if res.Form != nil && res.Form.Action != "" {
			action = string(res.Form.Action)
			content = res.Form.Content
		}
		result = map[string]any{"action": action, "content": content, "_meta": nil}
	case "question":
		answers := map[string]any{}
		for _, a := range res.Answers {
			sel := a.Selected
			if len(sel) == 0 && a.Text != "" {
				sel = []string{a.Text}
			}
			answers[a.QuestionID] = map[string]any{"answers": sel}
		}
		result = map[string]any{"answers": answers}
	default:
		if res.Permission == nil || res.Permission.OptionID == "" {
			rollback()
			return runtime.ErrInvalidOption
		}
		result = map[string]any{"decision": decisionValue(res.Permission.OptionID)}
	}
	if err := r.reply(ctx, ix.rpcID, result); err != nil {
		rollback()
		return err
	}
	r.settleIx(interactionID, runtime.IxResolved)
	return nil
}

// knownModel resolves a model id or display name to the id Codex takes.
func (r *runner) knownModel(ctx context.Context, name string) (string, error) {
	r.mu.Lock()
	current := r.model
	r.mu.Unlock()
	if name == current {
		return name, nil
	}
	models, err := r.Models(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range models {
		if m.ID == name {
			return m.ID, nil
		}
	}
	for _, m := range models {
		if m.Label == name {
			return m.ID, nil
		}
	}
	return "", fmt.Errorf("%w: model %q", runtime.ErrInvalidOption, name)
}

func canonicalCollab(mode string) (string, error) {
	switch mode {
	case "", runtime.CollaborationDefault, runtime.CollaborationPlan:
		return mode, nil
	default:
		return "", fmt.Errorf("%w: collaboration mode %q", runtime.ErrUnsupported, mode)
	}
}

func (r *runner) Reconfigure(ctx context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	mode := opts.CollaborationMode
	if mode != "" {
		var err error
		mode, err = canonicalCollab(mode)
		if err != nil {
			return nil, err
		}
	}
	if opts.PermissionMode != "" || opts.SandboxMode != "" {
		if !r.caps.LivePermissionSwitch {
			return nil, runtime.ErrUnsupported
		}
	}
	params := map[string]any{"threadId": r.Ref().NativeID}
	model := opts.Model
	if model != "" {
		id, err := r.knownModel(ctx, model)
		if err != nil {
			return nil, err
		}
		model = id
		params["model"] = model
	}
	if opts.Effort != "" {
		params["effort"] = opts.Effort
	}
	if opts.ServiceTier != "" {
		params["serviceTier"] = opts.ServiceTier
	}
	r.mu.Lock()
	if opts.PermissionMode != "" {
		policy, err := r.approvalUpdateLocked(opts.PermissionMode)
		if err != nil {
			r.mu.Unlock()
			return nil, err
		}
		params["approvalPolicy"] = policy
	}
	if opts.SandboxMode != "" {
		key, val, err := r.sandboxUpdateLocked(opts.SandboxMode)
		if err != nil {
			r.mu.Unlock()
			return nil, err
		}
		params[key] = val
	}
	r.mu.Unlock()
	if len(params) == 1 {
		if mode != "" {
			r.mu.Lock()
			r.applyCollabLocked(mode)
			r.mu.Unlock()
			meta := r.metaEvent("")
			caps := r.Caps()
			meta.Caps = &caps
			r.emit(meta)
			r.checkpoint()
		}
		r.mu.Lock()
		applied := r.options
		r.mu.Unlock()
		return &runtime.ReconfigureResult{Applied: applied, EffectiveNextTurn: mode != ""}, nil
	}
	// thread/settings/update returns {}. The notification is the applied state.
	// If it arrives before we record the request, do not overwrite it.
	r.mu.Lock()
	seen := r.settingsRev
	r.mu.Unlock()
	if _, err := r.call(ctx, "thread/settings/update", params); err != nil {
		return nil, err
	}
	if mode != "" {
		r.mu.Lock()
		r.applyCollabLocked(mode)
		r.mu.Unlock()
	}
	r.mu.Lock()
	if r.settingsRev == seen {
		if model != "" {
			r.model = model
			r.options.Model = model
		}
		if opts.Effort != "" {
			r.effort = opts.Effort
			r.options.Effort = opts.Effort
		}
		if opts.ServiceTier != "" {
			r.options.ServiceTier = opts.ServiceTier
		}
		if opts.PermissionMode != "" {
			r.options.PermissionMode = opts.PermissionMode
		}
		if opts.SandboxMode != "" {
			r.options.SandboxMode = opts.SandboxMode
		}
	}
	applied := r.options
	caps := r.caps
	r.mu.Unlock()
	meta := r.metaEvent("")
	if mode != "" {
		meta.Caps = &caps
	}
	r.emit(meta)
	r.checkpoint()
	return &runtime.ReconfigureResult{Applied: applied, EffectiveNextTurn: true}, nil
}

// maxListPages bounds paging through a list the server returns in pages.
const maxListPages = 50

func (r *runner) Models(ctx context.Context) ([]runtime.Model, error) {
	type modelRow struct {
		ID          string   `json:"id"`
		DisplayName string   `json:"displayName"`
		Description string   `json:"description"`
		IsDefault   bool     `json:"isDefault"`
		Modalities  []string `json:"inputModalities"`
		Efforts     []struct {
			ReasoningEffort string `json:"reasoningEffort"`
		} `json:"supportedReasoningEfforts"`
	}
	var rows []modelRow
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		params := map[string]any{"limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := r.call(ctx, "model/list", params)
		if err != nil {
			return nil, err
		}
		var body struct {
			Data       []modelRow `json:"data"`
			NextCursor *string    `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, err
		}
		rows = append(rows, body.Data...)
		if body.NextCursor == nil || *body.NextCursor == "" || *body.NextCursor == cursor {
			break
		}
		cursor = *body.NextCursor
	}
	r.mu.Lock()
	currentID := r.model
	r.mu.Unlock()
	out := make([]runtime.Model, 0, len(rows))
	for _, m := range rows {
		eff := make([]string, 0, len(m.Efforts))
		for _, e := range m.Efforts {
			if e.ReasoningEffort != "" {
				eff = append(eff, e.ReasoningEffort)
			}
		}
		img := false
		for _, mod := range m.Modalities {
			if mod == "image" {
				img = true
			}
		}
		cur := m.ID == currentID
		if currentID == "" {
			cur = m.IsDefault
		}
		out = append(out, runtime.Model{
			ID:            m.ID,
			Label:         m.DisplayName,
			Description:   m.Description,
			Current:       cur,
			Efforts:       eff,
			SupportsImage: img,
		})
	}
	return out, nil
}

func (r *runner) Commands(ctx context.Context) ([]runtime.Command, error) {
	raw, err := r.call(ctx, "skills/list", map[string]any{
		"cwds":        []string{r.cwd},
		"forceReload": false,
	})
	if err != nil {
		return nil, err
	}
	var body struct {
		Data []struct {
			Skills []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"skills"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	var out []runtime.Command
	seen := map[string]struct{}{}
	for _, row := range body.Data {
		for _, sk := range row.Skills {
			if sk.Name == "" {
				continue
			}
			if _, ok := seen[sk.Name]; ok {
				continue
			}
			seen[sk.Name] = struct{}{}
			out = append(out, runtime.Command{Name: sk.Name, Description: sk.Description, Kind: "skill"})
		}
	}
	r.emit(runtime.CommandsUpdatedEvent{EventMeta: r.meta(""), Commands: out})
	return out, nil
}

func (r *runner) Compact(ctx context.Context, _ string) error {
	if !r.caps.Compact {
		return runtime.ErrUnsupported
	}
	r.mu.Lock()
	r.expectCompact = true
	r.mu.Unlock()
	_, err := r.call(ctx, "thread/compact/start", map[string]any{"threadId": r.Ref().NativeID})
	if err != nil {
		r.mu.Lock()
		r.expectCompact = false
		// Send was busy for a compaction that will not run.
		idle := r.idleEventLocked()
		r.mu.Unlock()
		if idle != nil {
			r.emit(*idle)
		}
	}
	return err
}

func (r *runner) Rewind(ctx context.Context, req runtime.RewindReq) (*runtime.RewindResult, error) {
	if req.RestoreCode || req.DryRun {
		return nil, runtime.ErrUnsupported
	}
	if !r.caps.RewindConversation {
		return nil, runtime.ErrUnsupported
	}
	turnID := r.resolveTurn(req.Target)
	if turnID == "" {
		return nil, runtime.ErrNotFound
	}
	// 0.172 ends a running turn (interrupted) before it reverts. The user
	// asked for that: the turn's unread steers are cancelled, as on Interrupt.
	r.mu.Lock()
	running, prev := r.activeTurn, r.interruptTurn
	if running != "" {
		r.interruptTurn = running
	}
	r.mu.Unlock()
	if _, written, err := r.callOut(ctx, "thread/revert", map[string]any{
		"threadId":     r.Ref().NativeID,
		"beforeTurnId": turnID,
	}, nil, nil); err != nil {
		if running != "" && (!written || isRPCError(err)) {
			r.mu.Lock()
			if r.interruptTurn == running && r.activeTurn == running {
				r.interruptTurn = prev
			}
			r.mu.Unlock()
		}
		if serverMissing(err) {
			return nil, fmt.Errorf("%w: %v", runtime.ErrNotFound, err)
		}
		return nil, err
	}
	// No replay here: RuntimeEnv reloads the rewritten thread with ReadHistory.
	r.emit(runtime.HistoryRewrittenEvent{EventMeta: r.meta(""), FullRewrite: true})
	return &runtime.RewindResult{Rewritten: true}, nil
}

// resolveTurn names the Codex turn a TurnRef points at, by anchor only.
// Codex's TurnID is its own turn id, so it is the NativeAnchor too: Anchor
// wins, then TurnID. An empty ref is "" (the latest state). Whether the turn
// exists is the server's to say ("turn not found"), never guessed here.
func (r *runner) resolveTurn(at runtime.TurnRef) string {
	if at.Anchor != "" {
		return at.Anchor
	}
	return at.TurnID
}

// applyCollabLocked stores an explicit plan or default mode. Empty is rejected
// by the caller. A finished plan item does not call this; ordinary Send leaves
// the mode alone. SessionOptions.CollaborationMode is the contract switch.
func (r *runner) applyCollabLocked(mode string) {
	r.explicitCollab = mode
	r.options.CollaborationMode = mode
	switch mode {
	case runtime.CollaborationPlan:
		r.questionsLive = true
		r.caps.Questions = true
	case runtime.CollaborationDefault:
		r.planPending = false
		r.questionsLive = false
		r.caps.Questions = false
	}
}

// maxForkKids bounds the forks whose stray notifications are kept off the
// parent's timeline.
const maxForkKids = 16

func (r *runner) Fork(ctx context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	latest := at.IsEmpty()
	if latest && !r.caps.Fork {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	if !latest && !r.caps.ForkFromTurn {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	params := map[string]any{
		"threadId": r.Ref().NativeID,
		// The new thread is opened separately; its turns are not needed here.
		"excludeTurns": true,
		// A goal carried into the fork must not start a turn in this process.
		"deferGoalContinuation": true,
	}
	if !latest {
		// lastTurnId forks through that turn, inclusive.
		params["lastTurnId"] = r.resolveTurn(at)
	}
	// The fork is loaded into this app-server and announces itself (MCP
	// startup) before thread/fork returns. Those notifications are not ours.
	r.mu.Lock()
	r.forking++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.forking--
		r.mu.Unlock()
	}()
	raw, err := r.call(ctx, "thread/fork", params)
	if err != nil {
		if serverMissing(err) {
			return runtime.SessionRef{}, fmt.Errorf("%w: %v", runtime.ErrNotFound, err)
		}
		return runtime.SessionRef{}, err
	}
	var body struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	_ = json.Unmarshal(raw, &body)
	child := body.Thread.ID
	if child == "" {
		return runtime.SessionRef{}, fmt.Errorf("codex thread/fork: missing thread id")
	}
	r.mu.Lock()
	if len(r.forkKids) >= maxForkKids {
		r.forkKids = map[string]struct{}{}
	}
	r.forkKids[child] = struct{}{}
	r.mu.Unlock()
	ref := runtime.SessionRef{Agent: runtime.KindCodex, NativeID: child}
	// Drop the fork from this process so its events stay out of the parent.
	// The fork exists either way; its id must reach the caller.
	if _, err := r.call(ctx, "thread/unsubscribe", map[string]any{"threadId": child}); err != nil {
		r.emit(runtime.NoticeEvent{
			EventMeta:  r.meta(""),
			NoticeKind: "warning",
			Text:       fmt.Sprintf("fork %s stays loaded in this Codex process: thread/unsubscribe failed: %v", child, err),
		})
	}
	return ref, nil
}

func (r *runner) SideQuestion(context.Context, runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	return nil, runtime.ErrUnsupported
}

// addOpenToolLocked records a started tool. A repeated start keeps its first
// place in the start order. Caller holds r.mu.
func (r *runner) addOpenToolLocked(id, turnID string) {
	t, ok := r.openTools[id]
	if !ok {
		r.toolSeq++
		t.seq = r.toolSeq
	}
	t.turnID = turnID
	r.openTools[id] = t
}

// openToolIDsLocked lists the open tools of turnID (all of them when turnID
// is empty) in start order. Caller holds r.mu.
func (r *runner) openToolIDsLocked(turnID string) []string {
	ids := make([]string, 0, len(r.openTools))
	for id, t := range r.openTools {
		if turnID == "" || t.turnID == turnID {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Compare(r.openTools[a].seq, r.openTools[b].seq)
	})
	return ids
}

func (r *runner) BackgroundTasks(context.Context) ([]runtime.BackgroundTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]runtime.BackgroundTask, 0, len(r.bgTasks))
	for _, t := range r.bgTasks {
		out = append(out, t)
	}
	return out, nil
}

func (r *runner) StopTask(context.Context, runtime.StopTaskReq) error {
	return runtime.ErrUnsupported
}

func (r *runner) CanIdleRelease() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exited {
		return false, "process exited"
	}
	if r.activeTurn != "" || r.send != nil {
		return false, "turn in progress"
	}
	if len(r.openIxs) > 0 {
		return false, "interaction pending"
	}
	for _, t := range r.bgTasks {
		if t.State == "running" {
			return false, "background task running"
		}
	}
	return true, ""
}

// Close stops the app-server. The exit that follows is reported as asked for:
// CloseKilled after a forced close, CloseNormal after a graceful one, and a
// turn still running reads as interrupted, not failed. The intent is in the
// checkpoint, so an exit read after a daemon restart is classified the same way.
func (r *runner) Close(ctx context.Context, force bool) error {
	r.mu.Lock()
	prevClosing, prevForced := r.closing, r.forced
	r.closing = true
	if force {
		r.forced = true
	}
	r.mu.Unlock()
	var err error
	if force {
		err = r.tr.Terminate(ctx, true)
	} else {
		_ = r.tr.CloseStdin()
		err = r.tr.Terminate(ctx, false)
	}
	if err != nil {
		r.mu.Lock()
		r.closing, r.forced = prevClosing, prevForced
		r.mu.Unlock()
		return err
	}
	r.checkpoint()
	return nil
}

func (r *runner) userInput(ctx context.Context, in runtime.TurnInput) ([]any, error) {
	items := []any{map[string]any{"type": "text", "text": in.Text, "text_elements": []any{}}}
	for _, a := range in.Attachments {
		path, err := materializeImage(r.host, r.Ref().SessionID(), a)
		if err != nil {
			return nil, err
		}
		items = append(items, map[string]any{"type": "localImage", "path": path})
	}
	_ = ctx
	return items, nil
}

func materializeImage(host runtime.Host, sessionID string, a runtime.Attachment) (string, error) {
	if !strings.HasPrefix(a.Mime, "image/") {
		return "", runtime.ErrInvalidAttachment
	}
	if a.Path != "" {
		return a.Path, nil
	}
	if a.BlobID == "" {
		return "", runtime.ErrInvalidAttachment
	}
	_, data, err := host.ReadBlob(sessionID, a.BlobID)
	if err != nil {
		return "", err
	}
	name := filepath.Base(a.Name)
	if name == "." || name == ".." || name == string(filepath.Separator) || name == "" {
		name = a.BlobID
	}
	dir := host.InboxDir(sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func emptyAsNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}
