package acp

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

const agyDefaultWatchdog = 30 * time.Minute

type agyFlavor struct {
	baseFlavor
}

// NewAgyAdapter creates an ACP Adapter configured for Antigravity CLI (agy >= 1.5.16).
func NewAgyAdapter(opts ...Option) *Adapter {
	return newAdapter(&agyFlavor{}, opts...)
}

func (f *agyFlavor) Kind() runtime.Kind { return runtime.KindAgy }
func (f *agyFlavor) MinVersion() string { return "1.5.16" }

func (f *agyFlavor) DefaultCommand() []string {
	// One holder per session: do NOT pass --process-per-session (A-ACP-1).
	return []string{"agy", "acp"}
}

func (f *agyFlavor) StaticCaps() runtime.Caps {
	return runtime.Caps{
		Resume:               true,
		Import:               true, // Host.Exec session/list + client-side cwd filter (A-ACP-8)
		ReadNativeHistory:    true, // Host.Exec session/load
		Fork:                 false,
		ForkFromTurn:         false,
		IdleRelease:          true,
		AppendSystemPrompt:   true, // dynamically confirmed on initialize
		Interrupt:            true,
		Steer:                true,
		SteerWithAttachments: true,
		QueueAfterTurn:       false,
		WithdrawQueued:       false,
		ClearQueue:           false,
		QueueSendNow:         false,
		BusyDefault:          runtime.WhenSteer,
		Images:               true,
		Files:                true,
		SlashCommands:        true,
		LiveModelSwitch:      true,
		LiveEffortSwitch:     true,
		LivePermissionSwitch: true,
		PermissionModes:      []string{"default", "accept-edits", "auto", "plan"},
		Compact:              true,
		RewindConversation:   false,
		RewindFiles:          false,
		TokenUsage:           true,
		ContextWindow:        true,
		StreamText:           true,
		StreamThinking:       true,
		StreamToolOutput:     false, // agy sends output once on completion
		PromptSuggestion:     false,
		Approval:             true,
		Questions:            false, // uses standard JSON Schema Forms via elicitation/create
		Forms:                true,
		PlanReview:           false,
		PlanFollowUp:         false,
		CustomDialog:         false,
		Subagents:            true,
		SubagentEvents:       false, // agy invoke_subagent is opaque on wire (A-ACP-7)
		BackgroundTasks:      false, // agy exposes no structured background task list on wire
		StopSingleTask:       false,
		StopAllTasks:         false,
		Workflows:            false,
		ScheduledWake:        false, // agy ACP has no out-of-band wake turn-end signal
		SideQuestion:         false,
		WatchdogTimeout:      agyDefaultWatchdog,
	}
}

func (f *agyFlavor) BuildSpawnSpec(req runtime.OpenReq) runtime.LaunchSpec {
	argv := append([]string(nil), req.Launcher.Command...)
	if len(argv) == 0 {
		argv = f.DefaultCommand()
	} else if len(argv) == 1 {
		argv = append(argv, "acp")
	}
	// Strip --process-per-session if present in launcher config (A-ACP-1).
	filtered := make([]string, 0, len(argv)+len(req.ExtraReadDirs)*2+1)
	for _, a := range argv {
		if a == "--process-per-session" {
			continue
		}
		filtered = append(filtered, a)
	}
	if req.AllowBypassPermissions && req.Options.PermissionMode == "bypass" {
		filtered = append(filtered, "--dangerously-skip-permissions")
	}
	for _, dir := range req.ExtraReadDirs {
		if dir != "" {
			filtered = append(filtered, "--add-dir", dir)
		}
	}
	var env map[string]string
	if len(req.Launcher.Env) > 0 {
		env = maps.Clone(req.Launcher.Env)
	}
	return runtime.LaunchSpec{
		Argv: filtered,
		Cwd:  req.Cwd,
		Env:  env,
	}
}

func (f *agyFlavor) SessionMeta(req runtime.OpenReq, initRes initResult) (map[string]any, bool) {
	if req.AppendSystemPrompt == "" {
		return nil, false
	}
	if !initRes.AgentCapabilities.supportsAgyAppendSystemPrompt() {
		return nil, false
	}
	return map[string]any{
		"antigravity": map[string]any{
			"systemPrompt": map[string]any{
				"append": req.AppendSystemPrompt,
			},
		},
	}, true
}

