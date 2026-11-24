package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// This file wires the shared 13-item contract suite plus Pi-specific regressions.
// Every scenario is a scripted replay: one "out" line (what Bonfire writes) is
// followed by the "in" frames Pi answered with. The frames are taken from the
// real recordings in testdata, trimmed to the smallest sequence that still shows
// the behaviour.

const (
	sessionID   = "01a20d48-0000-7000-8000-000000000001"
	sessionFile = "/home/me/.pi/agent/sessions/--home-me-project--/2026-11-24T11-00-00-000Z_" + sessionID + ".jsonl"
	testCwd     = "/home/me/project"
)

// stateJSON is the get_state payload of a fresh Pi 1.6.0 session (one line: the
// wire format is JSONL and frames are split on newlines).
const stateJSON = `{"model":{"id":"deepseek-flash","name":"DeepSeek V4.1 Flash","api":"openai-completions","provider":"deepseek","reasoning":true,"thinkingLevelMap":{"minimal":null,"low":"low","medium":null,"high":"high","max":"max"},"input":["text","image"],"contextWindow":1000000,"maxTokens":384000},"thinkingLevel":"high","isStreaming":false,"isCompacting":false,"steeringMode":"one-at-a-time","followUpMode":"one-at-a-time","sessionFile":"` + sessionFile + `","sessionId":"` + sessionID + `","sessionName":"spike session","autoCompactionEnabled":true,"messageCount":0,"pendingMessageCount":0}`

func resp(cmd, id, data string) string {
	if data == "" {
		return fmt.Sprintf(`{"type":"response","id":%q,"command":%q,"success":true}`, id, cmd)
	}
	return fmt.Sprintf(`{"type":"response","id":%q,"command":%q,"success":true,"data":%s}`, id, cmd, data)
}

func failResp(cmd, id, msg string) string {
	return fmt.Sprintf(`{"type":"response","id":%q,"command":%q,"success":false,"error":%q}`, id, cmd, msg)
}

// usage is a Pi usage block for assistant messages.
const usage = `{"input":150,"output":8,"cacheRead":2816,"cacheWrite":4,"reasoning":3,"totalTokens":2978,"cost":{"input":0.000045,"output":0.0000096,"cacheRead":0.0000169,"cacheWrite":0.000015,"total":0.00009,"totalFromProvider":false}}`

func assistantEnd(text, stop string) string {
	content := fmt.Sprintf(`[{"type":"text","text":%q}]`, text)
	return fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","content":%s,"stopReason":%q,`+
		`"provider":"deepseek","model":"deepseek-flash","api":"openai-completions","usage":%s,"timestamp":1795518445718}}`,
		content, stop, usage)
}

func userEnd(text string) string {
	return fmt.Sprintf(`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":%q}],"timestamp":1795518445700}}`, text)
}

func userStart(text string) string {
	return fmt.Sprintf(`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":%q}],"timestamp":1795518445700}}`, text)
}

func assistantStart() string {
	return `{"type":"message_start","message":{"role":"assistant","content":[],"stopReason":"pending","timestamp":1795518445710}}`
}

func textDelta(s string) string {
	return fmt.Sprintf(`{"type":"message_update","usage":{},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":%q}}`, s)
}

func thinkingDelta(s string) string {
	return fmt.Sprintf(`{"type":"message_update","usage":{},"assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":%q}}`, s)
}

func turnEnd(stop string) string {
	return fmt.Sprintf(`{"type":"turn_end","message":{"role":"assistant","content":[],"stopReason":%q},"toolResults":[]}`, stop)
}

const (
	frameAgentStart   = `{"type":"agent_start"}`
	frameSettled      = `{"type":"agent_settled","aborted":false}`
	frameSettledAbort = `{"type":"agent_settled","aborted":true}`
	frameTurnStart    = `{"type":"turn_start"}`
	frameAgentEnd     = `{"type":"agent_end","messages":[],"willRetry":false}`
)

// toolStartFrame is a write tool call exactly as Pi reports it.
const toolStartFrame = `{"type":"tool_execution_start","toolCallId":"call_a1","toolName":"write",` +
	`"args":{"path":"a.txt","content":"hi\n"}}`

const toolEndFrame = `{"type":"tool_execution_end","toolCallId":"call_a1","toolName":"write",` +
	`"result":{"content":[{"type":"text","text":"Successfully wrote to a.txt"}]},"isError":false,"durationMs":1}`

// step is one scripted exchange: one client write and the frames it unlocked.
type step struct {
	cmd string
	in  []string
}

// script builds a ReplayTransport from steps with strictly increasing timestamps.
func script(steps ...step) *runtimetest.ReplayTransport {
	var entries []runtimetest.RecordingEntry
	t := int64(0)
	for _, st := range steps {
		if st.cmd != "" {
			t += 5
			entries = append(entries, runtimetest.RecordingEntry{T: t, Dir: "out", Line: st.cmd})
		}
		for _, f := range st.in {
			t++
			entries = append(entries, runtimetest.RecordingEntry{T: t, Dir: "in", Line: f})
		}
	}
	return runtimetest.NewReplayTransport(entries...)
}

// strictScript is a script whose writes are verified verbatim (JSON-canonical).
func strictScript(steps ...step) *runtimetest.ReplayTransport {
	tr := script(steps...)
	tr.SetStrict(true)
	return tr
}

func launcher() runtime.LauncherConfig {
	return runtime.LauncherConfig{Name: "pi", Agent: runtime.KindPi, Command: []string{"pi"}}
}

func openReq(t *testing.T) runtime.OpenReq {
	t.Helper()
	return runtime.OpenReq{SessionKey: "sess-1", Launcher: launcher(), Cwd: testCwd}
}

// ---------------------------------------------------------------- suite

// handshakeStep is the synthetic handshake: Pi's first record is our get_state.
func handshakeStep(extra ...string) step {
	in := append([]string{resp("get_state", "bonfire-1", stateJSON)}, extra...)
	return step{cmd: `{"type":"get_state","id":"bonfire-1"}`, in: in}
}

func basicTurn(t *testing.T) runtimetest.Scenario {
	t.Helper()
	return runtimetest.Scenario{Transport: strictScript(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"hello"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart,
				userStart("hello"), userEnd("hello"),
				assistantStart(), textDelta("Hel"), textDelta("lo"),
				`{"type":"message_update","usage":{},"assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":"Hello"}}`,
				assistantEnd("Hello", "stop"),
				turnEnd("stop"), frameAgentEnd, frameSettled,
			},
		},
	), HolderID: "holder-0001"}
}

func toolCall(t *testing.T) runtimetest.Scenario {
	t.Helper()
	return runtimetest.Scenario{Transport: strictScript(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"run tool"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart,
				userStart("run tool"), userEnd("run tool"),
				assistantStart(), thinkingDelta("plan"),
				assistantEnd("", "toolUse"),
				toolStartFrame, toolEndFrame,
				`{"type":"message_end","message":{"role":"toolResult","toolCallId":"call_a1","toolName":"write","content":[{"type":"text","text":"Successfully wrote to a.txt"}],"isError":false}}`,
				// Pi closes its own turn around the tool batch and opens the next
				// one; the hub turn must stay open across both.
				turnEnd("toolUse"), frameTurnStart,
				assistantStart(), textDelta("done"),
				assistantEnd("done", "stop"),
				turnEnd("stop"), frameAgentEnd, frameSettled,
			},
		},
	), HolderID: "holder-0001"}
}

// agentInitiated drives a turn Pi opens by itself after an autonomous queue update.
func agentInitiated(t *testing.T) runtimetest.Scenario {
	t.Helper()
	tr := script(handshakeStep())
	return runtimetest.Scenario{
		Transport: tr,
		HolderID:  "holder-0001",
		Drive: func(ctx context.Context, tr *runtimetest.ReplayTransport) {
			for _, f := range []string{
				`{"type":"queue_update","steering":[],"followUp":["finish up"]}`,
				frameAgentStart, frameTurnStart,
				userStart("finish up"), userEnd("finish up"),
				assistantStart(), assistantEnd("done", "stop"),
				turnEnd("stop"), frameAgentEnd, frameSettled,
			} {
				tr.PushStdoutLine(f)
			}
		},
	}
}

const confirmFrame = `{"type":"extension_ui_request","id":"uuid-confirm-1","method":"confirm",` +
	`"title":"Confirm title","message":"Allow the thing?"}`

const notifyFrame = `{"type":"extension_ui_request","id":"uuid-notify-1","method":"notify",` +
	`"message":"confirm=true","notifyType":"info"}`

