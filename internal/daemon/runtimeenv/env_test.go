package runtimeenv_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// --- Deterministic fake clock ---

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Unix(1_760_000_000, 0).UTC()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// --- Recording Uplink (captures exact proto sequence sent to hub) ---

type recordingUplink struct {
	mu     sync.Mutex
	events []*pb.Envelope
	notify chan struct{}
}

func newRecordingUplink() *recordingUplink {
	return &recordingUplink{notify: make(chan struct{}, 1)}
}

func (u *recordingUplink) Notify(_ context.Context, ev *pb.Envelope) error {
	u.mu.Lock()
	u.events = append(u.events, proto.Clone(ev).(*pb.Envelope))
	u.mu.Unlock()
	select {
	case u.notify <- struct{}{}:
	default:
	}
	return nil
}

func (u *recordingUplink) snapshot() []*pb.Envelope {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]*pb.Envelope, len(u.events))
	copy(out, u.events)
	return out
}

func (u *recordingUplink) waitFor(t *testing.T, desc string, pred func([]*pb.Envelope) bool) []*pb.Envelope {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		snap := u.snapshot()
		if pred(snap) {
			return snap
		}
		select {
		case <-u.notify:
		case <-deadline:
			t.Fatalf("timed out waiting for %s (got %d envelopes)", desc, len(snap))
		}
	}
}

// --- Fake HolderManager backed by runtimetest.ReplayTransport ---

type fakeHolderEntry struct {
	holderID         string
	sessionKey       string
	spec             runtime.LaunchSpec
	tr               *runtimetest.ReplayTransport
	liveTr           *runtimetest.ReplayTransport // most recently connected/spawned transport
	alive            bool
	completedUnacked bool
	terminated       bool
	connectFromSeq   *uint64 // optional override to force replay of Seq <= LastSeq
	onAck            func(seq uint64)
}

type fakeHolderManager struct {
	mu         sync.Mutex
	seq        int
	holders    map[string]*fakeHolderEntry
	cleaned    []string
	scanErr    error
	connectErr error
	onSpawn    func(entry *fakeHolderEntry)
}

func newFakeHolderManager() *fakeHolderManager {
	return &fakeHolderManager{holders: map[string]*fakeHolderEntry{}}
}

func (m *fakeHolderManager) Spawn(_ context.Context, sessionKey string, spec runtime.LaunchSpec) (runtime.SpawnResult, error) {
	m.mu.Lock()
	m.seq++
	id := fmt.Sprintf("holder-%04d", m.seq)
	rt := runtimetest.NewManualTransport()
	entry := &fakeHolderEntry{
		holderID:   id,
		sessionKey: sessionKey,
		spec: runtime.LaunchSpec{
			Argv: slices.Clone(spec.Argv),
			Cwd:  spec.Cwd,
			Env:  maps.Clone(spec.Env),
		},
		tr:     rt,
		liveTr: rt,
		alive:  true,
	}
	m.holders[id] = entry
	cb := m.onSpawn
	m.mu.Unlock()

	if cb != nil {
		cb(entry)
	}
	var tr runtime.Transport = rt
	if entry.onAck != nil {
		tr = &ackSpyTransport{Transport: rt, onAck: entry.onAck}
	}
	return runtime.SpawnResult{Transport: tr, HolderID: id}, nil
}

func (m *fakeHolderManager) Connect(_ context.Context, holderID string, lastAckSeq uint64) (runtime.Transport, error) {
	m.mu.Lock()
	entry := m.holders[holderID]
	connErr := m.connectErr
	m.mu.Unlock()
	if connErr != nil {
		return nil, connErr
	}
	if entry == nil {
		return nil, fmt.Errorf("holder %q not found", holderID)
	}
	from := lastAckSeq
	if entry.connectFromSeq != nil {
		from = *entry.connectFromSeq
	}
	resumed := entry.tr.ResumeFrom(from)
	m.mu.Lock()
	entry.liveTr = resumed
	m.mu.Unlock()
	if entry.onAck != nil {
		return &ackSpyTransport{Transport: resumed, onAck: entry.onAck}, nil
	}
	return resumed, nil
}

func (m *fakeHolderManager) detachLive(holderID string) error {
	m.mu.Lock()
	entry := m.holders[holderID]
	var live *runtimetest.ReplayTransport
	if entry != nil {
		live = entry.liveTr
	}
	m.mu.Unlock()
	if live == nil {
		return fmt.Errorf("holder %q has no live transport", holderID)
	}
	return live.Detach()
}

func (m *fakeHolderManager) Scan(_ context.Context) ([]runtimeenv.SurvivingHolder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.scanErr != nil {
		return nil, m.scanErr
	}
	var out []runtimeenv.SurvivingHolder
	for _, h := range m.holders {
		if h.alive || h.completedUnacked {
			out = append(out, runtimeenv.SurvivingHolder{
				HolderID:         h.holderID,
				SessionKey:       h.sessionKey,
				Alive:            h.alive,
				CompletedUnacked: h.completedUnacked,
				Terminated:       h.terminated,
			})
		}
	}
	return out, nil
}

func (m *fakeHolderManager) Cleanup(_ context.Context, holderID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleaned = append(m.cleaned, holderID)
	delete(m.holders, holderID)
	return nil
}

func (m *fakeHolderManager) wasCleaned(holderID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(m.cleaned, holderID)
}

func (m *fakeHolderManager) get(holderID string) *fakeHolderEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.holders[holderID]
}

func (m *fakeHolderManager) latest() *fakeHolderEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *fakeHolderEntry
	for _, h := range m.holders {
		if best == nil || h.holderID > best.holderID {
			best = h
		}
	}
	return best
}

type ackSpyTransport struct {
	runtime.Transport
	onAck func(seq uint64)
}

func (s *ackSpyTransport) Ack(seq uint64) error {
	if s.onAck != nil {
		s.onAck(seq)
	}
	return s.Transport.Ack(seq)
}

// --- Protocol-driven fake Adapter using ReplayTransport frames ---
//
// Wire JSON lines written to stdout:
//   {"type":"turn_start","turn_id":"...","prompt":"...","client_msg_id":"..."}
//   {"type":"text_delta","turn_id":"...","delta":"..."}
//   {"type":"tool_start","turn_id":"...","id":"...","name":"...","kind":"...","summary":"..."}
//   {"type":"tool_done","turn_id":"...","id":"...","output":"..."}
//   {"type":"message","turn_id":"...","role":"assistant","text":"..."}
//   {"type":"perm_req","turn_id":"...","native_key":"...","tool":"Bash","summary":"..."}
//   {"type":"perm_closed","id":"...","reason":"resolved"}
//   {"type":"turn_end","turn_id":"...","status":"completed","cost":0.01,"ctx_tokens":1000,"ctx_window":200000}
//   {"type":"meta","title":"...","model":"...","perm":"...","sandbox":"..."}
//   {"type":"todos","items":[...]}
//   {"type":"raw","raw_type":"...","summary":"...","visible":true}
//   {"type":"bg","task_id":"...","state":"running|completed","desc":"..."}
//   {"type":"queue","state":"queued|started","text":"..."}

type wireMsg struct {
	Type         string             `json:"type"`
	TurnID       string             `json:"turn_id,omitempty"`
	NativeAnchor string             `json:"native_anchor,omitempty"`
	Prompt       string             `json:"prompt,omitempty"`
	ClientMsgID  string             `json:"client_msg_id,omitempty"`
	Delta        string             `json:"delta,omitempty"`
	ID           string             `json:"id,omitempty"`
	Name         string             `json:"name,omitempty"`
	Kind         string             `json:"kind,omitempty"`
	Summary      string             `json:"summary,omitempty"`
	Output       string             `json:"output,omitempty"`
	Role         string             `json:"role,omitempty"`
	Text         string             `json:"text,omitempty"`
	NativeKey    string             `json:"native_key,omitempty"`
	Tool         string             `json:"tool,omitempty"`
	Reason       string             `json:"reason,omitempty"`
	Status       string             `json:"status,omitempty"`
	Cost         float64            `json:"cost,omitempty"`
	CtxTokens    uint64             `json:"ctx_tokens,omitempty"`
	CtxWindow    uint64             `json:"ctx_window,omitempty"`
	Title        string             `json:"title,omitempty"`
	Model        string             `json:"model,omitempty"`
	Perm         string             `json:"perm,omitempty"`
	Sandbox      string             `json:"sandbox,omitempty"`
	RawType      string             `json:"raw_type,omitempty"`
	Interjection bool               `json:"interjection,omitempty"`
	Visible      *bool              `json:"visible,omitempty"`
	TaskID       string             `json:"task_id,omitempty"`
	State        string             `json:"state,omitempty"`
	Desc         string             `json:"desc,omitempty"`
	Todos        []runtime.TodoItem `json:"todos,omitempty"`
	Trigger      string             `json:"trigger,omitempty"`
	Idle         *bool              `json:"idle,omitempty"`
}

type fakeAdapter struct {
	kind       runtime.Kind
	minVersion string
	caps       runtime.Caps
	probeRes   runtime.ProbeResult

	mu                   sync.Mutex
	openCount            int
	attachCount          int
	sendCount            int
	sendAttempts         int
	rewindCount          int
	forkCount            int
	sendInputs           []runtime.TurnInput
	rewindReqs           []runtime.RewindReq
	forkRefs             []runtime.TurnRef
	attachEmitted        []runtime.Event
	lastOpenReq          runtime.OpenReq
	lastSendInput        runtime.TurnInput
	lastResolution       runtime.Resolution
	canIdle              bool
	canIdleReason        string
	reconfigRestart      bool
	sendErr              error
	firstSendDisposition runtime.SendDisposition
	openErr              error
	attachErr            error
	attachPanic          bool
	panicOnWireType      string
	hangAfterFirstFrame  bool
	delayCloseGate       chan struct{} // when non-nil, Close waits on gate before terminating
	closeRespectsCtx     bool          // when true, Close blocks on delayCloseGate and returns ctx.Err() if canceled
	overrideOpenRef      *runtime.SessionRef
	interruptUnconfirmed bool
	// interruptFn, if set, answers Interrupt (it may block).
	interruptFn       func() error
	hangGracefulClose bool
	hangImportAttach  bool
	readHistoryEvents []runtime.Event
	activeRunner      *fakeRunner
	// sendFn, when set, answers Send first: handled false lets the normal
	// fake Send run.
	sendFn func(in runtime.TurnInput) (res *runtime.SendResult, err error, handled bool)
	// respondErr is what Respond returns (after recording the resolution).
	respondErr error
	// readHistoryFn, when set, answers ReadHistory.
	readHistoryFn func(historyID, cursor string) (*runtime.HistoryBatch, error)
	// readHistoryCtxFn is readHistoryFn with the read's context.
	readHistoryCtxFn func(ctx context.Context, historyID, cursor string) (*runtime.HistoryBatch, error)
	// historyReads records the cursor of every ReadHistory call.
	historyReads []string
	// busyUntilTurnStarts makes a turn-starting Send leave the fake busy
	// until the turn starts or ends: another turn-starting Send meanwhile
	// gets ErrTurnBusy, as from a real agent (the v4 queue tests).
	busyUntilTurnStarts bool
	// rewindFullRewrite makes a real Rewind rewrite the transcript in place
	// and emit HistoryRewrittenEvent{FullRewrite: true}, as Codex does.
	rewindFullRewrite bool
	// rewindNewHistory is the FullRewrite event's NewHistory.
	rewindNewHistory string
	// afterFullRewrite runs after Rewind emitted the FullRewrite event and
	// before it returns.
	afterFullRewrite func()
}

