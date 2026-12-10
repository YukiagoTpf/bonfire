package claude

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// pendingIx is a can_use_tool request waiting for a person. It is part of sessState and
// holds everything needed to show the card again and answer it after a daemon restart.
type pendingIx struct {
	ID          string                  `json:"id"`
	Opened      uint64                  `json:"opened"` // event Seq of the first opening, for ordering
	RequestID   string                  `json:"request_id"`
	Kind        runtime.InteractionKind `json:"kind"`
	ToolName    string                  `json:"tool_name"`
	DisplayName string                  `json:"display_name,omitempty"`
	Description string                  `json:"description,omitempty"`
	Reason      string                  `json:"reason,omitempty"`
	ToolUseID   string                  `json:"tool_use_id,omitempty"`
	AgentID     string                  `json:"agent_id,omitempty"` // subagent (= its task id) that asked
	Input       json.RawMessage         `json:"input,omitempty"`
	Suggestions json.RawMessage         `json:"suggestions,omitempty"`
	Questions   []string                `json:"questions,omitempty"`
	Modes       []string                `json:"modes,omitempty"`
	Survives    bool                    `json:"survives,omitempty"` // opened outside any turn

	// resolving is set while Respond writes the answer; a failed write clears it.
	resolving bool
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
	// One card per request: the CLI may ask more than once for the same tool call.
	nativeKey := l.RequestID
	p := &pendingIx{
		ID:        runtime.InteractionID(r.s.Ref.SessionID(), r.holderID, nativeKey),
		RequestID: l.RequestID, ToolName: req.ToolName, DisplayName: req.DisplayName,
		Description: req.Description, Reason: req.DecisionReason, ToolUseID: req.ToolUseID, Input: req.Input,
		AgentID: req.AgentID,
		// A request outside any turn belongs to work that goes on without one; a
		// background subagent's requests also outlive the turn (survivesLocked).
		Survives: r.s.Turn == nil,
	}
	switch req.ToolName {
	case "AskUserQuestion":
		p.Kind = runtime.InteractionQuestion
		_, p.Questions = questionsFrom(req.Input)
	case "ExitPlanMode":
		p.Kind = runtime.InteractionPlan
		p.Modes = slices.DeleteFunc(slices.Clone(r.s.Caps.PermissionModes), func(m string) bool {
			return m == "plan" || (m == "bypassPermissions" && !r.s.AllowBypass)
		})
	default:
		p.Kind = runtime.InteractionPermission
		p.Suggestions = req.PermissionSuggestions
	}
	ev := r.openedEventLocked(p, at)
	p.Opened = ev.Seq
	r.s.Pending[p.ID] = p
	return ev
}

// openedEventLocked builds a card from its pending record, both when it first opens and
// when it is shown again after Attach (adapter pitfall 14).
func (r *runner) openedEventLocked(p *pendingIx, at time.Time) runtime.InteractionOpenedEvent {
	ev := runtime.InteractionOpenedEvent{
		EventMeta:       r.meta(at, ""),
		ID:              p.ID,
		NativeRequestID: p.RequestID,
		ToolUseID:       p.ToolUseID,
		Kind:            p.Kind,
		SurvivesTurnEnd: r.survivesLocked(p),
	}
	switch p.Kind {
	case runtime.InteractionQuestion:
		ev.Questions, _ = questionsFrom(p.Input)
		ev.Title = "Claude 有问题要问你"
		if len(ev.Questions) > 0 && ev.Questions[0].Header != "" {
			ev.Title = ev.Questions[0].Header
		}
	case runtime.InteractionPlan:
		var plan struct {
			Plan         string `json:"plan"`
			PlanFilePath string `json:"planFilePath"`
		}
		_ = json.Unmarshal(p.Input, &plan)
		ev.Title = "计划待批准"
		ev.Plan = &runtime.PlanReview{Markdown: plan.Plan, PlanFilePath: plan.PlanFilePath, AllowModeSwitch: true, AllowedModes: slices.Clone(p.Modes)}
	default:
		ev.Title = firstNonEmpty(p.DisplayName, p.ToolName)
		// The summary is what will run (the command, the file): the agent's
		// description of it is its words, so it goes with the reason. A card
		// must never show "Clean the build" for rm -rf.
		summary := firstNonEmpty(toolSummary(p.ToolName, parseToolInput(p.Input), r.cwd), p.Description)
		reason := p.Reason
		if d := strings.TrimSpace(p.Description); d != "" && d != summary {
			reason = d
			if p.Reason != "" {
				reason += " (" + p.Reason + ")"
			}
		}
		ev.Permission = &runtime.PermissionReq{
			ToolName:           p.ToolName,
			Summary:            summary,
			Input:              string(p.Input),
			Reason:             reason,
			Options:            permissionOptions(p.Suggestions),
			AllowRejectMessage: true,
		}
	}
	return ev
}

