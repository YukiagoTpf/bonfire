package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

func TestContractSuite(t *testing.T) {
	runtimetest.RunContractSuite(t, runtimetest.SuiteConfig{
		NewAdapter: func(t *testing.T) runtime.Adapter { return New() },
		Launcher:   runtime.LauncherConfig{Name: "codex", Agent: runtime.KindCodex, Command: []string{"codex"}},
		BasicTurn: func(t *testing.T) runtimetest.Scenario {
			return scenario(t, "turn.jsonl", "holder-turn")
		},
		AgentInitiatedTurn: func(t *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				HolderID:  "holder-auto",
				Transport: runtimetest.NewReplayTransport(script(append(handshakeLines(), agentTurnLines()...)...)...),
			}
		},
		ToolCall: func(t *testing.T) runtimetest.Scenario {
			return scenario(t, "tools.jsonl", "holder-tools")
		},
		Interactions: []runtimetest.InteractionScenario{
			{
				Name:   "command",
				Kind:   runtime.InteractionPermission,
				Cancel: &runtimetest.CancelExpectation{Unsupported: true},
				Build: func(t *testing.T, holderID string) runtimetest.Scenario {
					return pushAfterOpen(t, "approval.jsonl", holderID, "item/commandExecution/requestApproval")
				},
				Resolution: func(opened runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind:       runtime.InteractionPermission,
						Permission: &runtime.PermissionDecision{OptionID: opened.Permission.Options[0].ID},
					}
				},
			},
			{
				Name: "elicitation",
				Kind: runtime.InteractionForm,
				Build: func(t *testing.T, holderID string) runtimetest.Scenario {
					tr := runtimetest.NewReplayTransport(script(handshakeLines()...)...)
					return runtimetest.Scenario{
						HolderID:  holderID,
						Transport: tr,
						Drive: func(ctx context.Context, tr *runtimetest.ReplayTransport) {
							tr.PushStdoutLine(`{"id":7,"method":"mcpServer/elicitation/request","params":{"threadId":"thr-1","turnId":"t1","serverName":"docs","mode":"form","message":"need a name","requestedSchema":{"type":"object"}}}`)
						},
					}
				},
				Resolution: func(runtime.InteractionOpenedEvent) runtime.Resolution {
					return runtime.Resolution{
						Kind: runtime.InteractionForm,
						Form: &runtime.FormDecision{Action: runtime.FormAccept, Content: map[string]any{"name": "a"}},
					}
				},
			},
			{
				Name: "request_user_input",
				Kind: runtime.InteractionQuestion,
				Build: func(t *testing.T, holderID string) runtimetest.Scenario {
					return pushAfterOpen(t, "question.jsonl", holderID, "item/tool/requestUserInput")
				},
				Resolution: func(opened runtime.InteractionOpenedEvent) runtime.Resolution {
					id := "choice"
					sel := "ok"
					if len(opened.Questions) > 0 {
						id = opened.Questions[0].ID
						if len(opened.Questions[0].Options) > 0 {
							sel = opened.Questions[0].Options[0].Label
						}
					}
					return runtime.Resolution{
						Kind: runtime.InteractionQuestion,
						Answers: []runtime.QuestionAnswer{{
							QuestionID: id,
							Selected:   []string{sel},
						}},
					}
				},
			},
		},
		Interrupt: func(t *testing.T) runtimetest.Scenario {
			return scenario(t, "interrupt.jsonl", "holder-int")
		},
		BusyDelivery: func(t *testing.T) runtimetest.Scenario {
			return runtimetest.Scenario{
				HolderID:  "holder-busy",
				Transport: runtimetest.NewReplayTransport(script(append(handshakeLines(), busyLines()...)...)...),
			}
		},
		UnknownAndNoise: func(t *testing.T) runtimetest.UnknownNoiseScenario {
			return runtimetest.UnknownNoiseScenario{
				Scenario: scenario(t, "turn.jsonl", "holder-noise"),
				InjectUnknown: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"method":"codex/test/unknown","params":{"hello":"world"}}`)
				},
				UnknownRawType: "codex:codex/test/unknown",
				UnknownHidden:  true,
				InjectNoise: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"method":"remoteControl/status/changed","params":{"status":"disabled","serverName":"my-mac"}}`)
				},
				NoiseRawTypes: []string{"codex:remoteControl/status/changed"},
			}
		},
		CrashSettlement: func(t *testing.T) runtimetest.Scenario {
			entries, err := runtimetest.LoadRecording(filepath.Join("testdata", "turn.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			sc := runtimetest.Scenario{
				HolderID:  "holder-crash",
				Transport: runtimetest.NewReplayTransport(trimAfterThreadStart(entries)...),
			}
			sc.Drive = func(ctx context.Context, tr *runtimetest.ReplayTransport) {
				tr.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr","turnId":"turn-x","item":{"type":"commandExecution","id":"tool-1","command":"sleep 30","status":"inProgress"}}}`)
				tr.PushExit(1, "killed")
			}
			return sc
		},
		DaemonRestartAttach: func(t *testing.T) runtimetest.AttachScenario {
			return runtimetest.AttachScenario{
				Scenario: runtimetest.Scenario{
					HolderID:  "holder-attach",
					Transport: runtimetest.NewReplayTransport(script(append(handshakeLines(), attachLines()...)...)...),
				},
				ReadyToDetach: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnStartedEvent)
					return ok
				},
				PushSecondHalf: func(tr *runtimetest.ReplayTransport) {
					tr.PushStdoutLine(`{"method":"item/agentMessage/delta","params":{"threadId":"thr-1","turnId":"turn-1","itemId":"m1","delta":"你好"}}`)
					tr.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"agentMessage","id":"m1","text":"你好","phase":"final_answer"}}}`)
					tr.PushStdoutLine(`{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"completed","error":null}}}`)
				},
			}
		},
		IdleAndWatchdog: func(t *testing.T) runtimetest.IdleWatchdogScenario {
			return runtimetest.IdleWatchdogScenario{
				Scenario: scenario(t, "interrupt.jsonl", "holder-idle"),
				TriggerBusy: func(ctx context.Context, r runtime.Runner, _ *runtimetest.ReplayTransport) error {
					_, err := r.Send(ctx, runtime.TurnInput{Text: "sleep", When: runtime.WhenNowIfIdle})
					return err
				},
				WaitBusy: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnStartedEvent)
					return ok
				},
				FinishBusy: func(ctx context.Context, r runtime.Runner, _ *runtimetest.ReplayTransport) error {
					_, err := r.Interrupt(ctx)
					return err
				},
				WaitIdle: func(ev runtime.Event) bool {
					_, ok := ev.(runtime.TurnEndedEvent)
					return ok
				},
			}
		},
		HandshakeFail: func(t *testing.T) runtimetest.Scenario {
			tr := runtimetest.NewManualTransport()
			tr.SetOnWrite(func(_ []byte, tr *runtimetest.ReplayTransport) {
				tr.PushStderr([]byte("codex: handshake failed\n"))
				tr.PushExit(2, "handshake failed")
			})
			return runtimetest.Scenario{HolderID: "holder-fail", Transport: tr}
		},
		FixturesDir: "testdata",
		TurnIDUniqueness: func(t *testing.T) runtimetest.TurnIDUniquenessScenario {
			// One app-server per process; turn ids come from Codex (UUIDv7) and
			// are used as they are, so none repeats across Attach or resume.
			ids := &uniqTurnIDs{}
			resume := runtime.OpenReq{
				SessionKey:     "uniq",
				Cwd:            "/home/me/project",
				Launcher:       runtime.LauncherConfig{Name: "codex", Agent: runtime.KindCodex, Command: []string{"codex"}},
				ResumeNativeID: "thr-u",
			}
			return runtimetest.TurnIDUniquenessScenario{
				Process1: runtimetest.Scenario{HolderID: "holder-uniq-1", Transport: autoCodex(ids)},
				AttachNextTurn: func(ctx context.Context, r runtime.Runner, _ *runtimetest.ReplayTransport) error {
					_, err := r.Send(ctx, runtime.TurnInput{Text: "after attach", ClientMsgID: "uniq-attach"})
					return err
				},
				ResumedProcess: runtimetest.Scenario{HolderID: "holder-uniq-2", Transport: autoCodex(ids), OpenReq: &resume},
			}
		},
	})
}

// uniqTurnIDs hands out UUIDv7-shaped turn ids, as app-server does.
type uniqTurnIDs struct {
	mu sync.Mutex
	n  int
}

func (u *uniqTurnIDs) next() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.n++
	return fmt.Sprintf("01a20d4c-%04x-7000-8000-000000000000", u.n)
}

// autoCodex is a manual transport whose app-server opens or resumes thread
// thr-u and runs every turn/start as a short turn.
func autoCodex(ids *uniqTurnIDs) *runtimetest.ReplayTransport {
	tr := runtimetest.NewManualTransport()
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		id := itoa(rpcIDOf(p))
		switch methodOf(p) {
		case "initialize":
			tr.PushStdoutLine(`{"id":` + id + `,"result":{}}`)
		case "thread/start", "thread/resume":
			tr.PushStdoutLine(`{"id":` + id + `,"result":{"thread":{"id":"thr-u"},"model":"gpt-5.6-sol","approvalPolicy":"never","sandbox":{"type":"dangerFullAccess"}}}`)
		case "turn/start":
			turn := ids.next()
			tr.PushStdoutLine(`{"id":` + id + `,"result":{"turn":{"id":"` + turn + `","status":"inProgress"}}}`)
			tr.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-u","turn":{"id":"` + turn + `","status":"inProgress"}}}`)
			tr.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-u","turnId":"` + turn + `","item":{"type":"agentMessage","id":"m-` + turn + `","text":"ok","phase":"final_answer"}}}`)
			tr.PushStdoutLine(`{"method":"turn/completed","params":{"threadId":"thr-u","turn":{"id":"` + turn + `","status":"completed","error":null}}}`)
		}
	})
	return tr
}

