package acp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

const (
	maxToolOutputBytes = 4 << 10
	maxDiffBytes       = 24 << 10
	maxTextBytes       = 24 << 10
	eventChannelBuf    = 256
)

type openToolState struct {
	ToolUseID  string           `json:"tool_use_id"`
	ToolName   string           `json:"tool_name"`
	ToolKind   runtime.ToolKind `json:"tool_kind"`
	Summary    string           `json:"summary"`
	FilePath   string           `json:"file_path,omitempty"`
	Diff       string           `json:"diff,omitempty"`
	Added      uint32           `json:"added,omitempty"`
	Removed    uint32           `json:"removed,omitempty"`
	SessionID  string           `json:"session_id,omitempty"`
}

type pendingInteraction struct {
	ID              string                  `json:"id"`
	RPCID           json.RawMessage         `json:"rpc_id"`
	Kind            runtime.InteractionKind `json:"kind"`
	ToolUseID       string                  `json:"tool_use_id,omitempty"`
	NativeKey       string                  `json:"native_key"`
	SurvivesTurnEnd bool                    `json:"survives_turn_end,omitempty"`
	OptionIDs       []string                `json:"option_ids,omitempty"`
}

type adapterState struct {
	EventSeq            uint64                            `json:"event_seq"`
	NextRPCID           int64                             `json:"next_rpc_id"`
	EffectiveCaps       runtime.Caps                      `json:"effective_caps"`
	InTurn              bool                              `json:"in_turn"`
	AgentInitiatedTurn  bool                              `json:"agent_initiated_turn,omitempty"`
	ActiveTurnID        string                            `json:"active_turn_id,omitempty"`
	ActivePromptRPCID   int64                             `json:"active_prompt_rpc_id,omitempty"`
	SteerPromptRPCIDs   map[int64]bool                    `json:"steer_prompt_rpc_ids,omitempty"`
	QueuedPromptRPCIDs  map[int64]bool                    `json:"queued_prompt_rpc_ids,omitempty"`
	IgnoredRPCIDs       map[int64]bool                    `json:"ignored_rpc_ids,omitempty"`
	OpenTools           map[string]openToolState          `json:"open_tools,omitempty"`
	OpenIxs             map[string]pendingInteraction     `json:"open_ixs,omitempty"`
	ResolvedIxs         map[string]bool                   `json:"resolved_ixs,omitempty"`
	ChildToParentTool   map[string]string                 `json:"child_to_parent_tool,omitempty"`
	BgTasks             map[string]runtime.BackgroundTask `json:"bg_tasks,omitempty"`
	HasUntrackedBg      bool                              `json:"has_untracked_bg,omitempty"`
	PendingText         string                            `json:"pending_text,omitempty"`
	PendingThought      string                            `json:"pending_thought,omitempty"`
	ChildPendingText    map[string]string                 `json:"child_pending_text,omitempty"`
	ChildPendingThought map[string]string                 `json:"child_pending_thought,omitempty"`
	CurrentModel        string                            `json:"current_model,omitempty"`
	CurrentEffort       string                            `json:"current_effort,omitempty"`
	CurrentMode         string                            `json:"current_mode,omitempty"`
	ContextWindow       uint64                            `json:"context_window,omitempty"`
	ContextTokens       uint64                            `json:"context_tokens,omitempty"`
	Models              []runtime.Model                   `json:"models,omitempty"`
	Commands            []runtime.Command                 `json:"commands,omitempty"`
	ConfigOptions       []configOption                    `json:"config_options,omitempty"`
	SeenQueueIDs        map[string]bool                   `json:"seen_queue_ids,omitempty"`
	ToolOutSeen         map[string]string                 `json:"tool_out_seen,omitempty"`
	LastSubagentToolID  string                            `json:"last_subagent_tool_id,omitempty"`
	TurnCounter         uint64                            `json:"turn_counter,omitempty"`
}

type runnerInit struct {
	Ref           runtime.SessionRef
	HolderID      string
	LastSeq       uint64
	NextRPCID     int64
	Launcher      runtime.LauncherConfig
	Cwd           string
	Caps          runtime.Caps
	InitRes       initResult
	SessRes       sessionSetupResult
	StartupFrames []rpcMessage
	LeftoverBuf   []byte
	IsLoadReplay  bool
}

type acpRunner struct {
	flavor   Flavor
	host     runtime.Host
	tr       runtime.Transport
	ref      runtime.SessionRef
	holderID string
	launcher runtime.LauncherConfig
	cwd      string

	events chan runtime.Event
	stopCh chan struct{}
	wg     sync.WaitGroup

	mu                  sync.Mutex
	caps                runtime.Caps
	lastSeq             uint64
	eventSeq            uint64
	rpcIDSeq            int64
	turnCounter         uint64
	inTurn              bool
	agentInitiatedTurn  bool
	activeTurnID        string
	activePromptRPCID   int64
	steerPromptRPCIDs   map[int64]bool
	queuedPromptRPCIDs  map[int64]bool
	ignoredRPCIDs       map[int64]bool
	rpcWaiters          map[string]chan rpcMessage
	openTools           map[string]openToolState
	openIxs             map[string]pendingInteraction
	resolvedIxs         map[string]bool
	childToParentTool   map[string]string
	bgTasks             map[string]runtime.BackgroundTask
	hasUntrackedBg      bool
	pendingText         string
	pendingThought      string
	childPendingText    map[string]string
	childPendingThought map[string]string
	currentModel        string
	currentEffort       string
	currentMode         string
	contextWindow       uint64
	contextTokens       uint64
	models              []runtime.Model
	commands            []runtime.Command
	configOptions       []configOption
	seenQueueIDs        map[string]bool
	toolOutSeen         map[string]string
	lastSubagentToolID  string
	closing             bool
	forceClosing        bool
	closed              bool
	watchdogCancel      chan struct{}
}

func newRunner(flavor Flavor, host runtime.Host, tr runtime.Transport, init runnerInit) *acpRunner {
	r := &acpRunner{
		flavor:              flavor,
		host:                host,
		tr:                  tr,
		ref:                 init.Ref,
		holderID:            init.HolderID,
		launcher:            init.Launcher,
		cwd:                 init.Cwd,
		events:              make(chan runtime.Event, eventChannelBuf),
		stopCh:              make(chan struct{}),
		caps:                init.Caps,
		lastSeq:             init.LastSeq,
		rpcIDSeq:            init.NextRPCID - 1,
		steerPromptRPCIDs:   map[int64]bool{},
		queuedPromptRPCIDs:  map[int64]bool{},
		ignoredRPCIDs:       map[int64]bool{},
		rpcWaiters:          map[string]chan rpcMessage{},
		openTools:           map[string]openToolState{},
		openIxs:             map[string]pendingInteraction{},
		resolvedIxs:         map[string]bool{},
		childToParentTool:   map[string]string{},
		bgTasks:             map[string]runtime.BackgroundTask{},
		childPendingText:    map[string]string{},
		childPendingThought: map[string]string{},
		seenQueueIDs:        map[string]bool{},
		toolOutSeen:         map[string]string{},
	}

	r.ingestSetupMetadata(init.InitRes, init.SessRes)

	// Emit initial SessionBoundEvent and SessionMetaEvent before launching readLoop.
	r.emit(runtime.SessionBoundEvent{
		EventMeta: r.nextMeta(),
		Ref:       r.ref,
		HistoryID: r.ref.NativeID,
	})
	r.emitCurrentMeta(true)

	// Process any notifications buffered during initialize / session setup.
	for _, msg := range init.StartupFrames {
		if init.IsLoadReplay && msg.Method == "session/update" {
			r.handleLoadReplayUpdate(msg.Params)
			continue
		}
		r.dispatchMessage(msg, nil)
	}

	go r.readLoop(init.LeftoverBuf)
	return r
}

