// Package acp implements a shared Agent Client Protocol (ACP) runtime adapter
// with pluggable flavors for Agy (Antigravity CLI), Grok (Grok Build CLI),
// and generic ACP-compliant agents.
package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// JSON-RPC 2.0 wire envelope.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("acp rpc error %d: %s", e.Code, e.Message)
}

func (m *rpcMessage) hasID() bool {
	trimmed := bytes.TrimSpace(m.ID)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func (m *rpcMessage) idKey() string {
	return string(bytes.TrimSpace(m.ID))
}

func marshalRequest(id int64, method string, params any) ([]byte, error) {
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// marshalNotification encodes a JSON-RPC 2.0 notification strictly WITHOUT an "id" field.
// Grok drops notifications that include "id".
func marshalNotification(method string, params any) ([]byte, error) {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func marshalResponse(id json.RawMessage, result any, rpcErr *rpcError) ([]byte, error) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(bytes.TrimSpace(id)),
	}
	if rpcErr != nil {
		resp["error"] = rpcErr
	} else {
		resp["result"] = result
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// ACP initialize response.
type initResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentCapabilities agentCapabilities `json:"agentCapabilities"`
	AgentInfo         *agentInfo        `json:"agentInfo,omitempty"`
	AuthMethods       []authMethod      `json:"authMethods,omitempty"`
	Meta              map[string]any    `json:"_meta,omitempty"`
}

type agentInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

type authMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type agentCapabilities struct {
	LoadSession         bool                `json:"loadSession"`
	LoadSessionSnake    bool                `json:"load_session"`
	PromptCapabilities  *promptCapabilities `json:"promptCapabilities,omitempty"`
	SessionCapabilities *sessionCaps        `json:"sessionCapabilities,omitempty"`
	SessionCapsSnake    *sessionCaps        `json:"session_capabilities,omitempty"`
	MCPCapabilities     map[string]any      `json:"mcpCapabilities,omitempty"`
	Meta                map[string]any      `json:"_meta,omitempty"`
}

func (c agentCapabilities) canLoad() bool {
	if c.LoadSession || c.LoadSessionSnake {
		return true
	}
	sc := c.sessionCaps()
	return sc != nil && sc.Load != nil
}

func (c agentCapabilities) sessionCaps() *sessionCaps {
	if c.SessionCapabilities != nil {
		return c.SessionCapabilities
	}
	return c.SessionCapsSnake
}

func (c agentCapabilities) supportsAgyAppendSystemPrompt() bool {
	if c.Meta == nil {
		return false
	}
	agy, ok := c.Meta["antigravity"].(map[string]any)
	if !ok {
		return false
	}
	sp, ok := agy["systemPrompt"].(map[string]any)
	if !ok {
		return false
	}
	v, _ := sp["append"].(bool)
	return v
}

type promptCapabilities struct {
	Image           bool `json:"image"`
	Audio           bool `json:"audio"`
	EmbeddedContext bool `json:"embeddedContext"`
}

type sessionCaps struct {
	List                  any `json:"list,omitempty"`
	Load                  any `json:"load,omitempty"`
	Resume                any `json:"resume,omitempty"`
	Fork                  any `json:"fork,omitempty"`
	Close                 any `json:"close,omitempty"`
	AdditionalDirectories any `json:"additionalDirectories,omitempty"`
}

// ACP session/new, session/resume, session/load response.
type sessionSetupResult struct {
	SessionID     string         `json:"sessionId"`
	Models        *modelState    `json:"models,omitempty"`
	Modes         *modeState     `json:"modes,omitempty"`
	ConfigOptions []configOption `json:"configOptions,omitempty"`
	Meta          map[string]any `json:"_meta,omitempty"`
}

type modelState struct {
	CurrentModelID  string      `json:"currentModelId"`
	AvailableModels []modelInfo `json:"availableModels"`
}

type modelInfo struct {
	ModelID     string         `json:"modelId"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Meta        map[string]any `json:"_meta,omitempty"`
}

type modeState struct {
	CurrentModeID  string     `json:"currentModeId"`
	AvailableModes []modeInfo `json:"availableModes"`
}

type modeInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type configOption struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Category     string              `json:"category,omitempty"`
	Type         string              `json:"type,omitempty"`
	CurrentValue string              `json:"currentValue"`
	Options      []configOptionValue `json:"options,omitempty"`
}

type configOptionValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

func (o *configOption) UnmarshalJSON(data []byte) error {
	type plainOption configOption
	var wire struct {
		*plainOption
		Options []struct {
			configOptionValue
			Options []configOptionValue `json:"options"`
		} `json:"options"`
	}
	wire.plainOption = (*plainOption)(o)
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	o.Options = nil
	for _, entry := range wire.Options {
		if entry.Value != "" {
			o.Options = append(o.Options, entry.configOptionValue)
		} else {
			o.Options = append(o.Options, entry.Options...)
		}
	}
	return nil
}

type configOptionResponse struct {
	ConfigOptions []configOption `json:"configOptions"`
}

// ACP session/list response.
type sessionListResult struct {
	Sessions   []sessionListItem `json:"sessions"`
	NextCursor string            `json:"nextCursor,omitempty"`
}

type sessionListItem struct {
	SessionID string         `json:"sessionId"`
	Cwd       string         `json:"cwd"`
	Title     string         `json:"title,omitempty"`
	UpdatedAt string         `json:"updatedAt,omitempty"`
	Meta      map[string]any `json:"_meta,omitempty"`
}

// ACP session/prompt response.
type promptResult struct {
	StopReason string         `json:"stopReason"`
	Usage      *promptUsage   `json:"usage,omitempty"`
	Meta       map[string]any `json:"_meta,omitempty"`
}

type promptUsage struct {
	InputTokens       uint64 `json:"inputTokens"`
	OutputTokens      uint64 `json:"outputTokens"`
	CachedReadTokens  uint64 `json:"cachedReadTokens"`
	CachedWriteTokens uint64 `json:"cachedWriteTokens"`
	CacheCreation     uint64 `json:"cacheCreationTokens"`
	ThoughtTokens     uint64 `json:"thoughtTokens"`
	ReasoningTokens   uint64 `json:"reasoningTokens"`
	TotalTokens       uint64 `json:"totalTokens"`
	CostUsdTicks      uint64 `json:"costUsdTicks"`
}

// ACP session/update notification payload.
type sessionUpdateEnvelope struct {
	SessionID string          `json:"sessionId"`
	Update    json.RawMessage `json:"update"`
	Meta      map[string]any  `json:"_meta,omitempty"`
}

type sessionUpdateHeader struct {
	SessionUpdate string `json:"sessionUpdate"`
}

type chunkUpdate struct {
	SessionUpdate string `json:"sessionUpdate"`
	Content       struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

type toolLocation struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

type toolContentItem struct {
	Type    string `json:"type"`
	Path    string `json:"path,omitempty"`
	OldText string `json:"oldText,omitempty"`
	NewText string `json:"newText,omitempty"`
	Content *struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content,omitempty"`
	Meta map[string]any `json:"_meta,omitempty"`
}

type toolCallPayload struct {
	SessionUpdate string            `json:"sessionUpdate"`
	ToolCallID    string            `json:"toolCallId"`
	Name          string            `json:"name,omitempty"`
	Kind          string            `json:"kind,omitempty"`
	Status        string            `json:"status,omitempty"`
	Title         string            `json:"title,omitempty"`
	Args          json.RawMessage   `json:"args,omitempty"`
	RawInput      json.RawMessage   `json:"rawInput,omitempty"`
	RawOutput     json.RawMessage   `json:"rawOutput,omitempty"`
	Locations     []toolLocation    `json:"locations,omitempty"`
	Content       []toolContentItem `json:"content,omitempty"`
	Meta          map[string]any    `json:"_meta,omitempty"`
}

func (u *toolCallPayload) UnmarshalJSON(data []byte) error {
	type plainToolCall toolCallPayload
	if err := json.Unmarshal(data, (*plainToolCall)(u)); err != nil {
		return err
	}
	if u.Status == "cancelled" || u.Status == "canceled" {
		u.Status = "failed"
	}
	return nil
}

type availableCommand struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Meta        map[string]any `json:"_meta,omitempty"`
}

type availableCommandsUpdate struct {
	AvailableCommands []availableCommand `json:"availableCommands"`
}

type usageUpdate struct {
	Used uint64 `json:"used"`
	Size uint64 `json:"size"`
}

type sessionInfoUpdate struct {
	Title string `json:"title,omitempty"`
}

type currentModeUpdate struct {
	CurrentModeID string `json:"currentModeId"`
}

type configOptionUpdate struct {
	ConfigOptions []configOption `json:"configOptions"`
}

type planUpdate struct {
	Entries []struct {
		Content  string `json:"content"`
		Status   string `json:"status"`
		Priority string `json:"priority,omitempty"`
	} `json:"entries"`
}

// ACP incoming client requests.
type requestPermissionParams struct {
	SessionID string          `json:"sessionId"`
	ToolCall  toolCallPayload `json:"toolCall"`
	Options   []struct {
		OptionID string         `json:"optionId"`
		Name     string         `json:"name"`
		Kind     string         `json:"kind"`
		Meta     map[string]any `json:"_meta,omitempty"`
	} `json:"options"`
}

type elicitationCreateParams struct {
	SessionID       string          `json:"sessionId"`
	ToolCallID      string          `json:"toolCallId,omitempty"`
	Mode            string          `json:"mode"`
	Message         string          `json:"message"`
	RequestedSchema json.RawMessage `json:"requestedSchema"`
}

// Helpers for normalizing ACP concepts into runtime contract types.

func mapToolKind(kind, name string) runtime.ToolKind {
	switch strings.ToLower(kind) {
	case "read":
		return runtime.ToolRead
	case "edit", "write", "delete", "move":
		return runtime.ToolEdit
	case "execute", "run", "bash":
		return runtime.ToolRun
	case "search":
		return runtime.ToolSearch
	case "fetch", "web":
		return runtime.ToolWeb
	case "agent":
		return runtime.ToolAgent
	case "think", "other", "":
		// Fall through to name-based classification.
	}
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "subagent") || lower == "agent":
		return runtime.ToolAgent
	case strings.Contains(lower, "update_steps") || strings.Contains(lower, "todo"):
		return runtime.ToolTasks
	case strings.Contains(lower, "read") || strings.Contains(lower, "view_file") || strings.Contains(lower, "list_dir"):
		return runtime.ToolRead
	case strings.Contains(lower, "write") || strings.Contains(lower, "edit") || strings.Contains(lower, "replace"):
		return runtime.ToolEdit
	case strings.Contains(lower, "command") || strings.Contains(lower, "bash") || strings.Contains(lower, "shell"):
		return runtime.ToolRun
	case strings.Contains(lower, "grep") || strings.Contains(lower, "search") || strings.Contains(lower, "find"):
		return runtime.ToolSearch
	case strings.Contains(lower, "web") || strings.Contains(lower, "fetch"):
		return runtime.ToolWeb
	default:
		return runtime.ToolOther
	}
}