func newFakeAdapter(kind runtime.Kind) *fakeAdapter {
	return &fakeAdapter{
		kind:       kind,
		minVersion: "2.1.325",
		caps: runtime.Caps{
			Resume:               true,
			Import:               true,
			ReadNativeHistory:    true,
			Fork:                 true,
			IdleRelease:          true,
			AppendSystemPrompt:   true,
			Interrupt:            true,
			Steer:                true,
			Images:               true,
			Files:                true,
			SlashCommands:        true,
			LiveModelSwitch:      true,
			LivePermissionSwitch: true,
			PermissionModes:      []string{"default", "acceptEdits", "plan"},
			Compact:              true,
			RewindConversation:   true,
			TokenUsage:           true,
			ContextWindow:        true,
			StreamText:           true,
			Approval:             true,
			Questions:            true,
			Forms:                true,
			PlanReview:           true,
			BackgroundTasks:      true,
			StopSingleTask:       true,
			SideQuestion:         true,
		},
		probeRes: runtime.ProbeResult{Found: true, Version: "2.1.325", MinVersion: "2.1.325", OK: true},
		canIdle:  true,
	}
}

func (a *fakeAdapter) Kind() runtime.Kind { return a.kind }
func (a *fakeAdapter) MinVersion() string { return a.minVersion }
func (a *fakeAdapter) Caps() runtime.Caps { return a.caps }

func (a *fakeAdapter) Probe(_ context.Context, _ runtime.Host, _ runtime.LauncherConfig) (runtime.ProbeResult, error) {
	return a.probeRes, nil
}

func (a *fakeAdapter) Models(_ context.Context, _ runtime.Host, _ runtime.ProbeScope) ([]runtime.Model, error) {
	return []runtime.Model{{ID: "model-1", Label: "Model One", Current: true, SupportsImage: true}}, nil
}

func (a *fakeAdapter) Commands(_ context.Context, _ runtime.Host, _ runtime.ProbeScope) ([]runtime.Command, error) {
	return []runtime.Command{{Name: "compact", Description: "Compact context", Kind: "builtin"}}, nil
}

func (a *fakeAdapter) ListSessions(_ context.Context, _ runtime.Host, _ runtime.SessionFilter) ([]runtime.NativeSession, error) {
	if !a.caps.Import {
		return nil, runtime.ErrUnsupported
	}
	return []runtime.NativeSession{{
		Ref:   runtime.SessionRef{Agent: a.kind, NativeID: "imp-1"},
		Title: "Imported Session",
		Cwd:   "/tmp/work",
	}}, nil
}

func (a *fakeAdapter) ReadHistory(ctx context.Context, _ runtime.Host, _ runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	if !a.caps.ReadNativeHistory {
		return nil, runtime.ErrUnsupported
	}
	a.mu.Lock()
	a.historyReads = append(a.historyReads, afterCursor)
	if cfn := a.readHistoryCtxFn; cfn != nil {
		a.mu.Unlock()
		return cfn(ctx, historyID, afterCursor)
	}
	fn := a.readHistoryFn
	evs := slices.Clone(a.readHistoryEvents)
	a.mu.Unlock()
	if fn != nil {
		return fn(historyID, afterCursor)
	}
	return &runtime.HistoryBatch{HistoryID: historyID, Events: evs}, nil
}

func (a *fakeAdapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	if err := a.openErr; err != nil {
		a.mu.Unlock()
		return nil, err
	}
	a.mu.Unlock()

	res, err := host.Spawn(ctx, req.SessionKey, runtime.LaunchSpec{
		Argv: req.Launcher.Command,
		Cwd:  req.Cwd,
		Env:  req.Launcher.Env,
	})
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.openCount++
	a.lastOpenReq = req
	ref := runtime.SessionRef{Agent: a.kind, NativeID: req.ResumeNativeID}
	if a.overrideOpenRef != nil {
		ref = *a.overrideOpenRef
	} else if ref.NativeID == "" {
		ref.NativeID = fmt.Sprintf("sess-%d", a.openCount)
	}
	r := newFakeRunner(a, host, res.Transport, runtime.RunnerState{
		Version:   1,
		Ref:       ref,
		HolderID:  res.HolderID,
		Launcher:  req.Launcher,
		Cwd:       req.Cwd,
		Options:   req.Options,
		HistoryID: "hist-1",
	}, false, false)
	a.activeRunner = r
	a.mu.Unlock()
	return r, nil
}

func (a *fakeAdapter) Attach(_ context.Context, host runtime.Host, tr runtime.Transport, state runtime.RunnerState) (runtime.Runner, error) {
	a.mu.Lock()
	a.attachCount++
	shouldPanic := a.attachPanic
	attachErr := a.attachErr
	hang := a.hangImportAttach
	a.mu.Unlock()
	if shouldPanic {
		panic("injected adapter Attach panic")
	}
	if attachErr != nil {
		return nil, attachErr
	}
	a.mu.Lock()
	r := newFakeRunner(a, host, tr, state, true, hang)
	a.activeRunner = r
	a.mu.Unlock()
	return r, nil
}

type fakeAdapterState struct {
	OpenIx     map[string]runtime.InteractionOpenedEvent `json:"open_ix,omitempty"`
	OpenTools  map[string]bool                           `json:"open_tools,omitempty"`
	Exited     bool                                      `json:"exited,omitempty"`
	ExitReason runtime.CloseReason                       `json:"exit_reason,omitempty"`
	ExitCode   int                                       `json:"exit_code,omitempty"`
	ExitErr    string                                    `json:"exit_err,omitempty"`
}

type fakeRunner struct {
	ad     *fakeAdapter
	host   runtime.Host
	tr     runtime.Transport
	events chan runtime.Event

	mu          sync.Mutex
	state       runtime.RunnerState
	evSeq       uint64
	closingIdle bool
	closed      bool
	exited      bool
	exitReason  runtime.CloseReason
	exitCode    int
	exitErr     string
	attached    bool
	hangForever bool
	openIx      map[string]runtime.InteractionOpenedEvent
	openTools   map[string]bool
	// startPending is set by a turn-starting Send until the turn starts
	// (or ends): like a real agent, the fake refuses another turn-starting
	// Send meanwhile (ErrTurnBusy).
	startPending bool
}

func newFakeRunner(ad *fakeAdapter, host runtime.Host, tr runtime.Transport, state runtime.RunnerState, attached, hangForever bool) *fakeRunner {
	openIx := map[string]runtime.InteractionOpenedEvent{}
	openTools := map[string]bool{}
	var as fakeAdapterState
	if len(state.AdapterState) > 0 && json.Unmarshal(state.AdapterState, &as) == nil {
		if len(as.OpenIx) > 0 {
			openIx = as.OpenIx
		}
		if len(as.OpenTools) > 0 {
			openTools = as.OpenTools
		}
	}
	r := &fakeRunner{
		ad:          ad,
		host:        host,
		tr:          tr,
		events:      make(chan runtime.Event, 256),
		state:       state,
		exited:      as.Exited,
		exitReason:  as.ExitReason,
		exitCode:    as.ExitCode,
		exitErr:     as.ExitErr,
		attached:    attached,
		hangForever: hangForever,
		openIx:      openIx,
		openTools:   openTools,
	}
	go r.readLoop()
	return r
}

func (r *fakeRunner) emit(ev runtime.Event) {
	if r.attached {
		r.ad.mu.Lock()
		r.ad.attachEmitted = append(r.ad.attachEmitted, ev)
		r.ad.mu.Unlock()
	}
	r.events <- ev
}

func (r *fakeRunner) snapshotStateLocked() runtime.RunnerState {
	st := r.state
	if len(r.openIx) > 0 || len(r.openTools) > 0 || r.exited {
		b, _ := json.Marshal(fakeAdapterState{
			OpenIx:     r.openIx,
			OpenTools:  r.openTools,
			Exited:     r.exited,
			ExitReason: r.exitReason,
			ExitCode:   r.exitCode,
			ExitErr:    r.exitErr,
		})
		st.AdapterState = b
	} else {
		st.AdapterState = nil
	}
	return st
}

func (r *fakeRunner) emitCheckpoint() {
	r.mu.Lock()
	st := r.snapshotStateLocked()
	r.mu.Unlock()
	r.emit(runtime.CheckpointEvent{EventMeta: r.nextMeta(st.ActiveTurnID), State: st})
}

func (r *fakeRunner) nextMeta(turnID string) runtime.EventMeta {
	r.mu.Lock()
	r.evSeq++
	seq := r.evSeq
	r.mu.Unlock()
	return runtime.EventMeta{Seq: seq, At: r.host.Now(), TurnID: turnID}
}

