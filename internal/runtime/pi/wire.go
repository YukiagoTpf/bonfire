package pi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Wire commands accepted by `pi --mode rpc` on stdin (Pi 1.6.0). Busy-time
// delivery uses `prompt` with a streamingBehavior field rather than the separate
// `steer` / `follow_up` commands, so only that one path appears here.
const (
	cmdPrompt            = "prompt"
	cmdAbort             = "abort"
	cmdClearQueue        = "clear_queue"
	cmdGetState          = "get_state"
	cmdSetModel          = "set_model"
	cmdGetModels         = "get_available_models"
	cmdSetThinkingLevel  = "set_thinking_level"
	cmdGetThinkingLevels = "get_available_thinking_levels"
	cmdCompact           = "compact"
	cmdFork              = "fork"
	cmdClone             = "clone"
	cmdSetSessionName    = "set_session_name"
	cmdGetForkMessages   = "get_fork_messages"
	cmdGetCommands       = "get_commands"
	cmdGetEntries        = "get_entries"
	cmdBashUpdate        = "bash_execution_update"
)

// Agent event types emitted on stdout.
const (
	evtAgentStart      = "agent_start"
	evtAgentEnd        = "agent_end"
	evtAgentSettled    = "agent_settled"
	evtTurnStart       = "turn_start"
	evtTurnEnd         = "turn_end"
	evtMessageStart    = "message_start"
	evtMessageUpdate   = "message_update"
	evtMessageEnd      = "message_end"
	evtToolStart       = "tool_execution_start"
	evtToolUpdate      = "tool_execution_update"
	evtToolEnd         = "tool_execution_end"
	evtQueueUpdate     = "queue_update"
	evtSessionInfo     = "session_info_changed"
	evtThinkingLevel   = "thinking_level_changed"
	evtEntryAppended   = "entry_appended"
	evtCompactionStart = "compaction_start"
	evtCompactionEnd   = "compaction_end"
	evtAutoRetryStart  = "auto_retry_start"
	evtAutoRetryEnd    = "auto_retry_end"
	evtExtensionError  = "extension_error"
	evtExtensionUI     = "extension_ui_request"
	evtExtensionUIResp = "extension_ui_response"
)

// responseMsg is one "response" record answering a client command.
type responseMsg struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
}

// command builds one stdin record. The id is assigned by the runner.
func command(id, typ string, args map[string]any) ([]byte, error) {
	m := make(map[string]any, len(args)+2)
	for k, v := range args {
		m[k] = v
	}
	m["type"] = typ
	m["id"] = id
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// stateData is the get_state response payload (Pi 1.6.0).
type stateData struct {
	Model               *modelInfo `json:"model"`
	ThinkingLevel       string     `json:"thinkingLevel"`
	IsStreaming         bool       `json:"isStreaming"`
	IsCompacting        bool       `json:"isCompacting"`
	SteeringMode        string     `json:"steeringMode"`
	FollowUpMode        string     `json:"followUpMode"`
	SessionFile         string     `json:"sessionFile"`
	SessionID           string     `json:"sessionId"`
	SessionName         string     `json:"sessionName"`
	AutoCompaction      bool       `json:"autoCompactionEnabled"`
	MessageCount        int        `json:"messageCount"`
	PendingMessageCount int        `json:"pendingMessageCount"`
}

// modelInfo mirrors Pi's model object (the fields Bonfire uses).
type modelInfo struct {
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	API              string             `json:"api"`
	Provider         string             `json:"provider"`
	Reasoning        bool               `json:"reasoning"`
	ThinkingLevelMap map[string]*string `json:"thinkingLevelMap"`
	Input            []string           `json:"input"`
	ContextWindow    uint64             `json:"contextWindow"`
	MaxTokens        uint64             `json:"maxTokens"`
	Cost             *modelCost         `json:"cost"`
	Type             string             `json:"type"`
}

type modelCost struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
}

// supportsImage reports whether the model accepts image input.
func (m *modelInfo) supportsImage() bool {
	if m == nil {
		return false
	}
	for _, in := range m.Input {
		if in == "image" {
			return true
		}
	}
	return false
}