func newAttachedRunner(flavor Flavor, host runtime.Host, tr runtime.Transport, state runtime.RunnerState, p adapterState, caps runtime.Caps, nextRPCID int64) *acpRunner {
	r := &acpRunner{
		flavor:              flavor,
		host:                host,
		tr:                  tr,
		ref:                 state.Ref,
		holderID:            state.HolderID,
		launcher:            state.Launcher,
		cwd:                 state.Cwd,
		events:              make(chan runtime.Event, eventChannelBuf),
		stopCh:              make(chan struct{}),
		caps:                caps,
		lastSeq:             state.LastSeq,
		eventSeq:            p.EventSeq,
		rpcIDSeq:            nextRPCID - 1,
		turnCounter:         p.TurnCounter,
		inTurn:              p.InTurn,
		agentInitiatedTurn:  p.AgentInitiatedTurn,
		activeTurnID:        p.ActiveTurnID,
		activePromptRPCID:   p.ActivePromptRPCID,
		steerPromptRPCIDs:   orEmptyInt64Map(p.SteerPromptRPCIDs),
		queuedPromptRPCIDs:  orEmptyInt64Map(p.QueuedPromptRPCIDs),
		ignoredRPCIDs:       orEmptyInt64Map(p.IgnoredRPCIDs),
		rpcWaiters:          map[string]chan rpcMessage{},
		openTools:           orEmptyToolsMap(p.OpenTools),
		openIxs:             orEmptyIxsMap(p.OpenIxs),
		resolvedIxs:         orEmptyStrBoolMap(p.ResolvedIxs),
		childToParentTool:   orEmptyStrStrMap(p.ChildToParentTool),
		bgTasks:             orEmptyBgMap(p.BgTasks),
		hasUntrackedBg:      p.HasUntrackedBg,
		pendingText:         p.PendingText,
		pendingThought:      p.PendingThought,
		childPendingText:    orEmptyStrStrMap(p.ChildPendingText),
		childPendingThought: orEmptyStrStrMap(p.ChildPendingThought),
		currentModel:        p.CurrentModel,
		currentEffort:       p.CurrentEffort,
		currentMode:         p.CurrentMode,
		contextWindow:       p.ContextWindow,
		contextTokens:       p.ContextTokens,
		models:              append([]runtime.Model(nil), p.Models...),
		commands:            append([]runtime.Command(nil), p.Commands...),
		configOptions:       append([]configOption(nil), p.ConfigOptions...),
		seenQueueIDs:        orEmptyStrBoolMap(p.SeenQueueIDs),
		toolOutSeen:         orEmptyStrStrMap(p.ToolOutSeen),
		lastSubagentToolID:  p.LastSubagentToolID,
	}
	if r.activeTurnID == "" && state.ActiveTurnID != "" {
		r.activeTurnID = state.ActiveTurnID
	}
	if r.inTurn && r.caps.WatchdogTimeout > 0 {
		r.resetWatchdog()
	}
	go r.readLoop(nil)
	return r
}

func (r *acpRunner) ingestSetupMetadata(initRes initResult, sessRes sessionSetupResult) {
	if len(sessRes.ConfigOptions) > 0 {
		r.configOptions = append([]configOption(nil), sessRes.ConfigOptions...)
		for _, opt := range sessRes.ConfigOptions {
			switch opt.Category {
			case "model":
				r.currentModel = opt.CurrentValue
			case "thought_level":
				r.currentEffort = opt.CurrentValue
			case "mode":
				r.currentMode = opt.CurrentValue
			}
		}
	}
	if sessRes.Modes != nil && sessRes.Modes.CurrentModeID != "" {
		r.currentMode = sessRes.Modes.CurrentModeID
	}
	ms := sessRes.Models
	if ms == nil && initRes.Meta != nil {
		if rawMS, ok := initRes.Meta["modelState"]; ok {
			if b, err := json.Marshal(rawMS); err == nil {
				var parsed modelState
				if json.Unmarshal(b, &parsed) == nil {
					ms = &parsed
				}
			}
		}
	}
	if ms != nil {
		if r.currentModel == "" {
			r.currentModel = ms.CurrentModelID
		}
		models := make([]runtime.Model, 0, len(ms.AvailableModels))
		for _, m := range ms.AvailableModels {
			rm := runtime.Model{
				ID:            m.ModelID,
				Label:         m.Name,
				Description:   m.Description,
				Current:       m.ModelID == ms.CurrentModelID || m.ModelID == r.currentModel,
				SupportsImage: r.caps.Images,
			}
			if rm.Label == "" {
				rm.Label = m.ModelID
			}
			if m.Meta != nil {
				if cw, ok := m.Meta["totalContextTokens"].(float64); ok && cw > 0 {
					rm.ContextWindow = uint64(cw)
					if rm.Current && r.contextWindow == 0 {
						r.contextWindow = uint64(cw)
					}
				}
				if rawEfforts, ok := m.Meta["reasoningEfforts"].([]any); ok {
					for _, item := range rawEfforts {
						if em, ok := item.(map[string]any); ok {
							if v, ok := em["value"].(string); ok && v != "" {
								rm.Efforts = append(rm.Efforts, v)
							}
						}
					}
				}
				if rm.Current && r.currentEffort == "" {
					if eff, ok := m.Meta["reasoningEffort"].(string); ok {
						r.currentEffort = eff
					}
				}
			}
			models = append(models, rm)
		}
		r.models = models
	}
}

func (r *acpRunner) emitCurrentMeta(includeCaps bool) {
	r.mu.Lock()
	ev := runtime.SessionMetaEvent{
		Model:          r.currentModel,
		Effort:         r.currentEffort,
		PermissionMode: r.currentMode,
		ContextTokens:  r.contextTokens,
		ContextWindow:  r.contextWindow,
	}
	if effs := r.currentEffortsLocked(); len(effs) > 0 {
		ev.Efforts = effs
	}
	if includeCaps {
		c := r.caps
		ev.Caps = &c
	}
	r.mu.Unlock()
	ev.EventMeta = r.nextMeta()
	r.emit(ev)
}

func (r *acpRunner) currentEffortsLocked() []string {
	for _, opt := range r.configOptions {
		if opt.Category == "thought_level" && len(opt.Options) > 0 {
			out := make([]string, 0, len(opt.Options))
			for _, o := range opt.Options {
				out = append(out, o.Value)
			}
			return out
		}
	}
	for _, m := range r.models {
		if m.ID == r.currentModel && len(m.Efforts) > 0 {
			return append([]string(nil), m.Efforts...)
		}
	}
	return nil
}

// --- runtime.Runner interface ---

func (r *acpRunner) Ref() runtime.SessionRef      { return r.ref }
func (r *acpRunner) HolderID() string             { return r.holderID }
func (r *acpRunner) Events() <-chan runtime.Event { return r.events }

func (r *acpRunner) Caps() runtime.Caps {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.caps
}

func (r *acpRunner) nativeSessionID() string { return r.ref.NativeID }

func (r *acpRunner) currentOptions() runtime.SessionOptions {
	r.mu.Lock()
	defer r.mu.Unlock()
	return runtime.SessionOptions{
		Model:          r.currentModel,
		Effort:         r.currentEffort,
		PermissionMode: r.currentMode,
	}
}

func (r *acpRunner) State() runtime.RunnerState {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := adapterState{
		EventSeq:            r.eventSeq,
		NextRPCID:           r.rpcIDSeq + 1,
		EffectiveCaps:       r.caps,
		InTurn:              r.inTurn,
		AgentInitiatedTurn:  r.agentInitiatedTurn,
		ActiveTurnID:        r.activeTurnID,
		ActivePromptRPCID:   r.activePromptRPCID,
		SteerPromptRPCIDs:   maps.Clone(r.steerPromptRPCIDs),
		QueuedPromptRPCIDs:  maps.Clone(r.queuedPromptRPCIDs),
		IgnoredRPCIDs:       maps.Clone(r.ignoredRPCIDs),
		OpenTools:           maps.Clone(r.openTools),
		OpenIxs:             maps.Clone(r.openIxs),
		ResolvedIxs:         maps.Clone(r.resolvedIxs),
		ChildToParentTool:   maps.Clone(r.childToParentTool),
		BgTasks:             maps.Clone(r.bgTasks),
		HasUntrackedBg:      r.hasUntrackedBg,
		PendingText:         r.pendingText,
		PendingThought:      r.pendingThought,
		ChildPendingText:    maps.Clone(r.childPendingText),
		ChildPendingThought: maps.Clone(r.childPendingThought),
		CurrentModel:        r.currentModel,
		CurrentEffort:       r.currentEffort,
		CurrentMode:         r.currentMode,
		ContextWindow:       r.contextWindow,
		ContextTokens:       r.contextTokens,
		Models:              append([]runtime.Model(nil), r.models...),
		Commands:            append([]runtime.Command(nil), r.commands...),
		ConfigOptions:       append([]configOption(nil), r.configOptions...),
		SeenQueueIDs:        maps.Clone(r.seenQueueIDs),
		ToolOutSeen:         maps.Clone(r.toolOutSeen),
		LastSubagentToolID:  r.lastSubagentToolID,
		TurnCounter:         r.turnCounter,
	}
	blob, _ := json.Marshal(p)
	return runtime.RunnerState{
		Version:      1,
		Ref:          r.ref,
		HolderID:     r.holderID,
		LastSeq:      r.lastSeq,
		Launcher:     r.launcher,
		Cwd:          r.cwd,
		Options:      runtime.SessionOptions{Model: r.currentModel, Effort: r.currentEffort, PermissionMode: r.currentMode},
		HistoryID:    r.ref.NativeID,
		ActiveTurnID: r.activeTurnID,
		AdapterState: blob,
	}
}

