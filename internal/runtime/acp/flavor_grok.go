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
	"slices"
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
		Import:               true, // Host.Exec session/list
		ReadNativeHistory:    true, // Host.Exec session/load
		Fork:                 false,
		ForkFromTurn:         false,
		IdleRelease:          false, // cannot tell whether a scheduled or background task is still pending (contract v4)
		AppendSystemPrompt:   false, // RuntimeEnv prepends to first user turn (A-ACP-5)
		Interrupt:            true,
		Steer:                true, // _x.ai/interject (A-ACP-6)
		SteerWithAttachments: false,
		Images:               true,
		Files:                true,
		SlashCommands:        true,
		LiveModelSwitch:      true,
		LiveEffortSwitch:     true,
		LivePermissionSwitch: false, // ACP session/set_mode does not change the approval policy.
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

func grokLaunchPermissionOverride(mode string) bool {
	return mode == "default" || mode == "auto"
}

func (f *grokFlavor) BuildSpawnSpec(req runtime.OpenReq) runtime.LaunchSpec {
	bin := "grok"
	if len(req.Launcher.Command) > 0 && req.Launcher.Command[0] != "" {
		bin = req.Launcher.Command[0]
	}

	var preArgs []string
	var agentArgs []string
	var stdioArgs []string

	overrideMode := grokLaunchPermissionOverride(req.Options.PermissionMode)
	// Parse any extra flags from Launcher.Command while guaranteeing --no-leader (A-ACP-1).
	if len(req.Launcher.Command) > 1 {
		command := req.Launcher.Command
		inAgent := false
		inStdio := false
		for i := 1; i < len(command); i++ {
			tok := command[i]
			if overrideMode && !inStdio {
				switch {
				case tok == "--permission-mode":
					if i+1 < len(command) && command[i+1] != "agent" && command[i+1] != "stdio" && !strings.HasPrefix(command[i+1], "-") {
						i++
					}
					continue
				case strings.HasPrefix(tok, "--permission-mode="), tok == "--always-approve", tok == "--yolo":
					continue
				}
			}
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
	if overrideMode {
		preArgs = append(preArgs, "--permission-mode", req.Options.PermissionMode)
	} else if req.Options.PermissionMode == "always-approve" && req.AllowBypassPermissions {
		agentArgs = append(agentArgs, "--always-approve")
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
	} else {
		caps.Import = false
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

func (f *grokFlavor) ListSessions(ctx context.Context, host runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	return execSessionList(ctx, host, f, filter)
}

func (f *grokFlavor) ReadHistory(ctx context.Context, host runtime.Host, ref runtime.SessionRef, historyID, afterCursor string) (*runtime.HistoryBatch, error) {
	return execReadHistory(ctx, host, f, ref, historyID, afterCursor)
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
	if r.steerIsCommandLocked(in) {
		r.mu.Unlock()
		return nil, runtime.ErrTurnBusy
	}
	r.rpcIDSeq++
	rpcID := r.rpcIDSeq
	r.ignoredRPCIDs[rpcID] = true
	r.pendingInterjects = append(r.pendingInterjects, pendingInterjectSend{
		RPCID:       rpcID,
		ClientMsgID: in.ClientMsgID,
		Text:        in.Text,
		WrittenTurn: r.activeTurnID,
	})
	r.mu.Unlock()

	raw, err := marshalRequest(rpcID, "_x.ai/interject", map[string]any{
		"sessionId": r.nativeSessionID(),
		"text":      in.Text,
	})
	if err != nil {
		r.rollbackPendingInterject(rpcID)
		return nil, err
	}
	if err := r.tr.Write(ctx, raw); err != nil {
		r.rollbackPendingInterject(rpcID)
		return nil, err
	}
	r.emitStateCheckpointIfIdleFrame()
	return &runtime.SendResult{
		MessageID:   in.ClientMsgID,
		Disposition: runtime.DispositionSteered,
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
		qTexts := make(map[string]string, len(p.Questions))
		for i, q := range p.Questions {
			qid := q.ID
			if qid == "" {
				qid = fmt.Sprintf("q%d", i+1)
			}
			qTexts[qid] = q.Question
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
		title := "Question"
		if len(qs) > 0 && qs[0].Question != "" {
			title = qs[0].Question
		}
		opened := runtime.InteractionOpenedEvent{
			ID:              ixID,
			NativeRequestID: nativeKey,
			ToolUseID:       p.ToolCallID,
			Kind:            runtime.InteractionQuestion,
			Title:           title,
			Questions:       qs,
		}
		if r.registerInteraction(pendingInteraction{
			ID:            ixID,
			RPCID:         json.RawMessage(bytes.TrimSpace(id)),
			Kind:          runtime.InteractionQuestion,
			ToolUseID:     p.ToolCallID,
			NativeKey:     nativeKey,
			SessionID:     p.SessionID,
			QuestionTexts: qTexts,
			Opened:        opened,
		}) {
			r.emitForSession(p.SessionID, func(m runtime.EventMeta) runtime.Event {
				ev := opened
				ev.EventMeta = m
				return ev
			})
		}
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
		opened := runtime.InteractionOpenedEvent{
			ID:              ixID,
			NativeRequestID: nativeKey,
			ToolUseID:       p.ToolCallID,
			Kind:            runtime.InteractionPlan,
			Title:           "Plan approval",
			Plan: &runtime.PlanReview{
				Markdown:        p.PlanContent,
				AllowModeSwitch: false,
			},
		}
		if r.registerInteraction(pendingInteraction{
			ID:        ixID,
			RPCID:     json.RawMessage(bytes.TrimSpace(id)),
			Kind:      runtime.InteractionPlan,
			ToolUseID: p.ToolCallID,
			NativeKey: nativeKey,
			SessionID: p.SessionID,
			Opened:    opened,
		}) {
			r.emitForSession(p.SessionID, func(m runtime.EventMeta) runtime.Event {
				ev := opened
				ev.EventMeta = m
				return ev
			})
		}
		return true
	}
	return false
}

func (f *grokFlavor) RespondInteraction(_ *acpRunner, _ context.Context, ix pendingInteraction, res runtime.Resolution) (bool, []byte, error) {
	switch ix.Kind {
	case runtime.InteractionQuestion:
		if len(res.Answers) == 0 {
			// Dismissing the card is Resolution.Cancel (CancelInteraction); an empty
			// answer list is not an answer.
			return true, nil, runtime.ErrInvalidOption
		}
		answers := make(map[string]string, len(res.Answers))
		for _, a := range res.Answers {
			key := a.Question
			if key == "" && ix.QuestionTexts != nil {
				key = ix.QuestionTexts[a.QuestionID]
			}
			if key == "" {
				key = a.QuestionID
			}
			var parts []string
			if len(a.Selected) > 0 {
				parts = append(parts, strings.Join(a.Selected, ", "))
			}
			if strings.TrimSpace(a.Text) != "" {
				parts = append(parts, a.Text)
			}
			answers[key] = strings.Join(parts, ": ")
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

func (f *grokFlavor) CancelInteraction(ix pendingInteraction) ([]byte, bool) {
	switch ix.Kind {
	case runtime.InteractionPlan:
		b, err := marshalResponse(ix.RPCID, map[string]any{"outcome": "abandoned"}, nil)
		return b, err == nil
	case runtime.InteractionQuestion:
		b, err := marshalResponse(ix.RPCID, map[string]any{"outcome": "cancelled"}, nil)
		return b, err == nil
	default:
		return f.baseFlavor.CancelInteraction(ix)
	}
}

// Explicit known-noise tables for Grok (Rule 1, R6).
var grokNoiseMethods = map[string]bool{
	"_x.ai/announcements/update": true,
	"_x.ai/settings/update":      true,
	"_x.ai/session/setup":        true,
	"_x.ai/models/update":        true,
	"_x.ai/mcp_initialized":      true,
	"_x.ai/session/update":       true,
	// Connected-of-total while MCP servers start; each server's own
	// status comes as _x.ai/mcp/server_status.
	"_x.ai/mcp/init_progress": true,
	// The scheduled work appears through its task and wake turn.
	"_x.ai/scheduled_task_fired": true,
	"x.ai/scheduled_task_fired":  true,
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

// OutputCarriesPromptID: Grok tags session/update output with _meta.promptId.
func (f *grokFlavor) OutputCarriesPromptID() bool { return true }

// ReplayMarksFrames: grok 1.0.77 flags every load replay frame _meta.isReplay=true.
func (f *grokFlavor) ReplayMarksFrames() bool { return true }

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
			r.mu.Lock()
			r.mcpServers = slices.Clone(servers)
			r.mu.Unlock()
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.SessionMetaEvent{
					EventMeta:  m,
					McpServers: servers,
				}
			})
		}
		return true

	case "_x.ai/mcp/server_status":
		// One server's status (grok 1.0.77): merged into the list, which
		// SessionMetaEvent replaces whole.
		var p struct {
			SessionID string `json:"sessionId"`
			Name      string `json:"name"`
			Status    string `json:"status"`
			Reason    string `json:"reason"`
			Error     string `json:"error"`
		}
		if json.Unmarshal(params, &p) != nil || p.Name == "" {
			return false
		}
		if p.SessionID != "" && p.SessionID != r.nativeSessionID() {
			return true // another session's server: not this list
		}
		st := runtime.McpServerStatus{Name: p.Name, Status: p.Status, Error: p.Error}
		if st.Status == "" {
			st.Status = "connected"
		}
		if st.Error == "" && st.Status != "ready" && st.Status != "connected" {
			st.Error = p.Reason
		}
		r.mu.Lock()
		if i := slices.IndexFunc(r.mcpServers, func(s runtime.McpServerStatus) bool { return s.Name == st.Name }); i >= 0 {
			r.mcpServers[i] = st
		} else {
			r.mcpServers = append(r.mcpServers, st)
		}
		servers := slices.Clone(r.mcpServers)
		r.mu.Unlock()
		r.emit(func(m runtime.EventMeta) runtime.Event {
			return runtime.SessionMetaEvent{EventMeta: m, McpServers: servers}
		})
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
					title, model, effort, permMode := s.Title, s.ModelID, s.ReasoningEffort, mode
					r.emit(func(m runtime.EventMeta) runtime.Event {
						return runtime.SessionMetaEvent{
							EventMeta:      m,
							Title:          title,
							Model:          model,
							Effort:         effort,
							PermissionMode: permMode,
						}
					})
				}
			}
		}
		return true

	case "_x.ai/queue/changed":
		f.handleQueueChanged(r, params)
		return true

	case grokInterjectionEcho:
		var p struct {
			SessionID string `json:"sessionId"`
			Text      string `json:"text"`
		}
		if json.Unmarshal(params, &p) == nil && p.Text != "" {
			// The echo confirms Grok accepted a steer; the steer's own outcome
			// says whether it reached the model (pendingInterjectSend). An echo no
			// steer owns (written by another client) is shown as it is.
			r.mu.Lock()
			outcomes, owned := r.steerEchoedLocked(p.Text)
			r.mu.Unlock()
			r.emitSteerOutcomes(outcomes)
			if !owned {
				r.emitForSession(p.SessionID, func(m runtime.EventMeta) runtime.Event {
					return runtime.MessageEvent{
						EventMeta:    m,
						Role:         runtime.RoleUser,
						Text:         p.Text,
						Interjection: true,
					}
				})
			}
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
				status := mapStopReason(p.StopReason)
				// Only settle non-RPC turns (e.g. background wakes) whose native promptId
				// matches the active turn, so a stale prompt_complete for wake A arriving
				// after queue/changed(running=B) cannot prematurely settle wake B.
				// If a non-active prompt finishes before its pendingNext opens (X7),
				// record its terminal outcome so startPendingTurn settles it immediately.
				r.mu.Lock()
				matches := r.inTurn && !r.turnExpectsRPC &&
					(r.activeNativePromptID == "" || p.PromptID == r.activeNativePromptID) &&
					(p.PromptID == "" || !r.isRecentlySettledNativePromptLocked(p.PromptID))
				// Only record early completion when a pendingNext turn is waiting to open
				// and promptId is not the currently active turn (prevents checkpoint bloat, Y2).
				if !matches && p.PromptID != "" && p.PromptID != r.slotPromptIDLocked() {
					if r.pendingNext != nil && r.pendingNext.PromptID == p.PromptID {
						r.recordCompletedNativePromptLocked(p.PromptID, status)
					} else {
						r.recordRecentlySettledNativePromptLocked(p.PromptID)
					}
				}
				r.mu.Unlock()
				if matches {
					r.settleTurn(status, nil, nil)
				}
			}
		}
		return true

	case "_x.ai/task_backgrounded", "x.ai/task_backgrounded", "_x.ai/task_completed", "x.ai/task_completed":
		f.handleTaskLifecycle(r, method, params)
		return true

	case "_x.ai/scheduled_task_created", "x.ai/scheduled_task_created":
		f.handleScheduledTaskCreated(r, params)
		return true // the schedule is already represented as a background task

	case "_x.ai/scheduled_task_deleted", "x.ai/scheduled_task_deleted":
		f.handleScheduledTaskDeleted(r, params)
		return true

	case "_x.ai/session_notification", "x.ai/session_notification":
		return f.handleSessionNotification(r, params)
	}
	return false
}