// efforts lists the thinking levels the model actually exposes (non-null
// thinkingLevelMap entries), preserving Pi's canonical order.
func (m *modelInfo) efforts() []string {
	if m == nil || len(m.ThinkingLevelMap) == 0 {
		return nil
	}
	order := []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	out := make([]string, 0, len(order))
	for _, lvl := range order {
		if v, ok := m.ThinkingLevelMap[lvl]; ok && v != nil {
			out = append(out, lvl)
		}
	}
	return out
}

// qualID is Bonfire's stable model id: "<provider>/<id>".
func (m *modelInfo) qualID() string {
	if m == nil {
		return ""
	}
	if m.Provider == "" {
		return m.ID
	}
	return m.Provider + "/" + m.ID
}

// piUsage is the token/cost report attached to an assistant message.
type piUsage struct {
	Input       uint64  `json:"input"`
	Output      uint64  `json:"output"`
	CacheRead   uint64  `json:"cacheRead"`
	CacheWrite  uint64  `json:"cacheWrite"`
	Reasoning   uint64  `json:"reasoning"`
	TotalTokens uint64  `json:"totalTokens"`
	Cost        *piCost `json:"cost"`
}

type piCost struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Total      float64 `json:"total"`
	// TotalFromProvider distinguishes provider-reported spend from Pi's own
	// rate estimate.
	TotalFromProvider bool `json:"totalFromProvider"`
}

// piBlock is one content block inside a Pi message.
type piBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Data      string          `json:"data"`
	MimeType  string          `json:"mimeType"`
}

// piMessage is one persisted/streamed message (message_end.message).
type piMessage struct {
	Role         string          `json:"role"`
	Content      json.RawMessage `json:"content"`
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	API          string          `json:"api"`
	Usage        *piUsage        `json:"usage"`
	Timestamp    int64           `json:"timestamp"`
	ToolCallID   string          `json:"toolCallId"`
	ToolName     string          `json:"toolName"`
	IsError      bool            `json:"isError"`
	DurationMs   int64           `json:"durationMs"`
	Command      string          `json:"command"`
	Output       string          `json:"output"`
	ExitCode     *int            `json:"exitCode"`
	Sections     json.RawMessage `json:"sections"`
}

// blocks decodes Content into blocks. Pi allows a bare string for some roles.
func (m *piMessage) blocks() []piBlock {
	if len(m.Content) == 0 {
		return nil
	}
	var blocks []piBlock
	if err := json.Unmarshal(m.Content, &blocks); err == nil {
		return blocks
	}
	var s string
	if err := json.Unmarshal(m.Content, &s); err == nil && s != "" {
		return []piBlock{{Type: "text", Text: s}}
	}
	return nil
}

// text concatenates the text blocks of a message.
func (m *piMessage) text() string {
	var b strings.Builder
	for _, blk := range m.blocks() {
		if blk.Type == "text" {
			b.WriteString(blk.Text)
		}
	}
	return b.String()
}

// thinking concatenates the thinking blocks of a message.
func (m *piMessage) thinking() string {
	var b strings.Builder
	for _, blk := range m.blocks() {
		if blk.Type == "thinking" {
			b.WriteString(blk.Thinking)
		}
	}
	return b.String()
}

// record is a decoded stdout frame record. Unknown fields stay accessible to
// RawEvent passthrough.
type record map[string]any

func (r record) str(key string) string {
	if v, ok := r[key].(string); ok {
		return v
	}
	return ""
}

func (r record) num(key string) (uint64, bool) {
	switch v := r[key].(type) {
	case float64:
		if v < 0 {
			return 0, false
		}
		return uint64(v), true
	case json.Number:
		n, err := strconv.ParseUint(v.String(), 10, 64)
		return n, err == nil
	}
	return 0, false
}

func (r record) boolean(key string) bool {
	v, _ := r[key].(bool)
	return v
}

func (r record) strings(key string) []string {
	arr, ok := r[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func (r record) sub(key string) record {
	v, _ := r[key].(map[string]any)
	return record(v)
}

func (r record) typ() string { return r.str("type") }

// decodeLine parses one stdout line into a record.
func decodeLine(line []byte) (record, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("pi: decode line: %w", err)
	}
	return record(m), nil
}

// decodeMessage converts a message_end "message" object.
func decodeMessage(raw any) (*piMessage, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var msg piMessage
	if err := json.Unmarshal(b, &msg); err != nil {
		return nil, err
	}
	return &msg, nil
}
