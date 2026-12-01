package pi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

// entriesStep is the late anchor lookup a fresh runner writes after a turn
// settles, answered for an empty session.
func entriesStep(id string) step {
	return step{cmd: `{"type":"get_entries","id":"` + id + `"}`, in: []string{entriesAnswer("", id, "")}}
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
		entriesStep("bonfire-3"),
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
		entriesStep("bonfire-3"),
	), HolderID: "holder-0001"}
}

// agentInitiated drives a turn Pi opens by itself after an autonomous queue update
// (an extension's follow-up).
func agentInitiated(t *testing.T) runtimetest.Scenario {
	t.Helper()
	tr := script(handshakeStep())
	answerEntries(tr, "")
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
			tr := strictScript(
				handshakeStep(confirmFrame),
				step{
					cmd: `{"type":"extension_ui_response","id":"uuid-confirm-1","confirmed":true}`,
					in:  []string{notifyFrame},
				},
			)
			// The same card is answered or dismissed (the cancel case): strict mode
			// checks the record and the card id, VerifyWrite and Cancel.VerifyWrite
			// check the answer itself.
			tr.SetCanonicalize(dropDialogAnswer)
			return runtimetest.Scenario{Transport: tr, HolderID: holderID}
		},
		Cancel: &runtimetest.CancelExpectation{
			VerifyWrite: func(t *testing.T, writes []string, opened runtime.InteractionOpenedEvent) {
				t.Helper()
				if len(writes) != 1 || writes[0] != `{"cancelled":true,"id":"uuid-confirm-1","type":"extension_ui_response"}` {
					t.Fatalf("cancel wrote %v, want Pi's native cancel", writes)
				}
			},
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

// dropDialogAnswer removes the answer fields of an extension_ui_response so a
// strict script accepts both an answer and a cancel for the same card.
func dropDialogAnswer(v any) any {
	m, ok := v.(map[string]any)
	if !ok || m["type"] != evtExtensionUIResp {
		return v
	}
	out := map[string]any{}
	for k, val := range m {
		switch k {
		case "confirmed", "cancelled", "value":
		default:
			out[k] = val
		}
	}
	return out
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
		entriesStep("bonfire-4"),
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
		entriesStep("bonfire-4"),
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
	answerEntries(tr, "")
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
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"before restart"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart,
				userStart("before restart"), userEnd("before restart"),
				assistantStart(), textDelta("你"),
			},
		},
	)
	// The attached runner's lookup (its command ids are its own) is answered by
	// the shared replay log.
	answerEntries(tr, "")
	return runtimetest.AttachScenario{
		Scenario: runtimetest.Scenario{
			Transport: tr,
			HolderID:  "holder-0001",
		},
		ReadyToDetach: func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TextDeltaEvent)
			return ok
		},
		PushSecondHalf: func(tr *runtimetest.ReplayTransport) {
			for _, f := range []string{
				textDelta("好"), assistantEnd("你好", "stop"),
				turnEnd("stop"), frameAgentEnd, frameSettled,
			} {
				tr.PushStdoutLine(f)
			}
		},
	}
}

