package acp

import (
	"context"
	"encoding/json"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Option configures an ACP Adapter instance.
type Option func(*adapterOptions)

type adapterOptions struct {
	watchdogOverride         *time.Duration
	execTimeoutOverride      *time.Duration
	interruptConfirmOverride *time.Duration
}

// WithWatchdogTimeout overrides the flavor's default silent-turn watchdog duration.
// Primarily used by tests to exercise the watchdog without waiting tens of minutes.
func WithWatchdogTimeout(d time.Duration) Option {
	return func(o *adapterOptions) {
		o.watchdogOverride = &d
	}
}

// WithExecTimeout overrides the default per-query timeout applied to Host.Exec
// calls (ListSessions / ReadHistory) when callers supply a context without a shorter deadline.
func WithExecTimeout(d time.Duration) Option {
	return func(o *adapterOptions) {
		o.execTimeoutOverride = &d
	}
}

// WithInterruptConfirmTimeout overrides runtime.DefaultInterruptConfirmTimeout
// for waiting on authoritative turn-end confirmation after sending session/cancel.
func WithInterruptConfirmTimeout(d time.Duration) Option {
	return func(o *adapterOptions) {
		o.interruptConfirmOverride = &d
	}
}

// Flavor encapsulates all agent-specific differences on top of the shared ACP core.
type Flavor interface {
	Kind() runtime.Kind
	MinVersion() string
	StaticCaps() runtime.Caps
	DefaultCommand() []string

	// Process launch & handshake configuration.
	BuildSpawnSpec(req runtime.OpenReq) runtime.LaunchSpec
	ClientCapabilities() map[string]any
	InitMeta() map[string]any
	SessionMeta(req runtime.OpenReq, initRes initResult) (meta map[string]any, usedAppend bool)
	CancelMeta() map[string]any
	RefineCaps(base runtime.Caps, initRes initResult, sessRes sessionSetupResult, usedAppend bool) runtime.Caps

	// Passive discovery (MUST NEVER call Host.Spawn; Host.RunOnce is allowed).
	PassiveModels(ctx context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Model, error)
	PassiveCommands(ctx context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Command, error)
	ListSessions(ctx context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error)
	ReadHistory(ctx context.Context, host runtime.Host, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error)
	FilterSessions(sessions []runtime.NativeSession, filter runtime.SessionFilter) []runtime.NativeSession

	// Turn & busy delivery hooks.
	ValidateTurnInput(in runtime.TurnInput, host runtime.Host, sessionID string) error
	SendSteer(r *acpRunner, ctx context.Context, in runtime.TurnInput, blocks []any) (*runtime.SendResult, error)
	SendAfterTurn(r *acpRunner, ctx context.Context, in runtime.TurnInput, blocks []any) (*runtime.SendResult, error)

	// Reconfigure hook: returns (handled, result, err).
	Reconfigure(r *acpRunner, ctx context.Context, opts runtime.SessionOptions) (bool, *runtime.ReconfigureResult, error)

	// Wire extensions & vendor-specific event normalization.
	HandleExtRequest(r *acpRunner, id json.RawMessage, method string, params json.RawMessage) bool
	HandleExtNotification(r *acpRunner, method string, params json.RawMessage) bool
	HandleToolUpdate(r *acpRunner, sessionID string, u toolCallPayload) bool
	// ScheduleFromTool recognizes a tool call that creates an agent-side schedule
	// (which lives in the agent process; see schedule.go).
	ScheduleFromTool(u toolCallPayload) (scheduleSpec, bool)
	// ObserveSchedulerTool handles scheduler tool calls whose lifetime is not the
	// schedule's (Grok scheduler_create / scheduler_delete); true if it was one.
	ObserveSchedulerTool(r *acpRunner, u toolCallPayload) bool
	ExtractPromptUsage(r *acpRunner, res promptResult) *runtime.TurnUsage
	RespondInteraction(r *acpRunner, ctx context.Context, ix pendingInteraction, res runtime.Resolution) (handled bool, wireBytes []byte, err error)
	CancelInteraction(ix pendingInteraction) (wireBytes []byte, ok bool)
	IsKnownNoise(rawType string) bool
	// ReplayDropsAttachmentOnly reports that session/load replays no user message for
	// a prompt carrying only attachments (numbering then relies on the local record).
	ReplayDropsAttachmentOnly() bool
	// OutputCarriesPromptID reports that agent output names the prompt it belongs to
	// (Grok _meta.promptId), so output for other prompts can be told apart.
	OutputCarriesPromptID() bool
	// ReplayMarksFrames reports that the agent flags every session/load replay
	// frame with _meta.isReplay (Grok), so that flag alone identifies replay.
	ReplayMarksFrames() bool
}

// baseFlavor provides shared default implementations for flavors that need no special cases.
type baseFlavor struct{}

func (baseFlavor) ClientCapabilities() map[string]any {
	// Never advertise fs or terminal so agents use their own native tools (A-ACP-2).
	return map[string]any{
		"elicitation": map[string]any{
			"form": map[string]any{},
		},
	}
}

func (baseFlavor) InitMeta() map[string]any { return nil }

func (baseFlavor) SessionMeta(_ runtime.OpenReq, _ initResult) (map[string]any, bool) {
	return nil, false
}

func (baseFlavor) CancelMeta() map[string]any { return nil }

func (baseFlavor) PassiveModels(_ context.Context, _ runtime.Host, _ runtime.ProbeScope) ([]runtime.Model, error) {
	return nil, nil
}

func (baseFlavor) PassiveCommands(_ context.Context, _ runtime.Host, _ runtime.ProbeScope) ([]runtime.Command, error) {
	return nil, nil
}

func (baseFlavor) ListSessions(_ context.Context, _ runtime.Host, _ runtime.SessionFilter) ([]runtime.NativeSession, error) {
	return nil, runtime.ErrUnsupported
}

func (baseFlavor) ReadHistory(_ context.Context, _ runtime.Host, _ runtime.SessionRef, _, _ string) (*runtime.HistoryBatch, error) {
	return nil, runtime.ErrUnsupported
}

func (baseFlavor) FilterSessions(sessions []runtime.NativeSession, filter runtime.SessionFilter) []runtime.NativeSession {
	if filter.Limit > 0 && len(sessions) > filter.Limit {
		return sessions[:filter.Limit]
	}
	return sessions
}

func (baseFlavor) ValidateTurnInput(_ runtime.TurnInput, _ runtime.Host, _ string) error {
	return nil
}

func (baseFlavor) SendSteer(_ *acpRunner, _ context.Context, _ runtime.TurnInput, _ []any) (*runtime.SendResult, error) {
	return nil, runtime.ErrUnsupported
}

func (baseFlavor) SendAfterTurn(_ *acpRunner, _ context.Context, _ runtime.TurnInput, _ []any) (*runtime.SendResult, error) {
	return nil, runtime.ErrUnsupported
}

func (baseFlavor) Reconfigure(_ *acpRunner, _ context.Context, _ runtime.SessionOptions) (bool, *runtime.ReconfigureResult, error) {
	return false, nil, nil
}

func (baseFlavor) HandleExtRequest(_ *acpRunner, _ json.RawMessage, _ string, _ json.RawMessage) bool {
	return false
}

func (baseFlavor) HandleExtNotification(_ *acpRunner, _ string, _ json.RawMessage) bool {
	return false
}

func (baseFlavor) HandleToolUpdate(_ *acpRunner, _ string, _ toolCallPayload) bool {
	return false
}

func (baseFlavor) ScheduleFromTool(_ toolCallPayload) (scheduleSpec, bool) {
	return scheduleSpec{}, false
}

func (baseFlavor) ExtractPromptUsage(r *acpRunner, res promptResult) *runtime.TurnUsage {
	if res.Usage == nil {
		return nil
	}
	u := res.Usage
	reasoning := u.ThoughtTokens
	if u.ReasoningTokens > reasoning {
		reasoning = u.ReasoningTokens
	}
	cacheWrite := u.CachedWriteTokens
	if u.CacheCreation > cacheWrite {
		cacheWrite = u.CacheCreation
	}
	r.mu.Lock()
	ctxWin := r.contextWindow
	ctxTok := r.contextTokens
	r.mu.Unlock()
	if ctxTok == 0 {
		ctxTok = u.TotalTokens
	}
	return &runtime.TurnUsage{
		InputTokens:       u.InputTokens,
		CachedInputTokens: u.CachedReadTokens,
		CacheWriteTokens:  cacheWrite,
		OutputTokens:      u.OutputTokens,
		ReasoningTokens:   reasoning,
		ContextTokens:     ctxTok,
		ContextWindow:     ctxWin,
	}
}

func (baseFlavor) RespondInteraction(_ *acpRunner, _ context.Context, _ pendingInteraction, _ runtime.Resolution) (bool, []byte, error) {
	return false, nil, nil
}

func (baseFlavor) CancelInteraction(ix pendingInteraction) ([]byte, bool) {
	switch ix.Kind {
	case runtime.InteractionPermission:
		b, err := marshalResponse(ix.RPCID, map[string]any{
			"outcome": map[string]any{"outcome": "cancelled"},
		}, nil)
		return b, err == nil
	case runtime.InteractionForm:
		b, err := marshalResponse(ix.RPCID, map[string]any{"action": "cancel"}, nil)
		return b, err == nil
	default:
		return nil, false
	}
}

func (baseFlavor) IsKnownNoise(_ string) bool { return false }

func (baseFlavor) ReplayDropsAttachmentOnly() bool { return false }

func (baseFlavor) OutputCarriesPromptID() bool { return false }

func (baseFlavor) ObserveSchedulerTool(_ *acpRunner, _ toolCallPayload) bool { return false }

func (baseFlavor) ReplayMarksFrames() bool { return false }
