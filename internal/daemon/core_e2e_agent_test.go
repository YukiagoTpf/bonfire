package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/acp"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Only the installed-binary probe is simulated. The real ACP adapter speaks
// to a scripted peer over the holder's in-memory, sequenced transport.
type scenarioAdapter struct{ *acp.Adapter }

func (a scenarioAdapter) Probe(context.Context, runtime.Host, runtime.LauncherConfig) (runtime.ProbeResult, error) {
	return runtime.ProbeResult{Found: true, OK: true, Version: a.MinVersion(), MinVersion: a.MinVersion()}, nil
}

type scenarioHolder struct {
	runtimeenv.StubHolderManager
	name  string
	log   *slog.Logger
	mu    sync.Mutex
	peers []*scenarioAgent
}

func (h *scenarioHolder) Spawn(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := fmt.Sprintf("%s-%d", h.name, len(h.peers)+1)
	p := &scenarioAgent{id: id, log: h.log, transport: runtimetest.NewManualTransport()}
	p.transport.SetOnWrite(p.receive)
	h.peers = append(h.peers, p)
	return runtime.SpawnResult{Transport: p.transport, HolderID: id}, nil
}

func (h *scenarioHolder) agents() []*scenarioAgent {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]*scenarioAgent(nil), h.peers...)
}

type scenarioRPC struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
}

type scenarioPrompt struct {
	id     json.RawMessage
	text   string
	cardID json.RawMessage
}

var scenarioSharePrefix = agent.ShareHint("bonfire share") + "\n\n---\n\n"

type scenarioAgent struct {
	id        string
	log       *slog.Logger
	transport *runtimetest.ReplayTransport

	mu        sync.Mutex
	active    scenarioPrompt
	cancelled int
}

func (p *scenarioAgent) emitJSON(fields map[string]any) {
	fields["jsonrpc"] = "2.0"
	b, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	p.transport.PushStdoutLine(string(b))
}

func (p *scenarioAgent) reply(id json.RawMessage, result any) {
	p.emitJSON(map[string]any{"id": id, "result": result})
}

func (p *scenarioAgent) finish(answer, reason string) {
	if p.active.id == nil {
		p.log.Error("scenario agent has no active prompt", "agent", p.id)
		return
	}
	if answer != "" {
		p.emitJSON(map[string]any{"method": "session/update", "params": map[string]any{
			"sessionId": p.id, "update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]string{"type": "text", "text": answer},
			},
		}})
	}
	p.reply(p.active.id, map[string]string{"stopReason": reason})
	p.active = scenarioPrompt{}
}

func (p *scenarioAgent) release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.finish("Echo: "+p.active.text, "end_turn")
}

func (p *scenarioAgent) interruptCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cancelled
}

func (p *scenarioAgent) openCard(question bool) {
	p.active.cardID, _ = json.Marshal(p.active.text)
	params := map[string]any{"sessionId": p.id, "toolCallId": p.active.text}
	method := "elicitation/create"
	if question {
		params["mode"] = "form"
		params["message"] = "Choose a color"
		params["requestedSchema"] = map[string]any{
			"type": "object", "required": []string{"q1"},
			"properties": map[string]any{"q1": map[string]any{
				"type": "string", "title": "Which color?",
				"oneOf": []map[string]string{{"const": "blue", "title": "Blue"}, {"const": "green", "title": "Green"}},
			}},
		}
	} else {
		method = "session/request_permission"
		params["toolCall"] = map[string]any{
			"toolCallId": p.active.text, "name": "run_command", "kind": "execute",
			"title": "printf hello", "rawInput": map[string]string{"CommandLine": "printf hello"},
		}
		params["options"] = []map[string]string{
			{"optionId": "allow", "name": "Allow once", "kind": "allow_once"},
			{"optionId": "deny", "name": "Deny once", "kind": "reject_once"},
		}
	}
	p.emitJSON(map[string]any{"id": p.active.cardID, "method": method, "params": params})
}

func scenarioPromptText(params json.RawMessage) string {
	var body struct {
		Prompt []struct {
			Type string
			Text string
		}
	}
	if err := json.Unmarshal(params, &body); err == nil {
		for _, part := range body.Prompt {
			if part.Type == "text" {
				return part.Text
			}
		}
	}
	return ""
}

func (p *scenarioAgent) receive(data []byte, _ *runtimetest.ReplayTransport) {
	var rpc scenarioRPC
	if err := json.Unmarshal(data, &rpc); err != nil {
		p.log.Error("invalid scenario agent input", "err", err)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch rpc.Method {
	case "initialize":
		p.reply(rpc.ID, map[string]any{"protocolVersion": 1})
	case "session/new":
		p.reply(rpc.ID, map[string]string{"sessionId": p.id})
	case "session/prompt":
		text := strings.TrimPrefix(scenarioPromptText(rpc.Params), scenarioSharePrefix)
		p.active = scenarioPrompt{id: rpc.ID, text: text}
		switch {
		case p.active.text == "hold first turn", p.active.text == "hold for interrupt":
			// The test controls completion via release or session/cancel.
		case strings.HasPrefix(p.active.text, "question card"):
			p.openCard(true)
		case strings.HasPrefix(p.active.text, "permission card"):
			p.openCard(false)
		default:
			p.finish("Echo: "+p.active.text, "end_turn")
		}
	case "session/cancel":
		p.cancelled++
		p.finish("", "cancelled")
	case "":
		if p.active.cardID != nil && string(rpc.ID) == string(p.active.cardID) && rpc.Result != nil {
			p.finish("Echo: "+p.active.text, "end_turn")
		} else {
			p.log.Error("unexpected scenario card response", "rpc", string(data))
		}
	default:
		p.log.Error("unexpected scenario agent input", "rpc", string(data))
	}
}

func (p *scenarioAgent) cardAnswers(prompt string) []json.RawMessage {
	var results []json.RawMessage
	for _, line := range p.transport.Writes() {
		var rpc scenarioRPC
		var id string
		if json.Unmarshal(line, &rpc) == nil && rpc.Method == "" &&
			json.Unmarshal(rpc.ID, &id) == nil && id == prompt {
			results = append(results, rpc.Result)
		}
	}
	return results
}

func (p *scenarioAgent) prompts() []string {
	var prompts []string
	for _, line := range p.transport.Writes() {
		var rpc scenarioRPC
		if json.Unmarshal(line, &rpc) == nil && rpc.Method == "session/prompt" {
			prompts = append(prompts, scenarioPromptText(rpc.Params))
		}
	}
	return prompts
}
