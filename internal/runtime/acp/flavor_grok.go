package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"maps"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

const (
	grokMinImageDim    = 8
	grokMinImagePixels = 512
	grokCostTickUSD    = 1e-10
)

type grokFlavor struct {
	baseFlavor
}

// NewGrokAdapter creates an ACP Adapter configured for Grok Build CLI (grok >= 1.0.77).
func NewGrokAdapter(opts ...Option) *Adapter {
	return newAdapter(&grokFlavor{}, opts...)
}

func (f *grokFlavor) Kind() runtime.Kind { return runtime.KindGrok }
func (f *grokFlavor) MinVersion() string { return "1.0.77" }

func (f *grokFlavor) DefaultCommand() []string {
	// Always pass --no-leader so holder owns an isolated Grok process (A-ACP-1).
	return []string{"grok", "agent", "--no-leader", "stdio"}
}

func (f *grokFlavor) StaticCaps() runtime.Caps {
	return runtime.Caps{
		Resume:               true,
		Import:               true,
		ReadNativeHistory:    true,
		Fork:                 false,
		ForkFromTurn:         false,
		IdleRelease:          true,
		AppendSystemPrompt:   false, // RuntimeEnv prepends to first user turn (A-ACP-5)
		Interrupt:            true,
		Steer:                true, // _x.ai/interject (A-ACP-6)
		SteerWithAttachments: false,
		QueueAfterTurn:       true, // second session/prompt mid-turn queues (A-ACP-6)
		WithdrawQueued:       false,
		ClearQueue:           false,
		QueueSendNow:         false,
		BusyDefault:          runtime.WhenSteer,
		Images:               true,
		Files:                true,
		SlashCommands:        true,
		LiveModelSwitch:      true,
		LiveEffortSwitch:     true,
		LivePermissionSwitch: false, // controlled at launch & user config (A-ACP-4)
		PermissionModes:      []string{"default", "auto", "always-approve"},
		Compact:              true,
		RewindConversation:   false,
		RewindFiles:          false,
		TokenUsage:           true,
		ContextWindow:        true,
		StreamText:           true,
		StreamThinking:       true,
		StreamToolOutput:     true,
		PromptSuggestion:     false,
		Approval:             true,
		Questions:            true,  // _x.ai/ask_user_question
		Forms:                false, // Grok uses _x.ai/ask_user_question instead
		PlanReview:           true,  // _x.ai/exit_plan_mode
		PlanFollowUp:         false,
		CustomDialog:         false,
		Subagents:            true,
		SubagentEvents:       true, // child session/update streamed on same connection (A-ACP-7)
		BackgroundTasks:      true,
		StopSingleTask:       false,
		StopAllTasks:         false,
		Workflows:            false,
		ScheduledWake:        true,
		SideQuestion:         false,
	}
}

func (f *grokFlavor) BuildSpawnSpec(req runtime.OpenReq) runtime.LaunchSpec {
	bin := "grok"
	if len(req.Launcher.Command) > 0 && req.Launcher.Command[0] != "" {
		bin = req.Launcher.Command[0]
	}

	var preArgs []string
	var agentArgs []string
	var stdioArgs []string

	// Parse any extra flags from Launcher.Command while guaranteeing --no-leader (A-ACP-1).
	if len(req.Launcher.Command) > 1 {
		inAgent := false
		inStdio := false
		for _, tok := range req.Launcher.Command[1:] {
			switch tok {
			case "agent":
				inAgent = true
			case "stdio":
				inStdio = true
			case "--leader", "--no-leader":
				// Always normalized to --no-leader below.
			default:
				switch {
				case inStdio:
					stdioArgs = append(stdioArgs, tok)
				case inAgent:
					agentArgs = append(agentArgs, tok)
				default:
					preArgs = append(preArgs, tok)
				}
			}
		}
	}

	// Apply launch-time permission mode when explicitly requested.
	switch req.Options.PermissionMode {
	case "default", "auto":
		preArgs = append(preArgs, "--permission-mode", req.Options.PermissionMode)
	case "always-approve":
		if req.AllowBypassPermissions {
			agentArgs = append(agentArgs, "--always-approve")
		}
	}

	argv := make([]string, 0, 4+len(preArgs)+len(agentArgs)+len(stdioArgs))
	argv = append(argv, bin)
	argv = append(argv, preArgs...)
	argv = append(argv, "agent", "--no-leader")
	argv = append(argv, agentArgs...)
	argv = append(argv, "stdio")
	argv = append(argv, stdioArgs...)

	env := map[string]string{
		"GROK_DISABLE_AUTOUPDATER": "1",
	}
	maps.Copy(env, req.Launcher.Env)

	return runtime.LaunchSpec{
		Argv: argv,
		Cwd:  req.Cwd,
		Env:  env,
	}
}