func (r *acpRunner) Send(ctx context.Context, in runtime.TurnInput) (*runtime.SendResult, error) {
	when := in.EffectiveWhen()
	r.mu.Lock()
	caps := r.caps
	busy := r.inTurn
	closed := r.closed
	r.mu.Unlock()

	if closed {
		return nil, runtime.ErrSessionClosed
	}
	if !caps.SupportsWhen(when) {
		return nil, runtime.ErrUnsupported
	}
	if when == runtime.WhenSteer && len(in.Attachments) > 0 && !caps.SteerWithAttachments {
		return nil, runtime.ErrUnsupported
	}
	if when == runtime.WhenNowIfIdle && busy {
		return nil, runtime.ErrTurnBusy
	}

	if err := r.flavor.ValidateTurnInput(in, r.host, r.ref.SessionID()); err != nil {
		return nil, err
	}

	blocks, err := r.buildPromptBlocks(in)
	if err != nil {
		return nil, err
	}

	switch when {
	case runtime.WhenSteer:
		return r.flavor.SendSteer(r, ctx, in, blocks)
	case runtime.WhenAfterTurn:
		return r.flavor.SendAfterTurn(r, ctx, in, blocks)
	default:
		rpcID := r.nextRPCID()
		r.mu.Lock()
		if r.inTurn {
			r.mu.Unlock()
			return nil, runtime.ErrTurnBusy
		}
		r.turnCounter++
		turnID := fmt.Sprintf("turn-%d", r.turnCounter)
		r.inTurn = true
		r.agentInitiatedTurn = false
		r.activeTurnID = turnID
		r.activePromptRPCID = rpcID
		r.pendingText = ""
		r.pendingThought = ""
		r.mu.Unlock()

		raw, err := marshalRequest(rpcID, "session/prompt", map[string]any{
			"sessionId": r.nativeSessionID(),
			"prompt":    blocks,
		})
		if err != nil {
			r.clearFailedSend(rpcID)
			return nil, err
		}
		if err := r.tr.Write(ctx, raw); err != nil {
			r.clearFailedSend(rpcID)
			return nil, err
		}
		r.emit(runtime.TurnStartedEvent{
			EventMeta:      r.nextMeta(),
			Trigger:        runtime.TriggerUser,
			AgentInitiated: false,
			ClientMsgID:    in.ClientMsgID,
			Prompt:         in.Text,
			Attachments:    in.Attachments,
			FromTeam:       in.FromTeam,
		})
		if r.caps.WatchdogTimeout > 0 {
			r.resetWatchdog()
		}
		return &runtime.SendResult{
			MessageID:   in.ClientMsgID,
			Disposition: runtime.DispositionStarted,
		}, nil
	}
}

func (r *acpRunner) clearFailedSend(rpcID int64) {
	r.mu.Lock()
	if r.activePromptRPCID == rpcID {
		r.inTurn = false
		r.activeTurnID = ""
		r.activePromptRPCID = 0
	}
	r.mu.Unlock()
}

func (r *acpRunner) buildPromptBlocks(in runtime.TurnInput) ([]any, error) {
	var blocks []any
	for _, att := range in.Attachments {
		if strings.HasPrefix(strings.ToLower(att.Mime), "image/") {
			if !r.Caps().Images {
				return nil, runtime.ErrUnsupported
			}
			if r.host == nil || att.BlobID == "" {
				return nil, runtime.ErrInvalidAttachment
			}
			mime, data, err := r.host.ReadBlob(r.ref.SessionID(), att.BlobID)
			if err != nil {
				return nil, err
			}
			if mime == "" {
				mime = att.Mime
			}
			blocks = append(blocks, map[string]any{
				"type":     "image",
				"mimeType": mime,
				"data":     base64.StdEncoding.EncodeToString(data),
			})
		} else if att.Path != "" {
			if !r.Caps().Files {
				return nil, runtime.ErrUnsupported
			}
			blocks = append(blocks, map[string]any{
				"type": "resource_link",
				"uri":  "file://" + att.Path,
				"name": att.Name,
			})
		}
	}
	if in.Text != "" || len(blocks) == 0 {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": in.Text,
		})
	}
	return blocks, nil
}

func (r *acpRunner) QueueAction(_ context.Context, req runtime.QueueActionReq) (*runtime.QueueActionResult, error) {
	caps := r.Caps()
	switch req.Kind {
	case runtime.QueueWithdraw:
		if !caps.WithdrawQueued {
			return nil, runtime.ErrUnsupported
		}
	case runtime.QueueClear:
		if !caps.ClearQueue {
			return nil, runtime.ErrUnsupported
		}
	case runtime.QueueSendNow:
		if !caps.QueueSendNow {
			return nil, runtime.ErrUnsupported
		}
	default:
		return nil, runtime.ErrUnsupported
	}
	return nil, runtime.ErrUnsupported
}

func (r *acpRunner) Interrupt(ctx context.Context) (*runtime.InterruptResult, error) {
	r.mu.Lock()
	canInt := r.caps.Interrupt
	closed := r.closed
	r.mu.Unlock()
	if !canInt {
		return nil, runtime.ErrUnsupported
	}
	if closed {
		return nil, runtime.ErrSessionClosed
	}
	params := map[string]any{
		"sessionId": r.nativeSessionID(),
	}
	if meta := r.flavor.CancelMeta(); meta != nil {
		params["_meta"] = meta
	}
	// JSON-RPC notification strictly WITHOUT "id" (A-ACP-3).
	raw, err := marshalNotification("session/cancel", params)
	if err != nil {
		return nil, err
	}
	if err := r.tr.Write(ctx, raw); err != nil {
		return nil, err
	}
	return &runtime.InterruptResult{}, nil
}

