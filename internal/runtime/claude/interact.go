package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// pendingIx is a can_use_tool request waiting for a person. It is part of sessState so
// a card opened before a daemon restart can still be answered after Attach.
type pendingIx struct {
	ID          string                  `json:"id"`
	RequestID   string                  `json:"request_id"`
	Kind        runtime.InteractionKind `json:"kind"`
	ToolName    string                  `json:"tool_name"`
	ToolUseID   string                  `json:"tool_use_id,omitempty"`
	Input       json.RawMessage         `json:"input,omitempty"`
	Suggestions json.RawMessage         `json:"suggestions,omitempty"`
	Questions   []string                `json:"questions,omitempty"`
	Modes       []string                `json:"modes,omitempty"`
	Survives    bool                    `json:"survives,omitempty"`
}

// permissionSuggestion is one entry of can_use_tool's permission_suggestions, which the
// "always" option passes back unchanged as updatedPermissions (decision A-Cl-3).
type permissionSuggestion struct {
	Type        string   `json:"type"`
	Destination string   `json:"destination"`
	Behavior    string   `json:"behavior"`
	Mode        string   `json:"mode"`
	Directories []string `json:"directories"`
	Rules       []struct {
		ToolName    string `json:"toolName"`
		RuleContent string `json:"ruleContent"`
	} `json:"rules"`
}

const (
	optAllow       = "allow"
	optAllowAlways = "allow_always"
	optDeny        = "deny"
)

func (r *runner) handleControlRequest(l line, raw []byte, at time.Time) ([]runtime.Event, [][]byte) {
	var head struct {
		Subtype string `json:"subtype"`
	}
	_ = json.Unmarshal(l.Request, &head)
	switch head.Subtype {
	case "can_use_tool":
		var req canUseTool
		if err := json.Unmarshal(l.Request, &req); err != nil {
			return []runtime.Event{runtime.NewRawEvent(r.meta(at, ""), "claude:control_request/can_use_tool", "malformed permission request", raw)},
				[][]byte{controlErrorLine(l.RequestID, "malformed can_use_tool request")}
		}
		evs := r.ensureAutoTurnLocked(at, "", "")
		return append(evs, r.openInteractionLocked(l, req, at)), nil
	case "hook_callback":
		// Bonfire registers no hooks; answer so the CLI never waits on us.
		return nil, [][]byte{controlSuccessLine(l.RequestID, map[string]any{})}
	}
	ev := runtime.NewRawEvent(r.meta(at, ""), "claude:control_request/"+head.Subtype, "request Bonfire does not handle", raw)
	return []runtime.Event{ev}, [][]byte{controlErrorLine(l.RequestID, "unsupported by Bonfire: "+head.Subtype)}
}

func (r *runner) openInteractionLocked(l line, req canUseTool, at time.Time) runtime.Event {
	nativeKey := firstNonEmpty(req.ToolUseID, l.RequestID)
	id := runtime.InteractionID(r.s.Ref.SessionID(), r.holderID, nativeKey)
	p := &pendingIx{ID: id, RequestID: l.RequestID, ToolName: req.ToolName, ToolUseID: req.ToolUseID, Input: req.Input}
	ev := runtime.InteractionOpenedEvent{
		EventMeta:       r.meta(at, ""),
		ID:              id,
		NativeRequestID: l.RequestID,
		ToolUseID:       req.ToolUseID,
	}
	in := parseToolInput(req.Input)
	switch req.ToolName {
	case "AskUserQuestion":
		p.Kind = runtime.InteractionQuestion
		ev.Kind = p.Kind
		ev.Questions, p.Questions = questionsFrom(req.Input)
		ev.Title = "Claude 有问题要问你"
		if len(ev.Questions) > 0 && ev.Questions[0].Header != "" {
			ev.Title = ev.Questions[0].Header
		}
	case "ExitPlanMode":
		p.Kind = runtime.InteractionPlan
		ev.Kind = p.Kind
		modes := slices.DeleteFunc(slices.Clone(r.s.Caps.PermissionModes), func(m string) bool {
			return m == "plan" || (m == "bypassPermissions" && !r.s.AllowBypass)
		})
		p.Modes = modes
		var plan struct {
			Plan         string `json:"plan"`
			PlanFilePath string `json:"planFilePath"`
		}
		_ = json.Unmarshal(req.Input, &plan)
		ev.Title = "计划待批准"
		ev.Plan = &runtime.PlanReview{Markdown: plan.Plan, PlanFilePath: plan.PlanFilePath, AllowModeSwitch: true, AllowedModes: modes}
	default:
		p.Kind = runtime.InteractionPermission
		ev.Kind = p.Kind
		p.Suggestions = req.PermissionSuggestions
		ev.Title = firstNonEmpty(req.DisplayName, req.ToolName)
		ev.Permission = &runtime.PermissionReq{
			ToolName:           req.ToolName,
			Summary:            firstNonEmpty(req.Description, toolSummary(req.ToolName, in, r.cwd)),
			Input:              string(req.Input),
			Reason:             req.DecisionReason,
			Options:            permissionOptions(req.PermissionSuggestions),
			AllowRejectMessage: true,
		}
	}
	r.s.Pending[id] = p
	return ev
}

