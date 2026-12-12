package claude

import (
	"encoding/json"
	"strings"
)

// Wire shapes of Claude Code's stream-json control protocol, as measured on
// 2.1.325 (claude -p --input-format stream-json --output-format stream-json).
// Fields are decoded leniently: unknown fields are ignored and whole frames that
// do not fit a known shape are passed up as RawEvent.

// line is one decoded stdout line. Only the fields the adapter reads are listed.
type line struct {
	Type            string `json:"type"`
	Subtype         string `json:"subtype"`
	UUID            string `json:"uuid"`
	SessionID       string `json:"session_id"`
	ParentToolUseID string `json:"parent_tool_use_id"`

	// user / assistant
	IsReplay      bool            `json:"isReplay"`
	IsSynthetic   bool            `json:"isSynthetic"`
	Origin        *messageOrigin  `json:"origin"`
	Handback      json.RawMessage `json:"handback"`
	IsMeta        bool            `json:"isMeta"`
	Message       *apiMessage     `json:"message"`
	ToolUseResult json.RawMessage `json:"tool_use_result"`

	// stream_event: object. task_notification: string (Monitor event body).
	Event        json.RawMessage `json:"event"`
	APIMessageID string          `json:"api_message_id"`

	// control_request / control_response / control_cancel_request
	RequestID string          `json:"request_id"`
	Request   json.RawMessage `json:"request"`
	Response  json.RawMessage `json:"response"`

	// command_lifecycle
	CommandUUID string `json:"command_uuid"`
	State       string `json:"state"`

	// result
	IsError          bool                  `json:"is_error"`
	Result           string                `json:"result"`
	TerminalReason   string                `json:"terminal_reason"`
	StopReason       string                `json:"stop_reason"`
	APIErrorStatus   *int                  `json:"api_error_status"`
	TotalCostUSD     float64               `json:"total_cost_usd"`
	Usage            *apiUsage             `json:"usage"`
	ModelUsage       map[string]modelUsage `json:"modelUsage"`
	UserMessageUUIDs []string              `json:"user_message_uuids"`

	// system/init
	Model             string      `json:"model"`
	PermissionMode    string      `json:"permissionMode"`
	Capabilities      []string    `json:"capabilities"`
	SlashCommands     []string    `json:"slash_commands"`
	Skills            []string    `json:"skills"`
	McpServers        []mcpServer `json:"mcp_servers"`
	ClaudeCodeVersion string      `json:"claude_code_version"`

	// system/status
	Status        *string `json:"status"`
	CompactResult string  `json:"compact_result"`

	// system/compact_boundary
	CompactMetadata *compactMetadata `json:"compact_metadata"`

	// system/task_*
	AgentType      string `json:"subagent_type"`
	HandbackReport *struct {
		Text string `json:"text"`
	} `json:"handback_report"`
	TaskID           string            `json:"task_id"`
	TaskType         string            `json:"task_type"`
	Description      string            `json:"description"`
	Summary          string            `json:"summary"`
	ToolUseID        string            `json:"tool_use_id"`
	OutputFile       string            `json:"output_file"`
	IsBackgrounded   *bool             `json:"is_backgrounded"`
	ParentTaskID     string            `json:"parent_task_id"` // task_started: the subagent task that launched it
	Patch            *taskPatch        `json:"patch"`
	WorkflowProgress []json.RawMessage `json:"workflow_progress"`
	Tasks            []taskRef         `json:"tasks"`

	// system/api_retry
	Attempt      int             `json:"attempt"`
	MaxRetries   int             `json:"max_retries"`
	ErrorStatus  *int            `json:"error_status"`
	RetryDelayMs int64           `json:"retry_delay_ms"`
	Error        json.RawMessage `json:"error"`

	// system/session_title_changed
	Title string `json:"title"`

	// prompt_suggestion
	Suggestion string `json:"suggestion"`

	// rate_limit_event
	RateLimitInfo *rateLimitInfo `json:"rate_limit_info"`

	// conversation_reset
	Trigger string `json:"trigger"`
}

type mcpServer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type compactMetadata struct {
	Trigger    string `json:"trigger"`
	PreTokens  uint64 `json:"pre_tokens"`
	PostTokens uint64 `json:"post_tokens"`
	DurationMs int64  `json:"duration_ms"`
}

type taskPatch struct {
	Status         string `json:"status"`
	EndTime        int64  `json:"end_time"`
	IsBackgrounded *bool  `json:"is_backgrounded"`
}

type taskRef struct {
	TaskID      string `json:"task_id"`
	TaskType    string `json:"task_type"`
	Description string `json:"description"`
}

type rateLimitInfo struct {
	Status        string   `json:"status"`
	ResetsAt      int64    `json:"resetsAt"`
	RateLimitType string   `json:"rateLimitType"`
	Utilization   *float64 `json:"utilization"`
}