func (r *acpRunner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	switch res.Kind {
	case runtime.InteractionPermission,
		runtime.InteractionQuestion,
		runtime.InteractionForm,
		runtime.InteractionPlan,
		runtime.InteractionDialog:
	default:
		// E.g. "hand_back" must return ErrUnsupported (Rule 4).
		return runtime.ErrUnsupported
	}

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return runtime.ErrSessionClosed
	}
	ix, exists := r.openIxs[interactionID]
	if !exists || r.resolvedIxs[interactionID] {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	if ix.Kind != res.Kind {
		r.mu.Unlock()
		return runtime.ErrUnsupported
	}
	r.mu.Unlock()

	var (
		wireBytes []byte
		err       error
	)
	handled, b, herr := r.flavor.RespondInteraction(r, ctx, ix, res)
	if handled {
		wireBytes, err = b, herr
	} else {
		switch ix.Kind {
		case runtime.InteractionPermission:
			if res.Permission == nil || res.Permission.OptionID == "" {
				return runtime.ErrInvalidOption
			}
			var outcome map[string]any
			if res.Permission.OptionID == "cancelled" && !slices.Contains(ix.OptionIDs, "cancelled") {
				outcome = map[string]any{"outcome": "cancelled"}
			} else {
				outcome = map[string]any{
					"outcome":  "selected",
					"optionId": res.Permission.OptionID,
				}
			}
			wireBytes, err = marshalResponse(ix.RPCID, map[string]any{"outcome": outcome}, nil)

		case runtime.InteractionForm:
			if res.Form == nil {
				return runtime.ErrInvalidOption
			}
			payload := map[string]any{
				"action": string(res.Form.Action),
			}
			if res.Form.Action == runtime.FormAccept && res.Form.Content != nil {
				payload["content"] = res.Form.Content
			}
			wireBytes, err = marshalResponse(ix.RPCID, payload, nil)

		default:
			return runtime.ErrUnsupported
		}
	}
	if err != nil {
		return err
	}

	r.mu.Lock()
	if _, stillOpen := r.openIxs[interactionID]; !stillOpen || r.resolvedIxs[interactionID] {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	delete(r.openIxs, interactionID)
	r.resolvedIxs[interactionID] = true
	r.mu.Unlock()

	if err := r.tr.Write(ctx, wireBytes); err != nil {
		return err
	}
	r.emit(runtime.InteractionClosedEvent{
		EventMeta: r.nextMeta(),
		ID:        interactionID,
		Reason:    runtime.IxResolved,
	})
	return nil
}

func (r *acpRunner) Reconfigure(ctx context.Context, opts runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	if handled, res, err := r.flavor.Reconfigure(r, ctx, opts); handled {
		return res, err
	}
	caps := r.Caps()
	if opts.PermissionMode != "" && !caps.LivePermissionSwitch {
		return &runtime.ReconfigureResult{Applied: r.currentOptions(), RequiresRestart: true}, nil
	}
	if opts.Model != "" && !caps.LiveModelSwitch {
		return &runtime.ReconfigureResult{Applied: r.currentOptions(), RequiresRestart: true}, nil
	}
	if opts.Effort != "" && !caps.LiveEffortSwitch {
		return &runtime.ReconfigureResult{Applied: r.currentOptions(), RequiresRestart: true}, nil
	}

	if opts.PermissionMode != "" {
		if cfgID := r.findConfigOptionID("mode"); cfgID != "" {
			if err := r.callConfigOption(ctx, cfgID, opts.PermissionMode); err != nil {
				return nil, err
			}
		} else {
			if _, err := r.callRPC(ctx, "session/set_mode", map[string]any{
				"sessionId": r.nativeSessionID(),
				"modeId":    opts.PermissionMode,
			}); err != nil {
				return nil, err
			}
		}
		r.mu.Lock()
		r.currentMode = opts.PermissionMode
		r.mu.Unlock()
	}

	if opts.Model != "" {
		if cfgID := r.findConfigOptionID("model"); cfgID != "" {
			if err := r.callConfigOption(ctx, cfgID, opts.Model); err != nil {
				return nil, err
			}
		} else {
			params := map[string]any{
				"sessionId": r.nativeSessionID(),
				"modelId":   opts.Model,
			}
			if opts.Effort != "" {
				params["_meta"] = map[string]any{"reasoningEffort": opts.Effort}
			}
			if _, err := r.callRPC(ctx, "session/set_model", params); err != nil {
				return nil, err
			}
		}
		r.mu.Lock()
		r.currentModel = opts.Model
		r.mu.Unlock()
	}

	if opts.Effort != "" {
		if cfgID := r.findConfigOptionID("thought_level"); cfgID != "" {
			if err := r.callConfigOption(ctx, cfgID, opts.Effort); err != nil {
				return nil, err
			}
			r.mu.Lock()
			r.currentEffort = opts.Effort
			r.mu.Unlock()
		} else if opts.Model == "" {
			// Effort-only change on v1 model API: re-send currentModel with reasoningEffort.
			curModel := r.currentOptions().Model
			if curModel != "" {
				if _, err := r.callRPC(ctx, "session/set_model", map[string]any{
					"sessionId": r.nativeSessionID(),
					"modelId":   curModel,
					"_meta":     map[string]any{"reasoningEffort": opts.Effort},
				}); err != nil {
					return nil, err
				}
				r.mu.Lock()
				r.currentEffort = opts.Effort
				r.mu.Unlock()
			}
		}
	}

	return &runtime.ReconfigureResult{
		Applied: r.currentOptions(),
	}, nil
}

func (r *acpRunner) findConfigOptionID(category string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, opt := range r.configOptions {
		if opt.Category == category {
			return opt.ID
		}
	}
	return ""
}

func (r *acpRunner) callConfigOption(ctx context.Context, configID, value string) error {
	raw, err := r.callRPC(ctx, "session/set_config_option", map[string]any{
		"sessionId": r.nativeSessionID(),
		"configId":  configID,
		"value":     value,
	})
	if err != nil {
		return err
	}
	var resp configOptionResponse
	if len(raw) > 0 && json.Unmarshal(raw, &resp) == nil && len(resp.ConfigOptions) > 0 {
		r.applyConfigOptions(resp.ConfigOptions)
	}
	return nil
}

func (r *acpRunner) Models(_ context.Context) ([]runtime.Model, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]runtime.Model(nil), r.models...), nil
}

func (r *acpRunner) Commands(_ context.Context) ([]runtime.Command, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]runtime.Command(nil), r.commands...), nil
}

func (r *acpRunner) Compact(ctx context.Context, instructions string) error {
	if !r.Caps().Compact {
		return runtime.ErrUnsupported
	}
	text := "/compact"
	if strings.TrimSpace(instructions) != "" {
		text += " " + strings.TrimSpace(instructions)
	}
	_, err := r.Send(ctx, runtime.TurnInput{
		When: runtime.WhenNowIfIdle,
		Text: text,
	})
	return err
}

func (r *acpRunner) Rewind(_ context.Context, req runtime.RewindReq) (*runtime.RewindResult, error) {
	if req.RestoreCode && !r.Caps().RewindFiles {
		return nil, runtime.ErrUnsupported
	}
	if !req.RestoreCode && !r.Caps().RewindConversation {
		return nil, runtime.ErrUnsupported
	}
	return nil, runtime.ErrUnsupported
}

func (r *acpRunner) Fork(_ context.Context, at runtime.TurnRef) (runtime.SessionRef, error) {
	hasTurn := at.TurnID != "" || at.Anchor != "" || at.Prompt != ""
	if hasTurn && !r.Caps().ForkFromTurn {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	if !hasTurn && !r.Caps().Fork {
		return runtime.SessionRef{}, runtime.ErrUnsupported
	}
	return runtime.SessionRef{}, runtime.ErrUnsupported
}

func (r *acpRunner) SideQuestion(_ context.Context, _ runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	if !r.Caps().SideQuestion {
		return nil, runtime.ErrUnsupported
	}
	return nil, runtime.ErrUnsupported
}

func (r *acpRunner) BackgroundTasks(_ context.Context) ([]runtime.BackgroundTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]runtime.BackgroundTask, 0, len(r.bgTasks))
	for _, t := range r.bgTasks {
		out = append(out, t)
	}
	return out, nil
}

func (r *acpRunner) StopTask(_ context.Context, req runtime.StopTaskReq) error {
	if req.All && !r.Caps().StopAllTasks {
		return runtime.ErrUnsupported
	}
	if !req.All && !r.Caps().StopSingleTask {
		return runtime.ErrUnsupported
	}
	return runtime.ErrUnsupported
}

func (r *acpRunner) CanIdleRelease() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.caps.IdleRelease {
		return false, "idle release unsupported"
	}
	if r.inTurn {
		return false, "active turn"
	}
	if len(r.openIxs) > 0 {
		return false, "pending interaction"
	}
	if len(r.openTools) > 0 {
		return false, "open tool"
	}
	for _, t := range r.bgTasks {
		if t.State == "running" {
			return false, "running background task"
		}
	}
	if r.hasUntrackedBg {
		return false, "untracked background or scheduled task"
	}
	return true, ""
}

func (r *acpRunner) Close(ctx context.Context, force bool) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closing = true
	if force {
		r.forceClosing = true
	}
	idle := !r.inTurn
	r.mu.Unlock()

	if !force && idle {
		// Best-effort graceful session/close before closing stdin.
		if raw, err := marshalRequest(r.nextRPCID(), "session/close", map[string]any{"sessionId": r.nativeSessionID()}); err == nil {
			_ = r.tr.Write(ctx, raw)
		}
		_ = r.tr.CloseStdin()
	}
	return r.tr.Terminate(ctx, force)
}

// --- Internal RPC & event loop ---

func (r *acpRunner) nextRPCID() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rpcIDSeq++
	return r.rpcIDSeq
}

func (r *acpRunner) callRPC(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := r.nextRPCID()
	idKey := fmt.Sprintf("%d", id)
	ch := make(chan rpcMessage, 1)

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, runtime.ErrSessionClosed
	}
	r.rpcWaiters[idKey] = ch
	r.mu.Unlock()

	raw, err := marshalRequest(id, method, params)
	if err != nil {
		r.deleteWaiter(idKey)
		return nil, err
	}
	if err := r.tr.Write(ctx, raw); err != nil {
		r.deleteWaiter(idKey)
		return nil, err
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, classifyRPCError(resp.Error)
		}
		return resp.Result, nil
	case <-r.stopCh:
		return nil, runtime.ErrSessionClosed
	case <-ctx.Done():
		r.deleteWaiter(idKey)
		return nil, ctx.Err()
	}
}

func (r *acpRunner) deleteWaiter(idKey string) {
	r.mu.Lock()
	delete(r.rpcWaiters, idKey)
	r.mu.Unlock()
}

func (r *acpRunner) nextMeta() runtime.EventMeta {
	r.mu.Lock()
	r.eventSeq++
	seq := r.eventSeq
	turnID := r.activeTurnID
	r.mu.Unlock()
	return runtime.EventMeta{
		Seq:    seq,
		At:     r.host.Now(),
		TurnID: turnID,
	}
}

