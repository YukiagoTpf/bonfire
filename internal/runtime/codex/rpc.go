package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// noiseMethods are high-volume app-server notifications that are not conversation.
// They are still reported as RawEvent with Visible false.
var noiseMethods = map[string]struct{}{
	"remoteControl/status/changed": {},
	"thread/readState/changed":     {},
	"turn/moderationMetadata":      {},
	"account/updated":              {},
	"hook/started":                 {},
	"hook/completed":               {},
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return "codex: rpc error"
	}
	return fmt.Sprintf("codex: %s (%d)", e.Message, e.Code)
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

func (m rpcMessage) isResponse() bool {
	return len(bytes.TrimSpace(m.ID)) > 0 && string(bytes.TrimSpace(m.ID)) != "null" && m.Method == ""
}

func (m rpcMessage) isRequest() bool {
	return m.Method != "" && len(bytes.TrimSpace(m.ID)) > 0 && string(bytes.TrimSpace(m.ID)) != "null"
}

func initializeParams() map[string]any {
	return map[string]any{
		"clientInfo": map[string]any{
			"name":    "bonfire",
			"title":   "Bonfire",
			"version": "0.0.0",
		},
		"capabilities": map[string]any{
			"experimentalApi":    true,
			"requestAttestation": false,
		},
	}
}

// marshalLine is one complete JSON-RPC message, including the trailing newline.
// Transport.Write must send that buffer in one call. The holder accepts or
// rejects the whole write, so a second write must not carry the rest of it.
func marshalLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func idKey(id json.RawMessage) string {
	return string(bytes.TrimSpace(id))
}

// decisionValue turns a permission option id into the JSON value app-server expects.
// String options ("accept", "decline", "cancel") stay strings. Object options
// (acceptWithExecpolicyAmendment) are embedded as JSON.
func decisionValue(optionID string) any {
	if optionID == "" {
		return optionID
	}
	if optionID[0] == '{' || optionID[0] == '[' {
		if json.Valid([]byte(optionID)) {
			return json.RawMessage(optionID)
		}
	}
	return optionID
}