func (f *agyFlavor) RefineCaps(base runtime.Caps, initRes initResult, sessRes sessionSetupResult, usedAppend bool) runtime.Caps {
	caps := base
	caps.AppendSystemPrompt = initRes.AgentCapabilities.supportsAgyAppendSystemPrompt()
	if initRes.AgentCapabilities.PromptCapabilities != nil {
		caps.Images = initRes.AgentCapabilities.PromptCapabilities.Image
		caps.Files = initRes.AgentCapabilities.PromptCapabilities.EmbeddedContext
	}
	sc := initRes.AgentCapabilities.sessionCaps()
	if sc != nil {
		caps.Import = sc.List != nil
		caps.Resume = sc.Resume != nil || initRes.AgentCapabilities.canLoad()
		caps.ReadNativeHistory = initRes.AgentCapabilities.canLoad()
	} else {
		caps.Import = false
		caps.ReadNativeHistory = initRes.AgentCapabilities.canLoad()
	}
	caps.Fork = false
	caps.BackgroundTasks = false
	caps.ScheduledWake = false
	if sessRes.Modes != nil && len(sessRes.Modes.AvailableModes) > 0 {
		modes := make([]string, 0, len(sessRes.Modes.AvailableModes))
		for _, m := range sessRes.Modes.AvailableModes {
			modes = append(modes, m.ID)
		}
		caps.PermissionModes = modes
		caps.LivePermissionSwitch = true
	}
	_ = usedAppend
	return caps
}

func (f *agyFlavor) PassiveModels(ctx context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Model, error) {
	bin := "agy"
	if len(scope.Launcher.Command) > 0 && scope.Launcher.Command[0] != "" {
		bin = scope.Launcher.Command[0]
	}
	stdout, _, code, err := host.RunOnce(ctx, runtime.LaunchSpec{
		Argv: []string{bin, "models"},
		Cwd:  scope.Cwd,
		Env:  maps.Clone(scope.Launcher.Env),
	})
	if err != nil || code != 0 {
		return nil, err
	}
	var models []runtime.Model
	for _, line := range strings.Split(string(stdout), "\n") {
		line = strings.TrimSpace(line)
		// Strip spinner prefixes if present.
		if idx := strings.LastIndexByte(line, '\r'); idx >= 0 {
			line = strings.TrimSpace(line[idx+1:])
		}
		if line == "" || strings.HasPrefix(line, "Fetching") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		id := fields[0]
		label := strings.TrimSpace(strings.TrimPrefix(line, id))
		models = append(models, runtime.Model{
			ID:            id,
			Label:         label,
			SupportsImage: true,
		})
	}
	return models, nil
}

func (f *agyFlavor) ListSessions(ctx context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	return execSessionList(ctx, host, f, filter)
}

func (f *agyFlavor) ReadHistory(ctx context.Context, host runtime.Host, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	return execReadHistory(ctx, host, f, ref, historyID, afterCursor)
}

// FilterSessions filters sessions by Cwd client-side because agy 1.5.16 ignores
// the cwd parameter in session/list (A-ACP-8).
func (f *agyFlavor) FilterSessions(sessions []runtime.NativeSession, filter runtime.SessionFilter) []runtime.NativeSession {
	wantCwd := ""
	if filter.Cwd != "" {
		wantCwd = filepath.Clean(filter.Cwd)
	}
	var out []runtime.NativeSession
	for _, s := range sessions {
		if wantCwd != "" && filepath.Clean(s.Cwd) != wantCwd {
			continue
		}
		out = append(out, s)
		if filter.Limit > 0 && len(out) >= filter.Limit {
			break
		}
	}
	return out
}

func (f *agyFlavor) SendSteer(r *acpRunner, ctx context.Context, in runtime.TurnInput, blocks []any) (*runtime.SendResult, error) {
	// Agy 1.5.16 steers by sending another session/prompt mid-turn WITHOUT cancelling
	// (sending session/cancel would kill running commands/subagents, A-ACP-6).
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, runtime.ErrSessionClosed
	}
	if !r.inTurn {
		r.mu.Unlock()
		return &runtime.SendResult{
			MessageID:   in.ClientMsgID,
			Disposition: runtime.DispositionNotThisTurn,
		}, nil
	}
	r.rpcIDSeq++
	rpcID := r.rpcIDSeq
	adopted := false
	if r.activePromptRPCID == 0 {
		// Adopt RPC-less turns (e.g. idle output / schedule wake) so the steer prompt's
		// RPC reply settles the turn cleanly instead of leaving the session stuck busy.
		r.activePromptRPCID = rpcID
		r.turnExpectsRPC = true
		adopted = true
	} else {
		r.steerPromptRPCIDs = append(r.steerPromptRPCIDs, rpcID)
	}
	r.mu.Unlock()

	rollback := func() {
		r.mu.Lock()
		if adopted {
			if r.activePromptRPCID == rpcID {
				r.activePromptRPCID = 0
				r.turnExpectsRPC = false
			}
		} else {
			r.steerPromptRPCIDs = slices.DeleteFunc(r.steerPromptRPCIDs, func(id int64) bool { return id == rpcID })
		}
		r.mu.Unlock()
		r.emitStateCheckpointIfIdleFrame()
	}

	raw, err := marshalRequest(rpcID, "session/prompt", map[string]any{
		"sessionId": r.nativeSessionID(),
		"prompt":    blocks,
	})
	if err != nil {
		rollback()
		return nil, err
	}
	if err := r.tr.Write(ctx, raw); err != nil {
		rollback()
		return nil, err
	}
	// The steer is a user message in Agy's transcript: it takes the next native
	// ordinal (without opening a turn). Agy replays it as a plain user message, so
	// the ordinal is recorded as a steer for ReadHistory to merge it into this turn.
	r.mu.Lock()
	steerSeq := r.consumeSteerOrdinalLocked()
	r.mu.Unlock()
	r.persistTurnRecord(steerSeq, true, r.replayHidesMessage(in))
	r.emit(func(m runtime.EventMeta) runtime.Event {
		return runtime.MessageEvent{
			EventMeta:    m,
			Role:         runtime.RoleUser,
			Text:         in.Text,
			Attachments:  in.Attachments,
			ClientMsgID:  in.ClientMsgID,
			Interjection: true,
		}
	})
	r.emitStateCheckpointIfIdleFrame()
	r.resetWatchdog()
	return &runtime.SendResult{
		MessageID:   in.ClientMsgID,
		Disposition: runtime.DispositionSteered,
	}, nil
}