func (r *acpRunner) nextMetaForSession(sessionID string) runtime.EventMeta {
	r.mu.Lock()
	r.eventSeq++
	seq := r.eventSeq
	turnID := r.activeTurnID
	var parentTool, childSID string
	if sessionID != "" && sessionID != r.ref.NativeID {
		childSID = sessionID
		parentTool = r.childToParentTool[sessionID]
	}
	r.mu.Unlock()
	return runtime.EventMeta{
		Seq:             seq,
		At:              r.host.Now(),
		TurnID:          turnID,
		ParentToolUseID: parentTool,
		ChildSessionID:  childSID,
	}
}

func (r *acpRunner) emit(ev runtime.Event) {
	select {
	case r.events <- ev:
	case <-r.stopCh:
	}
}

func (r *acpRunner) registerInteraction(ix pendingInteraction) {
	r.mu.Lock()
	r.openIxs[ix.ID] = ix
	r.mu.Unlock()
}

func (r *acpRunner) lastOpenSubagentToolID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastSubagentToolID != "" {
		return r.lastSubagentToolID
	}
	for id, t := range r.openTools {
		if t.ToolKind == runtime.ToolAgent {
			return id
		}
	}
	return ""
}

func (r *acpRunner) upsertBackgroundTask(task runtime.BackgroundTask, notify bool) {
	r.mu.Lock()
	if prev, ok := r.bgTasks[task.TaskID]; ok {
		if task.ToolUseID == "" {
			task.ToolUseID = prev.ToolUseID
		}
		if task.Description == "" {
			task.Description = prev.Description
		}
		if task.StartedAt.IsZero() {
			task.StartedAt = prev.StartedAt
		}
	}
	r.bgTasks[task.TaskID] = task
	r.mu.Unlock()
	r.emit(runtime.BackgroundTaskEvent{
		EventMeta:            r.nextMeta(),
		Task:                 task,
		NotifyInConversation: notify,
	})
}

func (r *acpRunner) openAgentInitiatedTurn(trigger runtime.TurnTrigger, msgID, taskID, prompt string) {
	r.mu.Lock()
	if r.inTurn {
		r.mu.Unlock()
		return
	}
	r.turnCounter++
	r.inTurn = true
	r.agentInitiatedTurn = true
	r.activeTurnID = fmt.Sprintf("turn-%d", r.turnCounter)
	r.pendingText = ""
	r.pendingThought = ""
	r.mu.Unlock()

	r.emit(runtime.TurnStartedEvent{
		EventMeta:        r.nextMeta(),
		Trigger:          trigger,
		AgentInitiated:   true,
		TriggerMessageID: msgID,
		TriggerTaskID:    taskID,
		Prompt:           prompt,
	})
	if r.caps.WatchdogTimeout > 0 {
		r.resetWatchdog()
	}
}

func (r *acpRunner) readLoop(initialBuf []byte) {
	defer func() {
		r.stopWatchdog()
		close(r.stopCh)
		r.wg.Wait()
		r.failAllWaiters()
		close(r.events)
	}()

	lineBuf := append([]byte(nil), initialBuf...)
	processLines := func() {
		for {
			idx := bytes.IndexByte(lineBuf, '\n')
			if idx < 0 {
				return
			}
			line := bytes.TrimSpace(lineBuf[:idx])
			lineBuf = lineBuf[idx+1:]
			if len(line) == 0 {
				continue
			}
			var msg rpcMessage
			if err := json.Unmarshal(line, &msg); err != nil {
				r.emit(runtime.NewRawEvent(r.nextMeta(), "acp:unparsed", "malformed JSON frame", line))
				continue
			}
			r.dispatchMessage(msg, line)
		}
	}
	processLines()

	for f := range r.tr.Frames() {
		r.mu.Lock()
		if f.Seq <= r.lastSeq {
			r.mu.Unlock()
			continue
		}
		r.lastSeq = f.Seq
		inTurn := r.inTurn
		r.mu.Unlock()

		switch f.Stream {
		case runtime.StreamExit:
			var ep runtime.ExitPayload
			_ = json.Unmarshal(f.Data, &ep)
			r.handleExit(ep)
			return

		case runtime.StreamStderr:
			// Stderr is diagnostic only; never surface as visible RawEvent.

		case runtime.StreamStdout:
			if inTurn && r.caps.WatchdogTimeout > 0 {
				r.resetWatchdog()
			}
			lineBuf = append(lineBuf, f.Data...)
			processLines()
		}
		_ = r.tr.Ack(f.Seq)
	}
}

func (r *acpRunner) dispatchMessage(msg rpcMessage, rawLine []byte) {
	hasID := msg.hasID()
	hasMethod := msg.Method != ""

	switch {
	case hasID && !hasMethod:
		r.handleRPCResponse(msg)
	case hasID && hasMethod:
		r.handleIncomingRequest(msg, rawLine)
	case !hasID && hasMethod:
		r.handleIncomingNotification(msg, rawLine)
	}
}

func (r *acpRunner) handleRPCResponse(msg rpcMessage) {
	idKey := msg.idKey()
	r.mu.Lock()
	ch, hasWaiter := r.rpcWaiters[idKey]
	if hasWaiter {
		delete(r.rpcWaiters, idKey)
	}
	activePromptID := r.activePromptRPCID
	var numID int64
	_, _ = fmt.Sscanf(idKey, "%d", &numID)
	isSteerResp := r.steerPromptRPCIDs[numID]
	if isSteerResp {
		delete(r.steerPromptRPCIDs, numID)
	}
	isQueuedResp := r.queuedPromptRPCIDs[numID]
	if isQueuedResp {
		delete(r.queuedPromptRPCIDs, numID)
	}
	isIgnored := r.ignoredRPCIDs[numID]
	if isIgnored {
		delete(r.ignoredRPCIDs, numID)
	}
	inTurn := r.inTurn
	r.mu.Unlock()

	if hasWaiter {
		ch <- msg
		return
	}
	if isIgnored {
		if msg.Error != nil {
			r.emit(runtime.NoticeEvent{
				EventMeta:  r.nextMeta(),
				NoticeKind: "api_error",
				IsError:    true,
				Text:       msg.Error.Message,
				APIError:   &runtime.APIError{Kind: "request", Message: msg.Error.Message},
			})
		}
		return
	}

	// Handle session/prompt completion (including responses arriving after Attach or queued follow-ups).
	if numID == activePromptID || isSteerResp || isQueuedResp || (inTurn && looksLikePromptResult(msg)) {
		if msg.Error != nil {
			apiErr := &runtime.APIError{Kind: classifyAPIErrorKind(msg.Error), Message: msg.Error.Message}
			r.settleTurn(runtime.TurnFailed, nil, apiErr)
			return
		}
		var pr promptResult
		_ = json.Unmarshal(msg.Result, &pr)
		usage := r.flavor.ExtractPromptUsage(r, pr)
		// On Agy, a mid-turn steer prompt may return an empty/final end_turn alongside the primary prompt.
		if isSteerResp && !inTurn {
			return
		}
		r.settleTurn(mapStopReason(pr.StopReason), usage, nil)
	}
}

func looksLikePromptResult(msg rpcMessage) bool {
	if msg.Error != nil {
		return true
	}
	var pr struct {
		StopReason string `json:"stopReason"`
	}
	return json.Unmarshal(msg.Result, &pr) == nil && pr.StopReason != ""
}