func TestPitfalls(t *testing.T) {
	t.Run("persistent thread and no instruction override", func(t *testing.T) {
		ctx := context.Background()
		_, _, tr, _ := openScript(t, ctx, nil)
		var sawStart bool
		for _, line := range tr.WriteLines() {
			if !strings.Contains(line, "thread/start") {
				continue
			}
			sawStart = true
			if strings.Contains(line, `"ephemeral":true`) {
				t.Fatalf("thread/start used an ephemeral thread: %s", line)
			}
			if strings.Contains(line, "developerInstructions") || strings.Contains(line, "baseInstructions") {
				t.Fatalf("thread/start overrides instructions: %s", line)
			}
			if strings.Contains(line, "disabledPluginIds") || strings.Contains(line, "plugin/list") {
				t.Fatalf("thread/start disables plugins or lists them: %s", line)
			}
			if strings.Contains(line, "sessionStartSource") {
				t.Fatalf("thread/start sets sessionStartSource: %s", line)
			}
		}
		if !sawStart {
			t.Fatal("missing thread/start")
		}
		if New().Caps().AppendSystemPrompt {
			t.Fatal("AppendSystemPrompt must stay false; instructions fields are not documented as append-only")
		}
		if !New().Caps().PlanFollowUp {
			t.Fatal("PlanFollowUp must be true")
		}
	})

	t.Run("launch argv", func(t *testing.T) {
		argv := launchArgv([]string{"codex"})
		got := strings.Join(argv, " ")
		if got != "codex app-server --listen stdio://" {
			t.Fatalf("argv = %q", got)
		}
		if strings.Contains(got, "-p") || strings.Contains(got, "--profile") || strings.Contains(got, "--code-mode-host") {
			t.Fatalf("profile or code-mode flag is not valid on the launch line: %s", got)
		}
	})

	t.Run("rewind is revert and keeps the id", func(t *testing.T) {
		ctx := context.Background()
		lines := append(handshakeLines(),
			`OUT {"id":3,"method":"thread/revert"}`,
			`{"id":3,"result":{"thread":{"id":"thr-1"}}}`,
			`OUT {"id":4,"method":"thread/turns/list"}`,
			`{"id":4,"result":{"data":[{"id":"turn-1","status":"completed","items":[{"type":"agentMessage","id":"m1","text":"kept","phase":"final_answer"}]}],"nextCursor":null}}`,
		)
		_, r, tr, _ := openScript(t, ctx, lines)
		res, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: "turn-9"}})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Rewritten || res.NewRef != nil || res.CodeRestored {
			t.Fatalf("rewind result = %+v", res)
		}
		if _, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: "turn-9"}, RestoreCode: true}); err == nil {
			t.Fatal("file rewind must be unsupported")
		}
		joined := strings.Join(tr.WriteLines(), "\n")
		if strings.Contains(joined, "thread/rollback") {
			t.Fatal("sent thread/rollback")
		}
		if !strings.Contains(joined, "thread/revert") || !strings.Contains(joined, "turn-9") {
			t.Fatalf("missing thread/revert: %s", joined)
		}
	})

	t.Run("fork from a turn uses lastTurnId", func(t *testing.T) {
		ctx := context.Background()
		lines := append(handshakeLines(),
			`OUT {"id":3,"method":"thread/fork"}`,
			`{"id":3,"result":{"thread":{"id":"thr-fork","forkedFromId":"thr-1"}}}`,
			`OUT {"id":4,"method":"thread/unsubscribe"}`,
			`{"id":4,"result":{"status":"unsubscribed"}}`,
		)
		_, r, tr, _ := openScript(t, ctx, lines)
		child, err := r.Fork(ctx, runtime.TurnRef{TurnID: "turn-1"})
		if err != nil {
			t.Fatal(err)
		}
		if child.NativeID != "thr-fork" {
			t.Fatalf("child = %+v", child)
		}
		joined := strings.Join(tr.WriteLines(), "\n")
		if !strings.Contains(joined, `"lastTurnId":"turn-1"`) || !strings.Contains(joined, "thread/unsubscribe") {
			t.Fatalf("fork write = %s", joined)
		}
		if r.Ref().NativeID != "thr-1" {
			t.Fatalf("fork switched the live thread to %s", r.Ref().NativeID)
		}
	})

	t.Run("plan follow-up does not switch mode", func(t *testing.T) {
		ctx := context.Background()
		_, r, tr, transport := openScript(t, ctx, nil)
		transport.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"plan","id":"p1","text":"create c.txt"}}}`)
		waitEvent(t, r, func(ev runtime.Event) bool {
			msg, ok := ev.(runtime.MessageEvent)
			return ok && msg.Phase == "plan"
		})
		transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
			if strings.Contains(string(p), "turn/start") {
				tr.PushStdoutLine(`{"id":3,"result":{"turn":{"id":"turn-2","status":"completed"}}}`)
			}
		})
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "把第 2 步改一下"}); err != nil {
			t.Fatal(err)
		}
		for _, line := range tr.WriteLines() {
			if strings.Contains(line, "collaborationMode") {
				t.Fatalf("ordinary text switched collaboration mode: %s", line)
			}
		}
	})

	t.Run("explicit collaboration mode is sent", func(t *testing.T) {
		ctx := context.Background()
		for _, mode := range []string{runtime.CollaborationDefault, runtime.CollaborationPlan} {
			_, r, tr, transport := openScript(t, ctx, nil)
			res, err := r.Reconfigure(ctx, runtime.SessionOptions{CollaborationMode: mode})
			if err != nil {
				t.Fatal(err)
			}
			if res == nil || !res.EffectiveNextTurn || res.Applied.CollaborationMode != mode {
				t.Fatalf("reconfigure = %+v", res)
			}
			if mode == runtime.CollaborationPlan && !r.Caps().Questions {
				t.Fatal("plan mode did not enable questions")
			}
			if mode == runtime.CollaborationDefault && r.Caps().Questions {
				t.Fatal("default mode left questions enabled")
			}
			transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
				if strings.Contains(string(p), "turn/start") {
					tr.PushStdoutLine(`{"id":3,"result":{"turn":{"id":"turn-2","status":"completed"}}}`)
				}
			})
			if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, line := range tr.WriteLines() {
				if strings.Contains(line, "collaborationMode") && strings.Contains(line, `"mode":"`+mode+`"`) && strings.Contains(line, `"settings"`) {
					found = true
				}
			}
			if !found {
				t.Fatalf("mode %s was not sent: %v", mode, tr.WriteLines())
			}
		}
	})

	t.Run("unknown collaboration mode writes nothing", func(t *testing.T) {
		ctx := context.Background()
		_, r, tr, _ := openScript(t, ctx, nil)
		before := len(tr.WriteLines())
		_, err := r.Reconfigure(ctx, runtime.SessionOptions{CollaborationMode: "execute"})
		if !errors.Is(err, runtime.ErrUnsupported) {
			t.Fatalf("err = %v", err)
		}
		if len(tr.WriteLines()) != before {
			t.Fatalf("unsupported mode wrote %v", tr.WriteLines()[before:])
		}
		host := runtimetest.NewFakeHost(t)
		_, err = New().Open(ctx, host, runtime.OpenReq{
			SessionKey: "s",
			Cwd:        "/home/me/project",
			Options:    runtime.SessionOptions{CollaborationMode: "execute"},
		})
		if !errors.Is(err, runtime.ErrUnsupported) {
			t.Fatalf("open err = %v", err)
		}
		if host.SpawnCount() != 0 {
			t.Fatalf("unsupported mode spawned %d", host.SpawnCount())
		}
	})

	t.Run("a rejected write is one whole message and leaves no registration", func(t *testing.T) {
		ctx := context.Background()
		_, r, tr, transport := openScript(t, ctx, append(handshakeLines(), attachLines()...))
		for _, w := range tr.Writes() {
			if !bytes.HasSuffix(w, []byte("\n")) || bytes.Count(w, []byte("\n")) != 1 || !json.Valid(bytes.TrimRight(w, "\n")) {
				t.Fatalf("write is not one complete JSON message: %q", w)
			}
		}
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "run"}); err != nil {
			t.Fatal(err)
		}
		waitEvent(t, r, func(ev runtime.Event) bool {
			ts, ok := ev.(runtime.TurnStartedEvent)
			return ok && ts.TurnID == "turn-1"
		})
		tr.FailNextWrite(errors.New("input_queue_overflow"))
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "same words", When: runtime.WhenSteer, ClientMsgID: "c-steer"}); err == nil {
			t.Fatal("steer write was accepted")
		}
		transport.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"userMessage","id":"u9","content":[{"type":"text","text":"same words"}]}}}`)
		msg := waitEvent(t, r, func(ev runtime.Event) bool {
			m, ok := ev.(runtime.MessageEvent)
			return ok && m.Text == "same words"
		}).(runtime.MessageEvent)
		if msg.ClientMsgID != "" {
			t.Fatalf("rejected steer kept client id %q", msg.ClientMsgID)
		}
		if r.State().ActiveTurnID != "turn-1" {
			t.Fatalf("active turn = %q", r.State().ActiveTurnID)
		}

		beforeModel := r.State().Options.Model
		tr.FailNextWrite(errors.New("input_queue_overflow"))
		_, err := r.Reconfigure(ctx, runtime.SessionOptions{
			Model:             "gpt-other",
			CollaborationMode: runtime.CollaborationPlan,
		})
		if err == nil {
			t.Fatal("settings write was accepted")
		}
		if r.Caps().Questions {
			t.Fatal("rejected settings write enabled plan mode")
		}
		if got := r.State().Options.CollaborationMode; got != "" {
			t.Fatalf("collaboration mode = %q", got)
		}
		if got := r.State().Options.Model; got != beforeModel {
			t.Fatalf("model = %q, want %q", got, beforeModel)
		}
		for _, w := range tr.Writes() {
			if !bytes.HasSuffix(w, []byte("\n")) || bytes.Count(w, []byte("\n")) != 1 || !json.Valid(bytes.TrimRight(w, "\n")) {
				t.Fatalf("write is not one complete JSON message: %q", w)
			}
		}
	})

	t.Run("fork keeps the parent id", func(t *testing.T) {
		ctx := context.Background()
		lines := append(handshakeLines(),
			`OUT {"id":3,"method":"thread/fork"}`,
			`{"id":3,"result":{"thread":{"id":"thr-fork","forkedFromId":"thr-1"}}}`,
			`OUT {"id":4,"method":"thread/unsubscribe"}`,
			`{"id":4,"result":{"status":"unsubscribed"}}`,
		)
		_, r, tr, _ := openScript(t, ctx, lines)
		child, err := r.Fork(ctx, runtime.TurnRef{})
		if err != nil {
			t.Fatal(err)
		}
		if child.NativeID != "thr-fork" || child.NativeID == r.Ref().NativeID {
			t.Fatalf("child = %+v parent = %+v", child, r.Ref())
		}
		if r.Ref().NativeID != "thr-1" {
			t.Fatalf("fork switched the live thread to %s", r.Ref().NativeID)
		}
		if strings.Contains(strings.Join(tr.WriteLines(), "\n"), "thread/delete") {
			t.Fatal("fork deleted a thread; delete the fork before the parent")
		}
	})

	t.Run("compact ack is empty and the turn comes later", func(t *testing.T) {
		ctx := context.Background()
		_, r, tr, transport := openScript(t, ctx, nil)
		transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
			if strings.Contains(string(p), "thread/compact/start") {
				tr.PushStdoutLine(`{"id":3,"result":{}}`)
				tr.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-c","status":"inProgress"}}}`)
				tr.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"turn-c","item":{"type":"contextCompaction","id":"cc1"}}}`)
			}
		})
		if err := r.Compact(ctx, "shrink-me"); err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(tr.WriteLines(), "\n")
		if !strings.Contains(joined, "thread/compact/start") || strings.Contains(joined, "shrink-me") {
			t.Fatalf("compact write = %s", joined)
		}
		ev := waitEvent(t, r, func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnStartedEvent)
			return ok
		}).(runtime.TurnStartedEvent)
		if ev.Trigger != runtime.TriggerCompaction || !ev.AgentInitiated {
			t.Fatalf("trigger=%s agent=%v", ev.Trigger, ev.AgentInitiated)
		}
		if r.State().ActiveTurnID == "" {
			t.Fatal("item/started contextCompaction cleared the turn")
		}
		transport.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-c","item":{"type":"contextCompaction","id":"cc1"}}}`)
		transport.PushStdoutLine(`{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"turn-c","status":"completed","error":null}}}`)
		var sawNotice bool
		waitEvent(t, r, func(ev runtime.Event) bool {
			if n, ok := ev.(runtime.NoticeEvent); ok && n.NoticeKind == "compacted" {
				sawNotice = true
			}
			_, done := ev.(runtime.TurnEndedEvent)
			return done
		})
		if !sawNotice {
			t.Fatal("completed contextCompaction did not emit a notice")
		}
	})

	t.Run("turn completed items are not the transcript", func(t *testing.T) {
		ctx := context.Background()
		_, r, _, transport := openScript(t, ctx, nil)
		transport.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-z","status":"inProgress"}}}`)
		transport.PushStdoutLine(`{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"turn-z","status":"completed","error":null,"items":[{"type":"agentMessage","id":"hidden","text":"SHOULD NOT APPEAR"}]}}}`)
		waitEvent(t, r, func(ev runtime.Event) bool {
			if msg, ok := ev.(runtime.MessageEvent); ok && strings.Contains(msg.Text, "SHOULD NOT APPEAR") {
				t.Fatal("built the transcript from turn/completed.items")
			}
			_, done := ev.(runtime.TurnEndedEvent)
			return done
		})
	})

	t.Run("settings update is empty and a bad effort fails the turn", func(t *testing.T) {
		ctx := context.Background()
		_, r, tr, transport := openScript(t, ctx, nil)
		tr.ResetWrites()
		transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
			s := string(p)
			id := itoa(rpcIDOf(p))
			switch {
			case strings.Contains(s, "thread/settings/update"):
				tr.PushStdoutLine(`{"id":` + id + `,"result":{}}`)
				tr.PushStdoutLine(`{"method":"thread/settings/updated","params":{"threadId":"thr-1","threadSettings":{"model":"gpt-6-luna","effort":"minimal","approvalPolicy":"never","sandboxPolicy":{"type":"readOnly"}}}}`)
			case strings.Contains(s, "turn/start"):
				tr.PushStdoutLine(`{"id":` + id + `,"result":{"turn":{"id":"turn-bad","status":"inProgress"}}}`)
				tr.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-bad","status":"inProgress"}}}`)
				tr.PushStdoutLine(`{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"turn-bad","status":"failed","error":{"message":"unsupported reasoning effort: minimal"}}}}`)
			}
		})
		if _, err := r.Reconfigure(ctx, runtime.SessionOptions{PermissionMode: "never", SandboxMode: "read-only"}); err != nil {
			t.Fatalf("permission reconfigure: %v", err)
		}
		joined := strings.Join(tr.WriteLines(), "\n")
		// The session never reported a read-only policy, so the mode is selected
		// by Codex's built-in profile and filled from the user's config.
		if !strings.Contains(joined, `"approvalPolicy":"never"`) || !strings.Contains(joined, `"permissions":":read-only"`) || strings.Contains(joined, "sandboxPolicy") {
			t.Fatalf("settings write = %s", joined)
		}
		tr.ResetWrites()
		res, err := r.Reconfigure(ctx, runtime.SessionOptions{Effort: "minimal"})
		if err != nil {
			t.Fatal(err)
		}
		if !res.EffectiveNextTurn {
			t.Fatal("settings update should apply on the next turn")
		}
		waitEvent(t, r, func(ev runtime.Event) bool {
			meta, ok := ev.(runtime.SessionMetaEvent)
			return ok && meta.Model == "gpt-6-luna" && meta.Effort == "minimal"
		})
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "ping"}); err != nil {
			t.Fatalf("settings update must succeed even when the later turn rejects the effort: %v", err)
		}
		end := waitEvent(t, r, func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		}).(runtime.TurnEndedEvent)
		if end.Status != runtime.TurnFailed {
			t.Fatalf("status = %s", end.Status)
		}
	})

	t.Run("slash text is not a protocol command", func(t *testing.T) {
		ctx := context.Background()
		_, r, tr, transport := openScript(t, ctx, nil)
		transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
			if strings.Contains(string(p), "turn/start") {
				tr.PushStdoutLine(`{"id":3,"result":{"turn":{"id":"turn-s","status":"completed"}}}`)
				tr.PushStdoutLine(`{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"turn-s","status":"completed","error":null}}}`)
			}
		})
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "/status"}); err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(tr.WriteLines(), "\n")
		if !strings.Contains(joined, "/status") || !strings.Contains(joined, "turn/start") {
			t.Fatalf("slash text was not sent as a normal turn: %s", joined)
		}
	})

	t.Run("permission options come from the agent", func(t *testing.T) {
		opts := permissionOptions([]byte(`["accept",{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["echo","same-word"]}},"cancel"]`))
		if len(opts) != 3 {
			t.Fatalf("options = %+v", opts)
		}
		if opts[0].ID != "accept" || opts[0].Kind != runtime.PermAllowOnce {
			t.Fatalf("first option = %+v", opts[0])
		}
		if opts[1].Kind != runtime.PermAllowAlways || !strings.Contains(opts[1].ID, "acceptWithExecpolicyAmendment") {
			t.Fatalf("always option = %+v", opts[1])
		}
		if opts[2].Kind != runtime.PermCancel {
			t.Fatalf("cancel option = %+v", opts[2])
		}
		for _, o := range opts {
			if o.ID == "acceptForSession" || o.ID == "decline" {
				t.Fatalf("invented option %s", o.ID)
			}
		}
	})

	t.Run("version gate", func(t *testing.T) {
		if !versionLess("0.171.0", MinVersion) {
			t.Fatal("0.171 should be older than 0.172")
		}
		if versionLess("0.172.0", MinVersion) || versionLess("0.173.1", MinVersion) {
			t.Fatal("0.172 and newer must pass")
		}
		if parseVersion("codex-cli 0.172.0\n") != "0.172.0" {
			t.Fatalf("parseVersion = %q", parseVersion("codex-cli 0.172.0\n"))
		}
	})

	t.Run("turn id is the server id across attach", func(t *testing.T) {
		ctx := context.Background()
		_, r, tr, _ := openScript(t, ctx, append(handshakeLines(), attachLines()...))
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "before restart"}); err != nil {
			t.Fatal(err)
		}
		started := waitEvent(t, r, func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnStartedEvent)
			return ok
		}).(runtime.TurnStartedEvent)
		if started.TurnID != "turn-1" || started.AgentInitiated {
			t.Fatalf("start = %+v", started)
		}
		cp := waitEvent(t, r, func(ev runtime.Event) bool {
			c, ok := ev.(runtime.CheckpointEvent)
			return ok && c.State.ActiveTurnID == "turn-1"
		}).(runtime.CheckpointEvent)
		if err := tr.Detach(); err != nil {
			t.Fatal(err)
		}
		tr2 := tr.ResumeFrom(cp.State.LastSeq)
		r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr2, cp.State)
		if err != nil {
			t.Fatal(err)
		}
		tr2.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`)
		tr2.PushStdoutLine(`{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"completed","error":null}}}`)
		reopened := false
		ended := waitEvent(t, r2, func(ev runtime.Event) bool {
			if _, ok := ev.(runtime.TurnStartedEvent); ok {
				reopened = true
			}
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		}).(runtime.TurnEndedEvent)
		if reopened {
			t.Fatal("attach emitted another TurnStarted for turn-1")
		}
		if ended.TurnID != "turn-1" {
			t.Fatalf("end = %+v", ended)
		}
		tr2.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-2","status":"inProgress"}}}`)
		next := waitEvent(t, r2, func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnStartedEvent)
			return ok
		}).(runtime.TurnStartedEvent)
		if next.TurnID != "turn-2" {
			t.Fatalf("next start = %+v", next)
		}
	})

	t.Run("rollout filename keeps the thread uuid", func(t *testing.T) {
		got := rolloutID("/home/me/.codex/sessions/2026/11/24/rollout-2026-11-24T00-00-00-11111111-2222-3333-4444-555555555555.jsonl")
		if got != "11111111-2222-3333-4444-555555555555" {
			t.Fatalf("rolloutID = %q", got)
		}
	})
}

