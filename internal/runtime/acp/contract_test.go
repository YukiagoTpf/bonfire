package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

const (
	agyInitResp  = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"audio":false,"embeddedContext":true},"sessionCapabilities":{"resume":{},"close":{},"load":{},"list":{}},"_meta":{"antigravity":{"systemPrompt":{"append":true}}}},"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.16"}}}`
	agyNewResp   = `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"agy-sess-1","models":{"currentModelId":"gemini-3.8-flash-high","availableModels":[{"modelId":"gemini-3.8-flash-high","name":"Gemini 3.8 Flash (High)"}]},"modes":{"currentModeId":"default","availableModes":[{"id":"default","name":"Default"},{"id":"accept-edits","name":"Accept edits"},{"id":"auto","name":"Auto"},{"id":"plan","name":"Plan"}]},"configOptions":[{"id":"model","name":"Model","category":"model","type":"select","currentValue":"gemini-3.8-flash","options":[{"value":"gemini-3.8-flash","name":"Gemini 3.8 Flash"}]},{"id":"thought_level","name":"Thinking Level","category":"thought_level","type":"select","currentValue":"high","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]},{"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":"default","options":[{"value":"default","name":"Default"},{"value":"auto","name":"Auto"}]}]}}`
	grokInitResp = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"audio":false,"embeddedContext":true},"sessionCapabilities":{"list":{},"resume":{},"close":{}}},"_meta":{"agentVersion":"1.0.77","modelState":{"currentModelId":"grok-4.7-build-fast","availableModels":[{"modelId":"grok-4.7-build-fast","name":"Grok 4.7 Fast","_meta":{"totalContextTokens":256000,"supportsReasoningEffort":true,"reasoningEffort":"high","reasoningEfforts":[{"value":"high","label":"High"},{"value":"low","label":"Low"}]}}]}}}}`
	grokNewResp  = `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"grok-sess-1","models":{"currentModelId":"grok-4.7-build-fast","availableModels":[{"modelId":"grok-4.7-build-fast","name":"Grok 4.7 Fast","_meta":{"totalContextTokens":256000,"supportsReasoningEffort":true,"reasoningEffort":"high","reasoningEfforts":[{"value":"high","label":"High"},{"value":"low","label":"Low"}]}}]},"configOptions":[{"id":"model","name":"Model","category":"model","type":"select","currentValue":"grok-4.7-build-fast","options":[{"value":"grok-4.7-build-fast","name":"Grok 4.7 Fast"},{"value":"grok-4.6","name":"Grok 4.6"}]},{"id":"reasoning_effort","name":"Reasoning Effort","category":"thought_level","type":"select","currentValue":"high","options":[{"value":"high","name":"High"},{"value":"low","name":"Low"}]}]}}`
	genInitResp  = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"audio":false,"embeddedContext":true},"sessionCapabilities":{"resume":{},"close":{},"load":{}}},"agentInfo":{"name":"Generic ACP Agent","version":"1.0.0"}}}`
	genNewResp   = `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"gen-sess-1","models":{"currentModelId":"default-model","availableModels":[{"modelId":"default-model","name":"Default Model"}]}}}`
)

func handshakeEntries(initResp, newResp string, more ...runtimetest.RecordingEntry) *runtimetest.ReplayTransport {
	all := []runtimetest.RecordingEntry{
		{T: 0, Dir: "out", Line: `{"method":"initialize"}`},
		{T: 1, Dir: "in", Line: initResp},
		{T: 2, Dir: "out", Line: `{"method":"session/new"}`},
		{T: 3, Dir: "in", Line: newResp},
	}
	all = append(all, more...)
	return runtimetest.NewReplayTransport(all...)
}

// basicTurnTransport answers each session/prompt with lines(id) for the id the
// adapter actually sent. RPC ids are never reused after a failed write (pitfall
// 16), so the retry after an injected write failure carries a fresh id.
func basicTurnTransport(initResp, newResp string, lines func(id string) []string) *runtimetest.ReplayTransport {
	tr := handshakeEntries(initResp, newResp)
	tr.SetOnWrite(func(p []byte, rt *runtimetest.ReplayTransport) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(p, &req) != nil || req.Method != "session/prompt" {
			return
		}
		for _, l := range lines(strings.TrimSpace(string(req.ID))) {
			rt.PushStdoutLine(l)
		}
	})
	return tr
}