func dialogInteraction(t *testing.T) runtimetest.InteractionScenario {
	return runtimetest.InteractionScenario{
		Name: "confirm",
		Kind: runtime.InteractionDialog,
		Build: func(t *testing.T, holderID string) runtimetest.Scenario {
			return runtimetest.Scenario{
				Transport: strictScript(
					handshakeStep(confirmFrame),
					step{
						cmd: `{"type":"extension_ui_response","id":"uuid-confirm-1","confirmed":true}`,
						in:  []string{notifyFrame},
					},
				),
				HolderID: holderID,
			}
		},
		Resolution: func(opened runtime.InteractionOpenedEvent) runtime.Resolution {
			confirmed := true
			return runtime.Resolution{
				Kind:   runtime.InteractionDialog,
				Dialog: &runtime.DialogDecision{Confirmed: &confirmed, OptionKey: "confirm"},
			}
		},
		VerifyWrite: func(t *testing.T, writes []string, opened runtime.InteractionOpenedEvent) {
			t.Helper()
			if len(writes) != 1 {
				t.Fatalf("expected one write, got %v", writes)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(writes[0]), &got); err != nil {
				t.Fatalf("write is not JSON: %v", err)
			}
			if got["type"] != evtExtensionUIResp || got["id"] != "uuid-confirm-1" || got["confirmed"] != true {
				t.Fatalf("unexpected extension_ui_response: %s", writes[0])
			}
		},
	}
}

func interruptScenario(t *testing.T) runtimetest.Scenario {
	t.Helper()
	return runtimetest.Scenario{Transport: script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"long task"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart,
				userStart("long task"), userEnd("long task"),
				assistantStart(), textDelta("coun"),
			},
		},
		step{
			cmd: `{"type":"abort","id":"bonfire-3"}`,
			in: []string{
				resp(cmdAbort, "bonfire-3", ""),
				assistantEnd("", "aborted"),
				turnEnd("aborted"), frameAgentEnd, frameSettledAbort,
			},
		},
	), HolderID: "holder-0001"}
}

func earlyStop(t *testing.T) runtimetest.Scenario {
	t.Helper()
	return runtimetest.Scenario{Transport: script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"early stop"}`,
			in:  []string{resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`)},
		},
		step{
			cmd: `{"type":"abort","id":"bonfire-3"}`,
			in: []string{
				resp(cmdAbort, "bonfire-3", ""),
				frameAgentStart, frameTurnStart,
				userStart("early stop"), userEnd("early stop"),
				assistantStart(), assistantEnd("", "aborted"),
				turnEnd("aborted"), frameAgentEnd, frameSettledAbort,
			},
		},
	), HolderID: "holder-0001"}
}

func busyDelivery(t *testing.T) runtimetest.Scenario {
	t.Helper()
	return runtimetest.Scenario{Transport: script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"turn 1"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart,
				userStart("turn 1"), userEnd("turn 1"),
				assistantStart(), textDelta("work"),
			},
		},
		// Pi announces the queued message before it answers the command.
		step{
			cmd: `{"type":"prompt","id":"bonfire-3","message":"steer msg","streamingBehavior":"steer"}`,
			in: []string{
				`{"type":"queue_update","steering":["steer msg"],"followUp":[]}`,
				resp(cmdPrompt, "bonfire-3", `{"disposition":"queued"}`),
			},
		},
		step{
			cmd: `{"type":"prompt","id":"bonfire-4","message":"follow up","streamingBehavior":"followUp"}`,
			in: []string{
				`{"type":"queue_update","steering":["steer msg"],"followUp":["follow up"]}`,
				resp(cmdPrompt, "bonfire-4", `{"disposition":"queued"}`),
			},
		},
		step{
			cmd: `{"type":"clear_queue","id":"bonfire-5"}`,
			in: []string{
				resp(cmdClearQueue, "bonfire-5", `{"steering":["steer msg"],"followUp":["follow up"]}`),
				`{"type":"queue_update","steering":[],"followUp":[]}`,
			},
		},
	), HolderID: "holder-0001"}
}

func unknownAndNoise(t *testing.T) runtimetest.UnknownNoiseScenario {
	t.Helper()
	return runtimetest.UnknownNoiseScenario{
		Scenario: runtimetest.Scenario{Transport: script(handshakeStep()), HolderID: "holder-0001"},
		InjectUnknown: func(tr *runtimetest.ReplayTransport) {
			tr.PushStdoutLine(`{"type":"future_capability","payload":{"x":1}}`)
		},
		UnknownRawType: "pi:future_capability",
		InjectNoise: func(tr *runtimetest.ReplayTransport) {
			tr.PushStdoutLine(`{"type":"entry_appended","entry":{"type":"context_edit","id":"5e3fd3d1"}}`)
			tr.PushStdoutLine(`{"type":"extension_ui_request","id":"uuid-3","method":"setStatus","statusKey":"x","statusText":"y"}`)
		},
		NoiseRawTypes: []string{"pi:entry_appended", "pi:setStatus"},
	}
}

func crashSettlement(t *testing.T) runtimetest.Scenario {
	t.Helper()
	tr := script(handshakeStep())
	return runtimetest.Scenario{
		Transport: tr,
		HolderID:  "holder-0001",
		Drive: func(ctx context.Context, tr *runtimetest.ReplayTransport) {
			tr.PushStdoutLine(confirmFrame)
			tr.PushStdoutLine(toolStartFrame)
			tr.PushExit(1, "")
		},
	}
}

func turnIndependentInteraction(t *testing.T) runtimetest.Scenario {
	t.Helper()
	tr := script(handshakeStep())
	return runtimetest.Scenario{
		Transport: tr,
		HolderID:  "holder-0001",
		Drive: func(ctx context.Context, tr *runtimetest.ReplayTransport) {
			for _, f := range []string{
				frameAgentStart, frameTurnStart,
				userStart("hi"), userEnd("hi"),
				confirmFrame,
				assistantStart(), assistantEnd("ok", "stop"),
				turnEnd("stop"), frameAgentEnd, frameSettled,
			} {
				tr.PushStdoutLine(f)
			}
		},
	}
}

func daemonRestart(t *testing.T) runtimetest.AttachScenario {
	t.Helper()
	return runtimetest.AttachScenario{
		Scenario: runtimetest.Scenario{
			Transport: script(
				handshakeStep(),
				step{
					cmd: `{"type":"prompt","id":"bonfire-2","message":"before restart"}`,
					in: []string{
						resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
						frameAgentStart, frameTurnStart,
						userStart("before restart"), userEnd("before restart"),
						assistantStart(), textDelta("Hel"),
					},
				},
			),
			HolderID: "holder-0001",
		},
		ReadyToDetach: func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TextDeltaEvent)
			return ok
		},
		PushSecondHalf: func(tr *runtimetest.ReplayTransport) {
			for _, f := range []string{
				textDelta("lo"), assistantEnd("Hello", "stop"),
				turnEnd("stop"), frameAgentEnd, frameSettled,
			} {
				tr.PushStdoutLine(f)
			}
		},
	}
}

func idleAndWatchdog(t *testing.T) runtimetest.IdleWatchdogScenario {
	t.Helper()
	return runtimetest.IdleWatchdogScenario{
		Scenario: runtimetest.Scenario{
			Transport: script(
				handshakeStep(),
				step{
					cmd: `{"type":"prompt","id":"bonfire-2","message":"work"}`,
					in: []string{
						resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
						frameAgentStart, frameTurnStart,
						userStart("work"), userEnd("work"),
						assistantStart(),
					},
				},
			),
			HolderID: "holder-0001",
		},
		TriggerBusy: func(ctx context.Context, r runtime.Runner, tr *runtimetest.ReplayTransport) error {
			_, err := r.Send(ctx, runtime.TurnInput{Text: "work", When: runtime.WhenNowIfIdle})
			return err
		},
		WaitBusy: func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnStartedEvent)
			return ok
		},
		FinishBusy: func(ctx context.Context, r runtime.Runner, tr *runtimetest.ReplayTransport) error {
			for _, f := range []string{
				assistantEnd("done", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
			} {
				tr.PushStdoutLine(f)
			}
			// Frames are consumed asynchronously; wait until the runner has
			// actually settled before asking about idle release.
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if ok, _ := r.CanIdleRelease(); ok {
					return nil
				}
				time.Sleep(time.Millisecond)
			}
			return fmt.Errorf("runner did not become idle")
		},
		WaitIdle: func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		},
	}
}

// suiteConfig assembles every scenario the contract suite requires.
func suiteConfig(t *testing.T) runtimetest.SuiteConfig {
	return runtimetest.SuiteConfig{
		NewAdapter: func(t *testing.T) runtime.Adapter { return New() },
		Launcher:   launcher(),
		OpenReq:    openReq,
		PrepareHost: func(t *testing.T, host *runtimetest.FakeHost) {
			host.SetBinary("pi", "/usr/local/bin/pi")
		},
		BasicTurn:          basicTurn,
		AgentInitiatedTurn: agentInitiated,
		ToolCall:           toolCall,
		CheckToolEvents: func(t *testing.T, evs []runtime.Event) {
			t.Helper()
			var started *runtime.ToolStartedEvent
			for _, ev := range evs {
				if e, ok := ev.(runtime.ToolStartedEvent); ok {
					started = &e
				}
			}
			if started == nil {
				t.Fatal("no ToolStartedEvent")
			}
			if started.ToolKind != runtime.ToolEdit || started.FilePath != "a.txt" {
				t.Errorf("tool classification = %q/%q, want edit/a.txt", started.ToolKind, started.FilePath)
			}
			if started.Diff != "" || started.LinesAdded != 0 {
				t.Errorf("Pi reports no diff; got diff=%q lines=%d", started.Diff, started.LinesAdded)
			}
		},
		Interactions: []runtimetest.InteractionScenario{dialogInteraction(t)},
		Interrupt:    interruptScenario,
		EarlyStop:    earlyStop,
		BusyDelivery: busyDelivery,
		IdleForCapsGuard: func(t *testing.T) runtimetest.Scenario {
			t.Helper()
			return runtimetest.Scenario{Transport: script(handshakeStep()), HolderID: "holder-0001"}
		},
		UnknownAndNoise:            unknownAndNoise,
		CrashSettlement:            crashSettlement,
		TurnIndependentInteraction: turnIndependentInteraction,
		DaemonRestartAttach:        daemonRestart,
		IdleAndWatchdog:            idleAndWatchdog,
		FixturesDir:                "testdata",
	}
}