func questionsFrom(input json.RawMessage) ([]runtime.Question, []string) {
	var in struct {
		Questions []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
				Preview     string `json:"preview"`
			} `json:"options"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(input, &in)
	qs := make([]runtime.Question, 0, len(in.Questions))
	texts := make([]string, 0, len(in.Questions))
	for i, q := range in.Questions {
		rq := runtime.Question{ID: fmt.Sprintf("q%d", i), Header: q.Header, Question: q.Question, MultiSelect: q.MultiSelect, AllowCustom: true}
		for _, o := range q.Options {
			rq.Options = append(rq.Options, runtime.QuestionOption{Value: o.Label, Label: o.Label, Description: o.Description, Preview: o.Preview})
		}
		qs = append(qs, rq)
		texts = append(texts, q.Question)
	}
	return qs, texts
}

// permissionOptions offers what the terminal offers: allow once, the CLI's own
// suggestions as one lasting answer (when it made any), and deny.
func permissionOptions(raw json.RawMessage) []runtime.PermissionOption {
	opts := []runtime.PermissionOption{{ID: optAllow, Label: "允许", Kind: runtime.PermAllowOnce}}
	var sugs []permissionSuggestion
	_ = json.Unmarshal(raw, &sugs)
	if len(sugs) > 0 {
		kind := runtime.PermAllowSession
		for _, s := range sugs {
			if s.Destination != "session" {
				kind = runtime.PermAllowAlways
			}
		}
		opts = append(opts, runtime.PermissionOption{
			ID:         optAllowAlways,
			Label:      alwaysLabel(sugs),
			Kind:       kind,
			ScopeNote:  scopeNote(sugs),
			NativeData: append(json.RawMessage(nil), raw...),
		})
	}
	return append(opts, runtime.PermissionOption{ID: optDeny, Label: "拒绝", Kind: runtime.PermDenyOnce})
}

func alwaysLabel(sugs []permissionSuggestion) string {
	s := sugs[0]
	if s.Type == "setMode" && s.Mode == "acceptEdits" {
		return "允许，本次会话自动接受编辑"
	}
	if s.Type == "setMode" {
		return "允许，本次会话切到 " + s.Mode
	}
	switch s.Destination {
	case "session":
		return "本次会话都允许"
	case "localSettings":
		return "以后都允许（写进本项目的本机设置）"
	case "projectSettings":
		return "以后都允许（写进项目设置）"
	case "userSettings":
		return "以后都允许（写进用户设置）"
	}
	return "以后都允许"
}

func scopeNote(sugs []permissionSuggestion) string {
	var parts []string
	for _, s := range sugs {
		switch s.Type {
		case "addRules", "replaceRules":
			for _, rule := range s.Rules {
				if rule.RuleContent != "" {
					parts = append(parts, rule.ToolName+"("+rule.RuleContent+")")
				} else {
					parts = append(parts, rule.ToolName)
				}
			}
		case "setMode":
			parts = append(parts, "mode "+s.Mode)
		case "addDirectories":
			parts = append(parts, "dirs "+strings.Join(s.Directories, ", "))
		}
		switch s.Destination {
		case "localSettings":
			parts = append(parts, "→ .claude/settings.local.json")
		case "projectSettings":
			parts = append(parts, "→ .claude/settings.json")
		case "userSettings":
			parts = append(parts, "→ ~/.claude/settings.json")
		}
	}
	return strings.Join(parts, " ")
}

func (r *runner) Respond(ctx context.Context, interactionID string, res runtime.Resolution) error {
	switch res.Kind {
	case runtime.InteractionPermission, runtime.InteractionQuestion, runtime.InteractionPlan:
	default:
		return runtime.ErrUnsupported
	}
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.mu.Lock()
	p := r.s.Pending[interactionID]
	if p == nil || r.exitInfo != nil {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	if p.Kind != res.Kind {
		r.mu.Unlock()
		return fmt.Errorf("claude: answer kind %q for a %q card: %w", res.Kind, p.Kind, runtime.ErrInvalidOption)
	}
	body, err := responseBody(p, res)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	delete(r.s.Pending, interactionID)
	r.mu.Unlock()

	if err := r.tr.Write(ctx, controlSuccessLine(p.RequestID, body)); err != nil {
		r.mu.Lock()
		r.s.Pending[interactionID] = p
		r.mu.Unlock()
		return err
	}
	r.mu.Lock()
	ev := runtime.InteractionClosedEvent{EventMeta: r.meta(r.host.Now(), ""), ID: interactionID, Reason: runtime.IxResolved}
	r.mu.Unlock()
	r.deliver([]runtime.Event{ev})
	return nil
}

func rawOrEmptyObject(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage(`{}`)
	}
	return b
}

func deny(message string, interrupt bool) map[string]any {
	return map[string]any{"behavior": "deny", "message": message, "interrupt": interrupt}
}

func responseBody(p *pendingIx, res runtime.Resolution) (map[string]any, error) {
	input := rawOrEmptyObject(p.Input)
	switch p.Kind {
	case runtime.InteractionPermission:
		d := res.Permission
		if d == nil {
			return nil, fmt.Errorf("claude: permission answer without a decision: %w", runtime.ErrInvalidOption)
		}
		switch d.OptionID {
		case optAllow:
			return map[string]any{"behavior": "allow", "updatedInput": input}, nil
		case optAllowAlways:
			if len(p.Suggestions) == 0 {
				return nil, fmt.Errorf("claude: no lasting permission was offered: %w", runtime.ErrInvalidOption)
			}
			return map[string]any{"behavior": "allow", "updatedInput": input, "updatedPermissions": p.Suggestions}, nil
		case optDeny:
			msg := "The user denied this tool use."
			if strings.TrimSpace(d.Message) != "" {
				msg = "The user denied this tool use and said: " + d.Message
			}
			return deny(msg, false), nil
		}
		return nil, fmt.Errorf("claude: unknown permission option %q: %w", d.OptionID, runtime.ErrInvalidOption)
	case runtime.InteractionQuestion:
		answers := map[string]string{}
		for i, q := range p.Questions {
			for _, a := range res.Answers {
				if a.QuestionID != fmt.Sprintf("q%d", i) && (a.Question == "" || a.Question != q) {
					continue
				}
				parts := slices.Clone(a.Selected)
				if t := strings.TrimSpace(a.Text); t != "" {
					parts = append(parts, t)
				}
				if len(parts) > 0 {
					// multi-select answers are comma-separated, as in the terminal
					answers[q] = strings.Join(parts, ", ")
				}
			}
		}
		if len(answers) == 0 {
			return deny("The user declined to answer.", false), nil
		}
		var obj map[string]any
		if err := json.Unmarshal(input, &obj); err != nil || obj == nil {
			obj = map[string]any{}
		}
		obj["answers"] = answers
		return map[string]any{"behavior": "allow", "updatedInput": obj}, nil
	case runtime.InteractionPlan:
		d := res.Plan
		if d == nil {
			return nil, fmt.Errorf("claude: plan answer without a decision: %w", runtime.ErrInvalidOption)
		}
		switch d.Action {
		case runtime.PlanApprove:
			mode := firstNonEmpty(d.Mode, "default")
			if !slices.Contains(p.Modes, mode) {
				return nil, fmt.Errorf("claude: mode %q not allowed after the plan: %w", mode, runtime.ErrInvalidOption)
			}
			// One write: approve and leave plan mode together (measured on 2.1.325).
			return map[string]any{
				"behavior":           "allow",
				"updatedInput":       input,
				"updatedPermissions": []map[string]any{{"type": "setMode", "mode": mode, "destination": "session"}},
			}, nil
		case runtime.PlanRevise:
			return deny(firstNonEmpty(strings.TrimSpace(d.Feedback), "The user wants the plan revised. Keep planning."), false), nil
		case runtime.PlanAbandon:
			return deny(firstNonEmpty(strings.TrimSpace(d.Feedback), "The user rejected the plan."), true), nil
		}
		return nil, fmt.Errorf("claude: unknown plan action %q: %w", d.Action, runtime.ErrInvalidOption)
	}
	return nil, runtime.ErrUnsupported
}