func (f *grokFlavor) InitMeta() map[string]any {
	// Generic clients silently deny Auto refusals; "extension" prompts properly (A-ACP-2).
	return map[string]any{"clientType": "extension"}
}

func (f *grokFlavor) CancelMeta() map[string]any {
	return map[string]any{"cancelTrigger": "ctrl_c"}
}

func (f *grokFlavor) RefineCaps(base runtime.Caps, initRes initResult, _ sessionSetupResult, _ bool) runtime.Caps {
	caps := base
	if initRes.AgentCapabilities.PromptCapabilities != nil {
		caps.Images = initRes.AgentCapabilities.PromptCapabilities.Image
		caps.Files = initRes.AgentCapabilities.PromptCapabilities.EmbeddedContext
	}
	sc := initRes.AgentCapabilities.sessionCaps()
	if sc != nil {
		caps.Import = sc.List != nil
		caps.Resume = sc.Resume != nil || initRes.AgentCapabilities.canLoad()
		caps.ReadNativeHistory = initRes.AgentCapabilities.canLoad()
	}
	caps.Fork = false
	caps.AppendSystemPrompt = false
	return caps
}

func (f *grokFlavor) PassiveModels(ctx context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Model, error) {
	bin := "grok"
	if len(scope.Launcher.Command) > 0 && scope.Launcher.Command[0] != "" {
		bin = scope.Launcher.Command[0]
	}
	env := map[string]string{"GROK_DISABLE_AUTOUPDATER": "1"}
	maps.Copy(env, scope.Launcher.Env)
	stdout, _, code, err := host.RunOnce(ctx, runtime.LaunchSpec{
		Argv: []string{bin, "models"},
		Cwd:  scope.Cwd,
		Env:  env,
	})
	if err != nil || code != 0 {
		return nil, err
	}
	var models []runtime.Model
	for _, line := range strings.Split(string(stdout), "\n") {
		line = strings.TrimSpace(line)
		var current bool
		if strings.HasPrefix(line, "* ") {
			current = true
			line = strings.TrimSpace(strings.TrimPrefix(line, "* "))
		} else if strings.HasPrefix(line, "- ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "- "))
		} else {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		id := fields[0]
		models = append(models, runtime.Model{
			ID:            id,
			Label:         id,
			Current:       current,
			SupportsImage: true,
		})
	}
	return models, nil
}

func (f *grokFlavor) PassiveCommands(ctx context.Context, host runtime.Host, scope runtime.ProbeScope) ([]runtime.Command, error) {
	bin := "grok"
	if len(scope.Launcher.Command) > 0 && scope.Launcher.Command[0] != "" {
		bin = scope.Launcher.Command[0]
	}
	env := map[string]string{"GROK_DISABLE_AUTOUPDATER": "1"}
	maps.Copy(env, scope.Launcher.Env)
	stdout, _, code, err := host.RunOnce(ctx, runtime.LaunchSpec{
		Argv: []string{bin, "inspect", "--json"},
		Cwd:  scope.Cwd,
		Env:  env,
	})
	if err != nil || code != 0 || len(stdout) == 0 {
		return nil, err
	}
	var parsed struct {
		Skills []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(stdout, &parsed); err != nil {
		return nil, nil
	}
	cmds := make([]runtime.Command, 0, len(parsed.Skills))
	for _, s := range parsed.Skills {
		if s.Name == "" {
			continue
		}
		cmds = append(cmds, runtime.Command{
			Name:        s.Name,
			Description: s.Description,
			Kind:        "skill",
		})
	}
	return cmds, nil
}

func (f *grokFlavor) ListSessions(_ context.Context, _ runtime.Host, _ runtime.SessionFilter) ([]runtime.NativeSession, error) {
	return nil, nil
}

func (f *grokFlavor) ReadHistory(_ context.Context, _ runtime.Host, _ runtime.SessionRef, historyID, _ string) (*runtime.HistoryBatch, error) {
	return &runtime.HistoryBatch{HistoryID: historyID}, nil
}

// ValidateTurnInput enforces Grok's image size minimum (>= 8x8 and >= 512 total pixels)
// before sending so small images are never silently dropped (A-ACP-8).
func (f *grokFlavor) ValidateTurnInput(in runtime.TurnInput, host runtime.Host, sessionID string) error {
	for _, att := range in.Attachments {
		if !strings.HasPrefix(strings.ToLower(att.Mime), "image/") {
			continue
		}
		w, h := int(att.Width), int(att.Height)
		if (w == 0 || h == 0) && host != nil && att.BlobID != "" {
			if _, data, err := host.ReadBlob(sessionID, att.BlobID); err == nil {
				if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
					w, h = cfg.Width, cfg.Height
				}
			}
		}
		if w > 0 && h > 0 {
			if w < grokMinImageDim || h < grokMinImageDim || w*h < grokMinImagePixels {
				return fmt.Errorf("%w: grok requires images >= %dx%d and >= %d pixels (got %dx%d)",
					runtime.ErrInvalidAttachment, grokMinImageDim, grokMinImageDim, grokMinImagePixels, w, h)
			}
		}
	}
	return nil
}

func (f *grokFlavor) SendSteer(r *acpRunner, ctx context.Context, in runtime.TurnInput, _ []any) (*runtime.SendResult, error) {
	if len(in.Attachments) > 0 {
		return nil, runtime.ErrUnsupported
	}
	rpcID := r.nextRPCID()
	r.mu.Lock()
	r.ignoredRPCIDs[rpcID] = true
	r.mu.Unlock()
	raw, err := marshalRequest(rpcID, "_x.ai/interject", map[string]any{
		"sessionId": r.nativeSessionID(),
		"text":      in.Text,
	})
	if err != nil {
		return nil, err
	}
	if err := r.tr.Write(ctx, raw); err != nil {
		return nil, err
	}
	return &runtime.SendResult{
		MessageID:   in.ClientMsgID,
		Disposition: runtime.DispositionSteered,
	}, nil
}

func (f *grokFlavor) SendAfterTurn(r *acpRunner, ctx context.Context, in runtime.TurnInput, blocks []any) (*runtime.SendResult, error) {
	// Sending another session/prompt while busy queues it in Grok (A-ACP-6).
	rpcID := r.nextRPCID()
	r.mu.Lock()
	r.queuedPromptRPCIDs[rpcID] = true
	r.mu.Unlock()
	raw, err := marshalRequest(rpcID, "session/prompt", map[string]any{
		"sessionId": r.nativeSessionID(),
		"prompt":    blocks,
	})
	if err != nil {
		return nil, err
	}
	if err := r.tr.Write(ctx, raw); err != nil {
		return nil, err
	}
	return &runtime.SendResult{
		MessageID:   in.ClientMsgID,
		Disposition: runtime.DispositionQueued,
	}, nil
}

func (f *grokFlavor) Reconfigure(r *acpRunner, ctx context.Context, opts runtime.SessionOptions) (bool, *runtime.ReconfigureResult, error) {
	if opts.PermissionMode != "" {
		return true, &runtime.ReconfigureResult{
			Applied:         r.currentOptions(),
			RequiresRestart: true,
		}, nil
	}
	return false, nil, nil
}

func (f *grokFlavor) HandleExtRequest(r *acpRunner, id json.RawMessage, method string, params json.RawMessage) bool {
	switch method {
	case "_x.ai/ask_user_question", "x.ai/ask_user_question":
		var p struct {
			SessionID  string `json:"sessionId"`
			ToolCallID string `json:"toolCallId"`
			Questions  []struct {
				ID          string `json:"id"`
				Header      string `json:"header"`
				Question    string `json:"question"`
				MultiSelect bool   `json:"multiSelect"`
				Options     []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return false
		}
		qs := make([]runtime.Question, len(p.Questions))
		for i, q := range p.Questions {
			qid := q.ID
			if qid == "" {
				qid = fmt.Sprintf("q%d", i+1)
			}
			opts := make([]runtime.QuestionOption, len(q.Options))
			for j, o := range q.Options {
				opts[j] = runtime.QuestionOption{
					Value:       o.Label,
					Label:       o.Label,
					Description: o.Description,
				}
			}
			qs[i] = runtime.Question{
				ID:          qid,
				Header:      q.Header,
				Question:    q.Question,
				MultiSelect: q.MultiSelect,
				AllowCustom: true,
				Options:     opts,
			}
		}
		nativeKey := p.ToolCallID
		if nativeKey == "" {
			nativeKey = "ask:" + string(bytes.TrimSpace(id))
		} else {
			nativeKey = "ask:" + nativeKey
		}
		ixID := runtime.InteractionID(r.ref.SessionID(), r.holderID, nativeKey)
		r.registerInteraction(pendingInteraction{
			ID:        ixID,
			RPCID:     json.RawMessage(bytes.TrimSpace(id)),
			Kind:      runtime.InteractionQuestion,
			ToolUseID: p.ToolCallID,
			NativeKey: nativeKey,
		})
		title := "Question"
		if len(qs) > 0 && qs[0].Question != "" {
			title = qs[0].Question
		}
		r.emit(runtime.InteractionOpenedEvent{
			EventMeta:       r.nextMeta(),
			ID:              ixID,
			NativeRequestID: nativeKey,
			ToolUseID:       p.ToolCallID,
			Kind:            runtime.InteractionQuestion,
			Title:           title,
			Questions:       qs,
		})
		return true

	case "_x.ai/exit_plan_mode", "x.ai/exit_plan_mode":
		var p struct {
			SessionID   string `json:"sessionId"`
			ToolCallID  string `json:"toolCallId"`
			PlanContent string `json:"planContent"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return false
		}
		nativeKey := p.ToolCallID
		if nativeKey == "" {
			nativeKey = "plan:" + string(bytes.TrimSpace(id))
		} else {
			nativeKey = "plan:" + nativeKey
		}
		ixID := runtime.InteractionID(r.ref.SessionID(), r.holderID, nativeKey)
		r.registerInteraction(pendingInteraction{
			ID:        ixID,
			RPCID:     json.RawMessage(bytes.TrimSpace(id)),
			Kind:      runtime.InteractionPlan,
			ToolUseID: p.ToolCallID,
			NativeKey: nativeKey,
		})
		r.emit(runtime.InteractionOpenedEvent{
			EventMeta:       r.nextMeta(),
			ID:              ixID,
			NativeRequestID: nativeKey,
			ToolUseID:       p.ToolCallID,
			Kind:            runtime.InteractionPlan,
			Title:           "Plan approval",
			Plan: &runtime.PlanReview{
				Markdown:        p.PlanContent,
				AllowModeSwitch: false,
			},
		})
		return true
	}
	return false
}

func (f *grokFlavor) RespondInteraction(_ *acpRunner, _ context.Context, ix pendingInteraction, res runtime.Resolution) (bool, []byte, error) {
	switch ix.Kind {
	case runtime.InteractionQuestion:
		answers := make(map[string]string, len(res.Answers))
		for _, a := range res.Answers {
			key := a.Question
			if key == "" {
				key = a.QuestionID
			}
			val := a.Text
			if len(a.Selected) > 0 {
				val = strings.Join(a.Selected, ", ")
			}
			answers[key] = val
		}
		raw, err := marshalResponse(ix.RPCID, map[string]any{
			"outcome": "accepted",
			"answers": answers,
		}, nil)
		return true, raw, err

	case runtime.InteractionPlan:
		if res.Plan == nil {
			return true, nil, runtime.ErrInvalidOption
		}
		var outcome string
		switch res.Plan.Action {
		case runtime.PlanApprove:
			outcome = "approved"
		case runtime.PlanRevise:
			outcome = "request_changes"
		case runtime.PlanAbandon:
			outcome = "abandoned"
		default:
			return true, nil, runtime.ErrInvalidOption
		}
		payload := map[string]any{"outcome": outcome}
		if res.Plan.Feedback != "" {
			payload["feedback"] = res.Plan.Feedback
		}
		raw, err := marshalResponse(ix.RPCID, payload, nil)
		return true, raw, err
	}
	return false, nil, nil
}

// Explicit known-noise tables for Grok (Rule 1, R6).
var grokNoiseMethods = map[string]bool{
	"_x.ai/announcements/update": true,
	"_x.ai/settings/update":      true,
	"_x.ai/session/setup":        true,
	"_x.ai/models/update":        true,
	"_x.ai/mcp_initialized":      true,
	"_x.ai/session/update":       true,
}

var grokNoiseSessionNotifUpdates = map[string]bool{
	"hook_run_started":          true,
	"hook_execution":            true,
	"tool_call_delta_chunk":     true,
	"response_completed":        true,
	"session_summary_generated": true,
	"pending_interaction":       true,
	"interaction_resolved":      true,
	"last_turn_summary":         true,
}

func (f *grokFlavor) IsKnownNoise(rawType string) bool {
	if strings.HasPrefix(rawType, "acp:") {
		inner := strings.TrimPrefix(rawType, "acp:")
		if grokNoiseMethods[inner] {
			return true
		}
		if sub, ok := strings.CutPrefix(inner, "x.ai/session_notification/"); ok {
			return grokNoiseSessionNotifUpdates[sub]
		}
	}
	return false
}

func (f *grokFlavor) HandleExtNotification(r *acpRunner, method string, params json.RawMessage) bool {
	if grokNoiseMethods[method] {
		return true
	}

	switch method {
	case "_x.ai/mcp/servers_updated":
		var p struct {
			MCPServers []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
				Error  string `json:"error"`
			} `json:"mcpServers"`
		}
		if json.Unmarshal(params, &p) == nil {
			servers := make([]runtime.McpServerStatus, len(p.MCPServers))
			for i, s := range p.MCPServers {
				st := s.Status
				if st == "" {
					st = "connected"
				}
				servers[i] = runtime.McpServerStatus{Name: s.Name, Status: st, Error: s.Error}
			}
			r.emit(runtime.SessionMetaEvent{
				EventMeta:  r.nextMeta(),
				McpServers: servers,
			})
		}
		return true

	case "_x.ai/sessions/changed":
		var p struct {
			Upserted []struct {
				SessionID       string `json:"sessionId"`
				ModelID         string `json:"modelId"`
				ReasoningEffort string `json:"reasoningEffort"`
				Yolo            bool   `json:"yolo"`
				Title           string `json:"title"`
			} `json:"upserted"`
		}
		if json.Unmarshal(params, &p) == nil {
			mainID := r.nativeSessionID()
			for _, s := range p.Upserted {
				if s.SessionID != mainID {
					continue
				}
				r.mu.Lock()
				changed := false
				if s.ModelID != "" && s.ModelID != r.currentModel {
					r.currentModel = s.ModelID
					changed = true
				}
				if s.ReasoningEffort != "" && s.ReasoningEffort != r.currentEffort {
					r.currentEffort = s.ReasoningEffort
					changed = true
				}
				mode := ""
				if s.Yolo {
					mode = "always-approve"
				}
				if mode != "" && mode != r.currentMode {
					r.currentMode = mode
					changed = true
				}
				r.mu.Unlock()
				if changed {
					r.emit(runtime.SessionMetaEvent{
						EventMeta:      r.nextMeta(),
						Title:          s.Title,
						Model:          s.ModelID,
						Effort:         s.ReasoningEffort,
						PermissionMode: mode,
					})
				}
			}
		}
		return true

	case "_x.ai/queue/changed":
		f.handleQueueChanged(r, params)
		return true

	case "_x.ai/session/interjection":
		var p struct {
			SessionID string `json:"sessionId"`
			Text      string `json:"text"`
		}
		if json.Unmarshal(params, &p) == nil && p.Text != "" {
			r.emit(runtime.MessageEvent{
				EventMeta:    r.nextMetaForSession(p.SessionID),
				Role:         runtime.RoleUser,
				Text:         p.Text,
				Interjection: true,
			})
		}
		return true

	case "_x.ai/session/prompt_complete", "x.ai/session/prompt_complete":
		var p struct {
			SessionID  string `json:"sessionId"`
			PromptID   string `json:"promptId"`
			StopReason string `json:"stopReason"`
		}
		if json.Unmarshal(params, &p) == nil {
			// Only settle main session turns (never child subagent sessions).
			if p.SessionID == "" || p.SessionID == r.nativeSessionID() {
				// If an agent-initiated wake turn is active (no matching client RPC response expected),
				// settle it here. User RPC turns settle on the session/prompt RPC response.
				r.mu.Lock()
				agentInit := r.inTurn && r.agentInitiatedTurn
				r.mu.Unlock()
				if agentInit {
					r.settleTurn(mapStopReason(p.StopReason), nil, nil)
				}
			}
		}
		return true

	case "_x.ai/task_backgrounded", "x.ai/task_backgrounded", "_x.ai/task_completed", "x.ai/task_completed":
		f.handleTaskLifecycle(r, method, params)
		return true

	case "_x.ai/session_notification", "x.ai/session_notification":
		return f.handleSessionNotification(r, params)
	}
	return false
}

func (f *grokFlavor) handleQueueChanged(r *acpRunner, params json.RawMessage) {
	var p struct {
		SessionID       string `json:"sessionId"`
		RunningPromptID string `json:"runningPromptId"`
		RunningText     string `json:"runningText"`
		Entries         []struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"entries"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	if p.SessionID != "" && p.SessionID != r.nativeSessionID() {
		return
	}

	// Detect agent-initiated background wake or queued follow-up turn start.
	if p.RunningPromptID != "" {
		r.mu.Lock()
		inTurn := r.inTurn
		r.mu.Unlock()
		if !inTurn {
			trig := runtime.TriggerQueuedMessage
			taskID := ""
			if strings.HasPrefix(p.RunningPromptID, "task-completed-") {
				trig = runtime.TriggerBackgroundWake
				taskID = strings.TrimPrefix(p.RunningPromptID, "task-completed-")
			}
			r.openAgentInitiatedTurn(trig, p.RunningPromptID, taskID, p.RunningText)
		}
	}

	// Emit QueueEvent for newly queued entries.
	r.mu.Lock()
	if r.seenQueueIDs == nil {
		r.seenQueueIDs = map[string]bool{}
	}
	var newEntries []struct{ id, text string }
	for _, e := range p.Entries {
		if e.ID != "" && !r.seenQueueIDs[e.ID] {
			r.seenQueueIDs[e.ID] = true
			newEntries = append(newEntries, struct{ id, text string }{e.ID, e.Text})
		}
	}
	r.mu.Unlock()
	for _, e := range newEntries {
		r.emit(runtime.QueueEvent{
			EventMeta: r.nextMeta(),
			MessageID: e.id,
			When:      runtime.WhenAfterTurn,
			State:     runtime.QueueQueued,
			Text:      e.text,
		})
	}
}

func (f *grokFlavor) handleTaskLifecycle(r *acpRunner, method string, params json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			TaskID      string `json:"task_id"`
			ToolCallID  string `json:"tool_call_id"`
			Command     string `json:"command"`
			Description string `json:"description"`
			Snapshot    *struct {
				TaskID      string `json:"task_id"`
				Command     string `json:"command"`
				Description string `json:"description"`
				ExitCode    *int   `json:"exit_code"`
				Kind        string `json:"kind"`
			} `json:"task_snapshot"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	taskID := p.Update.TaskID
	desc := p.Update.Description
	if desc == "" {
		desc = p.Update.Command
	}
	isCompleted := strings.HasSuffix(method, "task_completed")
	state := "running"
	isErr := false
	kind := runtime.BgShell
	if p.Update.Snapshot != nil {
		if taskID == "" {
			taskID = p.Update.Snapshot.TaskID
		}
		if desc == "" {
			desc = p.Update.Snapshot.Description
		}
		if p.Update.Snapshot.Kind == "monitor" {
			kind = runtime.BgMonitor
		}
		if p.Update.Snapshot.ExitCode != nil && *p.Update.Snapshot.ExitCode != 0 {
			isErr = true
		}
	}
	if isCompleted {
		if isErr {
			state = "failed"
		} else {
			state = "completed"
		}
	}
	if taskID == "" {
		return
	}
	now := r.host.Now()
	task := runtime.BackgroundTask{
		TaskID:      taskID,
		ToolUseID:   p.Update.ToolCallID,
		Kind:        kind,
		State:       state,
		Description: desc,
		IsError:     isErr,
		StartedAt:   now,
	}
	if isCompleted {
		task.EndedAt = &now
	}
	r.upsertBackgroundTask(task, isCompleted)
}

func (f *grokFlavor) handleSessionNotification(r *acpRunner, params json.RawMessage) bool {
	var env struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if json.Unmarshal(params, &env) != nil {
		return false
	}
	var hdr sessionUpdateHeader
	if json.Unmarshal(env.Update, &hdr) != nil || hdr.SessionUpdate == "" {
		return false
	}
	if grokNoiseSessionNotifUpdates[hdr.SessionUpdate] {
		return true
	}

	switch hdr.SessionUpdate {
	case "background_tasks":
		var u struct {
			Tasks []struct {
				TaskID      string `json:"task_id"`
				Command     string `json:"command"`
				Description string `json:"description"`
				Kind        string `json:"kind"`
				Status      string `json:"status"`
				ExitCode    *int   `json:"exit_code"`
			} `json:"tasks"`
		}
		if json.Unmarshal(env.Update, &u) == nil {
			now := r.host.Now()
			for _, t := range u.Tasks {
				if t.TaskID == "" {
					continue
				}
				kind := runtime.BgShell
				if t.Kind == "monitor" {
					kind = runtime.BgMonitor
				}
				desc := t.Description
				if desc == "" {
					desc = t.Command
				}
				st := t.Status
				if st == "" {
					st = "running"
				}
				isErr := t.ExitCode != nil && *t.ExitCode != 0
				if st == "completed" && isErr {
					st = "failed"
				}
				bt := runtime.BackgroundTask{
					TaskID:      t.TaskID,
					Kind:        kind,
					State:       st,
					Description: desc,
					IsError:     isErr,
					StartedAt:   now,
				}
				if st != "running" {
					bt.EndedAt = &now
				}
				r.upsertBackgroundTask(bt, st != "running")
			}
		}
		return true

	case "subagent_spawned":
		var u struct {
			SubagentID string `json:"subagent_id"`
			AttemptID  string `json:"attempt_id"`
			ToolCallID string `json:"tool_call_id"`
		}
		if json.Unmarshal(env.Update, &u) == nil && u.SubagentID != "" {
			parentToolID := u.ToolCallID
			if parentToolID == "" {
				parentToolID = r.lastOpenSubagentToolID()
			}
			r.mu.Lock()
			if r.childToParentTool == nil {
				r.childToParentTool = map[string]string{}
			}
			r.childToParentTool[u.SubagentID] = parentToolID
			r.mu.Unlock()
			now := r.host.Now()
			r.upsertBackgroundTask(runtime.BackgroundTask{
				TaskID:         u.SubagentID,
				ToolUseID:      parentToolID,
				Kind:           runtime.BgAgent,
				State:          "running",
				ChildSessionID: u.SubagentID,
				StartedAt:      now,
			}, false)
		}
		return true

	case "subagent_progress":
		var u struct {
			SubagentID string `json:"subagent_id"`
			Summary    string `json:"summary"`
		}
		if json.Unmarshal(env.Update, &u) == nil && u.SubagentID != "" {
			r.mu.Lock()
			parentToolID := r.childToParentTool[u.SubagentID]
			r.mu.Unlock()
			r.upsertBackgroundTask(runtime.BackgroundTask{
				TaskID:         u.SubagentID,
				ToolUseID:      parentToolID,
				Kind:           runtime.BgAgent,
				State:          "running",
				Summary:        u.Summary,
				ChildSessionID: u.SubagentID,
			}, false)
		}
		return true

	case "subagent_finished":
		var u struct {
			SubagentID string `json:"subagent_id"`
			Status     string `json:"status"`
			Output     string `json:"output"`
			Error      string `json:"error"`
		}
		if json.Unmarshal(env.Update, &u) == nil && u.SubagentID != "" {
			r.mu.Lock()
			parentToolID := r.childToParentTool[u.SubagentID]
			r.mu.Unlock()
			st := u.Status
			if st == "" {
				st = "completed"
			}
			now := r.host.Now()
			r.upsertBackgroundTask(runtime.BackgroundTask{
				TaskID:         u.SubagentID,
				ToolUseID:      parentToolID,
				Kind:           runtime.BgAgent,
				State:          st,
				Summary:        boundString(u.Output, 512),
				IsError:        st == "failed" || u.Error != "",
				ChildSessionID: u.SubagentID,
				EndedAt:        &now,
			}, false)
		}
		return true

	case "auto_compact_completed":
		var u struct {
			TokensBefore uint64 `json:"tokens_before"`
			TokensAfter  uint64 `json:"tokens_after"`
		}
		if json.Unmarshal(env.Update, &u) == nil {
			r.emit(runtime.NoticeEvent{
				EventMeta:  r.nextMeta(),
				NoticeKind: "compacted",
				Text:       fmt.Sprintf("Compacted context (%d -> %d tokens)", u.TokensBefore, u.TokensAfter),
				Compaction: &runtime.Compaction{
					TokensBefore: u.TokensBefore,
					TokensAfter:  u.TokensAfter,
				},
			})
		}
		return true

	case "image_dropped":
		var u struct {
			Notes []string `json:"notes"`
		}
		if json.Unmarshal(env.Update, &u) == nil {
			r.emit(runtime.NoticeEvent{
				EventMeta:  r.nextMeta(),
				NoticeKind: "warning",
				IsError:    true,
				Text:       strings.Join(u.Notes, "; "),
			})
		}
		return true

	case "model_changed":
		var u struct {
			ModelID         string `json:"model_id"`
			ReasoningEffort string `json:"reasoning_effort"`
		}
		if json.Unmarshal(env.Update, &u) == nil {
			r.mu.Lock()
			if u.ModelID != "" {
				r.currentModel = u.ModelID
			}
			if u.ReasoningEffort != "" {
				r.currentEffort = u.ReasoningEffort
			}
			r.mu.Unlock()
			r.emit(runtime.SessionMetaEvent{
				EventMeta: r.nextMeta(),
				Model:     u.ModelID,
				Effort:    u.ReasoningEffort,
			})
		}
		return true

	case "turn_completed":
		var u struct {
			PromptID   string       `json:"prompt_id"`
			StopReason string       `json:"stop_reason"`
			Usage      *promptUsage `json:"usage"`
		}
		if json.Unmarshal(env.Update, &u) == nil {
			// Ignore child subagent turn_completed notifications (A-ACP-7).
			if env.SessionID != "" && env.SessionID != r.nativeSessionID() {
				return true
			}
			r.mu.Lock()
			agentInit := r.inTurn && r.agentInitiatedTurn
			r.mu.Unlock()
			if agentInit {
				var usage *runtime.TurnUsage
				if u.Usage != nil {
					usage = f.convertGrokUsage(r, *u.Usage, 0)
				}
				r.settleTurn(mapStopReason(u.StopReason), usage, nil)
			}
		}
		return true
	}

	// Unrecognized _x.ai/session_notification subtype: emit visible RawEvent (Rule 1).
	r.emit(runtime.NewRawEvent(r.nextMetaForSession(env.SessionID), "acp:x.ai/session_notification/"+hdr.SessionUpdate, "", env.Update))
	return true
}

// HandleToolUpdate handles Grok's streaming Bash updates, suppressing the spurious
// exit_code=0 emitted while status=="in_progress" (Report §6).
func (f *grokFlavor) HandleToolUpdate(r *acpRunner, sessionID string, u toolCallPayload) bool {
	if u.Status != "in_progress" {
		return false
	}
	// Stream incremental command output as ToolOutputDeltaEvent without completing the tool.
	var text string
	if len(u.RawOutput) > 0 {
		var ro struct {
			Type   string `json:"type"`
			Output []byte `json:"output"`
		}
		if json.Unmarshal(u.RawOutput, &ro) == nil && ro.Type == "Bash" {
			if len(ro.Output) > 0 {
				text = string(ro.Output)
			}
		}
	}
	if text == "" {
		text = extractContentText(u.Content)
	}
	if text != "" {
		r.mu.Lock()
		prev := r.toolOutSeen[u.ToolCallID]
		delta := text
		if strings.HasPrefix(text, prev) {
			delta = text[len(prev):]
		}
		r.toolOutSeen[u.ToolCallID] = text
		r.mu.Unlock()
		if delta != "" {
			r.emit(runtime.ToolOutputDeltaEvent{
				EventMeta: r.nextMetaForSession(sessionID),
				ToolUseID: u.ToolCallID,
				Stream:    runtime.StreamStdout,
				Delta:     delta,
			})
		}
	}
	return true
}

func (f *grokFlavor) ExtractPromptUsage(r *acpRunner, res promptResult) *runtime.TurnUsage {
	if res.Meta == nil {
		return f.baseFlavor.ExtractPromptUsage(r, res)
	}
	var ctxTok uint64
	if v, ok := res.Meta["inputTokens"].(float64); ok && v > 0 {
		ctxTok = uint64(v)
	}
	if rawUsage, ok := res.Meta["usage"]; ok {
		b, err := json.Marshal(rawUsage)
		if err == nil {
			var u promptUsage
			if json.Unmarshal(b, &u) == nil {
				return f.convertGrokUsage(r, u, ctxTok)
			}
		}
	}
	return f.baseFlavor.ExtractPromptUsage(r, res)
}

func (f *grokFlavor) convertGrokUsage(r *acpRunner, u promptUsage, ctxTok uint64) *runtime.TurnUsage {
	r.mu.Lock()
	ctxWin := r.contextWindow
	r.mu.Unlock()
	if ctxTok == 0 {
		ctxTok = u.InputTokens
	}
	// Grok inputTokens includes cachedReadTokens; normalize to non-cached input per TurnUsage doc.
	nonCached := u.InputTokens
	if nonCached >= u.CachedReadTokens {
		nonCached -= u.CachedReadTokens
	}
	costUSD := float64(u.CostUsdTicks) * grokCostTickUSD
	return &runtime.TurnUsage{
		InputTokens:       nonCached,
		CachedInputTokens: u.CachedReadTokens,
		CacheWriteTokens:  u.CacheCreation,
		OutputTokens:      u.OutputTokens,
		ReasoningTokens:   u.ReasoningTokens,
		ContextTokens:     ctxTok,
		ContextWindow:     ctxWin,
		CostUSD:           costUSD,
		CostFromProvider:  u.CostUsdTicks > 0,
	}
}