func TestContractSuite(t *testing.T) {
	runtimetest.RunContractSuite(t, suiteConfig(t))
}

// ---------------------------------------------------------------- regressions

// TestOpenFailuresReportStderr covers A-Pi-6: a startup failure is only visible
// as an exit code and plain-text stderr, so Open must surface it.
func TestOpenFailuresReportStderr(t *testing.T) {
	ctx := context.Background()
	ad := New()
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	tr := runtimetest.NewManualTransport()
	tr.PushStderr([]byte("Error: Failed to load extension \"/home/me/ext/broken.ts\": boom\n"))
	tr.PushExit(1, "")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-x"}, nil
	}
	_, err := ad.Open(ctx, host, openReq(t))
	if err == nil {
		t.Fatal("Open succeeded although the process exited instead of answering get_state")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("Open error does not quote stderr: %v", err)
	}
}

// TestOpenSendsGetStateFirst pins the synthetic handshake (A-Pi-1).
func TestOpenSendsGetStateFirst(t *testing.T) {
	ctx := context.Background()
	tr := strictScript(handshakeStep())
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := tr.WriteLines(); len(got) != 1 || !strings.Contains(got[0], `"get_state"`) {
		t.Fatalf("first write must be get_state, got %v", got)
	}
	if r.Ref().NativeID != sessionID {
		t.Fatalf("Ref = %q, want the id from get_state", r.Ref().NativeID)
	}
	if state := r.State(); state.HistoryID != sessionFile || state.HolderID != "holder-1" {
		t.Fatalf("unexpected state: %+v", state)
	}
	_ = r.Close(ctx, true)
}

// TestCloseAbortsBeforeClosingStdin covers A-Pi-2: closing stdin mid-turn throws
// the turn away, so Close must abort and wait first.
func TestCloseAbortsBeforeClosingStdin(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"work"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("work"), userEnd("work"), assistantStart(),
			},
		},
		step{
			cmd: `{"type":"abort","id":"bonfire-3"}`,
			in: []string{
				resp(cmdAbort, "bonfire-3", ""),
				assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd, frameSettledAbort,
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "work"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })

	if err := r.Close(ctx, false); err != nil {
		t.Fatalf("Close: %v", err)
	}
	writes := strings.Join(tr.WriteLines(), "\n")
	if !strings.Contains(writes, `"abort"`) {
		t.Fatalf("Close did not abort the running turn first: %v", tr.WriteLines())
	}
	if !tr.StdinClosed() {
		t.Fatal("Close did not close stdin")
	}
}

// TestUnansweredDialogKeepsSessionUsable covers the Pi-specific hazard: a dialog
// nobody answers never produces a response, but the session stays usable.
func TestUnansweredDialogKeepsSessionUsable(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(confirmFrame),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"after dialog"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("after dialog"), userEnd("after dialog"),
				assistantStart(), assistantEnd("done", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	opened := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	if opened.Dialog == nil || opened.Dialog.DialogKind != "confirm" || !opened.SurvivesTurnEnd {
		t.Fatalf("unexpected dialog card: %+v", opened)
	}
	if ok, reason := r.CanIdleRelease(); ok {
		t.Fatalf("CanIdleRelease = true with an open dialog (%s)", reason)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "after dialog"}); err != nil {
		t.Fatalf("Send with a pending dialog: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	_ = r.Close(ctx, true)
}

// TestSystemPromptIsNotAnItem: get_messages carries the assembled system prompt;
// it must never surface as a conversation item.
func TestSystemPromptIsNotAnItem(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(`{"type":"message_end","message":{"role":"system","content":"","sections":{"preamble":"secret"}}}`),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"hi"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("hi"), userEnd("hi"),
				assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	for _, ev := range evs {
		if msg, ok := ev.(runtime.MessageEvent); ok && msg.Role == runtime.RoleSystem {
			t.Fatalf("system prompt leaked as a MessageEvent: %+v", msg)
		}
	}
	_ = r.Close(ctx, true)
}

// TestExtensionCommandIsHandledNotStarted: an extension command answers
// disposition "handled", which must not leave the runner waiting for a turn.
func TestExtensionCommandIsHandledNotStarted(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"/uidemo"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"handled"}`),
				confirmFrame,
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	res, err := r.Send(ctx, runtime.TurnInput{Text: "/uidemo"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Disposition != runtime.DispositionHandled {
		t.Fatalf("disposition = %q, want handled", res.Disposition)
	}
	opened := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	if opened.Dialog == nil || !opened.SurvivesTurnEnd {
		t.Fatalf("extension dialog card = %+v", opened)
	}
	// A handled command never opens a turn, so the runner must not be waiting for
	// one: otherwise every later prompt would be rejected as busy. (The dialog
	// above still blocks idle release, which is a different state.)
	var st adapterState
	if err := json.Unmarshal(r.State().AdapterState, &st); err != nil {
		t.Fatalf("decode checkpoint: %v", err)
	}
	if st.Turn != nil || st.AwaitingTurn {
		t.Fatalf("runner still waits for a turn after a handled command: turn=%+v awaiting=%v", st.Turn, st.AwaitingTurn)
	}
	_ = r.Close(ctx, true)
}

// TestEffortValidation: Pi silently coerces unknown levels to "off", so the
// adapter rejects them instead.
func TestEffortValidation(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"get_available_thinking_levels","id":"bonfire-2"}`,
			in:  []string{resp(cmdGetThinkingLevels, "bonfire-2", `{"levels":["off","low","high","max"]}`)},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_, err = r.Reconfigure(ctx, runtime.SessionOptions{Effort: "ultra"})
	if err == nil || !strings.Contains(err.Error(), "not offered") {
		t.Fatalf("Reconfigure(effort=ultra) = %v, want an invalid-option error", err)
	}
	if len(tr.WriteLines()) != 2 {
		t.Fatalf("rejected effort must not reach Pi: %v", tr.WriteLines())
	}
	_ = r.Close(ctx, true)
}

// TestCompactFailureIsReported: short sessions cannot compact; the error must
// reach the caller and the notice.
func TestCompactFailureIsReported(t *testing.T) {
	ctx := context.Background()
	const msg = "Compaction failed: Nothing to compact (session too small)"
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"compact","id":"bonfire-2"}`,
			in: []string{
				failResp(cmdCompact, "bonfire-2", msg),
				`{"type":"compaction_end","reason":"manual","aborted":false,"willRetry":false,"errorMessage":"` + msg + `"}`,
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	err = r.Compact(ctx, "")
	if err == nil || !strings.Contains(err.Error(), "too small") {
		t.Fatalf("Compact = %v, want the Pi error", err)
	}
	notice := waitFor(t, r.Events(), func(ev runtime.Event) bool {
		n, ok := ev.(runtime.NoticeEvent)
		return ok && n.NoticeKind == "compacted"
	}).(runtime.NoticeEvent)
	if !notice.IsError || notice.Compaction == nil || notice.Compaction.Error == "" {
		t.Fatalf("compaction notice lost the error: %+v", notice)
	}
	_ = r.Close(ctx, true)
}

// TestForkUpdatesSession covers fork's id switch and lazy session file.
func TestForkUpdatesSession(t *testing.T) {
	ctx := context.Background()
	const forkedID = "01a20d48-0000-7000-8000-0000000000f0"
	forkedState := strings.ReplaceAll(stateJSON, sessionID, forkedID)
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"get_fork_messages","id":"bonfire-2"}`,
			in:  []string{resp(cmdGetForkMessages, "bonfire-2", `{"messages":[{"entryId":"3eacd671","text":"hi"}]}`)},
		},
		step{
			cmd: `{"type":"fork","id":"bonfire-3","entryId":"3eacd671"}`,
			in:  []string{resp(cmdFork, "bonfire-3", `{"text":"hi","cancelled":false}`)},
		},
		step{
			cmd: `{"type":"get_state","id":"bonfire-4"}`,
			in:  []string{resp(cmdGetState, "bonfire-4", forkedState)},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ref, err := r.Fork(ctx, runtime.TurnRef{})
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	if ref.NativeID != forkedID || r.Ref().NativeID != forkedID {
		t.Fatalf("Fork did not switch the session: %v / %v", ref, r.Ref())
	}
	var bound runtime.SessionBoundEvent
	for {
		ev := waitFor(t, r.Events(), func(ev runtime.Event) bool {
			b, ok := ev.(runtime.SessionBoundEvent)
			return ok && b.ContinuedFrom != ""
		})
		bound = ev.(runtime.SessionBoundEvent)
		break
	}
	if bound.ContinuedFrom == "" || bound.Ref.NativeID != forkedID {
		t.Fatalf("SessionBoundEvent after fork = %+v", bound)
	}
	_ = r.Close(ctx, true)
}