// resumeTurnTransport is basicTurnTransport for a session/load of sid.
func resumeTurnTransport(initResp, sid string, lines func(id string) []string) *runtimetest.ReplayTransport {
	tr := runtimetest.NewReplayTransport(
		runtimetest.RecordingEntry{T: 0, Dir: "out", Line: `{"method":"initialize"}`},
		runtimetest.RecordingEntry{T: 1, Dir: "in", Line: initResp},
		runtimetest.RecordingEntry{T: 2, Dir: "out", Line: `{"method":"session/load"}`},
		runtimetest.RecordingEntry{T: 3, Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"` + sid + `"}}`},
	)
	tr.SetOnWrite(func(p []byte, rt *runtimetest.ReplayTransport) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(p, &req) != nil || req.Method != "session/prompt" {
			return
		}
		for _, l := range lines(strings.TrimSpace(string(req.ID))) {
			rt.PushStdoutLine(l)
		}
	})
	return tr
}

// uniquenessScenario drives contract item 14a: turns in one process, one after a
// restart Attach, and one in a fresh process that resumed the session.
func uniquenessScenario(initResp, newResp, sid string, launcher runtime.LauncherConfig) runtimetest.TurnIDUniquenessScenario {
	reply := func(id string) []string {
		return []string{`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"end_turn"}}`}
	}
	resume := runtime.OpenReq{SessionKey: "s-uniq-2", Cwd: "/home/me/proj", Launcher: launcher, ResumeNativeID: sid}
	return runtimetest.TurnIDUniquenessScenario{
		Process1: runtimetest.Scenario{HolderID: "holder-uniq-1", Transport: basicTurnTransport(initResp, newResp, reply)},
		AttachNextTurn: func(ctx context.Context, r runtime.Runner, _ *runtimetest.ReplayTransport) error {
			_, err := r.Send(ctx, runtime.TurnInput{Text: "after attach", When: runtime.WhenNowIfIdle, ClientMsgID: "uniq-attach"})
			return err
		},
		ResumedProcess: runtimetest.Scenario{HolderID: "holder-uniq-2", Transport: resumeTurnTransport(initResp, sid, reply), OpenReq: &resume},
	}
}

func makePassiveACPExecStream(initResp, sid string) *runtimetest.ReplayExecStream {
	s := runtimetest.NewReplayExecStream()
	s.SetOnWrite(func(p []byte, es *runtimetest.ReplayExecStream) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(p, &req) != nil {
			return
		}
		idStr := strings.TrimSpace(string(req.ID))
		if idStr == "" {
			idStr = "2"
		}
		switch req.Method {
		case "initialize":
			es.PushStdoutLine(initResp)
		case "session/list":
			es.PushStdoutLine(`{"jsonrpc":"2.0","id":` + idStr + `,"result":{"sessions":[{"sessionId":"` + sid + `","cwd":"/home/me/proj","title":"Existing"}]}}`)
		case "session/load":
			es.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"hi"}}}}`)
			es.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"}}}}`)
			es.PushStdoutLine(`{"jsonrpc":"2.0","id":` + idStr + `,"result":{"sessionId":"` + sid + `"}}`)
		}
	})
	return s
}

type watchdogSendAdapter struct {
	*Adapter
}

func (a watchdogSendAdapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	r, err := a.Adapter.Open(ctx, host, req)
	if err != nil {
		return nil, err
	}
	if req.SessionKey == "s-agy-watchdog" {
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "silent turn", When: runtime.WhenNowIfIdle}); err != nil {
			_ = r.Close(context.Background(), true)
			return nil, err
		}
	}
	return r, nil
}