func (r *fakeRunner) readLoop() {
	defer close(r.events)

	// Per A2 & v3 #3: on Attach from an already-exited checkpoint, emit ONLY
	// SessionClosedEvent with the original CloseReason (no re-settlement, not
	// CloseDetached) and close Events(). Otherwise re-emit pending interactions.
	if r.attached {
		r.mu.Lock()
		hang := r.hangForever
		exited := r.exited
		exitReason := r.exitReason
		exitCode := r.exitCode
		exitErr := r.exitErr
		pending := make([]runtime.InteractionOpenedEvent, 0, len(r.openIx))
		for _, ev := range r.openIx {
			pending = append(pending, ev)
		}
		r.mu.Unlock()
		if hang {
			// Wait only until transport detaches (simulates wedged adapter on import).
			for range r.tr.Frames() {
			}
			// Remain hung briefly until caller stops waiting, then exit cleanly.
			time.Sleep(250 * time.Millisecond)
			return
		}
		if exited {
			if exitReason == "" {
				exitReason = runtime.CloseNormal
			}
			r.mu.Lock()
			r.closed = true
			r.mu.Unlock()
			r.emit(runtime.SessionClosedEvent{
				EventMeta: r.nextMeta(""),
				Reason:    exitReason,
				ExitCode:  exitCode,
				Err:       exitErr,
			})
			return
		}
		for _, ev := range pending {
			r.emit(ev)
		}
	} else {
		// Per A1: emit initial checkpoint on Open startup.
		r.emitCheckpoint()
	}

	for frame := range r.tr.Frames() {
		r.mu.Lock()
		if frame.Seq <= r.state.LastSeq {
			r.mu.Unlock()
			continue
		}
		r.mu.Unlock()

		if frame.Stream == runtime.StreamExit {
			var ep runtime.ExitPayload
			_ = json.Unmarshal(frame.Data, &ep)
			r.mu.Lock()
			idle := r.closingIdle
			wasTurn := r.state.ActiveTurnID
			r.state.ActiveTurnID = ""
			tools := make([]string, 0, len(r.openTools))
			for tid := range r.openTools {
				tools = append(tools, tid)
			}
			clear(r.openTools)
			ixIDs := make([]string, 0, len(r.openIx))
			for iid := range r.openIx {
				ixIDs = append(ixIDs, iid)
			}
			clear(r.openIx)
			reason := runtime.CloseNormal
			switch {
			case idle:
				reason = runtime.CloseIdleReleased
			case ep.ExitCode != 0 || ep.Error != "":
				reason = runtime.CloseCrashed
			}
			r.state.LastSeq = frame.Seq
			r.closed = true
			r.exited = true
			r.exitReason = reason
			r.exitCode = ep.ExitCode
			r.exitErr = ep.Error
			r.mu.Unlock()

			// Settle open tools, interactions, and active turn BEFORE final checkpoint.
			slices.Sort(tools)
			for _, tid := range tools {
				r.emit(runtime.ToolCompletedEvent{
					EventMeta: r.nextMeta(wasTurn),
					ToolUseID: tid,
					IsError:   true,
					Output:    "session crashed",
				})
			}
			slices.Sort(ixIDs)
			for _, iid := range ixIDs {
				r.emit(runtime.InteractionClosedEvent{
					EventMeta: r.nextMeta(wasTurn),
					ID:        iid,
					Reason:    runtime.IxSessionGone,
				})
			}
			if wasTurn != "" {
				r.emit(runtime.TurnEndedEvent{
					EventMeta: r.nextMeta(wasTurn),
					Status:    runtime.TurnFailed,
				})
			}
			// Per A1 & v3 #3: emit final checkpoint covering StreamExit (with exited
			// status and CloseReason) immediately BEFORE SessionClosedEvent.
			r.emitCheckpoint()
			r.emit(runtime.SessionClosedEvent{
				EventMeta: r.nextMeta(""),
				Reason:    reason,
				ExitCode:  ep.ExitCode,
				Err:       ep.Error,
			})
			return
		}
		if frame.Stream != runtime.StreamStdout {
			r.mu.Lock()
			r.state.LastSeq = frame.Seq
			r.mu.Unlock()
			r.emitCheckpoint()
			continue
		}
		sc := bufio.NewScanner(bytes.NewReader(frame.Data))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var m wireMsg
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				continue
			}
			r.handleWire(frame.Seq, m)
		}
		// Per A1: advance LastSeq after emitting all events for this frame,
		// emit CheckpointEvent, and NEVER call r.tr.Ack!
		r.mu.Lock()
		r.state.LastSeq = frame.Seq
		r.mu.Unlock()
		r.emitCheckpoint()

		r.ad.mu.Lock()
		hangAfterFirst := r.ad.hangAfterFirstFrame
		r.ad.mu.Unlock()
		if hangAfterFirst && r.attached {
			// Simulate adapter hanging mid-spool import after processing 1 frame
			// while additional frames remain buffered in transport (review #7/#10b).
			for range r.tr.Frames() {
			}
			return
		}
	}
	// Detached (Frames closed without StreamExit): per A1 emit CloseDetached
	// without synthetic failure settlements.
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.emit(runtime.SessionClosedEvent{EventMeta: r.nextMeta(""), Reason: runtime.CloseDetached})
}

func (r *fakeRunner) handleWire(frameSeq uint64, m wireMsg) {
	r.mu.Lock()
	sid := r.state.Ref.SessionID()
	holderID := r.state.HolderID
	r.mu.Unlock()

	meta := r.nextMeta(m.TurnID)
	switch m.Type {
	case "turn_start":
		r.mu.Lock()
		r.state.ActiveTurnID = m.TurnID
		r.startPending = false
		r.mu.Unlock()
		trigger := runtime.TurnTrigger(m.Trigger)
		if trigger == "" {
			trigger = runtime.TriggerUser
		}
		r.emit(runtime.TurnStartedEvent{
			EventMeta:      meta,
			Trigger:        trigger,
			AgentInitiated: trigger != runtime.TriggerUser,
			Prompt:         m.Prompt,
			ClientMsgID:    m.ClientMsgID,
			NativeAnchor:   m.NativeAnchor,
		})
	case "text_delta":
		r.emit(runtime.TextDeltaEvent{EventMeta: meta, Delta: m.Delta})
	case "tool_start":
		r.mu.Lock()
		r.openTools[m.ID] = true
		r.mu.Unlock()
		r.emit(runtime.ToolStartedEvent{
			EventMeta: meta,
			ToolUseID: m.ID,
			ToolName:  m.Name,
			ToolKind:  runtime.ToolKind(m.Kind),
			Summary:   m.Summary,
		})
	case "tool_done":
		r.mu.Lock()
		delete(r.openTools, m.ID)
		r.mu.Unlock()
		r.emit(runtime.ToolCompletedEvent{
			EventMeta: meta,
			ToolUseID: m.ID,
			Output:    m.Output,
		})
	case "message":
		role := runtime.Role(m.Role)
		if role == "" {
			role = runtime.RoleAssistant
		}
		r.emit(runtime.MessageEvent{EventMeta: meta, Role: role, Text: m.Text, ClientMsgID: m.ClientMsgID, Interjection: m.Interjection})
	case "perm_req":
		ixID := runtime.InteractionID(sid, holderID, m.NativeKey)
		ixEv := runtime.InteractionOpenedEvent{
			EventMeta:       meta,
			ID:              ixID,
			NativeRequestID: m.NativeKey,
			Kind:            runtime.InteractionPermission,
			Title:           m.Summary,
			Permission: &runtime.PermissionReq{
				ToolName:           m.Tool,
				Summary:            m.Summary,
				AllowRejectMessage: true,
				Options: []runtime.PermissionOption{
					{ID: "opt-once", Label: "Allow once", Kind: runtime.PermAllowOnce},
					{ID: "opt-session", Label: "Allow for session", Kind: runtime.PermAllowSession, ScopeNote: "Allow Bash this session"},
					{ID: "opt-always", Label: "Always allow", Kind: runtime.PermAllowAlways, ScopeNote: "Persist rule"},
					{ID: "opt-deny", Label: "Deny", Kind: runtime.PermDenyOnce},
				},
			},
		}
		r.mu.Lock()
		r.openIx[ixID] = ixEv
		r.mu.Unlock()
		r.emit(ixEv)
	case "turn_end":
		r.mu.Lock()
		r.state.ActiveTurnID = ""
		r.startPending = false
		r.mu.Unlock()
		st := runtime.TurnStatus(m.Status)
		if st == "" {
			st = runtime.TurnCompleted
		}
		var usage *runtime.TurnUsage
		if m.Cost > 0 || m.CtxTokens > 0 || m.CtxWindow > 0 {
			usage = &runtime.TurnUsage{CostUSD: m.Cost, ContextTokens: m.CtxTokens, ContextWindow: m.CtxWindow}
		}
		r.emit(runtime.TurnEndedEvent{EventMeta: meta, Status: st, Usage: usage, NativeAnchor: m.NativeAnchor})
	case "meta":
		r.emit(runtime.SessionMetaEvent{
			EventMeta:      meta,
			Title:          m.Title,
			Model:          m.Model,
			PermissionMode: m.Perm,
			SandboxMode:    m.Sandbox,
			Idle:           m.Idle,
		})
	case "todos":
		r.emit(runtime.TodoUpdatedEvent{EventMeta: meta, Items: m.Todos})
	case "raw":
		vis := true
		if m.Visible != nil {
			vis = *m.Visible
		}
		r.emit(runtime.RawEvent{
			EventMeta: meta,
			RawType:   m.RawType,
			Summary:   m.Summary,
			Payload:   json.RawMessage(`{"k":"v"}`),
			Visible:   vis,
		})
	case "bg":
		r.emit(runtime.BackgroundTaskEvent{
			EventMeta: meta,
			Task: runtime.BackgroundTask{
				TaskID:      m.TaskID,
				ToolUseID:   m.TaskID,
				Kind:        runtime.BgShell,
				State:       m.State,
				Description: m.Desc,
			},
			NotifyInConversation: m.State != "running",
		})
	case "queue":
		r.emit(runtime.QueueEvent{
			EventMeta:   meta,
			MessageID:   m.ID,
			ClientMsgID: m.ClientMsgID,
			When:        runtime.WhenSteer,
			State:       runtime.QueueState(m.State),
			Text:        m.Text,
		})
	}
}

func (r *fakeRunner) Ref() runtime.SessionRef {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.Ref
}

func (r *fakeRunner) HolderID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.HolderID
}

func (r *fakeRunner) Caps() runtime.Caps { return r.ad.Caps() }

func (r *fakeRunner) State() runtime.RunnerState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshotStateLocked()
}

func (r *fakeRunner) Events() <-chan runtime.Event { return r.events }