func idleAndWatchdog(t *testing.T) runtimetest.IdleWatchdogScenario {
	t.Helper()
	tr := script(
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
	)
	answerEntries(tr, "")
	return runtimetest.IdleWatchdogScenario{
		Scenario: runtimetest.Scenario{
			Transport: tr,
			HolderID:  "holder-0001",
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
			if started.Diff != "+hi" || started.LinesAdded != 1 || started.LinesRemoved != 0 {
				t.Errorf("write diff = %q, +%d -%d, want +hi, +1 -0", started.Diff, started.LinesAdded, started.LinesRemoved)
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
		TurnIDUniqueness:           turnIDUniqueness,
		LateBoundAnchor:            lateBoundAnchor,
	}
}

// turnIDUniqueness runs turns in one process, after a restart Attach, and in a
// second process resuming the same session file.
func turnIDUniqueness(t *testing.T) runtimetest.TurnIDUniquenessScenario {
	t.Helper()
	file := newSessionFile(t)
	tr1 := script(handshakeWithFile(file))
	scriptedPi(t, tr1, file)
	tr2 := script(handshakeWithFile(file))
	scriptedPi(t, tr2, file)
	req := openReq(t)
	req.ResumeNativeID = sessionID
	return runtimetest.TurnIDUniquenessScenario{
		Process1: runtimetest.Scenario{Transport: tr1, HolderID: "holder-0001"},
		AttachNextTurn: func(ctx context.Context, r runtime.Runner, tr *runtimetest.ReplayTransport) error {
			_, err := r.Send(ctx, runtime.TurnInput{Text: "turn after attach", ClientMsgID: "uniq-attach-1"})
			return err
		},
		ResumedProcess: runtimetest.Scenario{Transport: tr2, HolderID: "holder-0002", OpenReq: &req},
	}
}

// lateBoundAnchor: the turn's anchor is the entry Pi wrote for its prompt, u1 in
// an empty session.
func lateBoundAnchor(t *testing.T) runtimetest.LateBoundAnchorScenario {
	t.Helper()
	file := newSessionFile(t)
	tr := script(handshakeWithFile(file))
	scriptedPi(t, tr, file)
	return runtimetest.LateBoundAnchorScenario{
		Scenario:   runtimetest.Scenario{Transport: tr, HolderID: "holder-0001"},
		WantAnchor: "u1",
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-x"}, nil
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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

// stateJSONWithFile points the handshake at a hand-written session file.
func stateJSONWithFile(file string) string {
	return strings.Replace(stateJSON, sessionFile, file, 1)
}

func handshakeWithFile(file string) step {
	return step{
		cmd: `{"type":"get_state","id":"bonfire-1"}`,
		in:  []string{resp(cmdGetState, "bonfire-1", stateJSONWithFile(file))},
	}
}

// writeSessionWithUsers writes a session file whose active branch holds one user
// message per text (ids u1, u2, ...) and returns its path.
func writeSessionWithUsers(t *testing.T, texts ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	var entries []string
	parent := "null"
	for i, text := range texts {
		uid := fmt.Sprintf("u%d", i+1)
		aid := fmt.Sprintf("a%d", i+1)
		entries = append(entries,
			fmt.Sprintf(`{"type":"message","id":%q,"parentId":%s,"timestamp":"2026-11-24T11:00:0%d.000Z","message":{"role":"user","content":[{"type":"text","text":%q}]}}`, uid, parent, i, text))
		entries = append(entries,
			fmt.Sprintf(`{"type":"message","id":%q,"parentId":%q,"timestamp":"2026-11-24T11:00:1%d.000Z","message":{"role":"assistant","content":[{"type":"text","text":"ok"}],"stopReason":"stop"}}`, aid, uid, i))
		parent = fmt.Sprintf("%q", aid)
	}
	writeSessionFile(t, path, sessionID, testCwd, entries)
	return path
}

// twoTurns runs two prompts through the adapter so AdapterState knows t1 and t2.
func twoTurns(t *testing.T, file string) runtimetest.Scenario {
	t.Helper()
	turn := func(n int, prompt string) step {
		return step{
			cmd: fmt.Sprintf(`{"type":"prompt","id":"bonfire-%d","message":%q}`, n, prompt),
			in: []string{
				resp(cmdPrompt, fmt.Sprintf("bonfire-%d", n), `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart,
				userStart(prompt), userEnd(prompt),
				assistantStart(), textDelta("ok"),
				assistantEnd("ok", "stop"),
				turnEnd("stop"), frameAgentEnd, frameSettled,
			},
		}
	}
	return runtimetest.Scenario{
		Transport: handshakePlus(file, turn(2, "first ask"), turn(3, "second ask")),
		HolderID:  "holder-1",
	}
}

// handshakePlus builds a barrier script from a handshake step plus more steps.
func handshakePlus(file string, steps ...step) *runtimetest.ReplayTransport {
	all := append([]step{handshakeWithFile(file)}, steps...)
	return script(all...)
}

// forkExecScript is the throwaway helper process a Fork runs: the command, then
// get_state, then the rename that materialises the new session file.
func forkExecScript(t *testing.T, first string, newID, newFile string) *runtimetest.ReplayExecStream {
	t.Helper()
	state := strings.ReplaceAll(stateJSONWithFile(newFile), sessionID, newID)
	return runtimetest.NewReplayExecStream(
		runtimetest.RecordingEntry{T: 1, Dir: "out", Line: first},
		runtimetest.RecordingEntry{T: 2, Dir: "in", Line: resp(strings.SplitN(first, `"`, 8)[3], "fork-1", `{"text":"first ask","cancelled":false}`)},
		runtimetest.RecordingEntry{T: 3, Dir: "out", Line: `{"type":"get_state","id":"fork-2"}`},
		runtimetest.RecordingEntry{T: 4, Dir: "in", Line: resp(cmdGetState, "fork-2", state)},
		runtimetest.RecordingEntry{T: 5, Dir: "out", Line: `{"type":"set_session_name","id":"fork-3","name":"spike session"}`},
		runtimetest.RecordingEntry{T: 6, Dir: "in", Line: resp(cmdSetSessionName, "fork-3", "")},
	)
}

// forkFile describes a session file written by Fork.
type forkFile struct {
	Path    string
	Header  sessionHeader
	Entries []sessionEntry
}

// onlyForkNextTo returns the fork files written next to parentFile.
func onlyForkNextTo(t *testing.T, parentFile string) forkFile {
	t.Helper()
	dir := filepath.Dir(parentFile)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	parent := filepath.Base(parentFile)
	var found []string
	for _, e := range entries {
		if e.IsDir() || e.Name() == parent || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		found = append(found, filepath.Join(dir, e.Name()))
	}
	if len(found) != 1 {
		t.Fatalf("fork files next to the parent = %v, want exactly one", found)
	}
	path := found[0]
	header, err := readHeader(path)
	if err != nil {
		t.Fatalf("read fork header: %v", err)
	}
	entries2, err := readSessionEntries(path)
	if err != nil {
		t.Fatalf("read fork entries: %v", err)
	}
	return forkFile{Path: path, Header: header, Entries: entries2}
}

// turnIDsOf returns the turn ids the runner has recorded so far.
// anchorsOf returns the anchors of the turns on the runner's session branch: the
// first entry of every turn, as TurnEndedEvent.NativeAnchor reports it.
func anchorsOf(t *testing.T, r runtime.Runner) []string {
	t.Helper()
	out, err := turnAnchorsOf(r.State().HistoryID)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	return out
}

func entryIDs(entries []sessionEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}

// runTurns drives n prompts through the adapter.
func runTurns(t *testing.T, r runtime.Runner, prompts ...string) {
	t.Helper()
	for _, p := range prompts {
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: p}); err != nil {
			t.Fatalf("Send %q: %v", p, err)
		}
		waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	}
}

// openWithFile opens a runner on a hand-written session file. The scripted Pi
// echoes each prompt into the file too, because the adapter's turn bookkeeping is
// checked against what the agent really stored.
func openWithFile(t *testing.T, file string, extra ...func(cmd map[string]any, tr *runtimetest.ReplayTransport)) (runtime.Runner, *runtimetest.FakeHost, *runtimetest.ReplayTransport) {
	t.Helper()
	tr := script(handshakeWithFile(file))
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		for _, fn := range extra {
			fn(cmd, tr)
		}
		if cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		appendSessionTurn(t, file, text)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{
			frameAgentStart, frameTurnStart,
			userStart(text), userEnd(text),
			assistantStart(), assistantEnd("ok", "stop"),
			turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	})
	host := p3Host(t, tr, file)
	r, err := New().Open(context.Background(), host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return r, host, tr
}

// newSessionFile creates an empty session file (header only) for tests that let the
// adapter's own turns fill it.
func newSessionFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	writeSessionFile(t, path, sessionID, testCwd, nil)
	return path
}

// appendSessionTurn appends one user+assistant exchange to a session file, the way
// Pi does while a turn runs.
func appendSessionTurn(t *testing.T, file, text string) {
	t.Helper()
	entries, err := readSessionEntries(file)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	users := 0
	parent := "null"
	for _, e := range entries {
		var msg piMessage
		if len(e.Message) > 0 && json.Unmarshal(e.Message, &msg) == nil && msg.Role == "user" {
			users++
		}
		if e.ID != "" {
			parent = fmt.Sprintf("%q", e.ID)
		}
	}
	uid := fmt.Sprintf("u%d", users+1)
	aid := fmt.Sprintf("a%d", users+1)
	lines := fmt.Sprintf(
		"{\"type\":\"message\",\"id\":%q,\"parentId\":%s,\"timestamp\":%q,\"message\":{\"role\":\"user\",\"content\":[{\"type\":\"text\",\"text\":%q}]}}\n"+
			"{\"type\":\"message\",\"id\":%q,\"parentId\":%q,\"timestamp\":%q,\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"ok\"}],\"stopReason\":\"stop\"}}\n",
		uid, parent, "2026-11-24T12:00:0"+uid[len(uid)-1:]+".000Z", text,
		aid, uid, "2026-11-24T12:00:1"+aid[len(aid)-1:]+".000Z")
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("append session: %v", err)
	}
	defer f.Close()
	if _, err := f.WriteString(lines); err != nil {
		t.Fatalf("append session: %v", err)
	}
}

func p3Host(t *testing.T, tr *runtimetest.ReplayTransport, file ...string) *runtimetest.FakeHost {
	t.Helper()
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	session := ""
	if len(file) > 0 {
		session = file[0]
	}
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: withEntries(tr, session), HolderID: "holder-1"}, nil
	}
	return host
}

// TestForkByAnchorWritesAfterThatTurn: Fork(at) contains turn at and everything
// before it, so the new file stops at the *next* turn's prompt entry. Nothing runs
// as a helper and the parent file is untouched byte for byte.
func TestForkByAnchorWritesAfterThatTurn(t *testing.T) {
	file := newSessionFile(t)
	r, host, _ := openWithFile(t, file)
	runTurns(t, r, "first ask", "second ask")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read parent: %v", err)
	}

	ids := anchorsOf(t, r)
	if len(ids) != 2 {
		t.Fatalf("turns on the branch = %v, want two", ids)
	}
	ref, err := r.Fork(context.Background(), runtime.TurnRef{Anchor: ids[0]})
	if err != nil {
		t.Fatalf("Fork(t1): %v", err)
	}
	if ref.NativeID == "" || ref.NativeID == sessionID {
		t.Fatalf("forked ref = %+v", ref)
	}
	if r.Ref().NativeID != sessionID {
		t.Fatalf("Fork moved the running session: %v", r.Ref())
	}
	if n := host.ExecCount(); n != 0 {
		t.Fatalf("Fork spawned %d helper process(es); it must write the file itself", n)
	}
	after, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read parent: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("Fork modified the parent session file")
	}
	fork := onlyForkNextTo(t, file)
	if fork.Header.ID != ref.NativeID {
		t.Fatalf("fork header id = %q, ref = %q", fork.Header.ID, ref.NativeID)
	}
	if fork.Header.ParentSession != file {
		t.Fatalf("fork header parent = %q, want %q", fork.Header.ParentSession, file)
	}
	// u1/a1 (turn 1) only: the cut is the second turn's prompt entry.
	if got, want := entryIDs(fork.Entries), []string{"u1", "a1"}; !slices.Equal(got, want) {
		t.Fatalf("fork entries = %v, want %v", got, want)
	}
}