func TestAgyContractSuite(t *testing.T) {
	sid := "agy-sess-1"
	runtimetest.RunContractSuite(t, runtimetest.SuiteConfig{
		NewAdapter: func(_ *testing.T) runtime.Adapter {
			return watchdogSendAdapter{Adapter: NewAgyAdapter(WithWatchdogTimeout(50 * time.Millisecond))}
		},
		Launcher: runtime.LauncherConfig{
			Name:    "agy",
			Agent:   runtime.KindAgy,
			Command: []string{"agy", "acp"},
		},
		PrepareHost: func(_ *testing.T, h *runtimetest.FakeHost) {
			h.SetBinary("agy", "/usr/local/bin/agy")
			h.OnRunOnce = func(_ context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
				if len(spec.Argv) >= 2 && spec.Argv[1] == "--version" {
					return []byte("1.5.16\n"), nil, 0, nil
				}
				if len(spec.Argv) >= 2 && spec.Argv[1] == "models" {
					return []byte("gemini-3.8-flash-high Gemini 3.8 Flash (High)\n"), nil, 0, nil
				}
				return nil, nil, 0, nil
			}
			h.OnExec = func(_ context.Context, _ runtime.LaunchSpec) (runtime.ExecStream, error) {
				return makePassiveACPExecStream(agyInitResp, sid), nil
			}
		},
		HandshakeFail: func(_ *testing.T) runtimetest.Scenario {
			tr := runtimetest.NewManualTransport()
			tr.SetOnWrite(func(_ []byte, rt *runtimetest.ReplayTransport) {
				rt.PushStderr([]byte("agy fatal startup error\n"))
				rt.PushExit(1, "startup crash")
			})
			return runtimetest.Scenario{Transport: tr}
		},
		BasicTurn: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: basicTurnTransport(agyInitResp, agyNewResp, func(id string) []string {
					return []string{
						`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}`,
						`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"end_turn","usage":{"inputTokens":100,"outputTokens":2,"totalTokens":102}}}`,
					}
				}),
			}
		},
		ToolCall: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(agyInitResp, agyNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","name":"edit_file","kind":"edit","status":"in_progress","title":"File a.txt","locations":[{"path":"/home/me/proj/a.txt"}]}}}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","name":"edit_file","kind":"edit","status":"completed","title":"File a.txt","content":[{"type":"diff","path":"/home/me/proj/a.txt","oldText":"hello","newText":"hi"}]}}}`},
					runtimetest.RecordingEntry{T: 13, Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`},
				),
			}
		},
		CheckToolEvents: func(t *testing.T, evs []runtime.Event) {
			for _, ev := range evs {
				if tc, ok := ev.(runtime.ToolCompletedEvent); ok && tc.ToolUseID == "tc-1" {
					if tc.FilePath != "/home/me/proj/a.txt" || tc.LinesAdded != 1 || tc.LinesRemoved != 1 || tc.Diff == "" {
						t.Errorf("unexpected diff on ToolCompletedEvent: %+v", tc)
					}
					return
				}
			}
			t.Errorf("missing ToolCompletedEvent for tc-1")
		},
		Interactions: []runtimetest.InteractionScenario{
			{
				Name: "permission",
				Kind: runtime.InteractionPermission,
				Cancel: &runtimetest.CancelExpectation{VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if !strings.Contains(strings.Join(writes, "\n"), `"cancelled"`) {
						t.Errorf("cancel writes %v lack the native cancelled outcome", writes)
					}
				}},
				Build: func(_ *testing.T, holderID string) runtimetest.Scenario {
					return runtimetest.Scenario{
						HolderID: holderID,
						Transport: handshakeEntries(agyInitResp, agyNewResp,
							runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"` + sid + `","toolCall":{"toolCallId":"call-p1","name":"run_command","kind":"execute","title":"cat a.txt","status":"pending"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`},
						),
					}
				},
				Resolution: func(op runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind:       runtime.InteractionPermission,
						Permission: &runtime.PermissionDecision{OptionID: op.Permission.Options[0].ID},
					}
				},
			},
			{
				Name:   "elicitation_form",
				Kind:   runtime.InteractionForm,
				Cancel: &runtimetest.CancelExpectation{Unsupported: true}, // own cancel action (FormCancel / PlanAbandon)
				Build: func(_ *testing.T, holderID string) runtimetest.Scenario {
					return runtimetest.Scenario{
						HolderID: holderID,
						Transport: handshakeEntries(agyInitResp, agyNewResp,
							runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":"1","method":"elicitation/create","params":{"sessionId":"` + sid + `","toolCallId":"call-f1","mode":"form","message":"Pick one","requestedSchema":{"type":"object","properties":{"q1":{"type":"string","oneOf":[{"const":"1","title":"A"}]}}}}}`},
						),
					}
				},
				Resolution: func(_ runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind: runtime.InteractionForm,
						Form: &runtime.FormDecision{Action: runtime.FormAccept, Content: map[string]any{"q1": "1"}},
					}
				},
				VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if len(writes) == 0 || !strings.Contains(writes[0], `"action":"accept"`) || !strings.Contains(writes[0], `"q1":"1"`) {
						t.Errorf("unexpected elicitation response write: %v", writes)
					}
				},
			},
			{
				Name: "agy_question",
				Kind: runtime.InteractionQuestion,
				Cancel: &runtimetest.CancelExpectation{VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if !strings.Contains(strings.Join(writes, "\n"), `"action":"cancel"`) {
						t.Errorf("missing native cancel: %v", writes)
					}
				}},
				Build: func(_ *testing.T, holderID string) runtimetest.Scenario {
					return runtimetest.Scenario{
						HolderID: holderID,
						Transport: handshakeEntries(agyInitResp, agyNewResp,
							runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":"1","method":"elicitation/create","params":{"sessionId":"` + sid + `","toolCallId":"call-q1","mode":"form","message":"The agent has a question.","requestedSchema":{"type":"object","properties":{"q1":{"type":"string","title":"Pick one","oneOf":[{"const":"1","title":"A"}]}}}}}`},
						),
					}
				},
				Resolution: func(op runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind:    runtime.InteractionQuestion,
						Answers: []runtime.QuestionAnswer{{QuestionID: op.Questions[0].ID, Selected: []string{"1"}}},
					}
				},
			},
		},
		Interrupt: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(agyInitResp, agyNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "out", Line: `{"method":"session/cancel"}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`},
				),
			}
		},
		EarlyStop: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(agyInitResp, agyNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "out", Line: `{"method":"session/cancel"}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`},
				),
			}
		},
		BusyDelivery: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(agyInitResp, agyNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "out", Line: `{"method":"session/prompt"}`},
				),
			}
		},
		UnknownAndNoise: func(_ *testing.T) runtimetest.UnknownNoiseScenario {
			return runtimetest.UnknownNoiseScenario{
				Scenario: runtimetest.Scenario{Transport: handshakeEntries(agyInitResp, agyNewResp)},
				InjectNoise: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"heartbeat","params":{}}`)
				},
				NoiseRawTypes: []string{"acp:heartbeat"},
				InjectUnknown: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_agy/future_event","params":{"v":1}}`)
				},
				UnknownRawType: "acp:_agy/future_event",
			}
		},
		CrashSettlement: func(_ *testing.T) runtimetest.Scenario {
			tr := handshakeEntries(agyInitResp, agyNewResp,
				runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"tc-crash","name":"run_command","kind":"execute","status":"in_progress","title":"sleep 99"}}}`},
				runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"` + sid + `","toolCall":{"toolCallId":"tc-crash","name":"run_command","title":"sleep 99"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`},
			)
			return runtimetest.Scenario{
				Transport: tr,
				Drive: func(_ context.Context, rt *runtimetest.ReplayTransport) {
					time.Sleep(20 * time.Millisecond)
					rt.PushExit(137, "killed")
				},
			}
		},
		DaemonRestartAttach: func(_ *testing.T) runtimetest.AttachScenario {
			return runtimetest.AttachScenario{
				Scenario: runtimetest.Scenario{
					Transport: handshakeEntries(agyInitResp, agyNewResp,
						runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
						runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"part1-"}}}}`},
					),
				},
				ReadyToDetach: func(ev runtime.Event) bool {
					td, ok := ev.(runtime.TextDeltaEvent)
					return ok && td.Delta == "part1-"
				},
				PushSecondHalf: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"part2 你好"}}}}`)
					tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
				},
			}
		},
		IdleAndWatchdog: func(_ *testing.T) runtimetest.IdleWatchdogScenario {
			return runtimetest.IdleWatchdogScenario{
				Scenario: runtimetest.Scenario{
					Transport: handshakeEntries(agyInitResp, agyNewResp),
				},
				TriggerBusy: func(ctx context.Context, r runtime.Runner, _ *runtimetest.ReplayTransport) error {
					_, err := r.Send(ctx, runtime.TurnInput{Text: "busy", When: runtime.WhenNowIfIdle})
					return err
				},
				WaitBusy: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnStartedEvent)
					return ok
				},
				FinishBusy: func(_ context.Context, _ runtime.Runner, tr *runtimetest.ReplayTransport) error {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
					return nil
				},
				WaitIdle: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnEndedEvent)
					return ok
				},
				Watchdog: func(_ *testing.T) runtimetest.Scenario {
					tr := handshakeEntries(agyInitResp, agyNewResp,
						runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					)
					return runtimetest.Scenario{
						Transport: tr,
						OpenReq: &runtime.OpenReq{
							SessionKey: "s-agy-watchdog",
							Cwd:        "/home/me/proj",
							Launcher: runtime.LauncherConfig{
								Name:    "agy",
								Agent:   runtime.KindAgy,
								Command: []string{"agy", "acp"},
							},
						},
					}
				},
			}
		},
		FixturesDir: "testdata/agy",
		TurnIDUniqueness: func(_ *testing.T) runtimetest.TurnIDUniquenessScenario {
			return uniquenessScenario(agyInitResp, agyNewResp, sid, runtime.LauncherConfig{Name: "agy", Agent: runtime.KindAgy, Command: []string{"agy", "acp"}})
		},
	})
}