func (r *fakeRunner) Send(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	r.ad.mu.Lock()
	r.ad.sendAttempts++
	err := r.ad.sendErr
	firstDisp := r.ad.firstSendDisposition
	if firstDisp != "" {
		r.ad.firstSendDisposition = ""
	}
	fn := r.ad.sendFn
	r.ad.mu.Unlock()
	if fn != nil {
		if res, ferr, handled := fn(in); handled {
			if ferr == nil {
				r.ad.mu.Lock()
				r.ad.sendCount++
				r.ad.sendInputs = append(r.ad.sendInputs, in)
				r.ad.lastSendInput = in
				r.ad.mu.Unlock()
			}
			return res, ferr
		}
	}
	if err != nil {
		return nil, err
	}
	if !r.ad.Caps().SupportsWhen(in.EffectiveWhen()) {
		return nil, runtime.ErrUnsupported
	}
	r.ad.mu.Lock()
	startsTurn := r.ad.busyUntilTurnStarts && in.EffectiveWhen() == runtime.WhenNowIfIdle
	r.ad.mu.Unlock()
	if startsTurn {
		r.mu.Lock()
		pending := r.startPending
		r.mu.Unlock()
		if pending {
			return nil, runtime.ErrTurnBusy
		}
	}
	if firstDisp == runtime.DispositionNotThisTurn {
		r.ad.mu.Lock()
		r.ad.sendCount++
		r.ad.sendInputs = append(r.ad.sendInputs, in)
		r.ad.lastSendInput = in
		r.ad.mu.Unlock()
		return &runtime.SendResult{Disposition: runtime.DispositionNotThisTurn}, nil
	}
	b, _ := json.Marshal(map[string]any{"type": "send", "text": in.Text, "when": in.EffectiveWhen(), "client_msg_id": in.ClientMsgID})
	if err := r.tr.Write(ctx, append(b, '\n')); err != nil {
		return nil, err
	}
	r.ad.mu.Lock()
	r.ad.sendCount++
	r.ad.sendInputs = append(r.ad.sendInputs, in)
	r.ad.lastSendInput = in
	r.ad.mu.Unlock()
	if startsTurn {
		r.mu.Lock()
		r.startPending = true
		r.mu.Unlock()
	}
	return &runtime.SendResult{MessageID: "msg-1", Disposition: runtime.DispositionStarted}, nil
}

func (r *fakeRunner) Interrupt(_ context.Context) (*runtime.InterruptResult, error) {
	r.ad.mu.Lock()
	unconf := r.ad.interruptUnconfirmed
	fn := r.ad.interruptFn
	r.ad.mu.Unlock()
	if fn != nil {
		if err := fn(); err != nil {
			return nil, err
		}
	}
	return &runtime.InterruptResult{Unconfirmed: unconf}, nil
}