// reopenPendingLocked shows every card still waiting after Attach again, with the same
// ids, in the order they first opened.
func (r *runner) reopenPendingLocked(at time.Time) []runtime.Event {
	// Older checkpoints can contain both a permission request and the task
	// that ran past it. Close it for consumers that already recorded the card.
	var evs []runtime.Event
	if r.s.PermissionMode == "bypassPermissions" {
		executing := make(map[string]bool, len(r.s.Tasks))
		for _, t := range r.s.Tasks {
			if t.TaskType == "local_bash" && t.Running && t.Task.ToolUseID != "" {
				executing[t.Task.ToolUseID] = true
			}
		}
		evs = r.closeCardsLocked(at, runtime.IxAnsweredLocally, func(p *pendingIx) bool {
			return p.Kind == runtime.InteractionPermission && p.AgentID == "" && executing[p.ToolUseID]
		})
	}
	ps := make([]*pendingIx, 0, len(r.s.Pending))
	for _, p := range r.s.Pending {
		ps = append(ps, p)
	}
	slices.SortFunc(ps, func(a, b *pendingIx) int {
		return cmp.Or(cmp.Compare(a.Opened, b.Opened), strings.Compare(a.ID, b.ID))
	})
	for _, p := range ps {
		evs = append(evs, r.openedEventLocked(p, at))
	}
	return evs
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
	// Cancel with an answer or decision is refused before anything is written; the
	// card stays open (contract: Resolution.CheckCancel).
	if err := res.CheckCancel(); err != nil {
		return fmt.Errorf("claude: cancel with an answer: %w", err)
	}
	switch res.Kind {
	case runtime.InteractionPermission, runtime.InteractionQuestion, runtime.InteractionPlan:
	default:
		return runtime.ErrUnsupported
	}
	// emitMu is held across the write so the CLI's reaction to the answer is read only
	// after the card's closing event.
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.mu.Lock()
	p := r.s.Pending[interactionID]
	if p == nil || p.resolving || r.goneLocked() {
		r.mu.Unlock()
		return runtime.ErrInteractionExpired
	}
	if p.Kind != res.Kind {
		r.mu.Unlock()
		return fmt.Errorf("claude: answer kind %q for a %q card: %w", res.Kind, p.Kind, runtime.ErrInvalidOption)
	}
	body, err := responseBody(p, res, r.s.QuestionDismiss)
	if err == nil && p.ToolUseID != "" {
		// With the tool call named, Claude Code drops a second answer for it ("Ignoring
		// duplicate control_response for already-resolved toolUseID"): a card answered
		// just before a restart can show again until its tool result arrives, and
		// answering it twice is harmless.
		body["toolUseID"] = p.ToolUseID
	}
	if err != nil {
		r.mu.Unlock()
		return err
	}
	// The card stays pending until the answer is written, so a state saved meanwhile
	// still shows it after a restart; a failed write leaves it open for another try.
	p.resolving = true
	r.mu.Unlock()

	werr := r.tr.Write(ctx, controlSuccessLine(p.RequestID, body))
	r.mu.Lock()
	p.resolving = false
	var evs []runtime.Event
	if werr == nil && r.s.Pending[interactionID] == p {
		delete(r.s.Pending, interactionID)
		reason := runtime.IxResolved
		if res.Cancel {
			reason = runtime.IxCancelled // dismissed without an answer
		}
		evs = append(evs, runtime.InteractionClosedEvent{EventMeta: r.meta(r.host.Now(), ""), ID: interactionID, Reason: reason})
	}
	r.mu.Unlock()
	r.deliver(evs)
	r.dispatched()
	return werr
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

// dismissedAnswer is what the model reads for a question the user closed unanswered.
const dismissedAnswer = "The user closed this question without answering."

func responseBody(p *pendingIx, res runtime.Resolution, dismissable bool) (map[string]any, error) {
	input := rawOrEmptyObject(p.Input)
	if res.Cancel {
		return cancelBody(p, input, dismissable)
	}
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

// cancelBody closes a question without an answer, the way Claude Code 2.1.325 records a
// dismissed card: an allowed AskUserQuestion whose annotations mark every question
// unanswered ("dismissed", which the tool result echoes) and whose answers carry the
// text the model reads. Only a CLI that advertises ask_user_question_unanswered_v1 takes
// the mark (an older strict host refuses the whole answer). Permission and plan cards
// carry their own refusal (deny, PlanAbandon) and take no Cancel.
func cancelBody(p *pendingIx, input json.RawMessage, dismissable bool) (map[string]any, error) {
	if p.Kind != runtime.InteractionQuestion {
		return nil, fmt.Errorf("claude: a %q card is closed with its own answer, not Cancel: %w", p.Kind, runtime.ErrInvalidOption)
	}
	if !dismissable {
		return nil, fmt.Errorf("claude: this Claude Code cannot mark a question unanswered: %w", runtime.ErrUnsupported)
	}
	var obj map[string]any
	if err := json.Unmarshal(input, &obj); err != nil || obj == nil {
		obj = map[string]any{}
	}
	answers := map[string]string{}
	notes := map[string]any{}
	for _, q := range p.Questions {
		answers[q] = dismissedAnswer
		notes[q] = map[string]any{"unanswered": "dismissed"}
	}
	obj["answers"], obj["annotations"] = answers, notes
	return map[string]any{"behavior": "allow", "updatedInput": obj}, nil
}