func (r *acpRunner) handleIncomingRequest(msg rpcMessage, rawLine []byte) {
	if r.flavor.HandleExtRequest(r, msg.ID, msg.Method, msg.Params) {
		return
	}

	switch msg.Method {
	case "session/request_permission":
		var p requestPermissionParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			r.emit(runtime.NewRawEvent(r.nextMeta(), "acp:session/request_permission", "invalid payload", rawLine))
			return
		}
		nativeKey := p.ToolCall.ToolCallID
		if nativeKey == "" {
			nativeKey = "perm:rpc:" + msg.idKey()
		} else {
			nativeKey = "perm:" + nativeKey
		}
		ixID := runtime.InteractionID(r.ref.SessionID(), r.holderID, nativeKey)
		opts := make([]runtime.PermissionOption, len(p.Options))
		optIDs := make([]string, len(p.Options))
		for i, o := range p.Options {
			scopeNote := ""
			destructive := false
			if o.Meta != nil {
				if w, ok := o.Meta["agy.security.warning"].(map[string]any); ok {
					if m, ok := w["message"].(string); ok {
						scopeNote = m
					}
					destructive = true
				}
			}
			opts[i] = runtime.PermissionOption{
				ID:          o.OptionID,
				Label:       o.Name,
				Kind:        mapPermissionOptionKind(o.Kind),
				ScopeNote:   scopeNote,
				Destructive: destructive,
			}
			optIDs[i] = o.OptionID
		}
		toolName := p.ToolCall.Name
		if toolName == "" {
			toolName = p.ToolCall.Title
		}
		inputStr := string(p.ToolCall.RawInput)
		if inputStr == "" {
			inputStr = string(p.ToolCall.Args)
		}
		r.registerInteraction(pendingInteraction{
			ID:        ixID,
			RPCID:     json.RawMessage(bytes.TrimSpace(msg.ID)),
			Kind:      runtime.InteractionPermission,
			ToolUseID: p.ToolCall.ToolCallID,
			NativeKey: nativeKey,
			OptionIDs: optIDs,
		})
		r.emit(runtime.InteractionOpenedEvent{
			EventMeta:       r.nextMetaForSession(p.SessionID),
			ID:              ixID,
			NativeRequestID: nativeKey,
			ToolUseID:       p.ToolCall.ToolCallID,
			Kind:            runtime.InteractionPermission,
			Title:           p.ToolCall.Title,
			Permission: &runtime.PermissionReq{
				ToolName:           toolName,
				Summary:            p.ToolCall.Title,
				Input:              boundString(inputStr, maxToolOutputBytes),
				Options:            opts,
				AllowRejectMessage: false,
			},
		})

	case "elicitation/create", "session/elicitation", "_session/elicitation":
		var p elicitationCreateParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			r.emit(runtime.NewRawEvent(r.nextMeta(), "acp:"+msg.Method, "invalid elicitation payload", rawLine))
			return
		}
		nativeKey := p.ToolCallID
		if nativeKey == "" {
			nativeKey = "form:rpc:" + msg.idKey()
		} else {
			nativeKey = "form:" + nativeKey
		}
		ixID := runtime.InteractionID(r.ref.SessionID(), r.holderID, nativeKey)
		r.registerInteraction(pendingInteraction{
			ID:        ixID,
			RPCID:     json.RawMessage(bytes.TrimSpace(msg.ID)),
			Kind:      runtime.InteractionForm,
			ToolUseID: p.ToolCallID,
			NativeKey: nativeKey,
		})
		title := p.Message
		if title == "" {
			title = "Form input required"
		}
		r.emit(runtime.InteractionOpenedEvent{
			EventMeta:       r.nextMetaForSession(p.SessionID),
			ID:              ixID,
			NativeRequestID: nativeKey,
			ToolUseID:       p.ToolCallID,
			Kind:            runtime.InteractionForm,
			Title:           title,
			Form: &runtime.FormReq{
				Title:           title,
				Message:         p.Message,
				RequestedSchema: p.RequestedSchema,
			},
		})

	default:
		// Reply -32601 to any unsupported client request (e.g. fs/*, terminal/*) and emit RawEvent.
		if raw, err := marshalResponse(msg.ID, nil, &rpcError{Code: -32601, Message: "client does not implement " + msg.Method}); err == nil {
			_ = r.tr.Write(context.Background(), raw)
		}
		r.emit(runtime.NewRawEvent(r.nextMeta(), "acp:"+msg.Method, "unhandled client request", rawLine))
	}
}

func (r *acpRunner) handleIncomingNotification(msg rpcMessage, rawLine []byte) {
	if msg.Method == "session/update" {
		r.handleSessionUpdate(msg.Params, rawLine)
		return
	}
	if r.flavor.HandleExtNotification(r, msg.Method, msg.Params) {
		return
	}
	rawType := "acp:" + msg.Method
	if r.flavor.IsKnownNoise(rawType) {
		return
	}
	payload := rawLine
	if len(payload) == 0 {
		payload = msg.Params
	}
	r.emit(runtime.NewRawEvent(r.nextMeta(), rawType, "", payload))
}

func (r *acpRunner) handleLoadReplayUpdate(params json.RawMessage) {
	var env sessionUpdateEnvelope
	if json.Unmarshal(params, &env) != nil {
		return
	}
	var hdr sessionUpdateHeader
	if json.Unmarshal(env.Update, &hdr) != nil {
		return
	}
	switch hdr.SessionUpdate {
	case "user_message_chunk":
		var u chunkUpdate
		if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
			r.emit(runtime.MessageEvent{
				EventMeta: r.nextMeta(),
				Role:      runtime.RoleUser,
				Text:      boundString(u.Content.Text, maxTextBytes),
			})
		}
	case "agent_message_chunk":
		var u chunkUpdate
		if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
			r.emit(runtime.MessageEvent{
				EventMeta: r.nextMeta(),
				Role:      runtime.RoleAssistant,
				Text:      boundString(u.Content.Text, maxTextBytes),
			})
		}
	case "available_commands_update", "usage_update", "session_info_update", "config_option_update", "current_mode_update":
		r.handleSessionUpdate(params, nil)
	}
}

func (r *acpRunner) handleSessionUpdate(params json.RawMessage, rawLine []byte) {
	var env sessionUpdateEnvelope
	if err := json.Unmarshal(params, &env); err != nil {
		r.emit(runtime.NewRawEvent(r.nextMeta(), "acp:session/update", "invalid envelope", rawLine))
		return
	}
	var hdr sessionUpdateHeader
	if err := json.Unmarshal(env.Update, &hdr); err != nil || hdr.SessionUpdate == "" {
		r.emit(runtime.NewRawEvent(r.nextMeta(), "acp:session/update", "missing sessionUpdate", env.Update))
		return
	}

	isChild := env.SessionID != "" && env.SessionID != r.ref.NativeID

	switch hdr.SessionUpdate {
	case "agent_thought_chunk":
		var u chunkUpdate
		if json.Unmarshal(env.Update, &u) != nil || u.Content.Text == "" {
			return
		}
		if !isChild {
			r.ensureTurnForAgentOutput()
			r.mu.Lock()
			r.pendingThought += u.Content.Text
			r.mu.Unlock()
		} else {
			r.mu.Lock()
			r.childPendingThought[env.SessionID] += u.Content.Text
			r.mu.Unlock()
		}
		r.emit(runtime.ThinkingDeltaEvent{
			EventMeta: r.nextMetaForSession(env.SessionID),
			Delta:     u.Content.Text,
		})

	case "agent_message_chunk":
		var u chunkUpdate
		if json.Unmarshal(env.Update, &u) != nil || u.Content.Text == "" {
			return
		}
		if !isChild {
			r.ensureTurnForAgentOutput()
			r.flushThinking("")
			r.mu.Lock()
			r.pendingText += u.Content.Text
			r.mu.Unlock()
		} else {
			r.flushThinking(env.SessionID)
			r.mu.Lock()
			r.childPendingText[env.SessionID] += u.Content.Text
			r.mu.Unlock()
		}
		r.emit(runtime.TextDeltaEvent{
			EventMeta: r.nextMetaForSession(env.SessionID),
			Delta:     u.Content.Text,
		})

	case "user_message_chunk":
		var u chunkUpdate
		if json.Unmarshal(env.Update, &u) == nil && u.Content.Text != "" {
			r.emit(runtime.MessageEvent{
				EventMeta: r.nextMetaForSession(env.SessionID),
				Role:      runtime.RoleUser,
				Text:      boundString(u.Content.Text, maxTextBytes),
			})
		}

	case "tool_call":
		var u toolCallPayload
		if json.Unmarshal(env.Update, &u) != nil {
			return
		}
		if !isChild {
			r.ensureTurnForAgentOutput()
			r.flushThinking("")
			r.flushText("")
		} else {
			r.flushThinking(env.SessionID)
			r.flushText(env.SessionID)
		}
		r.handleToolCallStart(env.SessionID, u)

	case "tool_call_update":
		var u toolCallPayload
		if json.Unmarshal(env.Update, &u) != nil {
			return
		}
		r.handleToolCallUpdate(env.SessionID, u)

	case "available_commands_update":
		var u availableCommandsUpdate
		if json.Unmarshal(env.Update, &u) == nil {
			cmds := make([]runtime.Command, 0, len(u.AvailableCommands))
			for _, c := range u.AvailableCommands {
				kind := "builtin"
				if c.Meta != nil {
					if scope, ok := c.Meta["scope"].(string); ok && scope != "" {
						kind = "skill"
					}
				}
				cmds = append(cmds, runtime.Command{
					Name:        strings.TrimPrefix(c.Name, "/"),
					Description: c.Description,
					Kind:        kind,
				})
			}
			r.mu.Lock()
			r.commands = cmds
			r.mu.Unlock()
			r.emit(runtime.CommandsUpdatedEvent{
				EventMeta: r.nextMeta(),
				Commands:  cmds,
			})
		}

	case "usage_update":
		var u usageUpdate
		if json.Unmarshal(env.Update, &u) == nil {
			r.mu.Lock()
			r.contextTokens = u.Used
			if u.Size > 0 {
				r.contextWindow = u.Size
			}
			agentInit := r.inTurn && r.agentInitiatedTurn
			hasPendingText := r.pendingText != ""
			r.mu.Unlock()
			r.emit(runtime.SessionMetaEvent{
				EventMeta:     r.nextMeta(),
				ContextTokens: u.Used,
				ContextWindow: u.Size,
			})
			// For Agy detached/scheduled continuations that stream outside a prompt RPC,
			// usage_update after assistant text marks completion.
			if agentInit && hasPendingText && r.flavor.Kind() == runtime.KindAgy {
				r.settleTurn(runtime.TurnCompleted, &runtime.TurnUsage{
					ContextTokens: u.Used,
					ContextWindow: u.Size,
				}, nil)
			}
		}

	case "session_info_update":
		var u sessionInfoUpdate
		if json.Unmarshal(env.Update, &u) == nil && u.Title != "" {
			r.emit(runtime.SessionMetaEvent{
				EventMeta: r.nextMeta(),
				Title:     u.Title,
			})
		}

	case "current_mode_update":
		var u currentModeUpdate
		if json.Unmarshal(env.Update, &u) == nil && u.CurrentModeID != "" {
			r.mu.Lock()
			r.currentMode = u.CurrentModeID
			r.mu.Unlock()
			r.emit(runtime.SessionMetaEvent{
				EventMeta:      r.nextMeta(),
				PermissionMode: u.CurrentModeID,
			})
		}

	case "config_option_update":
		var u configOptionUpdate
		if json.Unmarshal(env.Update, &u) == nil && len(u.ConfigOptions) > 0 {
			r.applyConfigOptions(u.ConfigOptions)
			r.emitCurrentMeta(false)
		}

	case "plan":
		var u planUpdate
		if json.Unmarshal(env.Update, &u) == nil {
			items := make([]runtime.TodoItem, len(u.Entries))
			for i, e := range u.Entries {
				items[i] = runtime.TodoItem{
					ID:     fmt.Sprintf("plan-%d", i+1),
					Text:   e.Content,
					Status: mapTodoStatus(e.Status),
				}
			}
			r.emit(runtime.TodoUpdatedEvent{
				EventMeta: r.nextMetaForSession(env.SessionID),
				Items:     items,
			})
		}

	default:
		rawType := "acp:session/update/" + hdr.SessionUpdate
		if r.flavor.IsKnownNoise(rawType) {
			return
		}
		r.emit(runtime.NewRawEvent(r.nextMetaForSession(env.SessionID), rawType, "", env.Update))
	}
}