// grokSlotView is handleQueueChanged's view of the turn slot. A user Send whose
// Write is still in flight (r.pendingUserTurn) counts as an RPC-backed user turn
// with no promptId bound yet; what queue/changed reveals about it is recorded on
// the reservation and applied when it commits, so it never reaches a checkpoint
// before the turn itself does.
type grokSlotView struct {
	r              *acpRunner
	pending        *pendingUserTurn
	busy           bool // a turn is active or a user Send holds the slot
	userRPC        bool // the slot holder is an RPC-backed turn (user Send or queued prompt)
	promptText     string
	nativePromptID string
	ignoredWakeID  string
}

func (r *acpRunner) grokSlotViewLocked() grokSlotView {
	if p := r.pendingUserTurn; p != nil {
		return grokSlotView{r: r, pending: p, busy: true, userRPC: true, promptText: p.input.Text, nativePromptID: p.nativePromptID, ignoredWakeID: p.ignoredWakeID}
	}
	return grokSlotView{
		r:              r,
		busy:           r.inTurn,
		userRPC:        r.inTurn && r.turnExpectsRPC,
		promptText:     r.activePromptText,
		nativePromptID: r.activeNativePromptID,
		ignoredWakeID:  r.ignoredPreTurnWakeID,
	}
}

func (v *grokSlotView) bindPrompt(id string) {
	v.nativePromptID = id
	if v.pending != nil {
		v.pending.nativePromptID = id
	} else {
		v.r.activeNativePromptID = id
	}
}