func TestGrokContractSuite(t *testing.T) {
	sid := "grok-sess-1"
	runtimetest.RunContractSuite(t, runtimetest.SuiteConfig{
		NewAdapter: func(_ *testing.T) runtime.Adapter {
			return NewGrokAdapter()
		},
		Launcher: runtime.LauncherConfig{
			Name:    "grok",
			Agent:   runtime.KindGrok,
			Command: []string{"grok", "agent", "stdio"},
		},
		PrepareHost: func(_ *testing.T, h *runtimetest.FakeHost) {
			h.SetBinary("grok", "/usr/local/bin/grok")
			h.OnRunOnce = func(_ context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
				if len(spec.Argv) >= 2 && spec.Argv[1] == "--version" {
					return []byte("grok 1.0.77 (50ca579fa996)\n"), nil, 0, nil
				}
				if len(spec.Argv) >= 2 && spec.Argv[1] == "models" {
					return []byte("  * grok-4.7-build-fast (default)\n  - grok-4.7\n"), nil, 0, nil
				}
				if len(spec.Argv) >= 2 && spec.Argv[1] == "inspect" {
					return []byte(`{"skills":[{"name":"review","description":"Code review"}]}`), nil, 0, nil
				}
				return nil, nil, 0, nil
			}
			h.OnExec = func(_ context.Context, _ runtime.LaunchSpec) (runtime.ExecStream, error) {
				return makePassiveACPExecStream(grokInitResp, sid), nil
			}
		},
		HandshakeFail: func(_ *testing.T) runtimetest.Scenario {
			tr := runtimetest.NewManualTransport()
			tr.SetOnWrite(func(_ []byte, rt *runtimetest.ReplayTransport) {
				rt.PushStderr([]byte("grok failed to start\n"))
				rt.PushExit(1, "boom")
			})
			return runtimetest.Scenario{Transport: tr}
		},
		BasicTurn: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: basicTurnTransport(grokInitResp, grokNewResp, func(id string) []string {
					return []string{
						`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}`,
						`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"end_turn","_meta":{"inputTokens":18000,"usage":{"inputTokens":18000,"outputTokens":10,"cachedReadTokens":1000,"reasoningTokens":4,"costUsdTicks":50000000}}}}`,
					}
				}),
			}
		},
		AgentInitiatedTurn: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(grokInitResp, grokNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + sid + `","entries":[],"runningPromptId":"task-completed-bg1","runningText":"background task finished"}}`},
					runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"bg done"}}}}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"turn_completed","prompt_id":"task-completed-bg1","stop_reason":"end_turn"}}}`},
				),
			}
		},
		ToolCall: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(grokInitResp, grokNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"call-g1","title":"run_terminal_command","_meta":{"x.ai/tool":{"name":"run_terminal_command","kind":"execute"}}}}}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"call-g1","status":"in_progress","title":"Execute echo hi","rawInput":{"command":"echo hi"},"content":[{"type":"content","content":{"type":"text","text":"hi\n"}}],"rawOutput":{"type":"Bash","output":[104,105,10],"exit_code":0}}}}`},
					runtimetest.RecordingEntry{T: 13, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"call-g1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"hi\n"}}],"rawOutput":{"type":"Bash","output":[104,105,10],"exit_code":0}}}}`},
					runtimetest.RecordingEntry{T: 14, Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`},
				),
			}
		},
		CheckToolEvents: func(t *testing.T, evs []runtime.Event) {
			var sawDelta, sawUpdate, sawDone bool
			for _, ev := range evs {
				switch e := ev.(type) {
				case runtime.ToolOutputDeltaEvent:
					if e.ToolUseID == "call-g1" && e.Delta == "hi\n" {
						sawDelta = true
					}
				case runtime.ToolUpdatedEvent:
					if e.ToolUseID == "call-g1" && e.Summary == "echo hi" {
						sawUpdate = true
					}
				case runtime.ToolCompletedEvent:
					if e.ToolUseID == "call-g1" && e.ExitCode != nil && *e.ExitCode == 0 {
						sawDone = true
					}
				}
			}
			if !sawDelta || !sawUpdate || !sawDone {
				t.Errorf("expected tool output, metadata update and completion (delta=%v update=%v done=%v)", sawDelta, sawUpdate, sawDone)
			}
		},
		Interactions: []runtimetest.InteractionScenario{
			{
				Name: "permission",
				Kind: runtime.InteractionPermission,
				Cancel: &runtimetest.CancelExpectation{VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if !strings.Contains(strings.Join(writes, "\n"), `"cancelled"`) {
						t.Errorf("cancel writes %v lack the native cancelled outcome", writes)
					}
				}},
				Build: func(_ *testing.T, holderID string) runtimetest.Scenario {
					return runtimetest.Scenario{
						HolderID: holderID,
						Transport: handshakeEntries(grokInitResp, grokNewResp,
							runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"` + sid + `","toolCall":{"toolCallId":"call-gp1","kind":"execute","title":"Execute curl"},"options":[{"optionId":"always-allow","name":"Always","kind":"allow_always"},{"optionId":"allow-once","name":"Once","kind":"allow_once"},{"optionId":"reject-once","name":"Reject","kind":"reject_once"},{"optionId":"reject-always","name":"Never","kind":"reject_always"}]}}`},
						),
					}
				},
				Resolution: func(op runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind:       runtime.InteractionPermission,
						Permission: &runtime.PermissionDecision{OptionID: op.Permission.Options[1].ID},
					}
				},
			},
			{
				Name: "ask_user_question",
				Kind: runtime.InteractionQuestion,
				Cancel: &runtimetest.CancelExpectation{VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if !strings.Contains(strings.Join(writes, "\n"), `"cancelled"`) {
						t.Errorf("cancel writes %v lack the native cancelled outcome", writes)
					}
				}},
				Build: func(_ *testing.T, holderID string) runtimetest.Scenario {
					return runtimetest.Scenario{
						HolderID: holderID,
						Transport: handshakeEntries(grokInitResp, grokNewResp,
							runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":0,"method":"_x.ai/ask_user_question","params":{"sessionId":"` + sid + `","toolCallId":"call-gq1","questions":[{"question":"Pick A or B?","options":[{"label":"A"},{"label":"B"}]}]}}`},
						),
					}
				},
				Resolution: func(op runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind: runtime.InteractionQuestion,
						Answers: []runtime.QuestionAnswer{{
							QuestionID: op.Questions[0].ID,
							Question:   op.Questions[0].Question,
							Selected:   []string{"A"},
						}},
					}
				},
				VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if len(writes) == 0 || !strings.Contains(writes[0], `"outcome":"accepted"`) || !strings.Contains(writes[0], `"Pick A or B?":"A"`) {
						t.Errorf("unexpected ask_user_question write: %v", writes)
					}
				},
			},
			{
				Name:   "exit_plan_mode",
				Kind:   runtime.InteractionPlan,
				Cancel: &runtimetest.CancelExpectation{Unsupported: true}, // own cancel action (FormCancel / PlanAbandon)
				Build: func(_ *testing.T, holderID string) runtimetest.Scenario {
					return runtimetest.Scenario{
						HolderID: holderID,
						Transport: handshakeEntries(grokInitResp, grokNewResp,
							runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":0,"method":"_x.ai/exit_plan_mode","params":{"sessionId":"` + sid + `","toolCallId":"call-gplan1","planContent":"# Plan\n1. Do X"}}`},
						),
					}
				},
				Resolution: func(_ runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind: runtime.InteractionPlan,
						Plan: &runtime.PlanDecision{Action: runtime.PlanApprove},
					}
				},
				VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if len(writes) == 0 || !strings.Contains(writes[0], `"outcome":"approved"`) {
						t.Errorf("unexpected exit_plan_mode write: %v", writes)
					}
				},
			},
		},
		Interrupt: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(grokInitResp, grokNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "out", Line: `{"method":"session/cancel"}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`},
				),
			}
		},
		EarlyStop: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(grokInitResp, grokNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "out", Line: `{"method":"session/cancel"}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`},
				),
			}
		},
		BusyDelivery: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(grokInitResp, grokNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "out", Line: `{"method":"_x.ai/interject"}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","id":4,"result":{"result":{"status":"queued"}}}`},
					runtimetest.RecordingEntry{T: 13, Dir: "out", Line: `{"method":"session/prompt"}`},
				),
			}
		},
		UnknownAndNoise: func(_ *testing.T) runtimetest.UnknownNoiseScenario {
			return runtimetest.UnknownNoiseScenario{
				Scenario: runtimetest.Scenario{Transport: handshakeEntries(grokInitResp, grokNewResp)},
				InjectNoise: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/announcements/update","params":{"gen":1}}`)
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"hook_run_started","event_name":"stop"}}}`)
				},
				NoiseRawTypes: []string{
					"acp:_x.ai/announcements/update",
					"acp:x.ai/session_notification/hook_run_started",
				},
				InjectUnknown: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/future_capability","params":{"ok":true}}`)
				},
				UnknownRawType: "acp:_x.ai/future_capability",
			}
		},
		CrashSettlement: func(_ *testing.T) runtimetest.Scenario {
			tr := handshakeEntries(grokInitResp, grokNewResp,
				runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"call-gc","title":"run_terminal_command"}}}`},
				runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","id":0,"method":"_x.ai/exit_plan_mode","params":{"sessionId":"` + sid + `","toolCallId":"call-gc","planContent":"plan"}}`},
			)
			return runtimetest.Scenario{
				Transport: tr,
				Drive: func(_ context.Context, rt *runtimetest.ReplayTransport) {
					time.Sleep(20 * time.Millisecond)
					rt.PushExit(1, "segfault")
				},
			}
		},
		DaemonRestartAttach: func(_ *testing.T) runtimetest.AttachScenario {
			return runtimetest.AttachScenario{
				Scenario: runtimetest.Scenario{
					Transport: handshakeEntries(grokInitResp, grokNewResp,
						runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
						runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"g1-"}}}}`},
					),
				},
				ReadyToDetach: func(ev runtime.Event) bool {
					td, ok := ev.(runtime.TextDeltaEvent)
					return ok && td.Delta == "g1-"
				},
				PushSecondHalf: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"g2 你好"}}}}`)
					tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
				},
			}
		},
		IdleAndWatchdog: func(_ *testing.T) runtimetest.IdleWatchdogScenario {
			return runtimetest.IdleWatchdogScenario{
				Scenario: runtimetest.Scenario{
					Transport: handshakeEntries(grokInitResp, grokNewResp),
				},
				TriggerBusy: func(_ context.Context, _ runtime.Runner, tr *runtimetest.ReplayTransport) error {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"background_tasks","tasks":[{"task_id":"bg-1","command":"sleep 5","status":"running"}]}}}`)
					return nil
				},
				WaitBusy: func(ev runtime.Event) bool {
					bt, ok := ev.(runtime.BackgroundTaskEvent)
					return ok && bt.Task.State == "running"
				},
				FinishBusy: func(_ context.Context, _ runtime.Runner, tr *runtimetest.ReplayTransport) error {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"background_tasks","tasks":[{"task_id":"bg-1","command":"sleep 5","status":"completed","exit_code":0}]}}}`)
					return nil
				},
				WaitIdle: func(ev runtime.Event) bool {
					bt, ok := ev.(runtime.BackgroundTaskEvent)
					return ok && bt.Task.State == "completed"
				},
			}
		},
		FixturesDir: "testdata/grok",
		TurnIDUniqueness: func(_ *testing.T) runtimetest.TurnIDUniquenessScenario {
			return uniquenessScenario(grokInitResp, grokNewResp, sid, runtime.LauncherConfig{Name: "grok", Agent: runtime.KindGrok, Command: []string{"grok", "agent", "stdio"}})
		},
		// Grok names a user prompt (promptId) only once it runs: the turn starts with no
		// anchor and its TurnEndedEvent carries the promptId. The output comes first:
		// it commits the turn on readLoop, so the queue change that names the prompt is
		// always read after TurnStarted. (With the queue change first, readLoop could
		// bind the promptId before Send's Write returned and the turn would start with
		// its anchor already known: valid, but not the case under test; that ordering
		// made this case flaky.)
		LateBoundAnchor: func(_ *testing.T) runtimetest.LateBoundAnchorScenario {
			return runtimetest.LateBoundAnchorScenario{
				Scenario: runtimetest.Scenario{
					Transport: basicTurnTransport(grokInitResp, grokNewResp, func(id string) []string {
						return []string{
							`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}},"_meta":{"promptId":"p-late"}}}`,
							`{"jsonrpc":"2.0","method":"_x.ai/queue/changed","params":{"sessionId":"` + sid + `","entries":[],"runningPromptId":"p-late","runningKind":"prompt","runningText":"late anchor"}}`,
							`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"end_turn"}}`,
						}
					}),
				},
				WantAnchor: "p-late",
			}
		},
	})
}