func (r *fakeRunner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	r.mu.Lock()
	_, open := r.openIx[interactionID]
	if !open {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	delete(r.openIx, interactionID)
	r.mu.Unlock()

	r.ad.mu.Lock()
	r.ad.lastResolution = res
	respondErr := r.ad.respondErr
	r.ad.mu.Unlock()
	if respondErr != nil {
		r.mu.Lock()
		r.openIx[interactionID] = runtime.InteractionOpenedEvent{ID: interactionID}
		r.mu.Unlock()
		return respondErr
	}

	b, _ := json.Marshal(map[string]any{"type": "respond", "id": interactionID, "res": res})
	if err := r.tr.Write(ctx, append(b, '\n')); err != nil {
		return err
	}
	r.emit(runtime.InteractionClosedEvent{
		EventMeta: r.nextMeta(""),
		ID:        interactionID,
		Reason:    runtime.IxResolved,
	})
	r.emitCheckpoint()
	return nil
}

func (r *fakeRunner) Reconfigure(_ context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	r.ad.mu.Lock()
	restart := r.ad.reconfigRestart
	r.ad.mu.Unlock()
	return &runtime.ReconfigureResult{Applied: opts, RequiresRestart: restart}, nil
}

func (r *fakeRunner) Models(_ context.Context) ([]runtime.Model, error) {
	return []runtime.Model{{ID: "m1", Label: "Model 1", Current: true}}, nil
}

func (r *fakeRunner) Commands(_ context.Context) ([]runtime.Command, error) {
	return []runtime.Command{{Name: "review", Description: "Review diff", Kind: "custom"}}, nil
}

func (r *fakeRunner) Compact(_ context.Context, _ string) error { return nil }
func (r *fakeRunner) Rewind(_ context.Context, req runtime.RewindReq) (*runtime.RewindResult, error) {
	r.ad.mu.Lock()
	r.ad.rewindCount++
	r.ad.rewindReqs = append(r.ad.rewindReqs, req)
	full, after, newHist := r.ad.rewindFullRewrite, r.ad.afterFullRewrite, r.ad.rewindNewHistory
	r.ad.mu.Unlock()
	if full && !req.DryRun {
		r.emit(runtime.HistoryRewrittenEvent{EventMeta: r.nextMeta(""), FullRewrite: true, NewHistory: newHist})
		if after != nil {
			after()
		}
	}
	return &runtime.RewindResult{Rewritten: !req.DryRun}, nil
}
func (r *fakeRunner) Fork(_ context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	r.ad.mu.Lock()
	r.ad.forkCount++
	r.ad.forkRefs = append(r.ad.forkRefs, at)
	idx := r.ad.forkCount
	r.ad.mu.Unlock()
	return runtime.SessionRef{Agent: r.ad.kind, NativeID: fmt.Sprintf("fork-%d", idx)}, nil
}
func (r *fakeRunner) SideQuestion(_ context.Context, req runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	return &runtime.SideQuestionResult{Answer: "side: " + req.Question}, nil
}
func (r *fakeRunner) BackgroundTasks(_ context.Context) ([]runtime.BackgroundTask, error) {
	return nil, nil
}
func (r *fakeRunner) StopTask(_ context.Context, _ runtime.StopTaskReq) error { return nil }

func (r *fakeRunner) CanIdleRelease() (bool, string) {
	r.ad.mu.Lock()
	defer r.ad.mu.Unlock()
	return r.ad.canIdle, r.ad.canIdleReason
}

func (r *fakeRunner) Close(ctx context.Context, force bool) error {
	r.ad.mu.Lock()
	hangGrace := r.ad.hangGracefulClose
	gate := r.ad.delayCloseGate
	respectCtx := r.ad.closeRespectsCtx
	r.ad.mu.Unlock()
	if !force && hangGrace {
		// Simulate an agent that ignores graceful Close(false) and never exits.
		return nil
	}
	if gate != nil {
		if respectCtx {
			select {
			case <-gate:
				r.mu.Lock()
				r.closingIdle = !force
				r.mu.Unlock()
				return r.tr.Terminate(ctx, force)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		// Delay emitting StreamExit asynchronously until test releases gate
		// (verifies caller waits on loopDone before spawning replacement runner).
		go func() {
			<-gate
			r.mu.Lock()
			r.closingIdle = !force
			r.mu.Unlock()
			_ = r.tr.Terminate(context.Background(), force)
		}()
		return nil
	}
	r.mu.Lock()
	r.closingIdle = !force
	r.mu.Unlock()
	return r.tr.Terminate(ctx, force)
}

func pushWire(rt *runtimetest.ReplayTransport, m wireMsg) uint64 {
	b, _ := json.Marshal(m)
	return rt.PushStdoutLine(string(b))
}

// --- 1. Full End-to-End Lifecycle Test ---

func TestEndToEndLifecycle(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "my-project")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(tmp, "runtime")
	clk := newFakeClock()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	newEnv := func() *runtimeenv.Env {
		env, err := runtimeenv.New(runtimeenv.Config{
			HomeDir:          tmp,
			StateDir:         stateDir,
			Holders:          holders,
			Adapters:         []runtime.Adapter{ad},
			IdleTimeout:      30 * time.Minute,
			LiveTailInterval: 10 * time.Millisecond,
			Now:              clk.Now,
			ResolveWorkspace: func(_ context.Context, cwd string) (string, string) {
				return filepath.Base(cwd), "github.com/example/my-project"
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return env
	}

	env1 := newEnv()
	if err := env1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	up1 := newRecordingUplink()
	if err := env1.Attach(ctx, up1, nil); err != nil {
		t.Fatal(err)
	}

	// Step 1: StartSession.
	startReply, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      workDir,
			Launcher: "claude",
		}},
	})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	sum := startReply.GetSessionSummary()
	if sum == nil || sum.GetRef().GetSessionId() != "claude:sess-1" {
		t.Fatalf("unexpected SessionSummary: %+v", sum)
	}
	if sum.GetWorkspaceName() != "my-project" || sum.GetRepo() != "github.com/example/my-project" || sum.GetSleeping() {
		t.Fatalf("unexpected workspace/repo/sleeping: %+v", sum)
	}
	sid := sum.GetRef().GetSessionId()
	h1 := holders.latest()
	if h1 == nil {
		t.Fatal("expected holder spawned")
	}
	spawnToken := h1.spec.Env["BONFIRE_SESSION_TOKEN"]
	if spawnToken == "" {
		t.Fatal("BONFIRE_SESSION_TOKEN not injected")
	}

	// Enable WatchLive to verify streaming LiveTail.
	env1.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_WatchLive{WatchLive: &pb.WatchLive{
		Session: &pb.SessionRef{EnvId: "runtime", SessionId: sid},
		On:      true,
	}}})

	// Step 2: Turn 1 (SendMessage -> ItemsReport strictly BEFORE SessionsReport DONE).
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:     &pb.SessionRef{EnvId: "runtime", SessionId: sid},
			Text:        "hello world",
			ClientMsgId: "msg-turn-1",
		}},
	}); err != nil {
		t.Fatalf("SendMessage turn 1: %v", err)
	}

	pushWire(h1.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "hello world", ClientMsgID: "msg-turn-1"})
	pushWire(h1.tr, wireMsg{Type: "text_delta", TurnID: "t1", Delta: "Hel"})
	pushWire(h1.tr, wireMsg{Type: "tool_start", TurnID: "t1", ID: "tu1", Name: "Bash", Kind: "run", Summary: "echo hi"})
	pushWire(h1.tr, wireMsg{Type: "tool_done", TurnID: "t1", ID: "tu1", Output: "hi"})
	pushWire(h1.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "Hello back!"})
	pushWire(h1.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed", Cost: 0.02, CtxTokens: 500, CtxWindow: 200000})

	evs1 := up1.waitFor(t, "turn 1 DONE SessionsReport", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_DONE {
					return true
				}
			}
		}
		return false
	})

	// Assert TurnEnded ItemsReport occurred STRICTLY BEFORE SessionsReport DONE.
	turnEndItemIdx := -1
	doneSessionIdx := -1
	for i, ev := range evs1 {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
			for _, it := range ir.Items {
				if it.TurnEnd {
					turnEndItemIdx = i
				}
			}
		}
		if sr := ev.GetSessionsReport(); sr != nil && doneSessionIdx < 0 {
			for _, ds := range sr.Sessions {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_DONE {
					doneSessionIdx = i
				}
			}
		}
	}
	if turnEndItemIdx < 0 || doneSessionIdx < 0 || turnEndItemIdx >= doneSessionIdx {
		t.Fatalf("ordering violated: turnEndItemIdx=%d, doneSessionIdx=%d (ItemsReport MUST precede SessionsReport DONE)", turnEndItemIdx, doneSessionIdx)
	}

	// Step 3: Turn 2 opens a Permission card -> reject HandBack -> resolve via legacy iOS scope -> resolve second via OptionID.
	pushWire(h1.tr, wireMsg{Type: "turn_start", TurnID: "t2", Prompt: "run tests"})
	pushWire(h1.tr, wireMsg{Type: "perm_req", TurnID: "t2", NativeKey: "perm-1", Tool: "Bash", Summary: "Run go test"})

	var ixCard *pb.Interaction
	up1.waitFor(t, "InteractionOpened perm-1", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if io := ev.GetInteractionOpened(); io != nil {
				ixCard = io.GetInteraction()
				return true
			}
		}
		return false
	})
	if ixCard.GetVia() != pb.InteractionVia_INTERACTION_VIA_RUNTIME {
		t.Fatalf("expected INTERACTION_VIA_RUNTIME, got %v", ixCard.GetVia())
	}
	if !env1.OwnsInteraction(ixCard.GetId()) {
		t.Fatalf("OwnsInteraction(%q) = false", ixCard.GetId())
	}
	perm := ixCard.GetPermission()
	if len(perm.GetOptions()) != 4 || len(perm.GetScopes()) != 3 || len(perm.GetGrants()) != 2 {
		t.Fatalf("expected dual dynamic options + legacy scopes/grants, got options=%d scopes=%d grants=%d",
			len(perm.GetOptions()), len(perm.GetScopes()), len(perm.GetGrants()))
	}

	// HandBack MUST be rejected with CodeUnsupported (Rule 4).
	_, err = env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: ixCard.GetId(),
			Resolution:    &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}},
		}},
	})
	if protocol.CodeOf(err) != protocol.CodeUnsupported {
		t.Fatalf("HandBack err = %v, want CodeUnsupported", err)
	}

	// Resolve via legacy client (Allow: true, Scope: SESSION, empty OptionId) -> maps to "opt-session".
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: ixCard.GetId(),
			Resolution: &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{
				Allow: true,
				Scope: pb.PermissionScope_PERMISSION_SCOPE_SESSION,
			}}},
		}},
	}); err != nil {
		t.Fatalf("legacy ResolveInteraction failed: %v", err)
	}
	ad.mu.Lock()
	gotOptID := ad.lastResolution.Permission.OptionID
	ad.mu.Unlock()
	if gotOptID != "opt-session" {
		t.Fatalf("legacy scope mapped to %q, want %q", gotOptID, "opt-session")
	}

	// Double-resolve must fail cleanly (Rule 4).
	_, err = env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: ixCard.GetId(),
			Resolution: &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{
				OptionId: "opt-once",
			}}},
		}},
	})
	if code := protocol.CodeOf(err); code != protocol.CodeAlreadyResolved && code != protocol.CodeExpired {
		t.Fatalf("double-resolve err = %v, want already_resolved or expired", err)
	}

	up1.waitFor(t, "InteractionClosed perm-1", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ic := ev.GetInteractionClosed(); ic != nil && ic.InteractionId == ixCard.GetId() {
				return ic.Reason == pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED
			}
		}
		return false
	})

	// Second permission card resolved via modern OptionID path.
	pushWire(h1.tr, wireMsg{Type: "perm_req", TurnID: "t2", NativeKey: "perm-2", Tool: "Bash", Summary: "Run vet"})
	var ixCard2 *pb.Interaction
	up1.waitFor(t, "InteractionOpened perm-2", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if io := ev.GetInteractionOpened(); io != nil && io.GetInteraction().GetId() != ixCard.GetId() {
				ixCard2 = io.GetInteraction()
				return true
			}
		}
		return false
	})
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: ixCard2.GetId(),
			Resolution: &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{
				OptionId: "opt-once",
			}}},
		}},
	}); err != nil {
		t.Fatalf("modern OptionID ResolveInteraction failed: %v", err)
	}
	up1.waitFor(t, "InteractionClosed perm-2", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if ic := ev.GetInteractionClosed(); ic != nil && ic.InteractionId == ixCard2.GetId() {
				return true
			}
		}
		return false
	})

	// Record the hub's last cursor for sid before daemon restart.
	var hubCursor string
	var hubHistory string
	for _, ev := range up1.snapshot() {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid && ir.Cursor != "" {
			hubCursor = ir.Cursor
			hubHistory = ir.History
		}
	}

	// Step 4: Simulate daemon restart mid-turn (Turn 2 still running!).
	// Force Connect to replay from Seq 1 (simulating crash between persist and Ack)
	// to prove Seq <= LastSeq frames are discarded!
	replayFrom := uint64(0)
	h1.connectFromSeq = &replayFrom

	env1.Shutdown(ctx)
	if h1.tr.StdinClosed() {
		t.Fatal("Shutdown MUST NOT call CloseStdin (Rule 5)")
	}
	if term, _ := h1.tr.Terminated(); term {
		t.Fatal("Shutdown MUST NOT terminate surviving holder")
	}

	// While daemon is down, surviving agent finishes Turn 2.
	pushWire(h1.tr, wireMsg{Type: "message", TurnID: "t2", Role: "assistant", Text: "Turn 2 completed across restart!"})
	pushWire(h1.tr, wireMsg{Type: "turn_end", TurnID: "t2", Status: "completed"})

	// Start brand-new Env instance (simulating restarted daemon).
	env2 := newEnv()
	if err := env2.Start(ctx); err != nil {
		t.Fatalf("env2.Start: %v", err)
	}
	defer env2.Shutdown(ctx)

	// Surviving process's BONFIRE_SESSION_TOKEN must still authenticate after restart!
	if gotEnv, gotSid, ok := env2.ResolveCaller(spawnToken); !ok || gotEnv != "runtime" || gotSid != sid {
		t.Fatalf("ResolveCaller after restart = (%q,%q,%v), want (runtime,%s,true)", gotEnv, gotSid, ok, sid)
	}

	up2 := newRecordingUplink()
	if err := env2.Attach(ctx, up2, []*pb.ItemCursor{{
		EnvId:     "runtime",
		SessionId: sid,
		History:   hubHistory,
		Cursor:    hubCursor,
	}}); err != nil {
		t.Fatalf("env2.Attach: %v", err)
	}

	evs2 := up2.waitFor(t, "Turn 2 message + DONE after restart", func(evs []*pb.Envelope) bool {
		hasTurn2Msg := false
		hasDone := false
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Text == "Turn 2 completed across restart!" {
					hasTurn2Msg = true
				}
			}
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_DONE {
					hasDone = true
				}
			}
		}
		return hasTurn2Msg && hasDone
	})

	// Verify NO duplicate "Hello back!" (from Turn 1, Seq <= LastSeq) was re-emitted!
	for _, ev := range evs2 {
		for _, it := range ev.GetItemsReport().GetItems() {
			if it.Text == "Hello back!" {
				t.Fatalf("duplicate Turn 1 item re-emitted after Attach; Seq <= LastSeq was not discarded!")
			}
		}
	}

	// Step 5: Idle Release Gate (Decision R7).
	// 29 minutes: must stay live.
	clk.Advance(29 * time.Minute)
	env2.CheckIdleOnce(ctx)
	if term, _ := h1.tr.Terminated(); term {
		t.Fatal("session released before 30m idle timeout")
	}

	// 31 minutes, but CanIdleRelease() == false (background work running): gate must hold!
	ad.mu.Lock()
	ad.canIdle = false
	ad.canIdleReason = "background task running"
	ad.mu.Unlock()
	clk.Advance(2 * time.Minute)
	env2.CheckIdleOnce(ctx)
	if term, _ := h1.tr.Terminated(); term {
		t.Fatal("session released while CanIdleRelease() returned false")
	}

	// Now allow idle release: process closes gracefully, session stays reported as IDLE + sleeping: true!
	ad.mu.Lock()
	ad.canIdle = true
	ad.mu.Unlock()
	h1.alive = false
	env2.CheckIdleOnce(ctx)
	if term, force := h1.tr.Terminated(); !term || force {
		t.Fatalf("expected graceful Close(false) on idle release, got term=%v force=%v", term, force)
	}

	up2.waitFor(t, "IDLE + sleeping: true in SessionsReport", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_IDLE && ds.Sleeping {
					return true
				}
			}
		}
		return false
	})

	// Step 6: Next SendMessage transparently auto-resumes from sleeping!
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:     &pb.SessionRef{EnvId: "runtime", SessionId: sid},
			Text:        "wake up and continue",
			ClientMsgId: "msg-turn-3",
		}},
	}); err != nil {
		t.Fatalf("SendMessage while sleeping failed: %v", err)
	}

	ad.mu.Lock()
	reopenReq := ad.lastOpenReq
	openCount := ad.openCount
	ad.mu.Unlock()
	if openCount != 2 || reopenReq.ResumeNativeID != "sess-1" {
		t.Fatalf("expected transparent auto-resume of sess-1, got openCount=%d resume=%q", openCount, reopenReq.ResumeNativeID)
	}

	h2 := holders.latest()
	if h2 == nil || h2.holderID == h1.holderID {
		t.Fatal("expected new holder spawned on transparent auto-resume")
	}
	pushWire(h2.tr, wireMsg{Type: "turn_start", TurnID: "t3", Prompt: "wake up and continue"})
	pushWire(h2.tr, wireMsg{Type: "message", TurnID: "t3", Role: "assistant", Text: "Awake again!"})
	pushWire(h2.tr, wireMsg{Type: "turn_end", TurnID: "t3", Status: "completed"})

	up2.waitFor(t, "Turn 3 after auto-resume", func(evs []*pb.Envelope) bool {
		hasAwake := false
		hasAwakeStatus := false
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.Text == "Awake again!" {
					hasAwake = true
				}
			}
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_DONE && !ds.Sleeping {
					hasAwakeStatus = true
				}
			}
		}
		return hasAwake && hasAwakeStatus
	})
}

// --- 2. H4 & B1 Durability: CheckpointEvent-driven Persist BEFORE Ack (incl. buffered-channel race) ---

type gatingUplink struct {
	*recordingUplink
	gateMu    sync.Mutex
	gateMatch func(*pb.Envelope) bool
	hit       chan struct{}
	release   chan struct{}
}