func (v *grokSlotView) ignoreWake(id string) {
	v.ignoredWakeID = id
	if v.pending != nil {
		v.pending.ignoredWakeID = id
	} else {
		v.r.ignoredPreTurnWakeID = id
	}
}

// unbound reports an RPC-backed turn whose Grok promptId is not known yet.
func (v grokSlotView) unbound() bool {
	return v.userRPC && v.nativePromptID == ""
}

// promptMatches reports whether a Grok queue text (entry text or runningText) can
// be the slot holder's own prompt. A prompt with text compares by text (tolerating
// Grok's truncation); an attachment-only prompt compares by its content blocks:
// it has no text, so Grok shows nothing or only attachment placeholders.
func (v grokSlotView) promptMatches(text string) bool {
	if v.promptText != "" {
		return text != "" && matchesRunningPromptText(v.promptText, text)
	}
	return v.userRPC && (text == "" || isAttachmentPlaceholderText(text))
}

// isAttachmentPlaceholderText reports text made only of bracketed placeholders
// such as "[Image #1]".
func isAttachmentPlaceholderText(text string) bool {
	rest := strings.TrimSpace(text)
	if rest == "" {
		return false
	}
	for rest != "" {
		if rest[0] != '[' {
			return false
		}
		end := strings.IndexByte(rest, ']')
		if end < 0 || strings.ContainsRune(rest[1:end], '[') {
			return false
		}
		rest = strings.TrimSpace(rest[end+1:])
	}
	return true
}