func (r *acpRunner) applyConfigOptions(opts []configOption) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.configOptions = append([]configOption(nil), opts...)
	for _, opt := range opts {
		switch opt.Category {
		case "model":
			r.currentModel = opt.CurrentValue
		case "thought_level":
			r.currentEffort = opt.CurrentValue
		case "mode":
			r.currentMode = opt.CurrentValue
		}
	}
}

func (r *acpRunner) ensureTurnForAgentOutput() {
	r.mu.Lock()
	inTurn := r.inTurn
	r.mu.Unlock()
	if !inTurn {
		r.openAgentInitiatedTurn(runtime.TriggerContinuation, "", "", "")
	}
}

func (r *acpRunner) handleToolCallStart(sessionID string, u toolCallPayload) {
	if u.ToolCallID == "" {
		return
	}
	name := u.Name
	if name == "" {
		if u.Meta != nil {
			if xm, ok := u.Meta["x.ai/tool"].(map[string]any); ok {
				if n, ok := xm["name"].(string); ok && n != "" {
					name = n
				}
			}
		}
	}
	if name == "" {
		name = u.Title
	}
	kind := mapToolKind(u.Kind, name)
	if u.Meta != nil {
		if xm, ok := u.Meta["x.ai/tool"].(map[string]any); ok {
			if k, ok := xm["kind"].(string); ok && k != "" {
				kind = mapToolKind(k, name)
			}
		}
	}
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
		SessionID: sessionID,
	}
	r.mu.Lock()
	r.openTools[u.ToolCallID] = st
	if kind == runtime.ToolAgent {
		r.lastSubagentToolID = u.ToolCallID
	}
	r.mu.Unlock()

	r.emit(runtime.ToolStartedEvent{
		EventMeta:    r.nextMetaForSession(sessionID),
		ToolUseID:    u.ToolCallID,
		ToolName:     name,
		ToolKind:     kind,
		Summary:      u.Title,
		InputJSON:    boundString(inputJSON, maxToolOutputBytes),
		FilePath:     fp,
		LinesAdded:   added,
		LinesRemoved: removed,
		Diff:         st.Diff,
	})

	// Allow flavor hook (e.g. Agy update_steps / schedule detection).
	r.flavor.HandleToolUpdate(r, sessionID, u)
}