// TestForkLatestAndLastTurnClone: Fork(latest) and Fork(last turn) copy the whole
// branch.
func TestForkLatestAndLastTurnClone(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   func(r runtime.Runner) runtime.TurnRef
	}{
		{"latest", func(runtime.Runner) runtime.TurnRef { return runtime.TurnRef{} }},
		{"last turn", func(r runtime.Runner) runtime.TurnRef {
			ids := anchorsOf(t, r)
			return runtime.TurnRef{Anchor: ids[len(ids)-1]}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := newSessionFile(t)
			r, _, _ := openWithFile(t, file)
			runTurns(t, r, "first ask", "second ask")
			if _, err := r.Fork(context.Background(), tc.at(r)); err != nil {
				t.Fatalf("Fork: %v", err)
			}
			fork := onlyForkNextTo(t, file)
			// Both turns are in the file (the prompt echo is appended like Pi does),
			// so a clone copies all of them.
			want := []string{"u1", "a1", "u2", "a2"}
			if got := entryIDs(fork.Entries); !slices.Equal(got, want) {
				t.Fatalf("clone entries = %v, want %v", got, want)
			}
		})
	}
}

// TestForkUnknownTurnFails: a live TurnID names no entry (contract v4: anchors
// only), and an anchor not on the branch is unknown too. Both are ErrNotFound and
// write nothing.
func TestForkUnknownTurnFails(t *testing.T) {
	file := writeSessionWithUsers(t, "first ask")
	r, _, _ := openWithFile(t, file)
	runTurns(t, r, "first ask")
	if _, err := r.Fork(context.Background(), runtime.TurnRef{TurnID: runtime.NewTurnID()}); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("Fork(live turn id) = %v, want ErrNotFound", err)
	}
	if _, err := r.Fork(context.Background(), runtime.TurnRef{Anchor: "nope0009"}); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("Fork(unknown anchor) = %v, want ErrNotFound", err)
	}
	dir := filepath.Dir(file)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("Fork(unknown turn) wrote files: %v", entries)
	}
}

