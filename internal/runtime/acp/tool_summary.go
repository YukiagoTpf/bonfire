package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func (u toolCallPayload) toolName() string {
	meta, _ := u.Meta["x.ai/tool"].(map[string]any)
	name, _ := meta["name"].(string)
	return firstToolValue(u.Name, name, u.Title)
}

func (u toolCallPayload) toolKind() string {
	meta, _ := u.Meta["x.ai/tool"].(map[string]any)
	kind, _ := meta["kind"].(string)
	kind = firstToolValue(u.Kind, kind)
	if kind == "" || kind == "other" {
		agy, _ := u.Meta["antigravity"].(map[string]any)
		swarm, _ := agy["swarm"].(map[string]any)
		if swarm["tool"] == "swarm" && swarm["action"] == "add" && u.Meta["is_mcp_tool_call"] != true {
			return "agent"
		}
	}
	return kind
}

func (u toolCallPayload) input() json.RawMessage {
	raw := bytes.TrimSpace(u.RawInput)
	if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		return u.RawInput
	}
	return u.Args
}

type toolCallSubject struct {
	command  string
	path     string
	schedule string
}

func (u toolCallPayload) subject() toolCallSubject {
	var in struct {
		Command         string      `json:"command"`
		CommandLine     string      `json:"CommandLine"`
		Path            string      `json:"path"`
		FilePath        string      `json:"file_path"`
		TargetFile      string      `json:"target_file"`
		TargetDirectory string      `json:"target_directory"`
		Cron            string      `json:"CronExpression"`
		DurationSeconds json.Number `json:"DurationSeconds"`
		Interval        string      `json:"interval"`
		Prompt          string      `json:"prompt"`
	}
	// Use the same input for the subject and permission evaluation.
	_ = json.Unmarshal(u.input(), &in)

	subject := toolCallSubject{
		command: firstToolValue(in.CommandLine, in.Command),
		path:    firstToolValue(in.Path, in.FilePath, in.TargetFile, in.TargetDirectory),
	}
	for _, location := range u.Locations {
		subject.path = firstToolValue(subject.path, location.Path)
	}
	for _, content := range u.Content {
		subject.path = firstToolValue(subject.path, content.Path)
	}

	switch strings.ToLower(u.toolName()) {
	case "schedule", "run schedule", "scheduler_create":
		when := firstToolValue(in.Cron, in.Interval)
		if seconds, err := in.DurationSeconds.Float64(); when == "" && err == nil && seconds > 0 {
			when = fmt.Sprintf("in %ss", in.DurationSeconds)
		}
		subject.schedule = strings.TrimSpace(in.Prompt)
		if when != "" {
			subject.schedule = when
			if prompt := strings.TrimSpace(in.Prompt); prompt != "" {
				subject.schedule += ": " + prompt
			}
		}
	}
	return subject
}

func (s toolCallSubject) summary(kind runtime.ToolKind) string {
	var summary string
	switch kind {
	case runtime.ToolRun:
		summary = s.command
	case runtime.ToolEdit, runtime.ToolRead:
		summary = firstToolValue(s.path, s.command)
	default:
		summary = firstToolValue(s.schedule, s.command, s.path)
	}
	return boundString(summary, maxToolOutputBytes)
}

func firstToolValue(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func rawSummary(eventType, fallback string) string {
	return firstToolValue(agent.Brief(eventType, 120), fallback)
}
