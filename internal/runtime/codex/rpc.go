package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// noiseMethods are high-volume app-server notifications that are not conversation.
// They are still reported as RawEvent with Visible false.
var noiseMethods = map[string]struct{}{
	"remoteControl/status/changed":              {},
	"thread/readState/changed":                  {},
	"turn/moderationMetadata":                   {},
	"account/updated":                           {},
	"hook/started":                              {},
	"hook/completed":                            {},
	"item/commandExecution/terminalInteraction": {},
	"item/fileChange/outputDelta":               {},
	"item/fileChange/patchUpdated":              {},
	"item/mcpToolCall/progress":                 {},
	"item/reasoning/summaryPartAdded":           {},
	// Codex's own after-turn queue. This adapter never uses it (after-turn
	// queueing is RuntimeEnv's), so a change is not conversation.
	"thread/queue/changed": {},
	// Sent after thread/revert; Rewind reports the FullRewrite itself.
	"thread/reverted": {},
	// active / idle / notLoaded around every turn and reload; the turn
	// events already say it (0.172 sends it about three times a turn).
	"thread/status/changed": {},
	// 0.172 sends it on every thread/resume, with only the thread id, also
	// when the thread never had a goal; Bonfire has no goals to clear.
	"thread/goal/cleared": {},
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

// serverMissing reports whether app-server said the thread or turn does not
// exist. 0.172 answers those (code -32600) with a message that starts
// "turn not found: <id>", "thread not found: <id>" or
// "no rollout found for thread id <id>". Other failures, including other
// messages that merely contain "not found", are not.
func serverMissing(err error) bool {
	return serverSays(err, "turn not found: ") || serverSays(err, "thread not found: ") || serverSays(err, "no rollout found for thread id ")
}

// notSteerable reports whether app-server refused turn/start or turn/steer
// because the active turn takes no steer (a review or a manual compaction).
// 0.172 says so two ways: turn/steer carries CodexErrorInfo
// activeTurnNotSteerable in data; turn/start is -32603 "failed to submit turn
// input: ActiveTurnNotSteerable { turn_kind: Compact }" with no data.
func notSteerable(err error) bool {
	var e *rpcError
	if !errors.As(err, &e) || e == nil {
		return false
	}
	return bytes.Contains(e.Data, []byte(`"activeTurnNotSteerable"`)) || strings.Contains(e.Message, "ActiveTurnNotSteerable")
}

// steerTurnOver reports whether app-server refused turn/steer because the
// turn it named is not the running one. 0.172 (-32600): "no active turn to
// steer", or "expected active turn id `X` but found `Y`".
func steerTurnOver(err error) bool {
	return serverSays(err, "no active turn to steer") || serverSays(err, "expected active turn id ")
}

// isRPCError reports whether err is app-server's own answer, not a transport
// or context failure.
func isRPCError(err error) bool {
	var e *rpcError
	return errors.As(err, &e) && e != nil
}

// serverSays reports whether err is a JSON-RPC error from app-server whose
// message starts with prefix.
func serverSays(err error, prefix string) bool {
	var e *rpcError
	return errors.As(err, &e) && e != nil && strings.HasPrefix(e.Message, prefix)
}

// serverSaysContains reports whether err is a JSON-RPC error from app-server
// whose message contains part ("thread <id> already has an active writer").
func serverSaysContains(err error, part string) bool {
	var e *rpcError
	return errors.As(err, &e) && e != nil && strings.Contains(e.Message, part)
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