// ScheduleFromTool recognizes Agy's schedule tool creating a schedule. Recorded
// (agy 1.5.16): name "schedule", title "Run schedule", args/rawInput with
// CronExpression, ExactTiming, IsDaemon, MaxIterations, Prompt. A schedule call
// whose input cannot be read is still tracked: keeping a process is cheaper than
// losing the user's schedule.
func (f *agyFlavor) ScheduleFromTool(u toolCallPayload) (scheduleSpec, bool) {
	name := strings.ToLower(u.Name)
	if name != "schedule" && (name != "" || !strings.Contains(strings.ToLower(u.Title), "schedule")) {
		return scheduleSpec{}, false
	}
	raw := u.RawInput
	if len(raw) == 0 {
		raw = u.Args
	}
	var args struct {
		CronExpression  string      `json:"CronExpression"`
		DurationSeconds json.Number `json:"DurationSeconds"`
		IsDaemon        bool        `json:"IsDaemon"`
		MaxIterations   json.Number `json:"MaxIterations"`
		Prompt          string      `json:"Prompt"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &args) != nil {
		return scheduleSpec{}, true
	}
	spec := scheduleSpec{
		Cron:   strings.TrimSpace(args.CronExpression),
		Daemon: args.IsDaemon,
		Prompt: args.Prompt,
	}
	if d, err := args.DurationSeconds.Float64(); err == nil && d > 0 {
		spec.DurationSeconds = int64(d)
	}
	if n, err := args.MaxIterations.Int64(); err == nil && n > 0 {
		spec.MaxIterations = int(n)
	}
	return spec, true
}

func (f *agyFlavor) HandleToolUpdate(r *acpRunner, _ string, u toolCallPayload) bool {
	// Track untracked background daemons for CanIdleRelease (schedules are tracked
	// one by one through ScheduleFromTool).
	lowerName := strings.ToLower(u.Name)
	if lowerName == "run_command" && len(u.Args) > 0 {
		var args struct {
			IsDaemon bool `json:"IsDaemon"`
		}
		if json.Unmarshal(u.Args, &args) == nil && args.IsDaemon {
			r.mu.Lock()
			r.hasUntrackedBg = true
			r.mu.Unlock()
		}
	}

	// Project update_steps into TodoUpdatedEvent alongside normal tool tracking.
	if lowerName == "update_steps" {
		raw := u.RawInput
		if len(raw) == 0 {
			raw = u.Args
		}
		var payload struct {
			Steps []struct {
				Title  string `json:"title"`
				Status string `json:"status"`
			} `json:"steps"`
		}
		if len(raw) > 0 && json.Unmarshal(raw, &payload) == nil && len(payload.Steps) > 0 {
			items := make([]runtime.TodoItem, len(payload.Steps))
			for i, st := range payload.Steps {
				items[i] = runtime.TodoItem{
					ID:     strings.TrimSpace(st.Title),
					Text:   st.Title,
					Status: mapTodoStatus(st.Status),
				}
			}
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.TodoUpdatedEvent{
					EventMeta: m,
					Items:     items,
				}
			})
		}
	}
	return false // let shared core handle normal tool lifecycle events
}

// ReplayDropsAttachmentOnly: agy 1.5.16 replays no user_message_chunk at all for a
// prompt made only of attachments (image or image + empty text), verified on real
// session/load replays; its reply is folded into the previous turn.
func (f *agyFlavor) ReplayDropsAttachmentOnly() bool { return true }

var agyNoiseTypes = map[string]bool{
	"acp:heartbeat": true,
}

func (f *agyFlavor) IsKnownNoise(rawType string) bool {
	return agyNoiseTypes[rawType]
}
