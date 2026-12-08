package claude

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/danger"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Hook events Bonfire registers for (docs/architecture.md §8.2).
const (
	EventPreToolUse        = "PreToolUse"
	EventPermissionRequest = "PermissionRequest"
	EventSessionStart      = "SessionStart"
	EventUserPromptSubmit  = "UserPromptSubmit"
	EventStop              = "Stop"
	EventNotification      = "Notification"
)

const (
	toolAskUserQuestion = "AskUserQuestion"
	toolExitPlanMode    = "ExitPlanMode"
	// Blocking hooks wait for a remote answer; the daemon releases them
	// earlier (timeout, hand back, answered on the computer).
	blockingTimeoutSec = 86400
	reportTimeoutSec   = 10
)

// HookSettings returns the JSON for `claude --settings`, scoped to one
// process. hookCmd is the command prefix that runs `bonfire hook`, e.g.
// `"/usr/local/bin/bonfire" hook --agent claude --event`.
func HookSettings(hookCmd string) ([]byte, error) { return hookSettings(hookCmd, false) }

// hookSettings is HookSettings, with bypass also without the dialog before
// bypassPermissions mode (bypassSettingsFile).
func hookSettings(hookCmd string, bypass bool) ([]byte, error) {
	h := func(event string, timeout int) []map[string]any {
		return []map[string]any{{"type": "command", "command": hookCmd + " " + event, "timeout": timeout}}
	}
	settings := map[string]any{"hooks": map[string]any{
		EventPreToolUse:        []map[string]any{{"matcher": toolAskUserQuestion, "hooks": h(EventPreToolUse, blockingTimeoutSec)}},
		EventPermissionRequest: []map[string]any{{"matcher": "*", "hooks": h(EventPermissionRequest, blockingTimeoutSec)}},
		EventSessionStart:      []map[string]any{{"hooks": h(EventSessionStart, reportTimeoutSec)}},
		EventUserPromptSubmit:  []map[string]any{{"hooks": h(EventUserPromptSubmit, reportTimeoutSec)}},
		EventStop:              []map[string]any{{"hooks": h(EventStop, reportTimeoutSec)}},
		EventNotification:      []map[string]any{{"hooks": h(EventNotification, reportTimeoutSec)}},
	}}
	if bypass {
		settings["skipDangerousModePermissionPrompt"] = true
	}
	return json.Marshal(settings)
}

// HookInput is what Claude Code passes to a hook on stdin.
type HookInput struct {
	Event          string          `json:"hook_event_name"`
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	Cwd            string          `json:"cwd"`
	PermissionMode string          `json:"permission_mode"`
	ToolName       string          `json:"tool_name"`
	ToolInput      json.RawMessage `json:"tool_input"`
	ToolUseID      string          `json:"tool_use_id"`
	Suggestions    json.RawMessage `json:"permission_suggestions"`
	// SessionStart: startup, resume, clear, compact, fork.
	Source string `json:"source"`
}

// DecodeHook parses a hook's stdin.
func DecodeHook(raw []byte) (*HookInput, error) {
	var in HookInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("claude hook input: %w", err)
	}
	return &in, nil
}

// NeedsAnswer reports whether the hook waits for a human decision.
func (in *HookInput) NeedsAnswer() bool {
	switch in.Event {
	case EventPreToolUse:
		return in.ToolName == toolAskUserQuestion
	case EventPermissionRequest:
		return true
	}
	return false
}

// Interaction builds the card for a hook that needs an answer. attempt is the
// hook process's own id; it keeps PermissionRequest ids unique because
// Claude does not pass a tool_use_id there.
func (in *HookInput) Interaction(ref *pb.SessionRef, attempt string) *pb.Interaction {
	key := in.ToolUseID
	if key == "" {
		key = attempt
	}
	it := &pb.Interaction{
		Id:      interactionID(in.SessionID, in.Event, in.ToolName, key),
		Session: ref,
		Via:     pb.InteractionVia_INTERACTION_VIA_HOOK,
		State:   pb.InteractionState_INTERACTION_STATE_PENDING,
	}
	switch {
	case in.Event == EventPreToolUse && in.ToolName == toolAskUserQuestion:
		qs := askQuestions(in.ToolInput)
		if len(qs.Questions) > 0 {
			it.Title = qs.Questions[0].Question
		}
		it.Content = &pb.Interaction_Question{Question: qs}
	case in.ToolName == toolExitPlanMode:
		var p struct {
			Plan string `json:"plan"`
		}
		json.Unmarshal(in.ToolInput, &p)
		it.Title = firstLine(p.Plan)
		it.Content = &pb.Interaction_Plan{Plan: &pb.PlanReview{PlanMarkdown: p.Plan}}
	default:
		summary := toolSummary(in.ToolName, in.ToolInput)
		it.Title = in.ToolName
		if summary != "" {
			it.Title += ": " + summary
		}
		p := &pb.PermissionRequest{
			ToolName: in.ToolName,
			Summary:  summary,
			Input:    compactJSON(in.ToolInput),
			Scopes:   []pb.PermissionScope{pb.PermissionScope_PERMISSION_SCOPE_ONCE, pb.PermissionScope_PERMISSION_SCOPE_SESSION},
		}
		danger.Fill(p, "")
		it.Content = &pb.Interaction_Permission{Permission: p}
	}
	return it
}