// TestAttachKeepsOpenTurn verifies the Attach checkpoint really carries an open
// turn: unexported state fields would silently survive as an empty struct.
func TestAttachKeepsOpenTurn(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"count to 3"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart,
				userStart("count to 3"), userEnd("count to 3"),
				assistantStart(), textDelta("one"),
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "count to 3", ClientMsgID: "msg-7"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TextDeltaEvent); return ok })

	state := r.State()
	if !strings.Contains(string(state.AdapterState), `"client_msg_id":"msg-7"`) {
		t.Fatalf("checkpoint dropped the open turn: %s", state.AdapterState)
	}
	if err := tr.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	tr2 := tr.ResumeFrom(state.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, state)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	tr2.PushStdoutLine(assistantEnd("one two three", "stop"))
	tr2.PushStdoutLine(turnEnd("stop"))
	tr2.PushStdoutLine(frameAgentEnd)
	tr2.PushStdoutLine(frameSettled)
	evs := collectUntil(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	for _, ev := range evs {
		if _, ok := ev.(runtime.TurnStartedEvent); ok {
			t.Fatalf("Attach re-emitted TurnStarted for the resumed turn")
		}
	}
	end := evs[len(evs)-1].(runtime.TurnEndedEvent)
	if end.Status != runtime.TurnCompleted {
		t.Fatalf("turn status after Attach = %q", end.Status)
	}
	if end.Usage == nil || end.Usage.InputTokens == 0 || end.Usage.CostUSD == 0 {
		t.Fatalf("usage lost across Attach: %+v", end.Usage)
	}
}

// TestReadHistoryToleratesMissingFile covers the lazy fork file.
func TestReadHistoryToleratesMissingFile(t *testing.T) {
	ctx := context.Background()
	host := runtimetest.NewFakeHost(t)
	batch, err := New().ReadHistory(ctx, host, runtime.SessionRef{Agent: runtime.KindPi, NativeID: "x"},
		"/home/me/.pi/agent/sessions/--home-me-project--/missing.jsonl", "")
	if err != nil {
		t.Fatalf("ReadHistory on a missing file: %v", err)
	}
	if len(batch.Events) != 0 || batch.Reset {
		t.Fatalf("expected an empty batch, got %+v", batch)
	}
}

// TestReadHistoryBuildsTurnsAndCursor: history is normalized into paired turns,
// and entry ids repeat across clones so a cursor only makes sense per file.
func TestReadHistoryCursorReset(t *testing.T) {
	ctx := context.Background()
	host := runtimetest.NewFakeHost(t)
	path := filepath.Join(t.TempDir(), "session.jsonl")
	writeSessionFile(t, path, sessionID, testCwd, []string{
		`{"type":"message","id":"aaaa1111","parentId":null,"timestamp":"2026-11-24T11:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`,
		`{"type":"message","id":"bbbb2222","parentId":"aaaa1111","timestamp":"2026-11-24T11:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"ok"}],"stopReason":"stop"}}`,
	})
	ref := runtime.SessionRef{Agent: runtime.KindPi, NativeID: sessionID}

	batch, err := New().ReadHistory(ctx, host, ref, path, "")
	if err != nil {
		t.Fatalf("ReadHistory: %v", err)
	}
	if len(batch.Events) != 4 || batch.Cursor != "bbbb2222" {
		t.Fatalf("unexpected batch: %d events, cursor %q", len(batch.Events), batch.Cursor)
	}
	start, ok := batch.Events[0].(runtime.TurnStartedEvent)
	if !ok || start.Trigger != runtime.TriggerUser || start.NativeAnchor != "aaaa1111" {
		t.Fatalf("first event = %#v, want a user TurnStarted anchored on the entry", batch.Events[0])
	}
	if msg, ok := batch.Events[2].(runtime.MessageEvent); !ok || msg.Text != "ok" || msg.Role != runtime.RoleAssistant {
		t.Fatalf("third event = %#v, want the assistant message", batch.Events[2])
	}
	if end, ok := batch.Events[3].(runtime.TurnEndedEvent); !ok || end.Status != runtime.TurnCompleted {
		t.Fatalf("last event = %#v, want a completed TurnEnded", batch.Events[3])
	}

	batch, err = New().ReadHistory(ctx, host, ref, path, "ffffffff")
	if err != nil {
		t.Fatalf("ReadHistory with unknown cursor: %v", err)
	}
	if !batch.Reset || len(batch.Events) != 0 {
		t.Fatalf("unknown cursor must request a reset, got %+v", batch)
	}
	batch, err = New().ReadHistory(ctx, host, ref, path, "aaaa1111")
	if err != nil {
		t.Fatalf("ReadHistory with cursor: %v", err)
	}
	if batch.Reset {
		t.Fatalf("known cursor must not reset")
	}
	for _, ev := range batch.Events {
		if _, ok := ev.(runtime.MessageEvent); ok {
			continue
		}
		if _, ok := ev.(runtime.TurnEndedEvent); !ok {
			t.Fatalf("unexpected event after cursor: %#v", ev)
		}
	}
}

// TestReadHistoryDropsAbandonedBranch: the file keeps the branch the user left,
// but only the active one (walked back through parentId) is reported.
func TestReadHistoryDropsAbandonedBranch(t *testing.T) {
	ctx := context.Background()
	host := runtimetest.NewFakeHost(t)
	path := filepath.Join(t.TempDir(), "session.jsonl")
	writeSessionFile(t, path, sessionID, testCwd, []string{
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-11-24T11:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"first ask"}]}}`,
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-11-24T11:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"abandoned answer"}],"stopReason":"stop"}}`,
		`{"type":"message","id":"u2","parentId":"u1","timestamp":"2026-11-24T11:00:03.000Z","message":{"role":"user","content":[{"type":"text","text":"better ask"}]}}`,
		`{"type":"message","id":"a2","parentId":"u2","timestamp":"2026-11-24T11:00:04.000Z","message":{"role":"assistant","content":[{"type":"text","text":"kept answer"}],"stopReason":"stop"}}`,
	})
	batch, err := New().ReadHistory(ctx, host, runtime.SessionRef{Agent: runtime.KindPi, NativeID: sessionID}, path, "")
	if err != nil {
		t.Fatalf("ReadHistory: %v", err)
	}
	for _, ev := range batch.Events {
		if msg, ok := ev.(runtime.MessageEvent); ok && strings.Contains(msg.Text, "abandoned") {
			t.Fatalf("abandoned branch leaked into history: %+v", msg)
		}
	}
	starts, ends := 0, 0
	for _, ev := range batch.Events {
		switch ev.(type) {
		case runtime.TurnStartedEvent:
			starts++
		case runtime.TurnEndedEvent:
			ends++
		}
	}
	if starts != 2 || ends != 2 {
		t.Fatalf("turns = %d/%d, want 2/2 (events: %d)", starts, ends, len(batch.Events))
	}
	if batch.Cursor != "a2" {
		t.Fatalf("cursor = %q, want the active leaf", batch.Cursor)
	}
}

// TestListSessionsScansStore: sessions are listed by reading the store, no spawn.
func TestListSessionsScansStore(t *testing.T) {
	ctx := context.Background()
	host := runtimetest.NewFakeHost(t)
	home := t.TempDir()
	host.SetAmbientEnv(map[string]string{"HOME": home, "PATH": "/usr/bin"})
	dir := filepath.Join(home, ".pi", "agent", "sessions", "--home-me-project--")
	writeSessionFile(t, filepath.Join(dir, "a.jsonl"), sessionID, testCwd, []string{
		`{"type":"session_info","id":"aaaa1111","name":"my session"}`,
		`{"type":"model_change","id":"bbbb2222","provider":"deepseek","modelId":"deepseek-flash"}`,
	})
	writeSessionFile(t, filepath.Join(dir, "b.jsonl"), "01a20d48-0000-7000-8000-000000000002", "/home/me/other", nil)

	sessions, err := New().ListSessions(ctx, host, runtime.SessionFilter{Cwd: testCwd, Limit: 10})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session for %s, got %d", testCwd, len(sessions))
	}
	if sessions[0].Title != "my session" || sessions[0].Model != "deepseek/deepseek-flash" {
		t.Fatalf("unexpected session summary: %+v", sessions[0])
	}
	if host.SpawnCount() != 0 {
		t.Fatal("ListSessions must not spawn a process")
	}
}

