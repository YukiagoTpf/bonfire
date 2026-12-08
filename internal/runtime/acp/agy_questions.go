// Portions adapted from apps/server/src/provider/acp/AntigravityProtocol.ts and
// packages/provider-acp/src/server/elicitationForm.ts in https://github.com/pingdotgg/t3code.
// MIT License, Copyright (c) 2026 T3 Tools Inc.

package acp

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

var agyQuestionID = regexp.MustCompile(`^q[0-9]+$`)

type agyChoice struct {
	Value string `json:"const"`
	Title string `json:"title"`
}

type agyQuestionField struct {
	Type  string      `json:"type"`
	Title string      `json:"title"`
	OneOf []agyChoice `json:"oneOf"`
	Items struct {
		Type  string      `json:"type"`
		AnyOf []agyChoice `json:"anyOf"`
	} `json:"items"`
	MinItems int `json:"minItems"`
	MaxItems int `json:"maxItems"`
}

func extractAgyQuestions(p elicitationCreateParams) ([]runtime.Question, []string) {
	if p.Mode != "form" {
		return nil, nil
	}
	var schema struct {
		Type       string                      `json:"type"`
		Properties map[string]agyQuestionField `json:"properties"`
		Required   []string                    `json:"required"`
	}
	if json.Unmarshal(p.RequestedSchema, &schema) != nil || schema.Type != "object" {
		return nil, nil
	}
	for _, id := range schema.Required {
		if !agyQuestionID.MatchString(id) {
			return nil, nil
		}
		if _, ok := schema.Properties[id]; !ok {
			return nil, nil
		}
	}

	var questions []runtime.Question
	ranks := make(map[string]uint64, len(schema.Properties))
	for id, field := range schema.Properties {
		if base, other := strings.CutSuffix(id, "_other"); other {
			if _, ok := schema.Properties[base]; !ok || !agyQuestionID.MatchString(base) ||
				field.Type != "string" || field.Title != "Other" || len(field.OneOf) != 0 {
				return nil, nil
			}
			continue
		}
		if !agyQuestionID.MatchString(id) {
			return nil, nil
		}
		rank, err := strconv.ParseUint(id[1:], 10, 64)
		title := strings.TrimSpace(field.Title)
		if err != nil || title == "" {
			return nil, nil
		}
		ranks[id] = rank
		if field.MinItems != 0 || field.MaxItems != 0 {
			// The question card cannot express schema-specific selection limits.
			return nil, nil
		}
		q := runtime.Question{ID: id, Question: title}
		choices := field.OneOf
		switch field.Type {
		case "string":
		case "array":
			if field.Items.Type != "" && field.Items.Type != "string" {
				return nil, nil
			}
			q.MultiSelect = true
			choices = field.Items.AnyOf
		default:
			return nil, nil
		}
		if len(choices) == 0 {
			return nil, nil
		}
		seen := make(map[string]bool, len(choices))
		for _, choice := range choices {
			label := strings.TrimSpace(choice.Title)
			if strings.TrimSpace(choice.Value) == "" || seen[choice.Value] || label == "" {
				return nil, nil
			}
			seen[choice.Value] = true
			q.Options = append(q.Options, runtime.QuestionOption{Value: choice.Value, Label: label})
		}
		_, q.AllowCustom = schema.Properties[id+"_other"]
		questions = append(questions, q)
	}
	slices.SortFunc(questions, func(a, b runtime.Question) int {
		switch {
		case ranks[a.ID] < ranks[b.ID]:
			return -1
		case ranks[a.ID] > ranks[b.ID]:
			return 1
		default:
			return strings.Compare(a.ID, b.ID)
		}
	})
	for i := range questions {
		questions[i].Header = "Question " + strconv.Itoa(i+1)
	}
	return questions, schema.Required
}

func (f *agyFlavor) HandleExtRequest(r *acpRunner, id json.RawMessage, method string, params json.RawMessage) bool {
	switch method {
	case "session/request_permission":
		var p requestPermissionParams
		if json.Unmarshal(params, &p) != nil {
			return false
		}
		q, ok := extractAgyPermissionQuestion(p)
		if !ok {
			return false
		}
		openAgyQuestion(r, id, p.SessionID, q.ID, "perm:"+q.ID, q.Question, []runtime.Question{q}, nil)
		return true
	case "elicitation/create", "session/elicitation", "_session/elicitation":
		var p elicitationCreateParams
		if json.Unmarshal(params, &p) != nil {
			return false
		}
		questions, required := extractAgyQuestions(p)
		if len(questions) == 0 {
			return false
		}
		nativeKey := "form:" + p.ToolCallID
		if p.ToolCallID == "" {
			msg := rpcMessage{ID: id}
			nativeKey = "form:rpc:" + msg.idKey()
		}
		openAgyQuestion(r, id, p.SessionID, p.ToolCallID, nativeKey, p.Message, questions, required)
		return true
	default:
		return false
	}
}

func extractAgyPermissionQuestion(p requestPermissionParams) (runtime.Question, bool) {
	if !strings.HasPrefix(p.ToolCall.ToolCallID, "interaction_") || len(p.Options) == 0 {
		return runtime.Question{}, false
	}
	q := runtime.Question{
		ID:       p.ToolCall.ToolCallID,
		Header:   "Question",
		Question: firstToolValue(strings.TrimSpace(p.ToolCall.Title), "Choose an option."),
	}
	seen := make(map[string]bool, len(p.Options))
	for _, o := range p.Options {
		if strings.TrimSpace(o.OptionID) == "" || seen[o.OptionID] || o.Kind != "allow_once" ||
			o.Meta["agy.security.warning"] != nil {
			return runtime.Question{}, false
		}
		seen[o.OptionID] = true
		label := firstToolValue(strings.TrimSpace(o.Name), o.OptionID)
		q.Options = append(q.Options, runtime.QuestionOption{Value: o.OptionID, Label: label})
	}
	return q, true
}