func mapPermissionOptionKind(kind string) runtime.PermissionOptionKind {
	switch kind {
	case "allow_once":
		return runtime.PermAllowOnce
	case "allow_always":
		return runtime.PermAllowAlways
	case "allow_session":
		return runtime.PermAllowSession
	case "reject_once":
		return runtime.PermDenyOnce
	case "reject_always":
		return runtime.PermDenyAlways
	case "cancel", "cancelled":
		return runtime.PermCancel
	default:
		// Never default unknown permission kinds to the most permissive option.
		return ""
	}
}

// extractDiff builds a unified-style diff and line counts from ACP content diff items.
func extractDiff(items []toolContentItem) (filePath string, added, removed uint32, diff string) {
	var b strings.Builder
	for _, it := range items {
		if it.Type != "diff" {
			continue
		}
		if filePath == "" && it.Path != "" {
			filePath = it.Path
		}
		if it.Path != "" {
			fmt.Fprintf(&b, "--- %s\n+++ %s\n", it.Path, it.Path)
		}
		if it.OldText != "" {
			for _, line := range splitNonEmptyLines(it.OldText) {
				b.WriteString("-")
				b.WriteString(line)
				b.WriteByte('\n')
				removed++
			}
		}
		if it.NewText != "" {
			for _, line := range splitNonEmptyLines(it.NewText) {
				b.WriteString("+")
				b.WriteString(line)
				b.WriteByte('\n')
				added++
			}
		}
	}
	return filePath, added, removed, strings.TrimRight(b.String(), "\n")
}

func splitNonEmptyLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func extractContentText(items []toolContentItem) string {
	var parts []string
	for _, it := range items {
		if it.Type == "content" && it.Content != nil && it.Content.Text != "" {
			parts = append(parts, it.Content.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// parseSemver extracts a dotted numeric version (e.g. "1.5.16" from "grok 1.0.77 (abc)").
func parseSemver(raw string) string {
	for _, tok := range strings.Fields(raw) {
		tok = strings.TrimPrefix(tok, "v")
		tok = strings.Trim(tok, "(),;:")
		parts := strings.Split(tok, ".")
		if len(parts) < 2 || len(parts) > 4 {
			continue
		}
		allNum := true
		for _, p := range parts {
			if p == "" {
				allNum = false
				break
			}
			for _, r := range p {
				if r < '0' || r > '9' {
					allNum = false
					break
				}
			}
			if !allNum {
				break
			}
		}
		if allNum {
			return tok
		}
	}
	return ""
}

// versionAtLeast reports whether got >= min using dotted integer semver comparison.
func versionAtLeast(got, minVer string) bool {
	if minVer == "" {
		return true
	}
	if got == "" {
		return false
	}
	gp := strings.Split(got, ".")
	mp := strings.Split(minVer, ".")
	n := max(len(gp), len(mp))
	for i := range n {
		var gv, mv int
		if i < len(gp) {
			gv, _ = strconv.Atoi(gp[i])
		}
		if i < len(mp) {
			mv, _ = strconv.Atoi(mp[i])
		}
		if gv != mv {
			return gv > mv
		}
	}
	return true
}

func mapTodoStatus(s string) runtime.TodoStatus {
	switch strings.ToLower(s) {
	case "in_progress", "running", "active":
		return runtime.TodoInProgress
	case "done", "completed":
		return runtime.TodoDone
	default:
		return runtime.TodoPending
	}
}

func boundString(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut]
}