// TestForkAnchorCoversUnrecordedTurns: turns this process never ran are located
// from the file by anchor (or the history turn id built from it), and the cut
// lands on the next turn's prompt.
func TestForkAnchorCoversUnrecordedTurns(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   runtime.TurnRef
		want []string
	}{
		{"history turn id u2", runtime.TurnRef{TurnID: "h:u2"}, []string{"u1", "a1", "u2", "a2"}},
		{"anchor u1", runtime.TurnRef{Anchor: "u1"}, []string{"u1", "a1"}},
		{"anchor of an answer", runtime.TurnRef{Anchor: "a1"}, []string{"u1", "a1"}},
		{"last turn", runtime.TurnRef{Anchor: "u3"}, []string{"u1", "a1", "u2", "a2", "u3", "a3"}},
		{"unknown anchor", runtime.TurnRef{Anchor: "zz"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := writeSessionWithUsers(t, "a", "b", "c")
			// An older session: no turns recorded by this process at all.
			r, _, _ := openWithFile(t, file)
			_, err := r.Fork(context.Background(), tc.at)
			if tc.want == nil {
				if !errors.Is(err, runtime.ErrNotFound) {
					t.Fatalf("Fork = %v, want ErrNotFound", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Fork: %v", err)
			}
			fork := onlyForkNextTo(t, file)
			if got := entryIDs(fork.Entries); !slices.Equal(got, tc.want) {
				t.Fatalf("fork entries = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestForkWhileRunning: copying a running turn would copy half a turn.
func TestForkWhileRunning(t *testing.T) {
	file := writeSessionWithUsers(t, "a")
	tr := script(
		handshakeWithFile(file),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"long"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("long"), userEnd("long"), assistantStart(),
			},
		},
	)
	host := p3Host(t, tr, file)
	r, err := New().Open(context.Background(), host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "long"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })

	// Pi persists the running prompt at its message_end, before the answer: its
	// entry is on the branch, and it is inside the running turn.
	appendSessionEntry(t, file, `{"type":"message","id":"u2","parentId":"a1","timestamp":"2026-11-24T12:00:02.000Z","message":{"role":"user","content":[{"type":"text","text":"long"}]}}`)
	if _, err := r.Fork(context.Background(), runtime.TurnRef{Anchor: "u2"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("Fork(running turn) = %v, want ErrTurnBusy", err)
	}
	if _, err := r.Fork(context.Background(), runtime.TurnRef{}); err != nil {
		t.Fatalf("Fork(latest) while running: %v", err)
	}
	fork := onlyForkNextTo(t, file)
	if got := entryIDs(fork.Entries); !slices.Equal(got, []string{"u1", "a1"}) {
		t.Fatalf("Fork(latest) while running copied %v, want everything before the running turn", got)
	}
}

// TestRewindForksAtTurnPrompt: Rewind(to) cuts *before* that turn's anchor, and the
// running process continues on the new session (ContinuedFrom for runtimeenv).
// The next turn's anchor lookup starts at the cut.
func TestRewindForksAtTurnPrompt(t *testing.T) {
	const forkedID = "01a20d48-0000-7000-8000-0000000000f5"
	file := newSessionFile(t)
	r, _, _ := openWithFile(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdFork:
			if cmd["entryId"] != "u1" {
				t.Errorf("Rewind forked at %v, want the turn's own prompt entry u1", cmd["entryId"])
			}
			tr.PushStdoutLine(resp(cmdFork, id, `{"text":"first ask","cancelled":false}`))
		case cmdGetState:
			tr.PushStdoutLine(resp(cmdGetState, id, strings.ReplaceAll(stateJSONWithFile(file), sessionID, forkedID)))
		}
	})
	runTurns(t, r, "first ask")
	ids := anchorsOf(t, r)
	if len(ids) != 1 {
		t.Fatalf("turns on the branch = %v", ids)
	}
	if _, err := r.Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{TurnID: runtime.NewTurnID()}}); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("Rewind(live turn id) = %v, want ErrNotFound", err)
	}
	res, err := r.Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{Anchor: ids[0]}})
	if err != nil {
		t.Fatalf("Rewind: %v", err)
	}
	if res.NewRef == nil || res.NewRef.NativeID != forkedID {
		t.Fatalf("Rewind result = %+v", res)
	}
	if r.Ref().NativeID != forkedID {
		t.Fatalf("Rewind did not switch the running session: %v", r.Ref())
	}
	var continued string
	for _, ev := range drainEvents(r.Events(), 100*time.Millisecond) {
		if bound, ok := ev.(runtime.SessionBoundEvent); ok && bound.ContinuedFrom != "" {
			continued = bound.ContinuedFrom
		}
	}
	if continued != "pi:"+sessionID {
		t.Fatalf("SessionBoundEvent.ContinuedFrom = %q, want the previous session", continued)
	}
	// The next lookup starts where the new session ends: before the cut entry.
	var st adapterState
	if err := json.Unmarshal(r.State().AdapterState, &st); err != nil {
		t.Fatalf("decode checkpoint: %v", err)
	}
	if !st.CursorOK || st.Cursor != "" {
		t.Fatalf("cursor after rewind = %q (known %v), want the cut's parent (none: u1 was the first entry)", st.Cursor, st.CursorOK)
	}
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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
	r2, err := ad.Attach(ctx, host, withEntries(tr2, ""), state)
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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
	all    []runtime.Event // in wire order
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
			out.all = append(out.all, ev)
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
// No Send of this runner queued the follow-up (the after-turn queue is
// RuntimeEnv's now), so to the adapter it is the agent's own: an agent-initiated
// turn, never announced as a QueueEvent (those are about steers).
func TestRecordedSteerFollowUpTurns(t *testing.T) {
	r, _, _ := replayRecording(t, "testdata/04_steer_followup.jsonl", "count from 1 to 30")
	seq := collectTurns(t, r.Events())
	if len(seq.starts) != 2 || len(seq.ends) != 2 {
		t.Fatalf("turns = %d started / %d ended, want 2/2", len(seq.starts), len(seq.ends))
	}
	if seq.starts[0].Trigger != runtime.TriggerUser || seq.starts[0].AgentInitiated {
		t.Fatalf("first turn = %+v", seq.starts[0])
	}
	if seq.starts[1].Trigger != runtime.TriggerContinuation || !seq.starts[1].AgentInitiated {
		t.Fatalf("follow-up turn = %+v", seq.starts[1])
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
	for _, ev := range seq.all {
		if q, ok := ev.(runtime.QueueEvent); ok && q.When != runtime.WhenSteer {
			t.Fatalf("QueueEvent for a non-steer item: %+v", q)
		}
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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

// TestDialogTimeoutClosesCard: Pi resolves a timed dialog with a default without
// telling the client, so the card is retired at ExpiresAt. The deadline is on the
// host clock, which is what the test advances.
func TestDialogTimeoutClosesCard(t *testing.T) {
	ctx := context.Background()
	timed := `{"type":"extension_ui_request","id":"uuid-timed","method":"confirm","title":"t","message":"m","timeout":30000}`
	tr := script(handshakeStep(timed))
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	opened := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	if opened.ExpiresAt == nil {
		t.Fatal("dialog timeout was not carried as ExpiresAt")
	}
	if want := host.Now().Add(30 * time.Second); !opened.ExpiresAt.Equal(want) {
		t.Fatalf("ExpiresAt = %v, want %v (host clock + timeout)", opened.ExpiresAt, want)
	}
	// Nothing expires while the host clock stands still.
	time.Sleep(400 * time.Millisecond)
	select {
	case ev := <-r.Events():
		if _, ok := ev.(runtime.InteractionClosedEvent); ok {
			t.Fatalf("dialog expired before its deadline: %#v", ev)
		}
	default:
	}
	host.Advance(31 * time.Second)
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
	confirmFrame2 := `{"type":"extension_ui_request","id":"uuid-conf2","method":"confirm","title":"Sure?","message":"go?"}`
	tr := script(handshakeStep(selectFrame, inputFrame, confirmFrame2))
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var selectID, inputID, confirmID string
	deadline := time.Now().Add(2 * time.Second)
	for selectID == "" || inputID == "" || confirmID == "" {
		if time.Now().After(deadline) {
			t.Fatalf("dialogs not announced (select=%q input=%q confirm=%q)", selectID, inputID, confirmID)
		}
		select {
		case ev := <-r.Events():
			if opened, ok := ev.(runtime.InteractionOpenedEvent); ok && opened.Dialog != nil {
				switch opened.Dialog.DialogKind {
				case "select":
					selectID = opened.ID
				case "confirm":
					confirmID = opened.ID
				default:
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
	if err := r.Respond(ctx, confirmID, runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{}}); !errors.Is(err, runtime.ErrInvalidOption) {
		t.Fatalf("empty confirm answer = %v, want ErrInvalidOption", err)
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
			cmd: `{"type":"prompt","id":"bonfire-3","message":"queued","streamingBehavior":"steer"}`,
			in: []string{
				`{"type":"queue_update","steering":["queued"],"followUp":[]}`,
				resp(cmdPrompt, "bonfire-3", `{"disposition":"queued"}`),
			},
		},
		step{
			cmd: `{"type":"clear_queue","id":"bonfire-4"}`,
			in: []string{
				resp(cmdClearQueue, "bonfire-4", `{"steering":["queued"],"followUp":[]}`),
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "turn 1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "queued", When: runtime.WhenSteer}); err != nil {
		t.Fatalf("Send(steer): %v", err)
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
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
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
	r2, err := ad.Attach(ctx, host, withEntries(tr2, ""), state)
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

// TestHalfLineKeepsMultibyteAcrossAttach: the half line is stored as bytes, so a
// Chinese character cut in two survives the checkpoint and the Attach.
func TestHalfLineKeepsMultibyteAcrossAttach(t *testing.T) {
	ctx := context.Background()
	const text = "答案：中文不能坏"
	tr := script(
		handshakeStep(),
		step{
			cmd: `{"type":"prompt","id":"bonfire-2","message":"说中文"}`,
			in: []string{
				resp(cmdPrompt, "bonfire-2", `{"disposition":"started"}`),
				frameAgentStart, frameTurnStart, userStart("说中文"), userEnd("说中文"),
				assistantStart(), textDelta("答"),
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
	}
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "说中文"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TextDeltaEvent); return ok })

	full := assistantEnd(text, "stop")
	// Split inside a multi-byte character: pick a UTF-8 continuation byte.
	cut := -1
	for i := 1; i < len(full); i++ {
		if full[i]&0xC0 == 0x80 {
			cut = i
			break
		}
	}
	if cut < 0 {
		t.Fatal("no multibyte character to split inside")
	}
	tr.PushStdout([]byte(full[:cut]))
	waitForCheckpoint(t, r, func(st adapterState) bool { return len(st.PendingLine) > 0 })
	state := r.State()
	var st adapterState
	if err := json.Unmarshal(state.AdapterState, &st); err != nil {
		t.Fatalf("decode checkpoint: %v", err)
	}
	if !bytes.Equal(st.PendingLine, []byte(full[:cut])) {
		t.Fatalf("checkpoint half line = %q, want the exact byte prefix %q", st.PendingLine, full[:cut])
	}
	if err := tr.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	tr2 := tr.ResumeFrom(state.LastSeq)
	r2, err := ad.Attach(ctx, host, withEntries(tr2, ""), state)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	tr2.PushStdout([]byte(full[cut:] + "\n"))
	for _, f := range []string{turnEnd("stop"), frameAgentEnd, frameSettled} {
		tr2.PushStdoutLine(f)
	}
	var got string
	for _, ev := range collectUntil(t, r2.Events(), func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	}) {
		if msg, ok := ev.(runtime.MessageEvent); ok && msg.Role == runtime.RoleAssistant {
			got = msg.Text
		}
	}
	if got != text {
		t.Fatalf("assistant text after split-frame Attach = %q, want %q", got, text)
	}
}

// waitForCheckpoint waits until a checkpoint satisfies pred.
func waitForCheckpoint(t *testing.T, r runtime.Runner, pred func(adapterState) bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var st adapterState
		if err := json.Unmarshal(r.State().AdapterState, &st); err == nil && pred(st) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no checkpoint matched within the deadline")
}

// TestSteerKeepsClientMsgID: the id of a steered Send travels through the queue
// event and the interjection item so the optimistic bubble can be matched.
func TestSteerKeepsClientMsgID(t *testing.T) {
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
			cmd: `{"type":"prompt","id":"bonfire-3","message":"steer me","streamingBehavior":"steer"}`,
			in: []string{
				`{"type":"queue_update","steering":["steer me"],"followUp":[]}`,
				resp(cmdPrompt, "bonfire-3", `{"disposition":"queued"}`),
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "turn 1", ClientMsgID: "c-1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	res, err := r.Send(ctx, runtime.TurnInput{Text: "steer me", When: runtime.WhenSteer, ClientMsgID: "c-steer"})
	if err != nil {
		t.Fatalf("Send(steer): %v", err)
	}
	tr.PushStdoutLine(`{"type":"queue_update","steering":[],"followUp":[]}`)
	tr.PushStdoutLine(userStart("steer me"))
	tr.PushStdoutLine(userEnd("steer me"))
	tr.PushStdoutLine(assistantStart())
	tr.PushStdoutLine(assistantEnd("done", "stop"))
	tr.PushStdoutLine(turnEnd("stop"))
	tr.PushStdoutLine(frameAgentEnd)
	tr.PushStdoutLine(frameSettled)

	var queued, started bool
	var interjectionID string
	for _, ev := range collectUntil(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }) {
		switch e := ev.(type) {
		case runtime.QueueEvent:
			if e.MessageID != res.MessageID {
				t.Fatalf("queue event id %q != Send id %q", e.MessageID, res.MessageID)
			}
			if e.ClientMsgID != "c-steer" {
				t.Fatalf("queue event lost the client id: %+v", e)
			}
			switch e.State {
			case runtime.QueueQueued:
				queued = true
			case runtime.QueueStarted:
				started = true
			}
		case runtime.MessageEvent:
			if e.Interjection {
				interjectionID = e.ClientMsgID
			}
		}
	}
	if !queued || !started {
		t.Fatal("queue lifecycle incomplete")
	}
	if interjectionID != "c-steer" {
		t.Fatalf("interjection client id = %q, want c-steer", interjectionID)
	}
	_ = r.Close(ctx, true)
}

// TestDuplicateQueuedTextsKeepTheirIDs: two identical steers are
// claimed one-to-one, so each keeps its own id and client id.
func TestDuplicateQueuedTextsKeepTheirIDs(t *testing.T) {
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
			cmd: `{"type":"prompt","id":"bonfire-3","message":"continue","streamingBehavior":"steer"}`,
			in: []string{
				`{"type":"queue_update","steering":["continue"],"followUp":[]}`,
				resp(cmdPrompt, "bonfire-3", `{"disposition":"queued"}`),
			},
		},
		step{
			cmd: `{"type":"prompt","id":"bonfire-4","message":"continue","streamingBehavior":"steer"}`,
			in: []string{
				`{"type":"queue_update","steering":["continue","continue"],"followUp":[]}`,
				resp(cmdPrompt, "bonfire-4", `{"disposition":"queued"}`),
			},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "turn 1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok })
	first, err := r.Send(ctx, runtime.TurnInput{Text: "continue", When: runtime.WhenSteer, ClientMsgID: "d-1"})
	if err != nil {
		t.Fatalf("Send 1: %v", err)
	}
	second, err := r.Send(ctx, runtime.TurnInput{Text: "continue", When: runtime.WhenSteer, ClientMsgID: "d-2"})
	if err != nil {
		t.Fatalf("Send 2: %v", err)
	}
	if first.MessageID == second.MessageID {
		t.Fatalf("both sends share the id %q", first.MessageID)
	}
	var ids []string
	for _, ev := range drainEvents(r.Events(), 150*time.Millisecond) {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueQueued {
			ids = append(ids, q.MessageID+"="+q.ClientMsgID)
		}
	}
	if len(ids) != 2 || ids[0] != first.MessageID+"=d-1" || ids[1] != second.MessageID+"=d-2" {
		t.Fatalf("queued ids = %v, want the two distinct Send ids", ids)
	}
	// Pi takes from the head, so the first to start is the first that was queued.
	tr.PushStdoutLine(`{"type":"queue_update","steering":["continue"],"followUp":[]}`)
	var started []string
	for _, ev := range drainEvents(r.Events(), 150*time.Millisecond) {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueStarted {
			started = append(started, q.MessageID+"="+q.ClientMsgID)
		}
	}
	if len(started) != 1 || started[0] != first.MessageID+"=d-1" {
		t.Fatalf("first started = %v, want the oldest queued message (%s=d-1)", started, first.MessageID)
	}
	_ = r.Close(ctx, true)
}

// TestCheckpointAfterRespond: an answered card must be gone from the checkpoint,
// otherwise a daemon restart would announce it again.
func TestCheckpointAfterRespond(t *testing.T) {
	ctx := context.Background()
	tr := script(
		handshakeStep(confirmFrame),
		step{
			cmd: `{"type":"extension_ui_response","id":"uuid-confirm-1","confirmed":true}`,
			in:  []string{notifyFrame},
		},
	)
	host := runtimetest.NewFakeHost(t)
	host.SetBinary("pi", "/usr/local/bin/pi")
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: withEntries(tr, ""), HolderID: "holder-1"}, nil
	}
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	opened := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	confirmed := true
	if err := r.Respond(ctx, opened.ID, runtime.Resolution{Kind: runtime.InteractionDialog, Dialog: &runtime.DialogDecision{Confirmed: &confirmed}}); err != nil {
		t.Fatalf("Respond: %v", err)
	}
	// A frame may still have produced a checkpoint while the answer was in
	// flight; the last checkpoint must be the one without the card.
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				t.Fatal("no checkpoint after the answer")
			}
			cp, isCP := ev.(runtime.CheckpointEvent)
			if !isCP {
				continue
			}
			var st adapterState
			if err := json.Unmarshal(cp.State.AdapterState, &st); err != nil {
				t.Fatalf("decode checkpoint: %v", err)
			}
			if len(st.Interactions) == 0 {
				_ = r.Close(ctx, true)
				return
			}
		case <-deadline:
			t.Fatal("answered card still in every checkpoint")
		}
	}
}

// drainEvents collects whatever is already queued within d.
func drainEvents(ch <-chan runtime.Event, d time.Duration) []runtime.Event {
	deadline := time.After(d)
	var out []runtime.Event
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return out
			}
			out = append(out, ev)
		case <-deadline:
			return out
		}
	}
}