func waitEvent(t *testing.T, r runtime.Runner, match func(runtime.Event) bool) runtime.Event {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				t.Fatal("event stream closed")
			}
			if match(ev) {
				return ev
			}
		case <-timer.C:
			t.Fatal("timed out waiting for an event")
		}
	}
}

func scenario(t *testing.T, name, holder string) runtimetest.Scenario {
	t.Helper()
	entries, err := runtimetest.LoadRecording(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	tr := runtimetest.NewReplayTransport(entries...)
	echoIDs(tr, entries)
	return runtimetest.Scenario{
		HolderID:  holder,
		Transport: tr,
	}
}

// echoIDs answers a request whose id differs from the recording's with a copy
// of the recorded result under the id actually sent. The adapter never hands
// an id out twice, even after a failed write, so a retried request carries a
// later id than the recording did; the recorded result under the old id then
// reaches the adapter as a late reply to nothing, and is ignored.
func echoIDs(tr *runtimetest.ReplayTransport, entries []runtimetest.RecordingEntry) {
	type msg struct {
		ID     *int   `json:"id"`
		Method string `json:"method"`
	}
	var order []int
	results := map[int]string{}
	for _, e := range entries {
		var m msg
		if json.Unmarshal([]byte(e.Line), &m) != nil || m.ID == nil {
			continue
		}
		switch {
		case e.Dir == "out" && m.Method != "":
			order = append(order, *m.ID)
		case e.Dir == "in" && m.Method == "":
			if _, ok := results[*m.ID]; !ok {
				results[*m.ID] = e.Line
			}
		}
	}
	var mu sync.Mutex
	next := 0
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		var m msg
		if json.Unmarshal(p, &m) != nil || m.ID == nil || m.Method == "" {
			return
		}
		mu.Lock()
		if next >= len(order) {
			mu.Unlock()
			return
		}
		want := order[next]
		next++
		mu.Unlock()
		line, ok := results[want]
		if *m.ID == want || !ok {
			return
		}
		tr.PushStdoutLine(strings.Replace(line, `"id":`+itoa(want), `"id":`+itoa(*m.ID), 1))
	})
}