func (g *gatingUplink) Notify(ctx context.Context, ev *pb.Envelope) error {
	if err := g.recordingUplink.Notify(ctx, ev); err != nil {
		return err
	}
	g.gateMu.Lock()
	fn := g.gateMatch
	hit := g.hit
	rel := g.release
	g.gateMu.Unlock()
	if fn != nil && fn(ev) {
		g.gateMu.Lock()
		g.gateMatch = nil
		g.gateMu.Unlock()
		close(hit)
		<-rel
	}
	return nil
}

func (g *gatingUplink) armGate(match func(*pb.Envelope) bool) (hit <-chan struct{}, release chan struct{}) {
	h := make(chan struct{})
	r := make(chan struct{})
	g.gateMu.Lock()
	g.gateMatch = match
	g.hit = h
	g.release = r
	g.gateMu.Unlock()
	return h, r
}

func readSingleSessionRecord(t *testing.T, stateDir string) runtimeenv.SessionRecord {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected 1 session record in %s, got %v (err=%v)", stateDir, matches, err)
	}
	b, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var rec runtimeenv.SessionRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestH4PersistBeforeAck(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	var ackMu sync.Mutex
	var acksSeen []uint64
	var violation error

	holders.onSpawn = func(entry *fakeHolderEntry) {
		entry.onAck = func(seq uint64) {
			ackMu.Lock()
			defer ackMu.Unlock()
			acksSeen = append(acksSeen, seq)
			// Read the persisted JSON directly from disk AT THE MOMENT Ack is called.
			matches, err := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
			if err != nil || len(matches) == 0 {
				violation = fmt.Errorf("Ack(%d) called before any session record existed on disk", seq)
				return
			}
			b, err := os.ReadFile(matches[0])
			if err != nil {
				violation = fmt.Errorf("Ack(%d) failed reading session file: %v", seq, err)
				return
			}
			var rec runtimeenv.SessionRecord
			if err := json.Unmarshal(b, &rec); err != nil {
				violation = fmt.Errorf("Ack(%d) invalid JSON on disk: %v", seq, err)
				return
			}
			if rec.State.LastSeq < seq {
				violation = fmt.Errorf("H4 violated: Ack(%d) called while disk LastSeq=%d", seq, rec.State.LastSeq)
			}
		}
	}

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:         tmp,
		StateDir:        stateDir,
		Holders:         holders,
		Adapters:        []runtime.Adapter{ad},
		PersistInterval: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}

	up := &gatingUplink{
		recordingUplink: newRecordingUplink(),
		hit:             make(chan struct{}),
		release:         make(chan struct{}),
	}
	// Pause consumeEvents inside Notify right when TurnStarted (frame 1) is delivered,
	// BEFORE CheckpointEvent(1) or frames 2..4 are consumed.
	up.gateMatch = func(ev *pb.Envelope) bool {
		for _, it := range ev.GetItemsReport().GetItems() {
			if it.Kind == pb.ItemKind_ITEM_KIND_TEXT && it.Role == pb.Role_ROLE_USER {
				return true
			}
		}
		return false
	}
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	}); err != nil {
		t.Fatal(err)
	}

	h := holders.latest()
	// Push frame 1 (turn_start) and wait until consumeEvents is blocked inside up.Notify.
	seq1 := pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "ping"})
	select {
	case <-up.hit:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for consumeEvents to hit gate on turn_start")
	}

	// While consumeEvents is paused at frame 1, push frames 2..4 so the adapter reads
	// them all into the buffered runner.Events() channel and advances runner.State().LastSeq to seq4!
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "buffered-msg-1"})
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "buffered-msg-2"})
	seq4 := pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})

	// Wait until runner.State().LastSeq has jumped ahead to seq4 while consumeEvents is still gated at seq1.
	deadlineAhead := time.After(3 * time.Second)
	for {
		ad.mu.Lock()
		r := ad.activeRunner
		ad.mu.Unlock()
		if r.State().LastSeq >= seq4 {
			break
		}
		select {
		case <-deadlineAhead:
			t.Fatalf("runner.State().LastSeq never reached %d", seq4)
		case <-time.After(5 * time.Millisecond):
		}
	}

	// B1 assertion #1: even though runner.State().LastSeq == seq4, disk LastSeq and AckedSeq
	// MUST still be < seq1 (0) because CheckpointEvent(seq1) hasn't been processed yet!
	recPaused := readSingleSessionRecord(t, stateDir)
	if recPaused.State.LastSeq >= seq1 || h.tr.AckedSeq() >= seq1 {
		t.Fatalf("B1 violated: runner jumped ahead to %d and caused premature persist=%d / ack=%d while consumeEvents paused at %d",
			seq4, recPaused.State.LastSeq, h.tr.AckedSeq(), seq1)
	}

	// B1 assertion #2 (kills M3 & M1): arm a second gate on frame 2 ("buffered-msg-1")
	// BEFORE releasing gate 1 so CheckpointEvent(seq1) persists & Acks while dt.SeenSeq()
	// is ALREADY seq4! Persisted LastSeq and AckedSeq MUST equal seq1, NEVER seq4!
	release1 := up.release
	hit2, release2 := up.armGate(func(ev *pb.Envelope) bool {
		for _, it := range ev.GetItemsReport().GetItems() {
			if it.Text == "buffered-msg-1" {
				return true
			}
		}
		return false
	})
	close(release1)
	select {
	case <-hit2:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for consumeEvents to hit gate 2 on buffered-msg-1")
	}
	recAfterCP1 := readSingleSessionRecord(t, stateDir)
	if recAfterCP1.State.LastSeq != seq1 {
		close(release2)
		t.Fatalf("B1 violated (M3): CheckpointEvent(%d) persisted LastSeq=%d (jumped ahead toward SeenSeq=%d)",
			seq1, recAfterCP1.State.LastSeq, seq4)
	}
	if h.tr.AckedSeq() != seq1 {
		close(release2)
		t.Fatalf("B1 violated (M1): CheckpointEvent(%d) AckedSeq=%d (jumped ahead toward SeenSeq=%d)",
			seq1, h.tr.AckedSeq(), seq4)
	}

	// Release gate 2 -> drain remaining buffered events -> persist final CheckpointEvent.
	close(release2)
	up.waitFor(t, "turn done", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.TurnEnd {
					return true
				}
			}
		}
		return false
	})

	// Wait for TurnEnded CheckpointEvent to persist and Ack seq4.
	deadline := time.After(3 * time.Second)
	for {
		ackMu.Lock()
		v := violation
		var maxAck uint64
		for _, a := range acksSeen {
			if a > maxAck {
				maxAck = a
			}
		}
		ackMu.Unlock()
		if v != nil {
			t.Fatal(v)
		}
		if maxAck >= seq4 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("expected Ack >= %d after CheckpointEvent persistence, got %d", seq4, maxAck)
		case <-time.After(10 * time.Millisecond):
		}
	}

	// Verify adapter never called Transport.Ack directly (only runtimeenv CommitAck via ackSpyTransport).
	env.Shutdown(ctx)
	recFinal := readSingleSessionRecord(t, stateDir)
	if recFinal.State.LastSeq != seq4 {
		t.Fatalf("final persisted LastSeq = %d, want %d", recFinal.State.LastSeq, seq4)
	}
}

// --- 3. H5 completed_unacked Spool Auto-Import ---

func TestH5CompletedUnackedAutoImport(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	// Prepare a completed_unacked holder spool with frames 2, 3, 4 (after LastSeq=1).
	spool := runtimetest.NewManualTransport()
	pushWire(spool, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "old prompt"})
	pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "recovered final answer"})
	pushWire(spool, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	spool.PushExit(0, "")

	holders.holders["holder-spool"] = &fakeHolderEntry{
		holderID:         "holder-spool",
		sessionKey:       "s_spool",
		tr:               spool,
		alive:            false,
		completedUnacked: true,
	}

	// Write matching SessionRecord at LastSeq=1 (simulating daemon offline when turn finished).
	if err := os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := runtimeenv.SessionRecord{
		Version:    1,
		SessionKey: "s_spool",
		SessionID:  "claude:spool-1",
		State: runtime.RunnerState{
			Version:   1,
			Ref:       runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "spool-1"},
			HolderID:  "holder-spool",
			LastSeq:   1,
			Cwd:       tmp,
			HistoryID: "h-spool",
		},
		ItemCursor: 1,
	}
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(stateDir, "sessions", "s_spool.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: stateDir,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	if spool.AckedSeq() < 4 {
		t.Fatalf("expected completed_unacked spool to be acked after import, got AckedSeq=%d", spool.AckedSeq())
	}

	// When hub attaches at cursor "1", imported items MUST be delivered before SessionsReport!
	up := newRecordingUplink()
	if err := env.Attach(ctx, up, []*pb.ItemCursor{{
		EnvId:     "runtime",
		SessionId: "claude:spool-1",
		History:   "h-spool",
		Cursor:    "1",
	}}); err != nil {
		t.Fatal(err)
	}

	gotRecovered := false
	for _, ev := range up.snapshot() {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == "claude:spool-1" {
			if ir.PrevCursor != "1" {
				t.Fatalf("imported ItemsReport PrevCursor = %q, want %q", ir.PrevCursor, "1")
			}
			for _, it := range ir.Items {
				if it.Text == "recovered final answer" {
					gotRecovered = true
				}
			}
		}
		for _, ds := range ev.GetSessionsReport().GetSessions() {
			if ds.SessionId == "claude:spool-1" {
				t.Fatalf("exited spool session must not be reported as live: %+v", ds)
			}
		}
	}
	if !gotRecovered {
		t.Fatal("recovered final answer from completed_unacked spool was not delivered to hub on Attach")
	}
}

// --- 4. Rule 3: Single-Writer Mutual Exclusion per Native Session ID ---

func TestRule3SameNativeSessionMutex(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	// Open session sess-1.
	reply, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := reply.GetSessionSummary().GetRef().GetSessionId()

	// Concurrent resume of the exact same native session must fail with REFUSAL_OPEN_ELSEWHERE.
	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:                "runtime",
			Cwd:                  tmp,
			Launcher:             "claude",
			ResumeAgentSessionId: sid,
		}},
	})
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code() != protocol.CodeRefused || pe.Msg.GetRefusal().GetRefusal() != pb.Refusal_REFUSAL_OPEN_ELSEWHERE {
		t.Fatalf("duplicate open err = %v, want REFUSAL_OPEN_ELSEWHERE", err)
	}
}

// --- 5. Rule 6: 10m Send Idempotency & Never Cache Unwritten Refusals ---