func (r *acpRunner) handleToolCallUpdate(sessionID string, u toolCallPayload) {
	if u.ToolCallID == "" {
		return
	}
	if r.flavor.HandleToolUpdate(r, sessionID, u) {
		return
	}

	fp, added, removed, diff := extractDiff(u.Content)
	if fp == "" && len(u.Locations) > 0 {
		fp = u.Locations[0].Path
	}

	r.mu.Lock()
	prev, exists := r.openTools[u.ToolCallID]
	if !exists {
		prev = openToolState{
			ToolUseID: u.ToolCallID,
			ToolName:  u.Name,
			ToolKind:  mapToolKind(u.Kind, u.Name),
			Summary:   u.Title,
			SessionID: sessionID,
		}
	}
	if u.Kind != "" {
		prev.ToolKind = mapToolKind(u.Kind, prev.ToolName)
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
	r.openTools[u.ToolCallID] = prev
	r.mu.Unlock()

	if !exists {
		r.emit(runtime.ToolStartedEvent{
			EventMeta:    r.nextMetaForSession(sessionID),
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

	switch u.Status {
	case "completed", "failed":
		r.mu.Lock()
		delete(r.openTools, u.ToolCallID)
		delete(r.toolOutSeen, u.ToolCallID)
		r.mu.Unlock()

		// If this tool was a subagent tool, flush any trailing child messages first.
		if prev.ToolKind == runtime.ToolAgent {
			r.flushSubagentMessages(u.ToolCallID)
		}

		out, exitCode := extractToolOutput(u)
		isErr := u.Status == "failed" || (exitCode != nil && *exitCode != 0)
		r.emit(runtime.ToolCompletedEvent{
			EventMeta:    r.nextMetaForSession(sessionID),
			ToolUseID:    u.ToolCallID,
			Output:       boundString(out, maxToolOutputBytes),
			IsError:      isErr,
			ExitCode:     exitCode,
			FilePath:     prev.FilePath,
			LinesAdded:   prev.Added,
			LinesRemoved: prev.Removed,
			Diff:         prev.Diff,
		})

	default:
		if u.Title != "" || fp != "" || diff != "" || u.Kind != "" {
			r.emit(runtime.ToolUpdatedEvent{
				EventMeta:    r.nextMetaForSession(sessionID),
				ToolUseID:    u.ToolCallID,
				ToolKind:     prev.ToolKind,
				Summary:      prev.Summary,
				FilePath:     prev.FilePath,
				LinesAdded:   prev.Added,
				LinesRemoved: prev.Removed,
				Diff:         prev.Diff,
			})
		}
	}
}

func (r *acpRunner) flushSubagentMessages(parentToolID string) {
	r.mu.Lock()
	var childIDs []string
	for cid, ptid := range r.childToParentTool {
		if ptid == parentToolID {
			childIDs = append(childIDs, cid)
		}
	}
	r.mu.Unlock()
	for _, cid := range childIDs {
		r.flushThinking(cid)
		r.flushText(cid)
	}
}

func extractToolOutput(u toolCallPayload) (string, *int) {
	var exitCode *int
	var out string
	if len(u.RawOutput) > 0 {
		var obj map[string]any
		if json.Unmarshal(u.RawOutput, &obj) == nil {
			if ec, ok := obj["exit_code"].(float64); ok {
				v := int(ec)
				exitCode = &v
			}
			if s, ok := obj["output"].(string); ok && s != "" {
				out = s
			} else if arr, ok := obj["output"].([]any); ok && len(arr) > 0 {
				bs := make([]byte, 0, len(arr))
				for _, elem := range arr {
					if n, ok := elem.(float64); ok {
						bs = append(bs, byte(n))
					}
				}
				out = string(bs)
			} else if s, ok := obj["output_for_prompt"].(string); ok && s != "" {
				out = s
			} else if s, ok := obj["output"].(string); ok {
				out = s
			}
		} else {
			var s string
			if json.Unmarshal(u.RawOutput, &s) == nil {
				out = s
			}
		}
	}
	if out == "" {
		out = extractContentText(u.Content)
	}
	return out, exitCode
}

func (r *acpRunner) flushThinking(childSessionID string) {
	r.mu.Lock()
	var txt string
	if childSessionID == "" {
		txt = r.pendingThought
		r.pendingThought = ""
	} else {
		txt = r.childPendingThought[childSessionID]
		delete(r.childPendingThought, childSessionID)
	}
	r.mu.Unlock()
	if txt != "" {
		r.emit(runtime.ThinkingEvent{
			EventMeta: r.nextMetaForSession(childSessionID),
			Text:      boundString(txt, maxTextBytes),
		})
	}
}

func (r *acpRunner) flushText(childSessionID string) {
	r.mu.Lock()
	var txt string
	if childSessionID == "" {
		txt = r.pendingText
		r.pendingText = ""
	} else {
		txt = r.childPendingText[childSessionID]
		delete(r.childPendingText, childSessionID)
	}
	r.mu.Unlock()
	if txt != "" {
		r.emit(runtime.MessageEvent{
			EventMeta: r.nextMetaForSession(childSessionID),
			Role:      runtime.RoleAssistant,
			Text:      boundString(txt, maxTextBytes),
		})
	}
}

func (r *acpRunner) settleTurn(status runtime.TurnStatus, usage *runtime.TurnUsage, apiErr *runtime.APIError) {
	r.stopWatchdog()
	r.flushThinking("")
	r.flushText("")

	r.mu.Lock()
	if !r.inTurn {
		r.mu.Unlock()
		return
	}
	r.inTurn = false
	r.agentInitiatedTurn = false
	r.activePromptRPCID = 0

	// Settle any unclosed tools and non-retained interactions before TurnEndedEvent (Rule 4).
	tools := make([]openToolState, 0, len(r.openTools))
	for _, t := range r.openTools {
		tools = append(tools, t)
	}
	clear(r.openTools)

	var expiredIxs []string
	var retainedIxs []string
	for id, ix := range r.openIxs {
		if ix.SurvivesTurnEnd {
			retainedIxs = append(retainedIxs, id)
		} else {
			expiredIxs = append(expiredIxs, id)
			delete(r.openIxs, id)
			r.resolvedIxs[id] = true
		}
	}
	r.mu.Unlock()

	for _, t := range tools {
		r.emit(runtime.ToolCompletedEvent{
			EventMeta: r.nextMetaForSession(t.SessionID),
			ToolUseID: t.ToolUseID,
			IsError:   true,
			Output:    "tool interrupted before completion",
		})
	}
	for _, id := range expiredIxs {
		r.emit(runtime.InteractionClosedEvent{
			EventMeta: r.nextMeta(),
			ID:        id,
			Reason:    runtime.IxExpired,
		})
	}
	r.emit(runtime.TurnEndedEvent{
		EventMeta:              r.nextMeta(),
		Status:                 status,
		Error:                  apiErr,
		Usage:                  usage,
		RetainedInteractionIDs: retainedIxs,
	})
	r.mu.Lock()
	r.activeTurnID = ""
	r.mu.Unlock()
}

func (r *acpRunner) handleExit(ep runtime.ExitPayload) {
	r.stopWatchdog()
	r.flushThinking("")
	r.flushText("")

	r.mu.Lock()
	r.closed = true
	wasInTurn := r.inTurn
	r.inTurn = false
	r.agentInitiatedTurn = false
	closing := r.closing
	forceClosing := r.forceClosing

	tools := make([]openToolState, 0, len(r.openTools))
	for _, t := range r.openTools {
		tools = append(tools, t)
	}
	clear(r.openTools)

	ixs := make([]string, 0, len(r.openIxs))
	for id := range r.openIxs {
		ixs = append(ixs, id)
		r.resolvedIxs[id] = true
	}
	clear(r.openIxs)

	var lostTasks []runtime.BackgroundTask
	for _, bt := range r.bgTasks {
		if bt.State == "running" {
			lostTasks = append(lostTasks, bt)
		}
	}
	r.mu.Unlock()

	for _, t := range tools {
		r.emit(runtime.ToolCompletedEvent{
			EventMeta: r.nextMetaForSession(t.SessionID),
			ToolUseID: t.ToolUseID,
			IsError:   true,
			Output:    "session exited",
		})
	}
	for _, id := range ixs {
		r.emit(runtime.InteractionClosedEvent{
			EventMeta: r.nextMeta(),
			ID:        id,
			Reason:    runtime.IxSessionGone,
		})
	}
	if wasInTurn {
		r.emit(runtime.TurnEndedEvent{
			EventMeta: r.nextMeta(),
			Status:    runtime.TurnFailed,
		})
	}

	reason := runtime.CloseCrashed
	switch {
	case forceClosing:
		reason = runtime.CloseKilled
	case closing && ep.ExitCode == 0 && ep.Error == "":
		reason = runtime.CloseNormal
	}
	r.emit(runtime.SessionClosedEvent{
		EventMeta: r.nextMeta(),
		Reason:    reason,
		ExitCode:  ep.ExitCode,
		Err:       ep.Error,
		LostTasks: lostTasks,
	})
}

func (r *acpRunner) failAllWaiters() {
	r.mu.Lock()
	waiters := r.rpcWaiters
	r.rpcWaiters = map[string]chan rpcMessage{}
	r.mu.Unlock()
	for _, ch := range waiters {
		ch <- rpcMessage{Error: &rpcError{Code: -32099, Message: "session closed"}}
	}
}

// --- Watchdog (silent-turn uncertain marker, NEVER emits TurnEndedEvent) ---

func (r *acpRunner) resetWatchdog() {
	r.mu.Lock()
	d := r.caps.WatchdogTimeout
	if d <= 0 || r.closed {
		r.mu.Unlock()
		return
	}
	if r.watchdogCancel != nil {
		close(r.watchdogCancel)
	}
	cancelCh := make(chan struct{})
	r.watchdogCancel = cancelCh
	r.mu.Unlock()

	r.wg.Add(1)
	go func(timeout time.Duration, cancel <-chan struct{}) {
		defer r.wg.Done()
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-timer.C:
			r.mu.Lock()
			stillInTurn := r.inTurn && !r.closed
			r.mu.Unlock()
			if stillInTurn {
				uncertain := true
				r.emit(runtime.SessionMetaEvent{
					EventMeta:       r.nextMeta(),
					StatusUncertain: &uncertain,
				})
				r.emit(runtime.NoticeEvent{
					EventMeta:  r.nextMeta(),
					NoticeKind: "stalled_uncertain",
					Text:       fmt.Sprintf("no agent output for %s; turn status uncertain", timeout),
				})
			}
		case <-cancel:
		case <-r.stopCh:
		}
	}(d, cancelCh)
}

func (r *acpRunner) stopWatchdog() {
	r.mu.Lock()
	if r.watchdogCancel != nil {
		close(r.watchdogCancel)
		r.watchdogCancel = nil
	}
	r.mu.Unlock()
}

func mapStopReason(stopReason string) runtime.TurnStatus {
	switch strings.ToLower(stopReason) {
	case "cancelled", "canceled":
		return runtime.TurnCancelled
	case "interrupted":
		return runtime.TurnInterrupted
	case "error", "failed", "rate_limit":
		return runtime.TurnFailed
	default:
		return runtime.TurnCompleted
	}
}

func classifyAPIErrorKind(e *rpcError) string {
	lower := strings.ToLower(e.Message)
	switch {
	case e.Code == -32000 || strings.Contains(lower, "auth"):
		return "auth"
	case e.Code == -32003 || strings.Contains(lower, "rate") || strings.Contains(lower, "quota") || strings.Contains(lower, "429"):
		return "rate_limit"
	default:
		return "other"
	}
}

// Helper map initializers for Attach restoration.
func orEmptyInt64Map(m map[int64]bool) map[int64]bool {
	if m == nil {
		return map[int64]bool{}
	}
	return maps.Clone(m)
}

func orEmptyToolsMap(m map[string]openToolState) map[string]openToolState {
	if m == nil {
		return map[string]openToolState{}
	}
	return maps.Clone(m)
}

func orEmptyIxsMap(m map[string]pendingInteraction) map[string]pendingInteraction {
	if m == nil {
		return map[string]pendingInteraction{}
	}
	return maps.Clone(m)
}

func orEmptyStrBoolMap(m map[string]bool) map[string]bool {
	if m == nil {
		return map[string]bool{}
	}
	return maps.Clone(m)
}

func orEmptyStrStrMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return maps.Clone(m)
}

func orEmptyBgMap(m map[string]runtime.BackgroundTask) map[string]runtime.BackgroundTask {
	if m == nil {
		return map[string]runtime.BackgroundTask{}
	}
	return maps.Clone(m)
}