// TestPassiveDiscoveryUsesRunOnce: Probe/Models go through RunOnce only.
func TestPassiveDiscoveryUsesRunOnce(t *testing.T) {
	ctx := context.Background()
	ad := New()
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnRunOnce = func(_ context.Context, spec runtime.LaunchSpec) ([]byte, []byte, int, error) {
		switch {
		case len(spec.Argv) > 1 && spec.Argv[1] == "--version":
			return []byte("1.6.0\n"), nil, 0, nil
		case len(spec.Argv) > 1 && spec.Argv[1] == "--list-models":
			return []byte("provider  model  context  max-out  thinking  images\n" +
				"deepseek  deepseek-flash  1M  384K  yes  yes\n" +
				"deepseek  deepseek-v4-pro  1M  384K  yes  no\n"), nil, 0, nil
		}
		return nil, nil, 0, nil
	}
	res, err := ad.Probe(ctx, host, launcher())
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !res.Found || !res.OK || res.Version != "1.6.0" {
		t.Fatalf("Probe = %+v", res)
	}
	models, err := ad.Models(ctx, host, runtime.ProbeScope{Launcher: launcher(), Cwd: testCwd})
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 2 || models[0].ID != "deepseek/deepseek-flash" || !models[0].SupportsImage || models[1].SupportsImage {
		t.Fatalf("unexpected models: %+v", models)
	}
	if host.SpawnCount() != 0 {
		t.Fatal("passive discovery spawned a process")
	}
}

// TestProbeRejectsOldVersion pins the minimum version gate (A-Pi-1).
func TestProbeRejectsOldVersion(t *testing.T) {
	ctx := context.Background()
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnRunOnce = func(context.Context, runtime.LaunchSpec) ([]byte, []byte, int, error) {
		return []byte("1.5.9\n"), nil, 0, nil
	}
	res, err := New().Probe(ctx, host, launcher())
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if res.OK || len(res.Notes) == 0 {
		t.Fatalf("Probe accepted an old version: %+v", res)
	}
}

// TestImagesRequireModelSupport: attachments are rejected when the model cannot
// take images (A-Pi-7).
func TestImagesRequireModelSupport(t *testing.T) {
	ctx := context.Background()
	textOnly := strings.Replace(stateJSON, `"input":["text","image"]`, `"input":["text"]`, 1)
	tr := script(step{
		cmd: `{"type":"get_state","id":"bonfire-1"}`,
		in:  []string{resp(cmdGetState, "bonfire-1", textOnly)},
	})
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	host.SeedBlob("pi:"+sessionID, "blobimg", "image/png", []byte("png"))
	_, err = r.Send(ctx, runtime.TurnInput{
		Text:        "look",
		Attachments: []runtime.Attachment{{BlobID: "blobimg", Mime: "image/png", Name: "x.png"}},
	})
	if err == nil || !strings.Contains(err.Error(), "does not accept images") {
		t.Fatalf("Send with an image on a text-only model = %v", err)
	}
	if len(tr.WriteLines()) != 1 {
		t.Fatalf("rejected attachment must not be written: %v", tr.WriteLines())
	}
	_ = r.Close(ctx, true)
}

// TestRecordedTurnReplay drives a copied recording through a real Send and checks
// the canonical result: one assistant message and a completed turn.
func TestRecordedTurnReplay(t *testing.T) {
	r, _, _ := replayRecording(t, "testdata/02_prompt.jsonl", "reply ok")
	seq := collectTurns(t, r.Events())
	if len(seq.starts) != 1 || len(seq.ends) != 1 {
		t.Fatalf("turns = %d/%d, want 1/1", len(seq.starts), len(seq.ends))
	}
	if seq.ends[0].Status != runtime.TurnCompleted || seq.ends[0].Usage == nil || seq.ends[0].Usage.CostUSD == 0 {
		t.Fatalf("unexpected settlement: %+v", seq.ends[0])
	}
	var text string
	for _, ev := range seq.other {
		if msg, ok := ev.(runtime.MessageEvent); ok && msg.Role == runtime.RoleAssistant {
			text = msg.Text
		}
	}
	if text != "ok" {
		t.Fatalf("assistant text = %q, want %q", text, "ok")
	}
}

// TestAllFixturesDecode replays every copied recording and checks a canonical
// shape per file: recordings are the only evidence that real Pi frames map right.
func TestAllFixturesDecode(t *testing.T) {
	cases := map[string]func(t *testing.T, evs []runtime.Event){
		"02_prompt.jsonl": func(t *testing.T, evs []runtime.Event) {
			requireAssistantText(t, evs, "ok")
		},
		"03_tools.jsonl": func(t *testing.T, evs []runtime.Event) {
			requireToolPair(t, evs, "write")
		},
		"04_steer_followup.jsonl": func(t *testing.T, evs []runtime.Event) {
			requireAssistantText(t, evs, "FOLLOWED")
			requireInterjection(t, evs)
		},
		"05_abort.jsonl": func(t *testing.T, evs []runtime.Event) {
			if countTurnEnds(evs) == 0 {
				t.Fatal("abort recording produced no settled turn")
			}
		},
		"06_extension_ui.jsonl": func(t *testing.T, evs []runtime.Event) {
			dialogs := 0
			for _, ev := range evs {
				if opened, ok := ev.(runtime.InteractionOpenedEvent); ok && opened.Kind == runtime.InteractionDialog {
					dialogs++
				}
			}
			if dialogs < 4 {
				t.Fatalf("dialogs = %d, want the four extension dialogs", dialogs)
			}
		},
		"16_network_error.jsonl": func(t *testing.T, evs []runtime.Event) {
			for _, ev := range evs {
				if end, ok := ev.(runtime.TurnEndedEvent); ok && end.Status == runtime.TurnFailed {
					return
				}
			}
			t.Fatalf("retry recording did not end with a failed turn: %v", eventKinds(evs))
		},
	}
	files, err := filepath.Glob("testdata/*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no fixtures found")
	}
	for _, file := range files {
		file := file
		name := filepath.Base(file)
		t.Run(name, func(t *testing.T) {
			r, _, _ := replayRecording(t, file, "replay")
			seq := collectTurns(t, r.Events())
			all := append(append([]runtime.Event{}, seq.other...), turnEvents(seq)...)
			if len(all) == 0 {
				t.Fatalf("%s produced no events", name)
			}
			if check := cases[name]; check != nil {
				check(t, all)
			}
		})
	}
}

func turnEvents(seq turnSequence) []runtime.Event {
	out := make([]runtime.Event, 0, len(seq.starts)+len(seq.ends))
	for _, e := range seq.starts {
		out = append(out, e)
	}
	for _, e := range seq.ends {
		out = append(out, e)
	}
	return out
}

func countTurnEnds(evs []runtime.Event) int {
	n := 0
	for _, ev := range evs {
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			n++
		}
	}
	return n
}

func requireAssistantText(t *testing.T, evs []runtime.Event, want string) {
	t.Helper()
	for _, ev := range evs {
		if msg, ok := ev.(runtime.MessageEvent); ok && msg.Role == runtime.RoleAssistant && msg.Text == want {
			return
		}
	}
	t.Fatalf("no assistant message %q in %v", want, eventKinds(evs))
}

func requireToolPair(t *testing.T, evs []runtime.Event, name string) {
	t.Helper()
	started := map[string]bool{}
	for _, ev := range evs {
		switch e := ev.(type) {
		case runtime.ToolStartedEvent:
			if e.ToolName == name {
				started[e.ToolUseID] = true
			}
		case runtime.ToolCompletedEvent:
			if started[e.ToolUseID] {
				delete(started, e.ToolUseID)
			}
		}
	}
	if len(started) != 0 {
		t.Fatalf("tool %q left open: %v", name, started)
	}
}

func requireInterjection(t *testing.T, evs []runtime.Event) {
	t.Helper()
	for _, ev := range evs {
		if msg, ok := ev.(runtime.MessageEvent); ok && msg.Interjection {
			return
		}
	}
	t.Fatal("no interjection message in the steer recording")
}

func eventKinds(evs []runtime.Event) []string {
	out := make([]string, 0, len(evs))
	for _, ev := range evs {
		out = append(out, fmt.Sprintf("%T", ev))
	}
	return out
}

// TestSplitFrameAcrossAttach covers the "frame cut mid-line" hazard: the half
// line must ride in the checkpoint and be completed after Attach without losing
// or duplicating events.
func TestSplitFrameAcrossAttach(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"say hi"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart,
				userStart("say hi"), userEnd("say hi"),
				assistantStart(), textDelta("h"),
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "say hi"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TextDeltaEvent); return ok })

	// A long message split in the middle of its JSON line.
	full := assistantEnd("hi there", "stop")
	split := len(full) / 2
	tr.PushStdout([]byte(full[:split]))
	waitForStateLine(t, r, full[:split])

	state := r.State()
	if err := tr.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	tr2 := tr.ResumeFrom(state.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, state)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	tr2.PushStdout([]byte(full[split:] + "\n"))
	for _, f := range []string{turnEnd("stop"), frameAgentEnd, frameSettled} {
		tr2.PushStdoutLine(f)
	}
	evs := collectUntil(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })

	var texts []string
	for _, ev := range evs {
		if msg, ok := ev.(runtime.MessageEvent); ok && msg.Role == runtime.RoleAssistant {
			texts = append(texts, msg.Text)
		}
	}
	if len(texts) != 1 || texts[0] != "hi there" {
		t.Fatalf("assistant messages after split-frame Attach = %q", texts)
	}
}