func pushAfterOpen(t *testing.T, name, holder, method string) runtimetest.Scenario {
	t.Helper()
	entries, err := runtimetest.LoadRecording(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	line := findMethodLine(t, entries, method)
	trimmed := trimAfterThreadStart(entries)
	tr := runtimetest.NewReplayTransport(trimmed...)
	return runtimetest.Scenario{
		HolderID:  holder,
		Transport: tr,
		Drive: func(ctx context.Context, tr *runtimetest.ReplayTransport) {
			tr.PushStdoutLine(line)
		},
	}
}

func findMethodLine(t *testing.T, entries []runtimetest.RecordingEntry, method string) string {
	t.Helper()
	needle := `"method":"` + method + `"`
	for _, e := range entries {
		if e.Dir == "in" && strings.Contains(e.Line, needle) {
			return e.Line
		}
	}
	t.Fatalf("fixture has no %s", method)
	return ""
}

func trimAfterThreadStart(entries []runtimetest.RecordingEntry) []runtimetest.RecordingEntry {
	var out []runtimetest.RecordingEntry
	saw := false
	for _, e := range entries {
		out = append(out, e)
		if e.Dir == "out" && strings.Contains(e.Line, `"method":"thread/start"`) {
			saw = true
			continue
		}
		if saw && e.Dir == "in" && strings.Contains(e.Line, `"result"`) {
			return out
		}
	}
	return out
}

func openScript(t *testing.T, ctx context.Context, extra []string) (runtime.Adapter, runtime.Runner, *runtimetest.ReplayTransport, *runtimetest.ReplayTransport) {
	t.Helper()
	lines := handshakeLines()
	if extra != nil {
		lines = extra
	}
	tr := runtimetest.NewReplayTransport(script(lines...)...)
	ad := New()
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "holder-script"}, nil
	}
	r, err := ad.Open(ctx, host, runtime.OpenReq{
		SessionKey: "s",
		Cwd:        "/home/me/project",
		Launcher:   runtime.LauncherConfig{Command: []string{"codex"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return ad, r, tr, tr
}

func script(lines ...string) []runtimetest.RecordingEntry {
	out := make([]runtimetest.RecordingEntry, 0, len(lines))
	for i, line := range lines {
		dir := "in"
		if strings.HasPrefix(line, "OUT ") {
			dir = "out"
			line = strings.TrimPrefix(line, "OUT ")
		}
		out = append(out, runtimetest.RecordingEntry{T: int64(i + 1), Dir: dir, Line: line})
	}
	return out
}

func handshakeLines() []string {
	return []string{
		`OUT {"id":1,"method":"initialize","params":{}}`,
		`{"id":1,"result":{"userAgent":"codex/0.172.0","codexHome":"/home/me/.codex","platformFamily":"unix","platformOs":"linux"}}`,
		`OUT {"method":"initialized"}`,
		`OUT {"id":2,"method":"thread/start","params":{}}`,
		`{"id":2,"result":{"thread":{"id":"thr-1","path":"/home/me/.codex/sessions/rollout-thr-1.jsonl"},"model":"gpt-5.6-sol","approvalPolicy":"never","sandbox":{"type":"dangerFullAccess"},"serviceTier":"default","reasoningEffort":"low"}}`,
	}
}

func agentTurnLines() []string {
	return []string{
		`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-auto","status":"inProgress"}}}`,
		`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-auto","item":{"type":"agentMessage","id":"m-auto","text":"auto","phase":"final_answer"}}}`,
		`{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"turn-auto","status":"completed","error":null}}}`,
	}
}

func busyLines() []string {
	return []string{
		`OUT {"id":3,"method":"turn/start"}`,
		`{"id":3,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`,
		`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`,
		`OUT {"id":4,"method":"turn/steer"}`,
		`{"id":4,"result":{"turnId":"turn-1"}}`,
	}
}

func attachLines() []string {
	return []string{
		`OUT {"id":3,"method":"turn/start"}`,
		`{"id":3,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`,
		`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`,
		`OUT {"id":99,"method":"barrier"}`,
	}
}