type apiMessage struct {
	ID         string          `json:"id"`
	Model      string          `json:"model"`
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	StopReason string          `json:"stop_reason"`
	Usage      *apiUsage       `json:"usage"`
}

type apiUsage struct {
	TotalTokens              uint64 `json:"total_tokens"`
	ToolUses                 uint32 `json:"tool_uses"`
	InputTokens              uint64 `json:"input_tokens"`
	OutputTokens             uint64 `json:"output_tokens"`
	CacheCreationInputTokens uint64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     uint64 `json:"cache_read_input_tokens"`
	OutputTokensDetails      *struct {
		ThinkingTokens uint64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

// contextTokens is the prompt size of the call this usage belongs to, plus its output.
func (u *apiUsage) contextTokens() uint64 {
	if u == nil {
		return 0
	}
	return u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens + u.OutputTokens
}

type modelUsage struct {
	ContextWindow   uint64  `json:"contextWindow"`
	MaxOutputTokens uint64  `json:"maxOutputTokens"`
	CostUSD         float64 `json:"costUSD"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
	Source    *imageSource    `json:"source"`
}

type imageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type streamEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		ID string `json:"id"`
	} `json:"message"`
	Delta *struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
	} `json:"delta"`
}

// blocks decodes message content, which is either a string or an array of blocks.
func (m *apiMessage) blocks() (text string, bs []block) {
	if m == nil || len(m.Content) == 0 {
		return "", nil
	}
	if m.Content[0] == '"' {
		_ = json.Unmarshal(m.Content, &text)
		return text, nil
	}
	_ = json.Unmarshal(m.Content, &bs)
	return "", bs
}

// contentText flattens a tool_result content (string or blocks) to text.
func contentText(raw json.RawMessage) (string, []block) {
	if len(raw) == 0 {
		return "", nil
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s, nil
	}
	var bs []block
	if err := json.Unmarshal(raw, &bs); err != nil {
		return string(raw), nil
	}
	var sb strings.Builder
	var images []block
	for _, b := range bs {
		switch b.Type {
		case "text":
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(b.Text)
		case "image":
			images = append(images, b)
		}
	}
	return sb.String(), images
}

// canUseTool is the body of a CLI-originated can_use_tool control request.
type canUseTool struct {
	Subtype                 string          `json:"subtype"`
	ToolName                string          `json:"tool_name"`
	DisplayName             string          `json:"display_name"`
	Description             string          `json:"description"`
	Input                   json.RawMessage `json:"input"`
	ToolUseID               string          `json:"tool_use_id"`
	DecisionReason          string          `json:"decision_reason"`
	PermissionSuggestions   json.RawMessage `json:"permission_suggestions"`
	RequiresUserInteraction bool            `json:"requires_user_interaction"`
	BlockedPath             string          `json:"blocked_path"`
	AgentID                 string          `json:"agent_id"`
}

// controlResponseBody is the `response` object of a control_response line.
type controlResponseBody struct {
	Subtype   string          `json:"subtype"`
	RequestID string          `json:"request_id"`
	Response  json.RawMessage `json:"response"`
	Error     string          `json:"error"`
	ErrorCode string          `json:"error_code"`
}

// initializeResponse is the part of the initialize answer the adapter reads.
type initializeResponse struct {
	ClaudeCodeVersion     string         `json:"claude_code_version"`
	CurrentPermissionMode string         `json:"current_permission_mode"`
	Models                []wireModel    `json:"models"`
	Commands              []wireCommand  `json:"commands"`
	Account               map[string]any `json:"account"`
}

type wireModel struct {
	Value                 string   `json:"value"`
	DisplayName           string   `json:"displayName"`
	Description           string   `json:"description"`
	ResolvedModel         string   `json:"resolvedModel"`
	SupportedEffortLevels []string `json:"supportedEffortLevels"`
}

type wireCommand struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argumentHint"`
}

// --- outgoing lines ---

func marshalLine(v any) []byte {
	b, _ := json.Marshal(v)
	return append(b, '\n')
}

// userLine is one user message. It carries no priority: without one the CLI reads it at
// the next tool boundary of a running turn (steer), or opens a turn for it.
func userLine(uuid string, content any) []byte {
	m := map[string]any{
		"type":               "user",
		"uuid":               uuid,
		"session_id":         "",
		"parent_tool_use_id": nil,
		"message":            map[string]any{"role": "user", "content": content},
	}
	return marshalLine(m)
}

func controlRequestLine(id string, req map[string]any) []byte {
	return marshalLine(map[string]any{"type": "control_request", "request_id": id, "request": req})
}

func controlSuccessLine(requestID string, resp any) []byte {
	return marshalLine(map[string]any{
		"type":     "control_response",
		"response": map[string]any{"subtype": "success", "request_id": requestID, "response": resp},
	})
}

func controlErrorLine(requestID, msg string) []byte {
	return marshalLine(map[string]any{
		"type":     "control_response",
		"response": map[string]any{"subtype": "error", "request_id": requestID, "error": msg},
	})
}