func interactionID(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "ix_" + hex.EncodeToString(h[:12])
}

// EncodeResolution turns an answer into the hook's stdout. A nil result
// means "print nothing": Claude then shows its own dialog in the terminal.
func (in *HookInput) EncodeResolution(r *pb.Resolution) ([]byte, error) {
	switch d := r.GetDecision().(type) {
	case *pb.Resolution_HandBack:
		return nil, nil
	case *pb.Resolution_Answers:
		if in.Event != EventPreToolUse || in.ToolName != toolAskUserQuestion {
			return nil, fmt.Errorf("answers for %s/%s", in.Event, in.ToolName)
		}
		input := map[string]any{}
		if err := json.Unmarshal(in.ToolInput, &input); err != nil {
			return nil, err
		}
		answers := map[string]string{}
		annotations := map[string]questionAnnotation{}
		questions := make(map[string]*pb.Question)
		for _, q := range askQuestions(in.ToolInput).GetQuestions() {
			questions[q.GetQuestion()] = q
		}
		for _, a := range d.Answers.GetAnswers() {
			question := a.GetQuestion()
			note := strings.TrimSpace(a.GetText())
			if q := questions[question]; hasPreviews(q) {
				labels := a.GetSelected()
				if len(labels) == 0 {
					return nil, errWordsAlone(q)
				}
				i := slices.IndexFunc(q.GetOptions(), func(o *pb.QuestionOption) bool { return o.GetLabel() == labels[0] })
				if len(labels) != 1 || i < 0 {
					return nil, fmt.Errorf("%w: %q takes one of its options", agent.ErrNoSuchOption, question)
				}
				answers[question] = labels[0]
				preview := q.GetOptions()[i].GetPreview()
				if preview != "" || note != "" {
					annotations[question] = questionAnnotation{Preview: preview, Notes: note}
				}
				continue
			}
			parts := append([]string(nil), a.GetSelected()...)
			if note != "" {
				parts = append(parts, note)
			}
			answers[question] = strings.Join(parts, ", ")
		}
		input["answers"] = answers
		delete(input, "annotations")
		if len(annotations) > 0 {
			input["annotations"] = annotations
		}
		return json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName":      EventPreToolUse,
			"permissionDecision": "allow",
			"updatedInput":       input,
		}})
	case *pb.Resolution_Plan:
		if in.ToolName != toolExitPlanMode {
			return nil, fmt.Errorf("plan decision for %s", in.ToolName)
		}
		if !d.Plan.GetApprove() {
			return permissionOutput(map[string]any{"behavior": "deny", "message": orDefault(d.Plan.GetFeedback(), "The user rejected the plan.")})
		}
		// A bare allow leaves Claude's "Would you like to proceed?" dialog up;
		// approving also needs the mode to continue in.
		return permissionOutput(map[string]any{
			"behavior":     "allow",
			"updatedInput": json.RawMessage(in.ToolInput),
			"updatedPermissions": []map[string]any{
				{"type": "setMode", "mode": planMode(d.Plan.GetMode()), "destination": "session"},
			},
		})
	case *pb.Resolution_Permission:
		p := d.Permission
		if !p.GetAllow() {
			return permissionOutput(map[string]any{"behavior": "deny", "message": orDefault(p.GetMessage(), "The user denied this action.")})
		}
		dec := map[string]any{"behavior": "allow"}
		if p.GetScope() == pb.PermissionScope_PERMISSION_SCOPE_SESSION {
			dec["updatedPermissions"] = in.sessionRules()
		}
		return permissionOutput(dec)
	}
	return nil, fmt.Errorf("unsupported resolution %T", r.GetDecision())
}

// Claude Code includes these separately from answers in the tool result.
type questionAnnotation struct {
	Preview string `json:"preview,omitempty"`
	Notes   string `json:"notes,omitempty"`
}

func permissionOutput(decision map[string]any) ([]byte, error) {
	return json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": EventPermissionRequest,
		"decision":      decision,
	}})
}

// sessionRules reuses Claude's own suggestions, scoped to this session, or
// falls back to allowing the tool for the session.
func (in *HookInput) sessionRules() []map[string]any {
	var sugg []map[string]any
	if json.Unmarshal(in.Suggestions, &sugg) == nil && len(sugg) > 0 {
		for _, s := range sugg {
			s["destination"] = "session"
		}
		return sugg
	}
	return []map[string]any{{
		"type":        "addRules",
		"rules":       []map[string]any{{"toolName": in.ToolName}},
		"behavior":    "allow",
		"destination": "session",
	}}
}

func planMode(m pb.PlanMode) string {
	switch m {
	case pb.PlanMode_PLAN_MODE_ACCEPT_EDITS:
		return "acceptEdits"
	case pb.PlanMode_PLAN_MODE_DEFAULT:
		return "default"
	case pb.PlanMode_PLAN_MODE_BYPASS:
		return "bypassPermissions"
	default:
		return "auto"
	}
}

// toolSummary is one display line for a permission card.
func toolSummary(tool string, input json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "file_path", "notebook_path", "url", "pattern", "query", "path"} {
		if v, ok := m[k].(string); ok && v != "" {
			return firstLine(v)
		}
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