func TestRule6SendIdempotencyAndNoRefusalCache(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	clk := newFakeClock()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
		Now:      clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	reply, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := reply.GetSessionSummary().GetRef().GetSessionId()

	// First attempt fails with unwritten refusal (ErrTurnBusy).
	ad.mu.Lock()
	ad.sendErr = runtime.ErrTurnBusy
	ad.mu.Unlock()
	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:     &pb.SessionRef{EnvId: "runtime", SessionId: sid},
			Text:        "try once",
			ClientMsgId: "idem-1",
			Delivery:    "now_if_idle",
		}},
	})
	if protocol.CodeOf(err) != protocol.CodeRefused {
		t.Fatalf("expected REFUSAL_BUSY, got %v", err)
	}

	// Retry SAME client_msg_id once busy clears -> MUST NOT return cached refusal!
	ad.mu.Lock()
	ad.sendErr = nil
	ad.mu.Unlock()
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:     &pb.SessionRef{EnvId: "runtime", SessionId: sid},
			Text:        "try once",
			ClientMsgId: "idem-1",
		}},
	}); err != nil {
		t.Fatalf("retry after unwritten refusal failed: %v", err)
	}

	// Duplicate send within 10 minutes -> cached DELIVERY_YES, runner.Send NOT called again.
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:     &pb.SessionRef{EnvId: "runtime", SessionId: sid},
			Text:        "try once",
			ClientMsgId: "idem-1",
		}},
	}); err != nil {
		t.Fatalf("idempotent retry failed: %v", err)
	}
	ad.mu.Lock()
	c1 := ad.sendCount
	ad.mu.Unlock()
	if c1 != 1 {
		t.Fatalf("sendCount = %d, want 1 (duplicate within 10m must be deduplicated)", c1)
	}

	// A durable receipt still applies beyond the former ten-minute window.
	clk.Advance(11 * time.Minute)
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session:     &pb.SessionRef{EnvId: "runtime", SessionId: sid},
			Text:        "try once",
			ClientMsgId: "idem-1",
		}},
	}); err != nil {
		t.Fatalf("send after TTL failed: %v", err)
	}
	ad.mu.Lock()
	c2 := ad.sendCount
	ad.mu.Unlock()
	if c2 != 1 {
		t.Fatalf("sendCount after 11m = %d, want 1", c2)
	}
}

// --- 6. Decision R5 (Old App Compatibility) & Rule 2 (Caps Honesty) & R8 (Env Sanitization) ---

func TestR5CompatRule2HonestyAndR8EnvIsolation(t *testing.T) {
	// R5: EnvID "native" MUST be rejected.
	if _, err := runtimeenv.New(runtimeenv.Config{EnvID: "native"}); err == nil {
		t.Fatal(`New(EnvID: "native") must fail per Decision R5`)
	}

	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()

	// Minimal adapter with most optional capabilities disabled to test Rule 2 honesty.
	minAd := newFakeAdapter(runtime.KindPi)
	minAd.caps = runtime.Caps{
		Resume:             true,
		IdleRelease:        false,
		AppendSystemPrompt: false,
		Interrupt:          false,
		Steer:              false,
		Compact:            false,
		RewindConversation: false,
		Fork:               false,
		SideQuestion:       false,
		StopSingleTask:     true,
	}

	dirtyEnv := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"ANTHROPIC_BASE_URL=https://api.example.com",
		"CLAUDE_CODE_USE_BEDROCK=1",
		"CLAUDE_CODE_GIT_BASH_PATH=/usr/bin/bash",
		"CLAUDE_CODE_OAUTH_TOKEN=tok-keep",
		"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1",
		"HERDR_PANE_ID=w1:p1",
		"HERDR_SOCKET=/tmp/herdr.sock",
		"CLAUDECODE=1",
		"CLAUDE_PID=1234",
		"CLAUDE_EFFORT=high",
		"CLAUDE_CODE_ENTRYPOINT=cli",
		"CLAUDE_CODE_SESSION_ID=dirty",
		"CLAUDE_CODE_CHILD_SESSION=1",
		"CLAUDE_CODE_MESSAGING_PORT=9999",
		"CLAUDE_CODE_SESSION_ATTENDED=1",
		"CLAUDE_CODE_EXECPATH=/bin/claude",
		"CLAUDE_CODE_SSE_PORT=8888",
		"PI_SESSION_ID=dirty-pi",
	}

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:    tmp,
		SocketPath: filepath.Join(tmp, "run", "daemon.sock"),
		Holders:    holders,
		Adapters:   []runtime.Adapter{minAd},
		Environ:    func() []string { return dirtyEnv },
		TeamGuide:  func(r pb.SessionRole) string { return "TEAM GUIDE" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	// Verify R5 EnvInfo fields.
	info := env.Info()
	if info.EnvId != "runtime" || info.HostKind != "runtime" {
		t.Fatalf("EnvInfo id=%q host_kind=%q, want runtime/runtime", info.EnvId, info.HostKind)
	}
	if slices.Contains(info.Caps, protocol.EnvCapTerminal) || slices.Contains(info.Caps, protocol.EnvCapFocus) {
		t.Fatalf("EnvInfo.Caps must omit terminal and focus: %v", info.Caps)
	}
	// Clients see this, not the daemon's hello, to start a Fire Keeper without a cwd.
	if !slices.Contains(info.Caps, protocol.CapLedger) {
		t.Fatalf("EnvInfo.Caps missing ledger: %v", info.Caps)
	}
	if len(info.Agents) != 1 {
		t.Fatalf("expected 1 agent in EnvInfo, got %d", len(info.Agents))
	}
	if !slices.Contains(info.Agents[0].Actions, protocol.ActionStopBackground) {
		t.Fatalf("legacy AgentInfo.Actions missing background.stop: %v", info.Agents[0].Actions)
	}
	if info.Agents[0].Caps == nil || !info.Agents[0].Caps.StopSingleTask {
		t.Fatalf("structured AgentInfo.Caps not populated: %+v", info.Agents[0].Caps)
	}
	if !slices.Contains(env.Capabilities(), protocol.CapRuntime) {
		t.Fatalf("env.Capabilities missing runtime: %v", env.Capabilities())
	}

	// Verify 5 default launchers match contract v2 §4.2.
	defaults := runtimeenv.DefaultLaunchers()
	if len(defaults) != 5 {
		t.Fatalf("expected 5 default launchers, got %d", len(defaults))
	}
	wantNames := []string{"claude", "codex", "pi", "agy", "grok"}
	for i, name := range wantNames {
		if defaults[i].Name != name || len(defaults[i].Command) == 0 {
			t.Fatalf("default launcher[%d] = %+v, want %s", i, defaults[i], name)
		}
	}
	if defaults[3].Description != "Antigravity (ACP)" || defaults[3].Command[0] != "agy" {
		t.Fatalf("unexpected Antigravity launcher: %+v", defaults[3])
	}
	if defaults[4].Env["GROK_DISABLE_AUTOUPDATER"] != "1" {
		t.Fatalf("grok default launcher missing GROK_DISABLE_AUTOUPDATER=1: %+v", defaults[4].Env)
	}

	// Open session with Team role (triggers AppendSystemPrompt fallback when !Caps.AppendSystemPrompt).
	reply, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:    "runtime",
			Cwd:      tmp,
			Launcher: "pi",
			Role:     pb.SessionRole_SESSION_ROLE_LEADER,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := reply.GetSessionSummary().GetRef().GetSessionId()

	// Verify R8 env sanitization + BONFIRE_* process identity injection.
	spawnEnv := holders.latest().spec.Env
	for _, forbidden := range []string{
		"HERDR_PANE_ID", "HERDR_SOCKET", "CLAUDECODE", "CLAUDE_PID", "CLAUDE_EFFORT",
		"CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION",
		"CLAUDE_CODE_MESSAGING_PORT", "CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_EXECPATH",
		"CLAUDE_CODE_SSE_PORT", "PI_SESSION_ID",
	} {
		if _, exists := spawnEnv[forbidden]; exists {
			t.Errorf("R8 violated: forbidden env var %s leaked to child process", forbidden)
		}
	}
	for _, kept := range []string{
		"ANTHROPIC_BASE_URL", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_GIT_BASH_PATH",
		"CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY",
	} {
		if spawnEnv[kept] == "" {
			t.Errorf("R8 violated: user config env var %s was stripped", kept)
		}
	}
	if spawnEnv["BONFIRE_ENV_ID"] != "runtime" || spawnEnv["BONFIRE_HOME"] != tmp ||
		spawnEnv["BONFIRE_SOCKET"] != filepath.Join(tmp, "run", "daemon.sock") ||
		spawnEnv["BONFIRE_SESSION_ID"] == "" || spawnEnv["BONFIRE_SESSION_TOKEN"] == "" {
		t.Fatalf("BONFIRE_* identity vars missing: %+v", spawnEnv)
	}

	// Verify Rule 2 Caps honesty: unsupported ops return CodeUnsupported with zero writes to transport.
	tr := holders.latest().tr
	tr.ResetWrites()
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}
	for name, req := range map[string]*pb.Envelope{
		"terminal":     {Body: &pb.Envelope_TerminalOpen{TerminalOpen: &pb.TerminalOpen{Session: ref}}},
		"focus":        {Body: &pb.Envelope_FocusSession{FocusSession: &pb.FocusSession{Session: ref}}},
		"send_keys":    {Body: &pb.Envelope_SendKeys{SendKeys: &pb.SendKeys{Session: ref}}},
		"read_screen":  {Body: &pb.Envelope_ReadScreen{ReadScreen: &pb.ReadScreen{Session: ref}}},
		"steer":        {Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "hi", Delivery: "steer"}}},
		"interrupt":    {Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}}},
		"compact":      {Body: &pb.Envelope_Compact{Compact: &pb.Compact{Session: ref}}},
		"rewind":       {Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref}}},
		"fork":         {Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref}}},
		"side_q":       {Body: &pb.Envelope_SideQuestion{SideQuestion: &pb.SideQuestion{Session: ref, Question: "hi"}}},
		"release_idle": {Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}},
	} {
		if _, err := env.HandleRequest(ctx, req); protocol.CodeOf(err) != protocol.CodeUnsupported {
			t.Errorf("%s: err = %v, want CodeUnsupported", name, err)
		}
	}
	if n := len(tr.Writes()); n != 0 {
		t.Fatalf("Rule 2 violated: unsupported operations wrote %d messages to transport", n)
	}

	// First message gets AppendSystemPrompt fallback prepended.
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "do work"}},
	}); err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}
	minAd.mu.Lock()
	firstSent := minAd.lastSendInput.Text
	minAd.mu.Unlock()
	if !strings.Contains(firstSent, "TEAM GUIDE") || !strings.Contains(firstSent, "do work") {
		t.Fatalf("expected AppendSystemPrompt fallback in first message, got %q", firstSent)
	}

	// Reconfigure with RequiresRestart=true closes and resumes with new options.
	minAd.mu.Lock()
	minAd.reconfigRestart = true
	minAd.mu.Unlock()
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SetSessionOptions{SetSessionOptions: &pb.SetSessionOptions{
			Session: ref,
			Model:   "new-model",
		}},
	}); err != nil {
		t.Fatalf("SetSessionOptions RequiresRestart failed: %v", err)
	}
	minAd.mu.Lock()
	reopenModel := minAd.lastOpenReq.Options.Model
	minAd.mu.Unlock()
	if reopenModel != "new-model" {
		t.Fatalf("restarted session model = %q, want new-model", reopenModel)
	}
}