// handleQueueChanged follows Grok's prompt queue (_x.ai/queue/changed): which
// prompt runs, and which wait. Bonfire never queues prompts in the agent (after-turn
// delivery belongs to RuntimeEnv, contract v4), so the entries are agent-generated
// wake prompts, or the user's own prompt when Grok held it behind a wake that was
// already running; they produce no QueueEvent (QueueEvent reports steers only).
func (f *grokFlavor) handleQueueChanged(r *acpRunner, params json.RawMessage) {
	var p struct {
		SessionID       string `json:"sessionId"`
		RunningPromptID string `json:"runningPromptId"`
		RunningText     string `json:"runningText"`
		RunningKind     string `json:"runningKind"`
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

	presentIDs := make(map[string]bool, len(p.Entries))
	for _, e := range p.Entries {
		if e.ID != "" {
			presentIDs[e.ID] = true
		}
	}

	var startNow *pendingNextTurn

	// emitMu is held across the state change and the Idle signal below, so a Send
	// that starts a turn meanwhile cannot get its TurnStarted out first.
	r.emitMu.Lock()
	r.flushOwedTurnStartLocked()
	r.mu.Lock()
	if r.trackedQueue == nil {
		r.trackedQueue = map[string]trackedQueueItem{}
	}
	v := r.grokSlotViewLocked()

	// Entries that left `entries` (in id order, deterministic for a given frame
	// sequence): one of them may be the prompt now running. A wake that waited in
	// the queue is known to be the agent's own: it is never ignored as a wake that
	// raced the user's Send, it gets a turn of its own (now, or as pendingNext).
	var startedFromQueue *trackedQueueItem
	leftIDs := make([]string, 0, len(r.trackedQueue))
	for id := range r.trackedQueue {
		if !presentIDs[id] {
			leftIDs = append(leftIDs, id)
		}
	}
	slices.Sort(leftIDs)
	for _, id := range leftIDs {
		item := r.trackedQueue[id]
		delete(r.trackedQueue, id)
		if p.RunningPromptID != "" && id == p.RunningPromptID {
			cp := item
			startedFromQueue = &cp
		}
	}

	// Determine whether RunningPromptID belongs to an autonomous turn (background wake,
	// scheduled loop, monitor, etc.) that was already running when our user Send raced it
	// (X5 / rev5 #3). Real Grok reports runningKind="prompt" for autonomous wakes too
	// (see testdata/grok/12-bg-cmd.jsonl:78), so we recognize our own prompt in p.Entries
	// (by text, or by content blocks for attachment-only prompts); if our prompt is
	// sitting in entries, whatever is currently in RunningPromptID is foreign.
	// task-completed- prefix is secondary.
	ownPromptInEntries := false
	if v.unbound() {
		for _, e := range p.Entries {
			if e.ID == "" || isGrokWakePromptID(e.ID) || !v.promptMatches(e.Text) {
				continue
			}
			if _, already := r.trackedQueue[e.ID]; !already && !r.isRecentlySettledNativePromptLocked(e.ID) {
				ownPromptInEntries = true
				break
			}
		}
	}
	runningIsForeign := p.RunningPromptID != "" && v.unbound() && (ownPromptInEntries ||
		isGrokWakePromptID(p.RunningPromptID) ||
		(p.RunningKind != "" && p.RunningKind != "prompt") ||
		(p.RunningText != "" && !v.promptMatches(p.RunningText)) ||
		(v.ignoredWakeID != "" && p.RunningPromptID == v.ignoredWakeID))

	// 1. Inspect entries currently in Grok's queue.
	// Grok briefly emits the just-submitted normal prompt in `entries` with
	// runningPromptId=="" (or while a pre-existing autonomous wake is still finishing,
	// X5) before moving it to runningPromptId. Bind it to the slot holder's promptId
	// so it is never taken for a waiting wake.
	for _, e := range p.Entries {
		if e.ID == "" {
			continue
		}
		if e.ID == v.nativePromptID || r.isRecentlySettledNativePromptLocked(e.ID) {
			continue
		}
		if _, already := r.trackedQueue[e.ID]; already {
			continue
		}
		if isGrokSteerFallback(e.ID) {
			// Not recorded (fallbacks were never listed), but if Grok lists one, its
			// steer waits for it.
			r.markSteerFallbackQueuedLocked(e.Text)
		}
		preTurnWakeRunning := p.RunningPromptID == "" ||
			runningIsForeign ||
			(v.ignoredWakeID != "" && p.RunningPromptID == v.ignoredWakeID) ||
			(r.pendingNext != nil && p.RunningPromptID == r.pendingNext.PromptID)
		// A wake prompt Grok wrote itself is never the slot holder's own prompt.
		matchesActivePrompt := !isGrokWakePromptID(e.ID) && (len(p.Entries) == 1 || v.promptMatches(e.Text))
		if v.busy && v.nativePromptID == "" && preTurnWakeRunning && matchesActivePrompt {
			v.bindPrompt(e.ID)
			if runningIsForeign && startedFromQueue == nil && !isGrokSteerFallback(p.RunningPromptID) {
				v.ignoreWake(p.RunningPromptID)
			}
			continue
		}
		r.trackedQueue[e.ID] = trackedQueueItem{ID: e.ID, Text: e.Text}
	}

	// 2. Handle runningPromptId transitions (a wake that waited in the queue, or one
	// that started directly).
	lateTurnID, lateSteer := r.settleLateSteerFallbackLocked(p.RunningPromptID, p.RunningText)
	if p.RunningPromptID != "" {
		switch {
		case p.RunningPromptID != v.nativePromptID && r.isRecentlySettledNativePromptLocked(p.RunningPromptID):
			// Stale queue/changed for a prompt that was already settled (whether currently
			// idle or in a newer turn, rev5 #2 / R16). Never reopen it as pendingNext.

		case isGrokSteerFallback(p.RunningPromptID):
			// Grok runs a late steer as a turn of its own: seen running, it is that
			// steer's outcome now (claimed), even while the turn here is still
			// settling or a user prompt waits behind it (recording 33). It is never
			// taken for the user's prompt or ignored as a wake that raced a Send.
			if p.RunningPromptID == v.nativePromptID || (r.pendingNext != nil && r.pendingNext.PromptID == p.RunningPromptID) {
				break
			}
			next := grokWakeTurn(p.RunningPromptID, p.RunningText)
			if !r.claimSteerFallbackLocked(next) {
				next.Trigger = runtime.TriggerContinuation
			}
			if v.busy {
				r.deferNextLocked(next)
			} else {
				startNow = next
			}

		case v.busy && v.nativePromptID == "" && startedFromQueue != nil &&
			!isGrokWakePromptID(startedFromQueue.ID) &&
			(v.promptMatches(p.RunningText) || v.promptMatches(startedFromQueue.Text)):
			// The slot holder's own prompt, tracked while another entry waited with it
			// and its queue text could not be told apart then, now runs. The texts
			// compare as in the entries above (an attachment-only prompt shows no text).
			v.bindPrompt(p.RunningPromptID)

		case v.busy && v.ignoredWakeID != "" && p.RunningPromptID == v.ignoredWakeID && startedFromQueue == nil:
			// Pre-existing wake that was already running when user Send raced it (X5);
			// do not bind it to the user turn and do not queue it as pendingNext.

		case runningIsForeign && startedFromQueue == nil:
			// User Send won the race while Grok had already started an autonomous wake (X5 / rev5 #3).
			// Never bind a foreign autonomous promptId to the user's RPC-backed turn.
			// Wakes that waited in the queue (startedFromQueue != nil) fall through to
			// default so they become pendingNext.
			v.ignoreWake(p.RunningPromptID)

		case v.busy && v.nativePromptID == "" && startedFromQueue == nil:
			// First prompt ID observed for the currently running (or in-flight) user turn.
			v.bindPrompt(p.RunningPromptID)

		case v.busy && p.RunningPromptID == v.nativePromptID:
			// Still running the current turn; nothing to transition.

		default:
			// New prompt started (either while previous turn is still settling, or while idle).
			if v.busy && r.pendingNext != nil && r.pendingNext.PromptID == p.RunningPromptID {
				break
			}
			next := grokWakeTurn(p.RunningPromptID, p.RunningText)
			if next.Text == "" && startedFromQueue != nil {
				next.Text = startedFromQueue.Text
			}
			if v.busy {
				// The slot holder has not settled yet (or its Send is still in flight);
				// open the next turn when it settles so TurnEnded precedes TurnStarted.
				r.deferNextLocked(next)
			} else {
				startNow = next
			}
		}
	}
	// A Send refused for the entries Grok had queued is retried by RuntimeEnv on
	// the TurnEnded of the turn they start; entries that left without running
	// (Grok dropped them, e.g. with a cancelled turn) need the Idle signal instead.
	idleAgain := false
	if r.sendRefusedForAgentQueue && len(r.trackedQueue) == 0 {
		r.sendRefusedForAgentQueue = false
		idleAgain = startNow == nil && !r.inTurn && r.pendingUserTurn == nil && r.pendingNext == nil
	}
	if lateSteer != nil && r.steerSettledIdleLocked() {
		idleAgain = true
	}
	r.mu.Unlock()
	if lateSteer != nil {
		r.sendEventLocked(lateTurnID, "", "", func(m runtime.EventMeta) runtime.Event { return withEventMeta(lateSteer, m) })
	}
	if idleAgain && !r.eventsClosed {
		idle := true
		ev := runtime.SessionMetaEvent{EventMeta: runtime.EventMeta{Seq: r.eventSeq.Add(1), At: r.host.Now()}, Idle: &idle}
		select {
		case r.events <- ev:
		case <-r.stopCh:
		}
	}
	r.emitMu.Unlock()

	if startNow != nil {
		r.startPendingTurn(startNow)
	}
	r.emitSteerOutcomes(r.takeOwedSteerEvents())
}

// grokWakeTurn describes a prompt Grok started on its own: task-completed- and
// subagent-completed- prompts are background wakes (the suffix names the task);
// interject-fallback- runs a user's steer accepted too late for its turn (Trigger
// user, agent-initiated; see pendingInterjectSend);
// anything else (a scheduler or monitor firing, whatever its runningKind) is a
// scheduled wake.
func grokWakeTurn(promptID, text string) *pendingNextTurn {
	next := &pendingNextTurn{Trigger: runtime.TriggerScheduled, PromptID: promptID, Text: text}
	if strings.HasPrefix(promptID, grokSteerFallbackPrefix) {
		// The user's steer, run by Grok as a turn of its own (live, a steer claims
		// it; see claimSteerFallbackLocked).
		next.Trigger = runtime.TriggerUser
		return next
	}
	for _, prefix := range grokWakePrefixes {
		if id, ok := strings.CutPrefix(promptID, prefix); ok {
			next.Trigger = runtime.TriggerBackgroundWake
			next.TaskID = id
		}
	}
	return next
}

// grokInterjectionEcho is the notification Grok sends when it takes a steer.
const grokInterjectionEcho = "_x.ai/session/interjection"

// grokWakePrefixes name the prompts Grok writes itself when background work ends.
var grokWakePrefixes = []string{"task-completed-", "subagent-completed-"}

// grokSteerFallbackPrefix names the turn Grok runs for a steer it accepted after
// the model's last call in its turn (testdata/grok/28, 30).
const grokSteerFallbackPrefix = "interject-fallback-"

// isGrokWakePromptID reports a promptId of a prompt Grok wrote on its own: when a
// background task or subagent finished, or to run a late steer. Such a prompt is
// never a user's Send.
func isGrokWakePromptID(promptID string) bool {
	if strings.HasPrefix(promptID, grokSteerFallbackPrefix) {
		return true
	}
	for _, prefix := range grokWakePrefixes {
		if strings.HasPrefix(promptID, prefix) {
			return true
		}
	}
	return false
}

// matchesRunningPromptText reports whether Grok's runningText matches a prompt we sent,
// tolerating surrounding whitespace and truncation suffixes ("..." / "…") on long
// prompts.
func matchesRunningPromptText(sentText, runningText string) bool {
	if sentText == runningText {
		return true
	}
	sentText, runningText = strings.TrimSpace(sentText), strings.TrimSpace(runningText)
	if runningText == "" || sentText == "" {
		return false
	}
	if sentText == runningText {
		return true
	}
	for _, suffix := range []string{"...", "…"} {
		if trimmed, ok := strings.CutSuffix(runningText, suffix); ok && len(trimmed) >= 16 && strings.HasPrefix(sentText, trimmed) {
			return true
		}
	}
	return false
}

// handleScheduledTaskCreated tracks a Grok scheduler task (/loop, scheduler_create).
// Grok 1.0.77 keeps these on disk and re-announces them when a new process loads
// or resumes the session (recorded: re-announced, one catch-up fire, then every
// interval), but they only fire while a grok process runs the session: released,
// a 1-minute loop stops ticking until someone reopens it (one reason Grok declares
// IdleRelease=false). The task is tracked like an Agy schedule, until
// scheduled_task_deleted.
// Recorded frame: {sessionId, update:{sessionUpdate:"scheduled_task_created",
// task_id, prompt, human_schedule:"every 1 minute", next_fire_at}}.
func (f *grokFlavor) handleScheduledTaskCreated(r *acpRunner, params json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			TaskID        string `json:"task_id"`
			Prompt        string `json:"prompt"`
			HumanSchedule string `json:"human_schedule"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil || p.Update.TaskID == "" {
		return
	}
	if p.SessionID != "" && p.SessionID != r.ref.NativeID {
		return
	}
	r.mu.Lock()
	_, known := r.schedules[p.Update.TaskID]
	toolKey, pending := r.pendingSchedulerCreateLocked()
	r.mu.Unlock()
	if !known && pending {
		// The scheduler_create call in flight created this task (recorded order:
		// tool_call, scheduled_task_created, then the call's completed with the id).
		r.linkScheduleTask(toolKey, p.Update.TaskID)
		return
	}
	r.trackSchedule(p.Update.TaskID, "", 0, grokScheduleDescription(p.Update.HumanSchedule, p.Update.Prompt))
}

func grokScheduleDescription(schedule, prompt string) string {
	var parts []string
	if s := strings.TrimSpace(schedule); s != "" {
		parts = append(parts, s)
	}
	if line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n"); line != "" {
		parts = append(parts, line)
	}
	return boundString(strings.Join(parts, ": "), maxToolOutputBytes)
}

// ObserveSchedulerTool tracks Grok's scheduler tools from the tool calls as well as
// from the scheduled_task_* notifications, so a schedule is tracked even if
// a notification is missed. Recorded (grok 1.0.77):
//   - scheduler_create: tool_call {title "scheduler_create", rawInput {interval,
//     prompt, fire_immediately}}, then (before it completes) scheduled_task_created,
//     then tool_call_update completed {rawOutput {type "SchedulerCreate", id}}.
//     A rawInput task_id modifies an existing task instead of creating one.
//   - scheduler_delete: rawInput {task_id}; completed {rawOutput {type
//     "SchedulerDelete", success}}, after scheduled_task_deleted.
//
// A scheduler_create whose task cannot be identified stays tracked (pitfall 18).
func (f *grokFlavor) ObserveSchedulerTool(r *acpRunner, u toolCallPayload) bool {
	r.mu.Lock()
	st, tracked := r.schedules[u.ToolCallID]
	delTask, deleting := r.schedulerDeletes[u.ToolCallID]
	r.mu.Unlock()
	if tracked && st.PendingTask {
		switch u.Status {
		case "failed":
			r.finishSchedule(u.ToolCallID, "failed")
		case "completed":
			var out struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			}
			if json.Unmarshal(u.RawOutput, &out) == nil && out.ID != "" {
				r.linkScheduleTask(u.ToolCallID, out.ID)
			}
		}
		return true
	}
	if deleting {
		if u.Status == "completed" || u.Status == "failed" {
			r.mu.Lock()
			delete(r.schedulerDeletes, u.ToolCallID)
			r.mu.Unlock()
			var out struct {
				Success *bool `json:"success"`
			}
			if u.Status == "completed" && json.Unmarshal(u.RawOutput, &out) == nil && out.Success != nil && *out.Success {
				r.finishSchedule(delTask, "stopped")
			}
		}
		return true
	}
	var in struct {
		TaskID   *string `json:"task_id"`
		Interval string  `json:"interval"`
		Prompt   string  `json:"prompt"`
	}
	_ = json.Unmarshal(u.RawInput, &in)
	switch u.toolName() {
	case "scheduler_create":
		if u.Status == "failed" || (in.TaskID != nil && *in.TaskID != "") {
			return true
		}
		desc := "scheduler_create"
		if in.Interval != "" || in.Prompt != "" {
			desc = grokScheduleDescription("every "+in.Interval, in.Prompt)
		}
		r.trackScheduleEntry(scheduleState{ID: u.ToolCallID, PendingTask: true}, u.ToolCallID, desc)
		return true
	case "scheduler_delete":
		if in.TaskID != nil && *in.TaskID != "" {
			r.mu.Lock()
			if r.schedulerDeletes == nil {
				r.schedulerDeletes = map[string]string{}
			}
			r.schedulerDeletes[u.ToolCallID] = *in.TaskID
			r.mu.Unlock()
		}
		return true
	}
	return false
}

// handleScheduledTaskDeleted ends a scheduler task. Recorded (grok 1.0.77) after
// scheduler_delete: {sessionId, update:{sessionUpdate:"scheduled_task_deleted",
// task_id, reason:"deleted"}}; no ticks follow and a reopened process does not
// re-announce it. Grok also expires tasks 7 days after creation (reason not
// recorded; any reason ends tracking).
func (f *grokFlavor) handleScheduledTaskDeleted(r *acpRunner, params json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			TaskID string `json:"task_id"`
			Reason string `json:"reason"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil || p.Update.TaskID == "" {
		return
	}
	if p.SessionID != "" && p.SessionID != r.ref.NativeID {
		return
	}
	state := "stopped"
	if p.Update.Reason == "expired" {
		state = "completed"
	}
	r.finishSchedule(p.Update.TaskID, state)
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
				// Signal names what ended the task early; "session_restart" when the
				// grok process that ran it went away (reported by the next process).
				Signal string `json:"signal"`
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
	summary := ""
	if isCompleted {
		switch {
		case p.Update.Snapshot != nil && p.Update.Snapshot.Signal != "":
			// Killed, not finished: e.g. a background command whose grok process
			// went away (grok 1.0.77 reports signal "session_restart" on reopen).
			state = "stopped"
			isErr = true
			summary = "ended by " + p.Update.Snapshot.Signal
		case isErr:
			state = "failed"
		default:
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
		Summary:     summary,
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
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.NoticeEvent{
					EventMeta:  m,
					NoticeKind: "compacted",
					Text:       fmt.Sprintf("Compacted context (%d -> %d tokens)", u.TokensBefore, u.TokensAfter),
					Compaction: &runtime.Compaction{
						TokensBefore: u.TokensBefore,
						TokensAfter:  u.TokensAfter,
					},
				}
			})
		}
		return true

	case "image_dropped":
		var u struct {
			Notes []string `json:"notes"`
		}
		if json.Unmarshal(env.Update, &u) == nil {
			text := strings.Join(u.Notes, "; ")
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.NoticeEvent{
					EventMeta:  m,
					NoticeKind: "warning",
					IsError:    true,
					Text:       text,
				}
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
			r.emit(func(m runtime.EventMeta) runtime.Event {
				return runtime.SessionMetaEvent{
					EventMeta: m,
					Model:     u.ModelID,
					Effort:    u.ReasoningEffort,
				}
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
			status := mapStopReason(u.StopReason)
			var usage *runtime.TurnUsage
			if u.Usage != nil {
				usage = f.convertGrokUsage(r, *u.Usage, 0)
			}
			r.mu.Lock()
			matches := r.inTurn && !r.turnExpectsRPC &&
				(r.activeNativePromptID == "" || u.PromptID == r.activeNativePromptID) &&
				(u.PromptID == "" || !r.isRecentlySettledNativePromptLocked(u.PromptID))
			// Only record early completion when a pendingNext turn is waiting to open
			// and promptId is not the currently active turn (prevents checkpoint bloat, Y2).
			if !matches && u.PromptID != "" && u.PromptID != r.slotPromptIDLocked() {
				if r.pendingNext != nil && r.pendingNext.PromptID == u.PromptID {
					r.recordCompletedNativePromptLocked(u.PromptID, status)
				} else {
					r.recordRecentlySettledNativePromptLocked(u.PromptID)
				}
			}
			r.mu.Unlock()
			if matches {
				r.settleTurn(status, usage, nil)
			}
		}
		return true
	}

	// Unrecognized _x.ai/session_notification subtype: emit visible RawEvent (Rule 1).
	rawType := "acp:x.ai/session_notification/" + hdr.SessionUpdate
	payload := append([]byte(nil), env.Update...)
	r.emitForSession(env.SessionID, func(m runtime.EventMeta) runtime.Event {
		return runtime.NewRawEvent(m, rawType, rawSummary(hdr.SessionUpdate, "session_notification"), payload)
	})
	return true
}

// HandleToolUpdate handles Grok's streaming Bash updates, suppressing the spurious
// exit_code=0 emitted while status=="in_progress" (Report §6).
func (f *grokFlavor) HandleToolUpdate(r *acpRunner, sessionID string, u toolCallPayload) bool {
	if u.Status != "in_progress" {
		return false
	}
	// Stream incremental command output as ToolOutputDeltaEvent without completing the tool.
	text, _ := extractToolOutput(u)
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
			r.emitForSession(sessionID, func(m runtime.EventMeta) runtime.Event {
				return runtime.ToolOutputDeltaEvent{
					EventMeta: m,
					ToolUseID: u.ToolCallID,
					Stream:    runtime.StreamStdout,
					Delta:     delta,
				}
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