func TestGenericContractSuite(t *testing.T) {
	sid := "gen-sess-1"
	runtimetest.RunContractSuite(t, runtimetest.SuiteConfig{
		NewAdapter: func(_ *testing.T) runtime.Adapter {
			return NewGenericAdapter("acp")
		},
		Launcher: runtime.LauncherConfig{
			Name:    "generic-acp",
			Agent:   runtime.Kind("acp"),
			Command: []string{"my-acp-agent", "--stdio"},
		},
		PrepareHost: func(_ *testing.T, h *runtimetest.FakeHost) {
			h.SetBinary("my-acp-agent", "/usr/local/bin/my-acp-agent")
			h.OnRunOnce = func(_ context.Context, _ runtime.LaunchSpec) ([]byte, []byte, int, error) {
				return []byte("1.0.0\n"), nil, 0, nil
			}
		},
		BasicTurn: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: basicTurnTransport(genInitResp, genNewResp, func(id string) []string {
					return []string{
						`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"generic ok"}}}}`,
						`{"jsonrpc":"2.0","id":` + id + `,"result":{"stopReason":"end_turn"}}`,
					}
				}),
			}
		},
		ToolCall: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(genInitResp, genNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"g-tc1","name":"read_file","kind":"read","status":"in_progress","title":"README.md"}}}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"g-tc1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"hello"}}]}}}`},
					runtimetest.RecordingEntry{T: 13, Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`},
				),
			}
		},
		Interactions: []runtimetest.InteractionScenario{
			{
				Name: "permission",
				Kind: runtime.InteractionPermission,
				Cancel: &runtimetest.CancelExpectation{VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if !strings.Contains(strings.Join(writes, "\n"), `"cancelled"`) {
						t.Errorf("cancel writes %v lack the native cancelled outcome", writes)
					}
				}},
				Build: func(_ *testing.T, holderID string) runtimetest.Scenario {
					return runtimetest.Scenario{
						HolderID: holderID,
						Transport: handshakeEntries(genInitResp, genNewResp,
							runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"` + sid + `","toolCall":{"toolCallId":"g-p1","name":"shell","title":"ls"},"options":[{"optionId":"yes","name":"Allow","kind":"allow_once"}]}}`},
						),
					}
				},
				Resolution: func(op runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind:       runtime.InteractionPermission,
						Permission: &runtime.PermissionDecision{OptionID: op.Permission.Options[0].ID},
					}
				},
			},
			{
				Name:   "form",
				Kind:   runtime.InteractionForm,
				Cancel: &runtimetest.CancelExpectation{Unsupported: true}, // own cancel action (FormCancel / PlanAbandon)
				Build: func(_ *testing.T, holderID string) runtimetest.Scenario {
					return runtimetest.Scenario{
						HolderID: holderID,
						Transport: handshakeEntries(genInitResp, genNewResp,
							runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","id":2,"method":"elicitation/create","params":{"sessionId":"` + sid + `","toolCallId":"g-f1","mode":"form","message":"Input","requestedSchema":{"type":"object"}}}`},
						),
					}
				},
				Resolution: func(_ runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind: runtime.InteractionForm,
						Form: &runtime.FormDecision{Action: runtime.FormDecline},
					}
				},
				VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					var m map[string]any
					if len(writes) == 0 || json.Unmarshal([]byte(writes[0]), &m) != nil {
						t.Fatalf("invalid form response write: %v", writes)
					}
				},
			},
		},
		Interrupt: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(genInitResp, genNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
					runtimetest.RecordingEntry{T: 11, Dir: "out", Line: `{"method":"session/cancel"}`},
					runtimetest.RecordingEntry{T: 12, Dir: "in", Line: `{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`},
				),
			}
		},
		BusyDelivery: func(_ *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: handshakeEntries(genInitResp, genNewResp,
					runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
				),
			}
		},
		UnknownAndNoise: func(_ *testing.T) runtimetest.UnknownNoiseScenario {
			return runtimetest.UnknownNoiseScenario{
				Scenario: runtimetest.Scenario{Transport: handshakeEntries(genInitResp, genNewResp)},
				InjectUnknown: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"_generic/mystery","params":{"k":"v"}}`)
				},
				UnknownRawType: "acp:_generic/mystery",
			}
		},
		CrashSettlement: func(_ *testing.T) runtimetest.Scenario {
			tr := handshakeEntries(genInitResp, genNewResp,
				runtimetest.RecordingEntry{T: 10, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"tool_call","toolCallId":"g-crash","name":"bash","status":"in_progress"}}}`},
			)
			return runtimetest.Scenario{
				Transport: tr,
				Drive: func(_ context.Context, rt *runtimetest.ReplayTransport) {
					time.Sleep(20 * time.Millisecond)
					rt.PushExit(2, "crash")
				},
			}
		},
		DaemonRestartAttach: func(_ *testing.T) runtimetest.AttachScenario {
			return runtimetest.AttachScenario{
				Scenario: runtimetest.Scenario{
					Transport: handshakeEntries(genInitResp, genNewResp,
						runtimetest.RecordingEntry{T: 10, Dir: "out", Line: `{"method":"session/prompt"}`},
						runtimetest.RecordingEntry{T: 11, Dir: "in", Line: `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"gen1-"}}}}`},
					),
				},
				ReadyToDetach: func(ev runtime.Event) bool {
					td, ok := ev.(runtime.TextDeltaEvent)
					return ok && td.Delta == "gen1-"
				},
				PushSecondHalf: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"gen2 你好"}}}}`)
					tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
				},
			}
		},
		IdleAndWatchdog: func(_ *testing.T) runtimetest.IdleWatchdogScenario {
			return runtimetest.IdleWatchdogScenario{
				Scenario: runtimetest.Scenario{Transport: handshakeEntries(genInitResp, genNewResp)},
				TriggerBusy: func(ctx context.Context, r runtime.Runner, _ *runtimetest.ReplayTransport) error {
					_, err := r.Send(ctx, runtime.TurnInput{Text: "busy", When: runtime.WhenNowIfIdle})
					return err
				},
				WaitBusy: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnStartedEvent)
					return ok
				},
				FinishBusy: func(_ context.Context, _ runtime.Runner, tr *runtimetest.ReplayTransport) error {
					tr.PushStdoutLine(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
					return nil
				},
				WaitIdle: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnEndedEvent)
					return ok
				},
			}
		},
		TurnIDUniqueness: func(_ *testing.T) runtimetest.TurnIDUniquenessScenario {
			return uniquenessScenario(genInitResp, genNewResp, sid, runtime.LauncherConfig{Name: "generic-acp", Agent: runtime.Kind("acp"), Command: []string{"my-acp-agent", "--stdio"}})
		},
	})
}
