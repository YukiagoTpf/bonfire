package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestContractSuite(t *testing.T) {
	runtimetest.RunContractSuite(t, runtimetest.SuiteConfig{
		NewAdapter:  func(*testing.T) runtime.Adapter { return newTestAdapter() },
		Launcher:    runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude, Command: []string{"claude"}},
		FixturesDir: "testdata",
		Timeout:     10 * time.Second,

		BasicTurn: func(t *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{Transport: runtimetest.NewReplayTransport(load(t, "basic_turn.jsonl")...)}
		},
		HandshakeFail: func(*testing.T) runtimetest.Scenario {
			tr := runtimetest.NewManualTransport()
			tr.SetOnWrite(func(_ []byte, tr *runtimetest.ReplayTransport) {
				tr.PushStderr([]byte("Error: Invalid API key · Please run /login\n"))
				tr.PushExit(1, "")
			})
			return runtimetest.Scenario{Transport: tr}
		},

		// The CLI opens a turn by itself when a background task it reported ends.
		AgentInitiatedTurn: func(t *testing.T) runtimetest.Scenario {
			es := load(t, "background_wake.jsonl")
			_, tail := cut(es, func(e runtimetest.RecordingEntry) bool {
				return e.Dir == "out" && strings.Contains(e.Line, `"subtype":"stop_task"`)
			})
			return runtimetest.Scenario{
				Transport: runtimetest.NewReplayTransport(initEntries(t)...),
				Drive:     func(_ context.Context, tr *runtimetest.ReplayTransport) { pushIn(tr, tail) },
			}
		},

		ToolCall: func(t *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{Transport: runtimetest.NewReplayTransport(load(t, "tools_write_edit.jsonl")...)}
		},
		CheckToolEvents: func(t *testing.T, evs []runtime.Event) {
			for _, st := range find[runtime.ToolStartedEvent](evs) {
				if st.ToolName == "Write" && (st.ToolKind != runtime.ToolEdit || !strings.HasSuffix(st.FilePath, "r.txt")) {
					t.Errorf("Write tool mapped to %+v", st)
				}
			}
		},

		// Interaction fixtures start with the CLI's own lines: the client prompt that led to
		// the card is dropped so the card arrives without a Send.
		Interactions: []runtimetest.InteractionScenario{
			{
				Name: "bash", Kind: runtime.InteractionPermission,
				Cancel: &runtimetest.CancelExpectation{Unsupported: true},
				Build: func(t *testing.T, holder string) runtimetest.Scenario {
					return runtimetest.Scenario{HolderID: holder, Transport: runtimetest.NewReplayTransport(without(load(t, "permission_bash.jsonl"), isUserWrite)...)}
				},
				Resolution: func(op runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: optAllow}}
				},
				VerifyWrite: func(t *testing.T, writes []string, op runtime.InteractionOpenedEvent) {
					w := strings.Join(writes, "\n")
					if !strings.Contains(w, `"behavior":"allow"`) || !strings.Contains(w, op.NativeRequestID) {
						t.Errorf("allow write %q does not answer request %s", w, op.NativeRequestID)
					}
				},
			},
			{
				Name: "ask", Kind: runtime.InteractionQuestion,
				Build: func(t *testing.T, holder string) runtimetest.Scenario {
					return runtimetest.Scenario{HolderID: holder, Transport: runtimetest.NewReplayTransport(without(load(t, "ask_question.jsonl"), isUserWrite)...)}
				},
				Resolution: func(op runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{Kind: runtime.InteractionQuestion, Answers: []runtime.QuestionAnswer{{QuestionID: op.Questions[0].ID, Selected: []string{"蓝色"}}}}
				},
				VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if w := strings.Join(writes, ""); !strings.Contains(w, `"answers":{"喜欢哪种颜色？":"蓝色"}`) {
						t.Errorf("answer write %q lacks the answer keyed by question text", w)
					}
				},
			},
			{
				Name: "plan", Kind: runtime.InteractionPlan,
				Build: func(t *testing.T, holder string) runtimetest.Scenario {
					return runtimetest.Scenario{HolderID: holder, Transport: runtimetest.NewReplayTransport(without(load(t, "plan_approve.jsonl"), isUserWrite)...)}
				},
				Resolution: func(runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{Kind: runtime.InteractionPlan, Plan: &runtime.PlanDecision{Action: runtime.PlanApprove, Mode: "acceptEdits"}}
				},
				VerifyWrite: func(t *testing.T, writes []string, _ runtime.InteractionOpenedEvent) {
					if len(writes) != 1 || !strings.Contains(writes[0], `"type":"setMode"`) || !strings.Contains(writes[0], `"mode":"acceptEdits"`) {
						t.Errorf("plan approval should be one allow with setMode, got %q", writes)
					}
				},
			},
		},

		Interrupt: func(t *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{Transport: runtimetest.NewReplayTransport(load(t, "interrupt.jsonl")...)}
		},
		// Stop right after sending: the CLI has not begun reading the prompt, so it is
		// withdrawn rather than interrupted.
		EarlyStop: func(*testing.T) runtimetest.Scenario {
			return manualScenario(map[string]func(map[string]any) []string{
				"cancel_async_message": func(m map[string]any) []string {
					uuid := m["request"].(map[string]any)["message_uuid"].(string)
					return []string{
						`{"type":"command_lifecycle","command_uuid":"` + uuid + `","state":"cancelled"}`,
						`{"type":"control_response","response":{"subtype":"success","request_id":"$ID","response":{"cancelled":true}}}`,
					}
				},
			})
		},

		// Recorded: prompt, then a message while the tool runs (the suite's steer). The
		// recording goes on with messages and a withdraw the suite no longer sends.
		BusyDelivery: func(t *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{Transport: runtimetest.NewReplayTransport(load(t, "busy_steer.jsonl")...)}
		},

		IdleForCapsGuard: func(t *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{Transport: runtimetest.NewReplayTransport(initEntries(t)...)}
		},

		UnknownAndNoise: func(t *testing.T) runtimetest.UnknownNoiseScenario {
			return runtimetest.UnknownNoiseScenario{
				Scenario:       runtimetest.Scenario{Transport: runtimetest.NewReplayTransport(initEntries(t)...)},
				NoiseRawTypes:  []string{"claude:keep_alive", "claude:system/hook_started", "claude:tool_progress", "claude:system/thinking_tokens"},
				UnknownRawType: "claude:brand_new_future_event",
				InjectNoise: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"type":"keep_alive"}`)
					tr.PushStdoutLine(`{"type":"system","subtype":"hook_started","hook_id":"h1","hook_name":"SessionStart:startup","hook_event":"SessionStart","uuid":"u1","session_id":"` + fixtureSession + `"}`)
					tr.PushStdoutLine(`{"type":"tool_progress","tool_use_id":"toolu_x-heartbeat-0","tool_name":"Bash","parent_tool_use_id":"toolu_x","elapsed_time_seconds":30,"heartbeat":true}`)
					tr.PushStdoutLine(`{"type":"system","subtype":"thinking_tokens","estimated_tokens":50,"estimated_tokens_delta":50}`)
				},
				InjectUnknown: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"type":"brand_new_future_event","detail":"from a newer Claude Code"}`)
				},
			}
		},

		// Killed mid-turn while a tool runs and its permission card is open.
		CrashSettlement: func(t *testing.T) runtimetest.Scenario {
			es := without(load(t, "crash_midturn.jsonl"), func(e runtimetest.RecordingEntry) bool {
				return isUserWrite(e) || isControlResponseWrite(e)
			})
			return runtimetest.Scenario{
				Transport: runtimetest.NewReplayTransport(es...),
				Drive:     func(_ context.Context, tr *runtimetest.ReplayTransport) { tr.PushExit(-1, "signal: killed") },
			}
		},

		// A turn whose answer ("红色") arrives after the cut, so restarts are also tested
		// with a frame split inside a multi-byte character.
		DaemonRestartAttach: func(t *testing.T) runtimetest.AttachScenario {
			first, rest := cut(load(t, "image.jsonl"), func(e runtimetest.RecordingEntry) bool {
				return e.Dir == "in" && strings.Contains(e.Line, `"text_delta"`)
			})
			return runtimetest.AttachScenario{
				Scenario: runtimetest.Scenario{HolderID: "holder-restart", Transport: runtimetest.NewReplayTransport(first...)},
				ReadyToDetach: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TextDeltaEvent)
					return ok
				},
				PushSecondHalf: func(tr *runtimetest.ReplayTransport) { pushIn(tr, rest) },
			}
		},

		IdleAndWatchdog: func(t *testing.T) runtimetest.IdleWatchdogScenario {
			es := load(t, "subagent_background.jsonl")
			var started, ended []runtimetest.RecordingEntry
			for _, e := range es {
				if e.Dir != "in" || !strings.Contains(e.Line, `"task_id":"bapkf13fb"`) {
					continue
				}
				if strings.Contains(e.Line, `"subtype":"task_started"`) {
					started = append(started, e)
				} else if strings.Contains(e.Line, `"subtype":"task_notification"`) {
					ended = append(ended, e)
				}
			}
			return runtimetest.IdleWatchdogScenario{
				Scenario: runtimetest.Scenario{Transport: runtimetest.NewReplayTransport(initEntries(t)...)},
				TriggerBusy: func(_ context.Context, _ runtime.Runner, tr *runtimetest.ReplayTransport) error {
					pushIn(tr, started)
					return nil
				},
				WaitBusy: func(ev runtime.Event) bool {
					e, ok := ev.(runtime.BackgroundTaskEvent)
					return ok && e.Task.State == "running"
				},
				FinishBusy: func(_ context.Context, _ runtime.Runner, tr *runtimetest.ReplayTransport) error {
					pushIn(tr, ended)
					return nil
				},
				WaitIdle: func(ev runtime.Event) bool {
					e, ok := ev.(runtime.BackgroundTaskEvent)
					return ok && e.Task.State != "running"
				},
			}
		},
		// User turns take the message uuid as TurnID (random in production; a per-adapter
		// sequence here), turns the CLI opens take "auto-<holder>-<n>" with n kept in the
		// checkpoint. The turn after Attach is one the CLI opens; the resumed process runs
		// in another holder.
		TurnIDUniqueness: func(*testing.T) runtimetest.TurnIDUniquenessScenario {
			resume := defaultReq()
			resume.ResumeNativeID = fixtureSession
			return runtimetest.TurnIDUniquenessScenario{
				Process1: runtimetest.Scenario{HolderID: "holder-uniq-1", Transport: autoTurns()},
				AttachNextTurn: func(_ context.Context, _ runtime.Runner, tr *runtimetest.ReplayTransport) error {
					tr.PushStdoutLine(initLine)
					tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_w","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"text","text":"woke up"}]}}`)
					tr.PushStdoutLine(resultLine)
					return nil
				},
				ResumedProcess: runtimetest.Scenario{HolderID: "holder-uniq-2", Transport: autoTurns(), OpenReq: &resume},
			}
		},
	})
}

// autoTurns is a manual transport whose CLI runs every user message as a short turn.
func autoTurns() *runtimetest.ReplayTransport {
	tr := runtimetest.NewManualTransport()
	answer := responder(map[string]func(map[string]any) []string{"initialize": success(initAnswer)})
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		answer(p, tr)
		var m map[string]any
		if json.Unmarshal(p, &m) != nil || m["type"] != "user" {
			return
		}
		id := fmt.Sprint(m["uuid"])
		tr.PushStdoutLine(lifecycle(id, "started"))
		tr.PushStdoutLine(initLine)
		tr.PushStdoutLine(`{"type":"assistant","message":{"id":"msg_` + id + `","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"text","text":"ok"}]}}`)
		tr.PushStdoutLine(resultLine)
		tr.PushStdoutLine(lifecycle(id, "completed"))
	})
	return tr
}