// waitForStateLine waits until the checkpoint carries the unparsed tail.
func waitForStateLine(t *testing.T, r runtime.Runner, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var st adapterState
		if err := json.Unmarshal(r.State().AdapterState, &st); err == nil && st.PendingLine == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	var st adapterState
	_ = json.Unmarshal(r.State().AdapterState, &st)
	t.Fatalf("checkpoint pending line = %q, want %q", st.PendingLine, want)
}

// TestBusySendWhenIdleIsNotThisTurn covers the between-turns guard: without a
// running turn nothing may be written and the caller is told to retry.
func TestBusySendWhenIdleIsNotThisTurn(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, when := range []runtime.TurnWhen{runtime.WhenSteer, runtime.WhenAfterTurn} {
		before := len(tr.Writes())
		res, err := r.Send(ctx, runtime.TurnInput{Text: "x", When: when})
		if err != nil {
			t.Fatalf("Send(%s) while idle: %v", when, err)
		}
		if res.Disposition != runtime.DispositionNotThisTurn {
			t.Fatalf("Send(%s) while idle disposition = %q, want not_this_turn", when, res.Disposition)
		}
		if len(tr.Writes()) != before {
			t.Fatalf("Send(%s) while idle wrote to the transport", when)
		}
	}
	_ = r.Close(ctx, true)
}

// TestRespondRollsBackOnWriteFailure: a failed answer must leave the card open
// so the user can retry.
func TestRespondRollsBackOnWriteFailure(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep(confirmFrame))
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	opened := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)

	// Closing stdin makes every further write fail.
	if err := tr.CloseStdin(); err != nil {
		t.Fatalf("CloseStdin: %v", err)
	}
	confirmed := true
	res := runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{Confirmed: &confirmed}}
	if err := r.Respond(ctx, opened.ID, res); err == nil {
		t.Fatal("Respond wrote to a closed stdin without reporting an error")
	}
	closed := 0
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				goto done
			}
			if _, ok := ev.(runtime.InteractionClosedEvent); ok {
				closed++
			}
			continue
		default:
			goto done
		}
	}
done:
	if closed != 0 {
		t.Fatalf("failed Respond still emitted InteractionClosed")
	}
	// The card is still there: the second attempt fails on the write, not on an
	// expired interaction.
	if err := r.Respond(ctx, opened.ID, res); err == nil || strings.Contains(err.Error(), "expired") {
		t.Fatalf("retry after a failed write = %v, want another write error", err)
	}
	_ = r.Close(ctx, true)
}

// TestTransportCloseWithoutExitIsDetached: when Frames() closes without an exit
// frame the holder was detached (daemon restart) or the link dropped. Nothing is
// settled and no failure is invented, but the stream still ends with
// SessionClosedEvent.
func TestTransportCloseWithoutExitIsDetached(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep(confirmFrame, toolStartFrame))
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.ToolStartedEvent); return ok })
	if err := tr.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	evs := drain(t, r.Events())
	last, ok := evs[len(evs)-1].(runtime.SessionClosedEvent)
	if !ok || last.Reason != runtime.CloseDetached {
		t.Fatalf("last event = %#v, want SessionClosedEvent{Reason: detached}", evs[len(evs)-1])
	}
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.ToolCompletedEvent, runtime.InteractionClosedEvent:
			t.Fatalf("detach must not fabricate settlements: %#v", ev)
		}
	}
}

// TestCheckpointsFollowEveryFrame: one CheckpointEvent per frame covering the
// events it produced, plus one after the handshake.
func TestCheckpointsFollowEveryFrame(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep(), step{
		cmd: `{"type":"prompt","id":"bonfire-2","message":"hi"}`,
		in: []string{
			resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
			frameAgentStart, frameTurnStart, userStart("hi"), userEnd("hi"),
			assistantStart(), textDelta("ok"), assistantEnd("ok", "stop"),
			turnEnd("stop"), frameAgentEnd, frameSettled,
		},
	})
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "hi"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	evs := collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	lastSeq := uint64(0)
	checkpoints, turns := 0, 0
	for _, ev := range evs {
		if cp, ok := ev.(runtime.CheckpointEvent); ok {
			checkpoints++
			if cp.State.LastSeq < lastSeq {
				t.Fatalf("checkpoint LastSeq regressed: %d after %d", cp.State.LastSeq, lastSeq)
			}
			lastSeq = cp.State.LastSeq
			if cp.State.HolderID == "" {
				t.Fatal("checkpoint without HolderID")
			}
			continue
		}
		if _, ok := ev.(runtime.TurnEndedEvent); ok {
			turns++
		}
	}
	if checkpoints < 2 {
		t.Fatalf("checkpoints = %d, want the startup one plus one per frame", checkpoints)
	}
	if turns != 1 {
		t.Fatalf("turn endings = %d, want 1", turns)
	}
	_ = r.Close(ctx, true)
}

// TestFrameCursorAdvancesAfterDispatch is the invariant the upcoming
// CheckpointEvent relies on: LastSeq never runs ahead of the events, and it
// reaches the last frame once everything is dispatched.
func TestFrameCursorAdvancesAfterDispatch(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := r.State().LastSeq; got != 1 {
		t.Fatalf("LastSeq after handshake = %d, want the handshake frame (1)", got)
	}

	f1 := tr.PushStdoutLine(frameAgentStart)
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if got := r.State().LastSeq; got != f1 {
		t.Fatalf("LastSeq = %d after the agent_start frame %d", got, f1)
	}

	// A frame carrying half a line dispatches its bytes but produces no event;
	// the completed line then yields the assistant message.
	full := assistantEnd("snap", "stop")
	half := tr.PushStdout([]byte(full[:len(full)/2]))
	deadline := time.Now().Add(2 * time.Second)
	for r.State().LastSeq != half {
		if time.Now().After(deadline) {
			t.Fatalf("half-line frame %d never dispatched (LastSeq=%d)", half, r.State().LastSeq)
		}
		time.Sleep(time.Millisecond)
	}
	var st adapterState
	if err := json.Unmarshal(r.State().AdapterState, &st); err != nil || st.PendingLine == "" {
		t.Fatalf("half line not in the checkpoint: %v (%q)", err, st.PendingLine)
	}

	f3 := tr.PushStdout([]byte(full[len(full)/2:] + "\n"))
	waitFor(t, r.Events(), func(ev runtime.Event) bool {
		msg, ok := ev.(runtime.MessageEvent)
		return ok && msg.Role == runtime.RoleAssistant
	})
	_ = f3
	if got, want := r.State().LastSeq, tr.LastSeq(); got != want {
		t.Fatalf("LastSeq = %d, transport delivered %d", got, want)
	}
	_ = r.Close(ctx, true)
}

// TestAttachReannouncesPendingDialog covers the restart case: the native handle
// lives in AdapterState and Attach re-publishes the card under the same
// deterministic id so the user can still answer it.
func TestAttachReannouncesPendingDialog(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep(confirmFrame))
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	before := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	state := r.State()
	if !strings.Contains(string(state.AdapterState), "uuid-confirm-1") {
		t.Fatalf("interaction handle missing from the checkpoint: %s", state.AdapterState)
	}
	if err := tr.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	tr2 := tr.ResumeFrom(state.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, state)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	after := waitFor(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	if after.ID != before.ID || after.Dialog == nil || after.Dialog.DialogKind != "confirm" || !after.SurvivesTurnEnd {
		t.Fatalf("re-announced card differs: before %+v after %+v", before, after)
	}
	tr2.ResetWrites()
	confirmed := true
	if err := r2.Respond(ctx, after.ID, runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{Confirmed: &confirmed}}); err != nil {
		t.Fatalf("Respond after Attach: %v", err)
	}
	writes := strings.Join(tr2.WriteLines(), "\n")
	if !strings.Contains(writes, "uuid-confirm-1") {
		t.Fatalf("answer did not reuse the native request id: %v", tr2.WriteLines())
	}
	closed := waitFor(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionClosedEvent); return ok }).(runtime.InteractionClosedEvent)
	if closed.ID != before.ID || closed.Reason != runtime.IxResolved {
		t.Fatalf("unexpected close after Attach: %+v", closed)
	}
	_ = r2.Close(ctx, true)
}