// TestResumedRewindUsesFileIndex: in a resumed session the first lookup starts
// after the entries the file already holds, so the new turn's late anchor is its
// own prompt (u3), and Rewind to it cuts there.
func TestResumedRewindUsesFileIndex(t *testing.T) {
	const forkedID = "01a20d48-0000-7000-8000-0000000000fb"
	file := writeSessionWithUsers(t, "old1", "old2")
	r, _, _ := openResumed(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) {
		id, _ := cmd["id"].(string)
		switch cmd["type"] {
		case cmdFork:
			// The turn ran after two existing user messages, so its prompt is u3.
			if cmd["entryId"] != "u3" {
				t.Errorf("Rewind forked at %v, want u3 (the resumed turn's prompt)", cmd["entryId"])
			}
			tr.PushStdoutLine(resp(cmdFork, id, `{"text":"new","cancelled":false}`))
		case cmdGetState:
			tr.PushStdoutLine(resp(cmdGetState, id, strings.ReplaceAll(stateJSONWithFile(file), sessionID, forkedID)))
		}
	})
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "new"}); err != nil {
		t.Fatal(err)
	}
	ended := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok }).(runtime.TurnEndedEvent)
	if ended.NativeAnchor != "u3" {
		t.Fatalf("late anchor = %q, want u3 (the resumed turn's prompt)", ended.NativeAnchor)
	}
	if _, err := r.Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{Anchor: ended.NativeAnchor}}); err != nil {
		t.Fatalf("Rewind: %v", err)
	}
}