func openAgyQuestion(r *acpRunner, rpcID json.RawMessage, sessionID, toolID, nativeKey, title string, questions []runtime.Question, required []string) {
	opened := runtime.InteractionOpenedEvent{
		ID:              runtime.InteractionID(r.ref.SessionID(), r.holderID, nativeKey),
		NativeRequestID: nativeKey,
		ToolUseID:       toolID,
		Kind:            runtime.InteractionQuestion,
		Title:           title,
		Questions:       questions,
	}
	if r.registerInteraction(pendingInteraction{
		ID:                  opened.ID,
		RPCID:               rpcID,
		Kind:                opened.Kind,
		ToolUseID:           toolID,
		NativeKey:           nativeKey,
		SessionID:           sessionID,
		RequiredQuestionIDs: required,
		Opened:              opened,
	}) {
		r.emitForSession(sessionID, func(m runtime.EventMeta) runtime.Event {
			ev := opened
			ev.EventMeta = m
			return ev
		})
	}
}

func agyAnswerOptions(q runtime.Question) map[string]string {
	values := make(map[string]string, 2*len(q.Options))
	for _, o := range q.Options {
		if _, ambiguous := values[o.Label]; ambiguous {
			values[o.Label] = ""
		} else {
			values[o.Label] = o.Value
		}
	}
	for _, o := range q.Options {
		values[o.Value] = o.Value
	}
	return values
}

func agyFormAnswer(questions []runtime.Question, answers []runtime.QuestionAnswer) (map[string]any, error) {
	if len(answers) == 0 {
		return nil, runtime.ErrInvalidOption
	}
	byID := make(map[string]runtime.Question, len(questions))
	byText := make(map[string]string, len(questions))
	for _, q := range questions {
		byID[q.ID] = q
		if _, duplicate := byText[q.Question]; duplicate {
			byText[q.Question] = ""
		} else {
			byText[q.Question] = q.ID
		}
	}
	content := make(map[string]any)
	answered := make(map[string]bool, len(questions))
	for _, answer := range answers {
		id := answer.QuestionID
		if id == "" {
			id = byText[answer.Question]
		}
		q, ok := byID[id]
		custom := strings.TrimSpace(answer.Text) != ""
		if !ok || answered[id] || (custom && !q.AllowCustom) ||
			(!q.MultiSelect && len(answer.Selected) > 1) {
			return nil, runtime.ErrInvalidOption
		}
		answered[id] = true
		values := make([]string, 0, len(answer.Selected))
		seen := make(map[string]bool, len(answer.Selected))
		optionIDs := agyAnswerOptions(q)
		var extra []string
		if custom {
			extra = append(extra, answer.Text)
		}
		for _, selected := range answer.Selected {
			value := optionIDs[selected]
			if value == "" {
				if !q.MultiSelect || !q.AllowCustom || strings.TrimSpace(selected) == "" {
					return nil, runtime.ErrInvalidOption
				}
				extra = append(extra, selected)
				continue
			}
			if !seen[value] {
				seen[value] = true
				values = append(values, value)
			}
		}
		if len(values) > 0 {
			if q.MultiSelect {
				content[id] = values
			} else {
				content[id] = values[0]
			}
		}
		if len(extra) > 0 && (q.MultiSelect || len(values) == 0) {
			content[id+"_other"] = strings.Join(extra, "\n")
		}
	}
	if len(content) == 0 {
		return nil, runtime.ErrInvalidOption
	}
	return content, nil
}

func (f *agyFlavor) RespondInteraction(_ *acpRunner, _ context.Context, ix pendingInteraction, res runtime.Resolution) (bool, []byte, error) {
	if ix.Kind != runtime.InteractionQuestion {
		return false, nil, nil
	}
	if strings.HasPrefix(ix.NativeKey, "perm:") {
		q := ix.Opened.Questions[0]
		if len(res.Answers) != 1 {
			return true, nil, runtime.ErrInvalidOption
		}
		a := res.Answers[0]
		if (a.QuestionID != q.ID && (a.QuestionID != "" || a.Question != q.Question)) ||
			len(a.Selected) != 1 || strings.TrimSpace(a.Text) != "" {
			return true, nil, runtime.ErrInvalidOption
		}
		value := agyAnswerOptions(q)[a.Selected[0]]
		if value == "" {
			return true, nil, runtime.ErrInvalidOption
		}
		b, err := marshalResponse(ix.RPCID, map[string]any{
			"outcome": map[string]any{"outcome": "selected", "optionId": value},
		}, nil)
		return true, b, err
	}
	if !strings.HasPrefix(ix.NativeKey, "form:") {
		return false, nil, nil
	}
	content, err := agyFormAnswer(ix.Opened.Questions, res.Answers)
	if err != nil {
		return true, nil, err
	}
	for _, id := range ix.RequiredQuestionIDs {
		if _, ok := content[id]; !ok {
			b, err := marshalResponse(ix.RPCID, map[string]any{"action": "cancel"}, nil)
			return true, b, err
		}
	}
	b, err := marshalResponse(ix.RPCID, map[string]any{"action": "accept", "content": content}, nil)
	return true, b, err
}

func (f *agyFlavor) CancelInteraction(ix pendingInteraction) ([]byte, bool) {
	if ix.Kind == runtime.InteractionQuestion {
		switch {
		case strings.HasPrefix(ix.NativeKey, "form:"):
			ix.Kind = runtime.InteractionForm
		case strings.HasPrefix(ix.NativeKey, "perm:"):
			ix.Kind = runtime.InteractionPermission
		}
	}
	return f.baseFlavor.CancelInteraction(ix)
}