// replayRecording drives a copied recording through the adapter: the handshake
// answers first, then every recorded agent frame is pushed in order. Client
// writes from the recording are ignored (they were the probe driver's), so the
// frames run in real Pi order without relying on barriers.
func replayRecording(t *testing.T, path, prompt string) (runtime.Runner, *runtimetest.FakeHost, *runtimetest.ReplayTransport) {
	t.Helper()
	ctx := context.Background()
	entries, err := runtimetest.LoadRecording(path)
	if err != nil {
		t.Fatalf("load %s: %v", path, err)
	}
	// The handshake is barrier-driven, so its answer cannot race the reader.
	tr := script(handshakeStep())
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// Answer our own Send when it is written (the recording's answer belongs to
	// the probe driver's request id).
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if strings.Contains(string(p), `"type":"prompt"`) {
			tr.PushStdoutLine(resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`))
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: prompt, When: runtime.WhenNowIfIdle, ClientMsgID: "msg-1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	for _, e := range entries {
		switch e.Dir {
		case "in":
			if strings.HasPrefix(strings.TrimSpace(e.Line), "{") {
				tr.PushStdoutLine(e.Line)
			}
		case "err":
			tr.PushStderr([]byte(e.Line + "\n"))
		}
	}
	// The recording ends when the driver closed the process; mirror that so the
	// event stream terminates like a real session.
	tr.PushExit(0, "")
	return r, host, tr
}

// turnSequence abstracts the turn events of one replay.
type turnSequence struct {
	starts []runtime.TurnStartedEvent
	ends   []runtime.TurnEndedEvent
	other  []runtime.Event
}

func collectTurns(t *testing.T, ch <-chan runtime.Event) turnSequence {
	t.Helper()
	var out turnSequence
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return out
			}
			switch e := ev.(type) {
			case runtime.TurnStartedEvent:
				out.starts = append(out.starts, e)
			case runtime.TurnEndedEvent:
				out.ends = append(out.ends, e)
			default:
				out.other = append(out.other, ev)
			}
		case <-deadline:
			t.Fatalf("timed out collecting events (starts=%d ends=%d)", len(out.starts), len(out.ends))
			return out
		}
	}
}

// TestRecordedToolTurnIsOneTurn replays the real 03_tools recording: Pi closes
// its own turn around the tool batch and opens another for the final answer, but
// the user asked one question, so the hub must see exactly one turn.
func TestRecordedToolTurnIsOneTurn(t *testing.T) {
	r, _, _ := replayRecording(t, "testdata/03_tools.jsonl", "create a.txt with hi")
	seq := collectTurns(t, r.Events())
	if len(seq.starts) != 1 || len(seq.ends) != 1 {
		t.Fatalf("turns = %d started / %d ended, want 1/1", len(seq.starts), len(seq.ends))
	}
	if seq.starts[0].AgentInitiated || seq.starts[0].Trigger != runtime.TriggerUser {
		t.Fatalf("unexpected first turn: %+v", seq.starts[0])
	}
	if seq.ends[0].Status != runtime.TurnCompleted {
		t.Fatalf("turn status = %q", seq.ends[0].Status)
	}
	tools := 0
	for _, ev := range seq.other {
		if _, ok := ev.(runtime.ToolCompletedEvent); ok {
			tools++
		}
	}
	if tools == 0 {
		t.Fatal("no tool result in the replayed turn")
	}
	if seq.ends[0].Usage == nil || seq.ends[0].Usage.OutputTokens == 0 {
		t.Fatalf("usage not accumulated across the tool batch: %+v", seq.ends[0].Usage)
	}
}

// TestRecordedSteerFollowUpTurns replays the real 04 recording: the steer stays
// inside the first turn as an interjection, the follow-up opens a second turn.
func TestRecordedSteerFollowUpTurns(t *testing.T) {
	r, _, _ := replayRecording(t, "testdata/04_steer_followup.jsonl", "count from 1 to 30")
	seq := collectTurns(t, r.Events())
	if len(seq.starts) != 2 || len(seq.ends) != 2 {
		t.Fatalf("turns = %d started / %d ended, want 2/2", len(seq.starts), len(seq.ends))
	}
	if seq.starts[0].Trigger != runtime.TriggerUser || seq.starts[0].AgentInitiated {
		t.Fatalf("first turn = %+v", seq.starts[0])
	}
	if seq.starts[1].Trigger != runtime.TriggerQueuedMessage || !seq.starts[1].AgentInitiated {
		t.Fatalf("follow-up turn = %+v", seq.starts[1])
	}
	if seq.starts[1].TriggerMessageID == "" {
		t.Fatal("follow-up turn is missing the queued message id")
	}
	for _, end := range seq.ends {
		if end.Status != runtime.TurnCompleted {
			t.Fatalf("turn status = %q", end.Status)
		}
	}
	var interjections int
	for _, ev := range seq.other {
		if msg, ok := ev.(runtime.MessageEvent); ok && msg.Interjection {
			interjections++
		}
	}
	if interjections != 1 {
		t.Fatalf("interjections = %d, want 1 (the steered message)", interjections)
	}
}

// TestRecordedRetryFailsOnce replays the real 16 recording: Pi retries internally,
// so the failure is reported once, after the retry gave up.
func TestRecordedRetryFailsOnce(t *testing.T) {
	r, _, _ := replayRecording(t, "testdata/16_network_error.jsonl", "say ok")
	seq := collectTurns(t, r.Events())
	if len(seq.starts) != 1 || len(seq.ends) != 1 {
		t.Fatalf("turns = %d started / %d ended, want 1/1", len(seq.starts), len(seq.ends))
	}
	if seq.ends[0].Status != runtime.TurnFailed || seq.ends[0].Error == nil {
		t.Fatalf("turn end = %+v, want one failure carrying the error", seq.ends[0])
	}
	retryNotices := 0
	for _, ev := range seq.other {
		if n, ok := ev.(runtime.NoticeEvent); ok && n.NoticeKind == "api_error" {
			retryNotices++
		}
	}
	if retryNotices == 0 {
		t.Fatal("no retry notice for the automatic retry")
	}
}

// TestRecordedAbortInterrupts turn 05: abort settles the turn as interrupted.
func TestRecordedAbortInterrupts(t *testing.T) {
	r, _, _ := replayRecording(t, "testdata/05_abort.jsonl", "count from 1 to 200")
	seq := collectTurns(t, r.Events())
	if len(seq.starts) == 0 || len(seq.ends) == 0 {
		t.Fatalf("no turns: %d/%d", len(seq.starts), len(seq.ends))
	}
	if seq.ends[0].Status != runtime.TurnInterrupted {
		t.Fatalf("first turn status = %q, want interrupted", seq.ends[0].Status)
	}
}

// TestQueueIDsFollowSend: Pi sends queue_update before the command response, so
// the queued item must reuse the id Send returned instead of inventing a second
// one, and a steer reports Steered.
func TestQueueIDsFollowSend(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"turn 1"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("turn 1"), userEnd("turn 1"), assistantStart(),
			},
		},
		step{
			cmd: `{"type":"prompt","id":"bonfire-3","message":"steer msg","streamingBehavior":"steer"}`,
			in: []string{
				`{"type":"queue_update","steering":["steer msg"],"followUp":[]}`,
				resp(cmdPrompt, "bonfire-3", `{"disposition":"queued"}`),
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "turn 1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	res, err := r.Send(ctx, runtime.TurnInput{Text: "steer msg", When: runtime.WhenSteer})
	if err != nil {
		t.Fatalf("Send(steer): %v", err)
	}
	if res.Disposition != runtime.DispositionSteered {
		t.Fatalf("steer disposition = %q, want steered", res.Disposition)
	}
	var queued []runtime.QueueEvent
	for {
		select {
		case ev := <-r.Events():
			if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueQueued {
				queued = append(queued, q)
			}
			continue
		default:
		}
		break
	}
	if len(queued) != 1 {
		t.Fatalf("queued events = %d, want exactly 1: %+v", len(queued), queued)
	}
	if queued[0].MessageID != res.MessageID {
		t.Fatalf("queue id = %q, want the Send id %q", queued[0].MessageID, res.MessageID)
	}
	_ = r.Close(ctx, true)
}

// TestForkResolvesEntryByPrompt: Pi turn ids are local counters, so the anchor is
// resolved from get_fork_messages instead of being sent straight to Pi.
func TestForkResolvesEntryByPrompt(t *testing.T) {
	ctx := context.Background()
	const forkedID = "01a20d48-0000-7000-8000-0000000000f1"
	forkedState := strings.ReplaceAll(stateJSON, sessionID, forkedID)
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"get_fork_messages","id":"bonfire-2"}`,
			in:  []string{resp(cmdGetForkMessages, "bonfire-2", `{"messages":[{"entryId":"aaaa0001","text":"first ask"},{"entryId":"aaaa0002","text":"second ask"}]}`)},
		},
		step{
			cmd: `{"type":"fork","id":"bonfire-3","entryId":"aaaa0002"}`,
			in:  []string{resp(cmdFork, "bonfire-3", `{"text":"second ask","cancelled":false}`)},
		},
		step{
			cmd: `{"type":"get_state","id":"bonfire-4"}`,
			in:  []string{resp(cmdGetState, "bonfire-4", forkedState)},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ref, err := r.Fork(ctx, runtime.TurnRef{TurnID: "t2", Prompt: "second ask"})
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	if ref.NativeID != forkedID {
		t.Fatalf("forked ref = %+v", ref)
	}
	if ok, reason := r.CanIdleRelease(); ok {
		t.Fatalf("CanIdleRelease right after a fork = true (%s); the file is not written yet", reason)
	}
	_ = r.Close(ctx, true)
}

// TestForkUnknownPromptFails: a turn the agent never recorded cannot be forked.
func TestForkUnknownPromptFails(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"get_fork_messages","id":"bonfire-2"}`,
			in:  []string{resp(cmdGetForkMessages, "bonfire-2", `{"messages":[{"entryId":"aaaa0001","text":"first ask"}]}`)},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Fork(ctx, runtime.TurnRef{Prompt: "no such message"}); err == nil {
		t.Fatal("Fork with an unknown prompt succeeded")
	}
	if len(tr.Writes()) != 2 {
		t.Fatalf("a failed anchor lookup must not fork: %v", tr.WriteLines())
	}
	_ = r.Close(ctx, true)
}

// TestForkCancelledFails: an extension can veto a fork; the session must not be
// reported as the forked one.
func TestForkCancelledFails(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"get_fork_messages","id":"bonfire-2"}`,
			in:  []string{resp(cmdGetForkMessages, "bonfire-2", `{"messages":[{"entryId":"aaaa0001","text":"ask"}]}`)},
		},
		step{
			cmd: `{"type":"fork","id":"bonfire-3","entryId":"aaaa0001"}`,
			in:  []string{resp(cmdFork, "bonfire-3", `{"text":"ask","cancelled":true}`)},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	before := r.Ref()
	if _, err := r.Fork(ctx, runtime.TurnRef{}); err == nil {
		t.Fatal("Fork reported success although the extension cancelled it")
	}
	if r.Ref() != before {
		t.Fatalf("session changed after a cancelled fork: %v -> %v", before, r.Ref())
	}
	_ = r.Close(ctx, true)
}

// TestDialogTimeoutClosesCard: Pi resolves a timed dialog with a default without
// telling the client, so the card is retired at ExpiresAt.
func TestDialogTimeoutClosesCard(t *testing.T) {
	ctx := context.Background()
	timed := `{"type":"extension_ui_request","id":"uuid-timed","method":"confirm","title":"t","message":"m","timeout":60}`
	tr := script(handshakeStep(timed))
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	opened := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	if opened.ExpiresAt == nil {
		t.Fatal("dialog timeout was not carried as ExpiresAt")
	}
	closed := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionClosedEvent); return ok }).(runtime.InteractionClosedEvent)
	if closed.ID != opened.ID || closed.Reason != runtime.IxExpired {
		t.Fatalf("close = %+v, want expired %q", closed, opened.ID)
	}
	if err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{}}); !errors.Is(err, runtime.ErrInteractionExpired) {
		t.Fatalf("Respond after expiry = %v", err)
	}
	_ = r.Close(ctx, true)
}