// openResumed opens a runner with ResumeNativeID set, i.e. continuing a session
// that already exists on disk.
func openResumed(t *testing.T, file string, extra ...func(map[string]any, *runtimetest.ReplayTransport)) (runtime.Runner, *runtimetest.FakeHost, *runtimetest.ReplayTransport) {
	t.Helper()
	tr := script(handshakeWithFile(file))
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		for _, fn := range extra {
			fn(cmd, tr)
		}
		if cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		appendSessionTurn(t, file, text)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{
			frameAgentStart, frameTurnStart,
			userStart(text), userEnd(text),
			assistantStart(), assistantEnd("ok", "stop"),
			turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	})
	host := p3Host(t, tr, file)
	req := openReq(t)
	req.ResumeNativeID = sessionID
	r, err := New().Open(context.Background(), host, req)
	if err != nil {
		t.Fatalf("Open (resume): %v", err)
	}
	return r, host, tr
}

// TestHandledCommandLeavesCleanCheckpoint: after an extension command answers
// "handled" the checkpoint must not keep the pending prompt, or an Attach would
// report ErrTurnBusy forever.
func TestHandledCommandLeavesCleanCheckpoint(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"handled"}`))
	})
	host := p3Host(t, tr)
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "/ext-cmd", ClientMsgID: "h-1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	var cp runtime.CheckpointEvent
	sawRegistered := false
	for {
		select {
		case ev := <-r.Events():
			c, ok := ev.(runtime.CheckpointEvent)
			if !ok {
				continue
			}
			cp = c
			var st adapterState
			if err := json.Unmarshal(cp.State.AdapterState, &st); err != nil {
				t.Fatalf("decode checkpoint: %v", err)
			}
			if st.AwaitingTurn || len(st.Pending) > 0 {
				sawRegistered = true
			}
		case <-time.After(60 * time.Millisecond):
			// Everything the handled command produced is on the wire by now.
			var st adapterState
			if err := json.Unmarshal(cp.State.AdapterState, &st); err != nil {
				t.Fatalf("decode checkpoint: %v", err)
			}
			if st.AwaitingTurn || len(st.Pending) > 0 {
				t.Fatalf("last checkpoint still holds the registration: %+v", st)
			}
			if !sawRegistered {
				t.Fatal("no checkpoint ever recorded the accepted prompt; the cleanup checkpoint is untested")
			}
			goto clean
		}
	}
clean:
	if err := tr.Detach(); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	tr2 := tr.ResumeFrom(cp.State.LastSeq)
	r2, err := ad.Attach(ctx, host, withEntries(tr2, ""), cp.State)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	tr2.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		tr.PushStdoutLine(frameAgentStart)
		tr.PushStdoutLine(frameTurnStart)
		tr.PushStdoutLine(userStart("hello"))
		tr.PushStdoutLine(userEnd("hello"))
		tr.PushStdoutLine(assistantStart())
		tr.PushStdoutLine(assistantEnd("ok", "stop"))
		tr.PushStdoutLine(turnEnd("stop"))
		tr.PushStdoutLine(frameAgentEnd)
		tr.PushStdoutLine(frameSettled)
	})
	if _, err := r2.Send(ctx, runtime.TurnInput{Text: "hello"}); err != nil {
		t.Fatalf("Send after Attach: %v", err)
	}
	waitFor(t, r2.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	_ = r2.Close(ctx, true)
}

// TestStartupDialogComesAfterSessionBound: a dialog Pi raises during startup can
// only be identified once the session id is known.
func TestStartupDialogComesAfterSessionBound(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep(confirmFrame))
	host := p3Host(t, tr)
	r, err := New().Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	sawBound := false
	var dialogAfterBound bool
	for _, ev := range drainEvents(r.Events(), 200*time.Millisecond) {
		switch e := ev.(type) {
		case runtime.SessionBoundEvent:
			sawBound = true
		case runtime.InteractionOpenedEvent:
			if sawBound {
				dialogAfterBound = true
			}
			if !strings.HasPrefix(e.ID, "ix_") {
				t.Fatalf("dialog id = %q", e.ID)
			}
		}
	}
	if !sawBound || !dialogAfterBound {
		t.Fatalf("startup dialog must follow SessionBound (bound=%v dialog=%v)", sawBound, dialogAfterBound)
	}
	_ = r.Close(ctx, true)
}

// TestTurnIDsAreUniqueAcrossProcesses: turn ids are random (contract v4), so a
// resumed runner never reuses an id an earlier process used.
func TestTurnIDsAreUniqueAcrossProcesses(t *testing.T) {
	file := newSessionFile(t)
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		sc := runtimetest.Scenario{Transport: script(handshakeWithFile(file)), HolderID: fmt.Sprintf("holder-%d", i+1)}
		sc.Transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
			var cmd map[string]any
			if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
				return
			}
			id, _ := cmd["id"].(string)
			text, _ := cmd["message"].(string)
			appendSessionTurn(t, file, text)
			tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
			for _, f := range []string{
				frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
				assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
			} {
				tr.PushStdoutLine(f)
			}
		})
		host := p3Host(t, sc.Transport)
		host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
			return runtime.SpawnResult{Transport: withEntries(sc.Transport, file), HolderID: sc.HolderID}, nil
		}
		req := openReq(t)
		if i > 0 {
			req.ResumeNativeID = sessionID
		}
		r, err := New().Open(context.Background(), host, req)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := r.Send(context.Background(), runtime.TurnInput{Text: fmt.Sprintf("prompt %d", i)}); err != nil {
			t.Fatal(err)
		}
		started := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
		if seen[started.TurnID] {
			t.Fatalf("turn id %q reused across processes", started.TurnID)
		}
		seen[started.TurnID] = true
		waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
		_ = r.Close(context.Background(), true)
	}
}

// TestVerifyRestoredTurnClearsStaleAwaiting: a checkpoint taken right after a
// prompt was accepted must not leave an attached runner permanently busy.
func TestVerifyRestoredTurnClearsStaleAwaiting(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	host := p3Host(t, tr)
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	state := r.State()
	var st adapterState
	if err := json.Unmarshal(state.AdapterState, &st); err != nil {
		t.Fatalf("decode: %v", err)
	}
	st.AwaitingTurn = true
	st.Pending = []pendingPrompt{{ID: "m9", ClientMsgID: "c9", Text: "stale", When: runtime.WhenNowIfIdle}}
	raw, _ := json.Marshal(st)
	state.AdapterState = raw

	tr2 := tr.ResumeFrom(state.LastSeq)
	tr2.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil {
			return
		}
		if cmd["type"] == cmdGetState {
			id, _ := cmd["id"].(string)
			tr.PushStdoutLine(resp(cmdGetState, id, strings.ReplaceAll(stateJSON, `"isStreaming":false`, `"isStreaming":false`)))
		}
	})
	r2, err := ad.Attach(ctx, host, withEntries(tr2, ""), state)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if ok, reason := r2.CanIdleRelease(); !ok {
		t.Fatalf("stale awaiting turn not cleared: %s", reason)
	}
	// The scoped ctx keeps the unanswered prompt from waiting out callTimeout; what
	// matters is that Send gets past the busy check.
	sendCtx, cancelSend := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancelSend()
	if _, err := r2.Send(sendCtx, runtime.TurnInput{Text: "hello"}); errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatal("Send after Attach reported a busy turn")
	}
	_ = r2.Close(ctx, true)
}

// TestTurnStartsRecognisesSteer: a user message straight after a tool result is a
// steer (Pi injects steers exactly there), and so are consecutive user messages;
// only a finished assistant message or a user-run bash command ends a turn.
func TestTurnStartsRecognisesSteer(t *testing.T) {
	parse := func(lines ...string) []sessionEntry {
		var out []sessionEntry
		for _, l := range lines {
			var e sessionEntry
			if err := json.Unmarshal([]byte(l), &e); err != nil {
				t.Fatalf("parse %s: %v", l, err)
			}
			out = append(out, e)
		}
		return out
	}
	user := func(id, parent, text string) string {
		return fmt.Sprintf(`{"type":"message","id":%q,"parentId":%q,"timestamp":"2026-11-24T12:00:00.000Z","message":{"role":"user","content":[{"type":"text","text":%q}]}}`, id, parent, text)
	}
	starts := turnStarts(parse(
		user("u1", "", "one"),
		`{"type":"message","id":"a1","parentId":"u1","timestamp":"2026-11-24T12:00:01.000Z","message":{"role":"assistant","content":[],"stopReason":"toolUse"}}`,
		`{"type":"message","id":"r1","parentId":"a1","timestamp":"2026-11-24T12:00:02.000Z","message":{"role":"toolResult","toolCallId":"c1","content":[]}}`,
		user("u2", "r1", "steer after the tool"),
		user("u3", "u2", "another steer"),
		`{"type":"message","id":"a2","parentId":"u3","timestamp":"2026-11-24T12:00:03.000Z","message":{"role":"assistant","content":[],"stopReason":"stop"}}`,
		`{"type":"message","id":"b1","parentId":"a2","timestamp":"2026-11-24T12:00:04.000Z","message":{"role":"bashExecution","command":"ls","output":""}}`,
		user("u4", "b1", "after the user's bash"),
		`{"type":"message","id":"a3","parentId":"u4","timestamp":"2026-11-24T12:00:05.000Z","message":{"role":"assistant","content":[],"stopReason":"stop"}}`,
		user("u5", "a3", "after a final answer"),
	))
	var got []string
	for _, s := range starts {
		got = append(got, fmt.Sprintf("%s@%d", s.EntryID, s.UserIndex))
	}
	if want := []string{"u1@0", "u4@3", "u5@4"}; !slices.Equal(got, want) {
		t.Fatalf("turn starts = %v, want %v (u2 and u3 are steers)", got, want)
	}
}

// TestReplayedExitFrameClosesAsCrashed: attaching with the exit frame still in the
// replay window reports the real reason instead of a detach.
func TestReplayedExitFrameClosesAsCrashed(t *testing.T) {
	ctx := context.Background()
	tr := script(handshakeStep())
	host := p3Host(t, tr)
	ad := New()
	r, err := ad.Open(ctx, host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	tr.PushExit(1, "boom")
	var last runtime.CheckpointEvent
	for ev := range r.Events() {
		if cp, ok := ev.(runtime.CheckpointEvent); ok {
			last = cp
		}
	}
	if last.State.LastSeq == 0 {
		t.Fatal("no final checkpoint")
	}
	tr2 := tr.ResumeFrom(last.State.LastSeq - 1) // the exit frame replays
	r2, err := ad.Attach(ctx, host, withEntries(tr2, ""), last.State)
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}
	evs := drain(t, r2.Events())
	closed, ok := evs[len(evs)-1].(runtime.SessionClosedEvent)
	if !ok {
		t.Fatalf("last event = %T", evs[len(evs)-1])
	}
	if closed.Reason != runtime.CloseCrashed {
		t.Fatalf("replayed exit reported %q, want crashed", closed.Reason)
	}
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.TurnStartedEvent, runtime.TurnEndedEvent, runtime.ToolStartedEvent:
			t.Fatalf("replayed exit re-emitted settlement: %#v", ev)
		}
	}
}

// TestForkCopiesLabelsAndUnknownEntries: labels move to the end of the new file
// (like Pi's createBranchedSession) and an entry with an unexpected field is
// copied anyway.
func TestForkCopiesLabelsAndUnknownEntries(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	writeSessionFile(t, file, sessionID, testCwd, []string{
		`{"type":"message","id":"u1","parentId":null,"timestamp":"2026-11-24T12:00:00.000Z","message":{"role":"user","content":[{"type":"text","text":"one"}]}}`,
		`{"type":"label","id":"l1","parentId":"u1","timestamp":"2026-11-24T12:00:00.500Z","targetId":"u1","label":"checkpoint"}`,
		`{"type":"message","id":"a1","parentId":"l1","timestamp":"2026-11-24T12:00:01.000Z","message":{"role":"assistant","content":[{"type":"text","text":"ok"}],"stopReason":"stop"}}`,
		`{"type":"compaction","id":"c1","parentId":"a1","timestamp":"2026-11-24T12:00:02.000Z","summary":"s","firstKeptEntryId":"l1","tokensBefore":1234.5}`,
		`{"type":"message","id":"u2","parentId":"c1","timestamp":"2026-11-24T12:00:03.000Z","message":{"role":"user","content":[{"type":"text","text":"two"}]}}`,
	})
	path, _, err := writeForkFile(file, "", true)
	if err != nil {
		t.Fatalf("writeForkFile: %v", err)
	}
	lines, err := readSessionLines(path)
	if err != nil {
		t.Fatalf("read fork: %v", err)
	}
	var ids []string
	for _, m := range lines.entries {
		ids = append(ids, m.Type+":"+m.ID)
	}
	// The label is pulled out of the chain and appended after the last entry.
	if len(ids) != 5 {
		t.Fatalf("fork kept %v, want the four chain entries plus the moved label", ids)
	}
	if ids[0] != "message:u1" || ids[1] != "message:a1" || ids[2] != "compaction:c1" || ids[3] != "message:u2" {
		t.Fatalf("chain = %v", ids)
	}
	if !strings.HasPrefix(ids[4], "label:") {
		t.Fatalf("last entry = %q, want the moved label", ids[4])
	}
	// The compaction entry's firstKeptEntryId pointed at the label; it must now
	// resolve to the entry the label preceded.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fork file: %v", err)
	}
	// Pi remaps a label reference to the entry that followed the label.
	if !strings.Contains(string(raw), `"firstKeptEntryId":"a1"`) {
		t.Fatalf("firstKeptEntryId was not remapped: %s", raw)
	}
	if !strings.Contains(string(raw), `"tokensBefore":1234.5`) {
		t.Fatalf("a field we cannot model was dropped: %s", raw)
	}
}

// TestTurnIDsAreLongEnough: live turn ids are 128 random bits (runtime.NewTurnID),
// so a session that cycles through many holders does not collide.
func TestTurnIDsAreLongEnough(t *testing.T) {
	file := newSessionFile(t)
	r, _, _ := openWithFile(t, file)
	if _, err := r.Send(context.Background(), runtime.TurnInput{Text: "one"}); err != nil {
		t.Fatal(err)
	}
	started := waitFor(t, r.Events(), func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnStartedEvent); return ok }).(runtime.TurnStartedEvent)
	if !regexp.MustCompile(`^t_[0-9a-f]{32}$`).MatchString(started.TurnID) {
		t.Fatalf("turn id %q is not a 128-bit random id", started.TurnID)
	}
}

// TestRewindCancelledByExtension: Rewind still goes through Pi, so a vetoed
// session_before_fork must fail and leave the runner where it was.
func TestRewindCancelledByExtension(t *testing.T) {
	file := newSessionFile(t)
	r, _, _ := openWithFile(t, file, func(cmd map[string]any, tr *runtimetest.ReplayTransport) {
		if cmd["type"] != cmdFork {
			return
		}
		id, _ := cmd["id"].(string)
		tr.PushStdoutLine(resp(cmdFork, id, `{"text":"x","cancelled":true}`))
	})
	runTurns(t, r, "one")
	ids := anchorsOf(t, r)
	before := r.Ref()
	if _, err := r.Rewind(context.Background(), runtime.RewindReq{Target: runtime.TurnRef{Anchor: ids[0]}}); err == nil {
		t.Fatal("Rewind succeeded although the extension cancelled the fork")
	}
	if r.Ref() != before {
		t.Fatalf("session moved after a cancelled rewind: %v -> %v", before, r.Ref())
	}
}

// noStateHost hides the state directory to model a Host that has none.
type noStateHost struct{ *runtimetest.FakeHost }

func (noStateHost) StateDir() string { return "" }

// TestSidecarNeedsStateDir: without a private state directory the adapter must not
// write a turn map into the process cwd (a relative path would land there).
func TestSidecarNeedsStateDir(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	dir := t.TempDir()
	file := filepath.Join(dir, "s.jsonl")
	writeSessionFile(t, file, sessionID, testCwd, nil)
	tr := script(handshakeWithFile(file))
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var cmd map[string]any
		if json.Unmarshal(p, &cmd) != nil || cmd["type"] != cmdPrompt {
			return
		}
		id, _ := cmd["id"].(string)
		text, _ := cmd["message"].(string)
		appendSessionTurn(t, file, text)
		tr.PushStdoutLine(resp(cmdPrompt, id, `{"disposition":"started"}`))
		for _, f := range []string{
			frameAgentStart, frameTurnStart, userStart(text), userEnd(text),
			assistantStart(), assistantEnd("ok", "stop"), turnEnd("stop"), frameAgentEnd, frameSettled,
		} {
			tr.PushStdoutLine(f)
		}
	})
	base := p3Host(t, tr)
	host := noStateHost{FakeHost: base}
	r, err := New().Open(context.Background(), host, openReq(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	runTurns(t, r, "one")
	for _, d := range []string{cwd, filepath.Dir(file)} {
		entries, err := os.ReadDir(d)
		if err != nil {
			t.Fatalf("read dir: %v", err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "pi-turns-") {
				t.Fatalf("sidecar written without a state dir: %s", filepath.Join(d, e.Name()))
			}
		}
	}
	_ = r.Close(context.Background(), true)
}