// --- 7. Canonical Event Translation Coverage ---

func TestCanonicalEventTranslation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindCodex)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}

	reply, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "codex"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := reply.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()

	visFalse := false
	visTrue := true
	pushWire(h.tr, wireMsg{Type: "meta", Title: "Fix bug", Model: "gpt-5", Perm: "untrusted", Sandbox: "workspace-write"})
	pushWire(h.tr, wireMsg{Type: "todos", Todos: []runtime.TodoItem{{ID: "1", Text: "Write tests", Status: runtime.TodoInProgress}}})
	pushWire(h.tr, wireMsg{Type: "bg", TaskID: "bg1", State: "running", Desc: "go test"})
	pushWire(h.tr, wireMsg{Type: "queue", State: "queued", Text: "next question"})
	pushWire(h.tr, wireMsg{Type: "raw", RawType: "codex:noise", Summary: "ignore me", Visible: &visFalse})
	pushWire(h.tr, wireMsg{Type: "raw", RawType: "codex:custom", Summary: "custom notice", Visible: &visTrue})
	pushWire(h.tr, wireMsg{Type: "bg", TaskID: "bg1", State: "completed", Desc: "go test"})

	evs := up.waitFor(t, "all canonical translations", func(evs []*pb.Envelope) bool {
		hasRaw := false
		hasBgDone := false
		for _, ev := range evs {
			for _, it := range ev.GetItemsReport().GetItems() {
				if it.NoticeKind == "raw:codex:custom" {
					hasRaw = true
				}
				if it.NoticeKind == "task_notification" && it.ToolUseId == "bg1" {
					hasBgDone = true
				}
			}
		}
		return hasRaw && hasBgDone
	})

	var sawMeta, sawTodos, sawBgStart, sawQueueAdd, sawWaitingTrue bool
	for _, ev := range evs {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
			if m := ir.GetMeta(); m != nil && m.PermissionMode == "untrusted:workspace-write" && m.SandboxMode == "workspace-write" {
				sawMeta = true
			}
			if ir.TodosSet && len(ir.Todos) == 1 && ir.Todos[0].Text == "Write tests" {
				sawTodos = true
			}
			for _, it := range ir.Items {
				if it.NoticeKind == "raw:codex:noise" {
					t.Fatal("non-visible RawEvent must not be emitted as an Item")
				}
				if it.Kind == pb.ItemKind_ITEM_KIND_MARKER && it.NoticeKind == "background_start" && it.ToolUseId == "bg1" {
					sawBgStart = true
				}
				if it.Kind == pb.ItemKind_ITEM_KIND_MARKER && it.NoticeKind == "queue_add" && it.Text == "next question" {
					sawQueueAdd = true
				}
			}
		}
		for _, ds := range ev.GetSessionsReport().GetSessions() {
			if ds.SessionId == sid && ds.Waiting {
				sawWaitingTrue = true
			}
		}
	}
	if !sawMeta || !sawTodos || !sawBgStart || !sawQueueAdd || !sawWaitingTrue {
		t.Fatalf("missing translated events: meta=%v todos=%v bgStart=%v queueAdd=%v waiting=%v",
			sawMeta, sawTodos, sawBgStart, sawQueueAdd, sawWaitingTrue)
	}
}

// --- 8. 800-Range Requests, Multi-Kind Interactions, SessionBound Rename, RunOnce ---

func TestRuntime800RangeInteractionsAndRunOnce(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)

	up := newRecordingUplink()
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}

	// ListImportableSessions (802/803).
	impRep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ListImportableSessions{ListImportableSessions: &pb.ListImportableSessions{
			EnvId: "runtime",
			Agent: "claude",
			Cwd:   tmp,
		}},
	})
	if err != nil || len(impRep.GetImportableSessionList().GetSessions()) != 1 {
		t.Fatalf("ListImportableSessions = (%+v, %v)", impRep, err)
	}

	// Start session and exercise SideQuestion (804/805), ForkSession (800), ReleaseSession (806).
	startRep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := startRep.GetSessionSummary().GetRef().GetSessionId()
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sid}
	tok := holders.latest().spec.Env["BONFIRE_SESSION_TOKEN"]

	// SideQuestion.
	sqRep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_SideQuestion{SideQuestion: &pb.SideQuestion{Session: ref, Question: "what file?"}},
	})
	if err != nil || sqRep.GetSideQuestionReply().GetAnswer() != "side: what file?" {
		t.Fatalf("SideQuestion = (%+v, %v)", sqRep, err)
	}

	// ForkSession.
	forkRep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref}},
	})
	if err != nil || forkRep.GetSessionSummary().GetRef().GetSessionId() != "claude:fork-1" {
		t.Fatalf("ForkSession = (%+v, %v)", forkRep, err)
	}

	// Exercise Form, Question, Plan (3-state), and Dialog interactions directly through runner.
	ad.mu.Lock()
	r := ad.activeRunner
	ad.mu.Unlock()
	forkRef := forkRep.GetSessionSummary().GetRef()
	forkSID := forkRef.GetSessionId()

	// Form interaction.
	formID := runtime.InteractionID(forkSID, r.HolderID(), "form-1")
	formEv := runtime.InteractionOpenedEvent{
		EventMeta: r.nextMeta("t1"),
		ID:        formID,
		Kind:      runtime.InteractionForm,
		Title:     "Config Form",
		Form:      &runtime.FormReq{Title: "Config", Message: "Fill fields", RequestedSchema: json.RawMessage(`{"type":"object"}`)},
	}
	r.mu.Lock()
	r.openIx[formID] = formEv
	r.mu.Unlock()
	r.emit(formEv)
	up.waitFor(t, "form opened", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if io := ev.GetInteractionOpened(); io != nil && io.GetInteraction().GetId() == formID {
				return io.GetInteraction().GetForm().GetTitle() == "Config"
			}
		}
		return false
	})
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: formID,
			Resolution: &pb.Resolution{Decision: &pb.Resolution_Form{Form: &pb.FormDecision{
				Action:      "accept",
				ContentJson: `{"env":"prod"}`,
			}}},
		}},
	}); err != nil {
		t.Fatalf("resolve form: %v", err)
	}
	ad.mu.Lock()
	if ad.lastResolution.Form == nil || ad.lastResolution.Form.Action != runtime.FormAccept || ad.lastResolution.Form.Content["env"] != "prod" {
		t.Fatalf("unexpected form resolution: %+v", ad.lastResolution.Form)
	}
	ad.mu.Unlock()

	// Plan 3-state interaction (abandon).
	planID := runtime.InteractionID(forkSID, r.HolderID(), "plan-1")
	planEv := runtime.InteractionOpenedEvent{
		EventMeta: r.nextMeta("t1"),
		ID:        planID,
		Kind:      runtime.InteractionPlan,
		Title:     "Review Plan",
		Plan:      &runtime.PlanReview{Markdown: "# Plan", AllowModeSwitch: false},
	}
	r.mu.Lock()
	r.openIx[planID] = planEv
	r.mu.Unlock()
	r.emit(planEv)
	up.waitFor(t, "plan opened", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			if io := ev.GetInteractionOpened(); io != nil && io.GetInteraction().GetId() == planID {
				return true
			}
		}
		return false
	})
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{
			InteractionId: planID,
			Resolution: &pb.Resolution{Decision: &pb.Resolution_Plan{Plan: &pb.PlanDecision{
				Action:   "abandon",
				Feedback: "try another approach",
			}}},
		}},
	}); err != nil {
		t.Fatalf("resolve plan: %v", err)
	}
	ad.mu.Lock()
	if ad.lastResolution.Plan == nil || ad.lastResolution.Plan.Action != runtime.PlanAbandon {
		t.Fatalf("unexpected plan resolution: %+v", ad.lastResolution.Plan)
	}
	ad.mu.Unlock()

	// SessionBoundEvent rename updates ResolveCaller(token) to the new canonical SessionID.
	r.emit(runtime.SessionBoundEvent{
		EventMeta:   r.nextMeta(""),
		Ref:         runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "renamed-1"},
		RenamedFrom: forkSID,
	})
	up.waitFor(t, "renamed session in SessionsReport", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == "claude:renamed-1" && ds.RenamedFrom == forkSID {
					return true
				}
			}
		}
		return false
	})
	forkTok := holders.latest().spec.Env["BONFIRE_SESSION_TOKEN"]
	if gotEnv, gotSID, ok := env.ResolveCaller(forkTok); !ok || gotEnv != "runtime" || gotSID != "claude:renamed-1" {
		t.Fatalf("ResolveCaller after rename = (%q,%q,%v)", gotEnv, gotSID, ok)
	}
	if _, _, ok := env.ResolveCaller(tok); !ok {
		t.Fatal("original session token must remain valid")
	}

	// ReleaseSession (806) transitions original session to IDLE + sleeping.
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}},
	}); err != nil {
		t.Fatalf("ReleaseSession: %v", err)
	}
	up.waitFor(t, "released sleeping session", func(evs []*pb.Envelope) bool {
		for _, ev := range evs {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid && ds.HostStatus == pb.HostStatus_HOST_STATUS_IDLE && ds.Sleeping {
					return true
				}
			}
		}
		return false
	})

	// Verify DaemonHost.RunOnce executes a sanitized short-lived command cleanly.
	stdout, _, exitCode, err := env.Host().RunOnce(ctx, runtime.LaunchSpec{
		Argv: []string{"go", "version"},
		Cwd:  tmp,
	})
	if err != nil || exitCode != 0 || !strings.Contains(string(stdout), "go version") {
		t.Fatalf("RunOnce(go version) = (%q, exit=%d, err=%v)", string(stdout), exitCode, err)
	}
}