// TestDialogAnswersAreValidated: an unknown option must not be forwarded to Pi,
// because an extension can read any unexpected value as consent.
func TestDialogAnswersAreValidated(t *testing.T) {
	ctx := context.Background()
	selectFrame := `{"type":"extension_ui_request","id":"uuid-select","method":"select","title":"Pick","options":["alpha","beta"]}`
	inputFrame := `{"type":"extension_ui_request","id":"uuid-input","method":"input","title":"Type","placeholder":"x"}`
	tr := script(handshakeStep(selectFrame, inputFrame))
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var selectID, inputID string
	deadline := time.Now().Add(2 * time.Second)
	for selectID == "" || inputID == "" {
		if time.Now().After(deadline) {
			t.Fatalf("dialogs not announced (select=%q input=%q)", selectID, inputID)
		}
		select {
		case ev := <-r.Events():
			if opened, ok := ev.(runtime.InteractionOpenedEvent); ok && opened.Dialog != nil {
				if opened.Dialog.DialogKind == "select" {
					selectID = opened.ID
				} else {
					inputID = opened.ID
				}
			}
		case <-time.After(10 * time.Millisecond):
		}
	}
	tr.ResetWrites()
	err = r.Respond(ctx, selectID, runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{Text: "gamma"}})
	if !errors.Is(err, runtime.ErrInvalidOption) {
		t.Fatalf("select with an option that is not on the card = %v, want ErrInvalidOption", err)
	}
	if len(tr.Writes()) != 0 {
		t.Fatalf("rejected answer was written to Pi: %v", tr.WriteLines())
	}
	if err := r.Respond(ctx, inputID, runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{Cancelled: true}}); err != nil {
		t.Fatalf("cancel input: %v", err)
	}
	if got := strings.Join(tr.WriteLines(), "\n"); !strings.Contains(got, `"cancelled":true`) {
		t.Fatalf("cancelled input wrote %q, want cancelled:true", got)
	}
	_ = r.Close(ctx, true)
}

// TestInterruptClearsQueue: Pi's abort leaves the queue alone, so Interrupt clears
// it and reports the dropped messages.
func TestInterruptClearsQueue(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"turn 1"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("turn 1"), userEnd("turn 1"), assistantStart(),
			},
		},
		step{
			cmd: `{"type":"prompt","id":"bonfire-3","message":"queued","streamingBehavior":"followUp"}`,
			in: []string{
				`{"type":"queue_update","steering":[],"followUp":["queued"]}`,
				resp(cmdPrompt, "bonfire-3", `{"disposition":"queued"}`),
			},
		},
		step{
			cmd: `{"type":"clear_queue","id":"bonfire-4"}`,
			in: []string{
				resp(cmdClearQueue, "bonfire-4", `{"steering":[],"followUp":["queued"]}`),
				`{"type":"queue_update","steering":[],"followUp":[]}`,
			},
		},
		step{
			cmd: `{"type":"abort","id":"bonfire-5"}`,
			in: []string{
				resp(cmdAbort, "bonfire-5", ""),
				assistantEnd("", "aborted"), turnEnd("aborted"), frameAgentEnd, frameSettledAbort,
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "turn 1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "queued", When: runtime.WhenAfterTurn}); err != nil {
		t.Fatalf("Send(after turn): %v", err)
	}
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	var cancelled int
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				goto done
			}
			if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueCancelled && q.Text == "queued" {
				cancelled++
			}
			if _, ok := ev.(runtime.TurnEndedEvent); ok {
				goto drained
			}
		case <-deadline:
			t.Fatal("timed out waiting for the turn end")
		}
	}
drained:
done:
	if cancelled != 1 {
		t.Fatalf("cancelled queue events = %d, want 1", cancelled)
	}
	if !strings.Contains(strings.Join(tr.WriteLines(), "\n"), `"clear_queue"`) {
		t.Fatalf("Interrupt did not clear Pi's queue: %v", tr.WriteLines())
	}
	if ok, reason := r.CanIdleRelease(); !ok {
		t.Fatalf("still not releasable after interrupt: %s", reason)
	}
	_ = r.Close(ctx, true)
}

func waitFor(t *testing.T, ch <-chan runtime.Event, pred func(runtime.Event) bool) runtime.Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatal("event channel closed before the expected event")
			}
			if pred(ev) {
				return ev
			}
		case <-deadline:
			t.Fatal("timed out waiting for an event")
			return nil
		}
	}
}

func drain(t *testing.T, ch <-chan runtime.Event) []runtime.Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	var out []runtime.Event
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return out
			}
			out = append(out, ev)
		case <-deadline:
			t.Fatalf("timed out draining events (got %d)", len(out))
			return out
		}
	}
}

func collectUntil(t *testing.T, ch <-chan runtime.Event, pred func(runtime.Event) bool) []runtime.Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	var out []runtime.Event
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event channel closed before the expected event (got %d events)", len(out))
			}
			out = append(out, ev)
			if pred(ev) {
				return out
			}
		case <-deadline:
			t.Fatalf("timed out waiting for an event (got %d events)", len(out))
		}
	}
}

// writeSessionFile writes a minimal Pi session file for store tests.
func writeSessionFile(t *testing.T, path, id, cwd string, entries []string) {
	t.Helper()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `{"type":"session","version":3,"id":%q,"timestamp":"2026-11-24T11:00:00.000Z","cwd":%q}`+"\n", id, cwd)
	for _, e := range entries {
		b.WriteString(e)
		b.WriteString("\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestOpenToolsSurviveAttach: a tool call that is running when the daemon
// restarts must still be settled afterwards, so the id belongs in the checkpoint.
func TestOpenToolsSurviveAttach(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"run tool"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("run tool"), userEnd("run tool"),
				assistantStart(), assistantEnd("", "toolUse"),
				toolStartFrame,
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-1"}, nil
	}
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "run tool"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.ToolStartedEvent); return ok })
	state := r.State()
	if !strings.Contains(string(state.AdapterState), "call_a1") {
		t.Fatalf("open tool missing from the checkpoint: %s", state.AdapterState)
	}
	if err := tr.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	tr2 := tr.ResumeFrom(state.LastSeq)
	r2, err := ad.Attach(ctx, host, tr2, state)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	tr2.PushExit(1, "")
	evs := drain(t, r2.Events())
	settled := false
	for _, ev := range evs {
		if c, ok := ev.(runtime.ToolCompletedEvent); ok && c.ToolUseID == "call_a1" && c.IsError {
			settled = true
		}
	}
	if !settled {
		t.Fatalf("tool left open after Attach + crash: %v", evs)
	}
}
