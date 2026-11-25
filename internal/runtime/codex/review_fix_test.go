package codex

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

func TestSubagentDoesNotStickBusy(t *testing.T) {
	r, _ := openFixture(t, "subagent.jsonl")
	ctx := context.Background()
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "x"}); err != nil {
		t.Fatal(err)
	}
	evs := drainUntil(t, r, func(ev runtime.Event) bool {
		_, ok := ev.(runtime.TurnEndedEvent)
		return ok
	})
	starts, ends := 0, 0
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.TurnStartedEvent:
			starts++
		case runtime.TurnEndedEvent:
			ends++
		}
	}
	if starts != 1 || ends != 1 {
		t.Fatalf("parent turn structure starts=%d ends=%d", starts, ends)
	}
	if r.State().ActiveTurnID != "" {
		t.Fatalf("child turn left ActiveTurnID=%q", r.State().ActiveTurnID)
	}
}

func TestFileChangeApprovalOptions(t *testing.T) {
	r, tr := openFixture(t, "turn.jsonl")
	tr.PushStdoutLine(`{"method":"item/fileChange/requestApproval","id":7,"params":{"threadId":"thr","turnId":"t1","itemId":"fc-1","reason":"write outside workspace","grantRoot":"/tmp/extra"}}`)
	evs := drainUntil(t, r, func(ev runtime.Event) bool {
		_, ok := ev.(runtime.InteractionOpenedEvent)
		return ok
	})
	o := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
	if o.Permission == nil || o.Permission.ToolName != "fileChange" || len(o.Permission.Options) != 4 {
		t.Fatalf("file change card: %+v", o.Permission)
	}
	if !strings.Contains(o.Permission.Summary, "write outside workspace") || !strings.Contains(o.Permission.Summary, "/tmp/extra") {
		t.Fatalf("summary = %q", o.Permission.Summary)
	}
	ids := map[string]bool{}
	for _, opt := range o.Permission.Options {
		ids[opt.ID] = true
		if opt.Kind == "" && opt.ID != "" {
			t.Fatalf("schema decision %s has an empty kind", opt.ID)
		}
	}
	for _, id := range []string{"accept", "acceptForSession", "decline", "cancel"} {
		if !ids[id] {
			t.Fatalf("missing file decision %s in %+v", id, o.Permission.Options)
		}
	}
}

func TestSameItemTwoApprovals(t *testing.T) {
	r, tr := openFixture(t, "turn.jsonl")
	ctx := context.Background()
	tr.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":7,"params":{"threadId":"thr","turnId":"t1","itemId":"exec-1","approvalId":"a1","command":"a","availableDecisions":["accept","cancel"]}}`)
	evs := drainUntil(t, r, func(ev runtime.Event) bool {
		_, ok := ev.(runtime.InteractionOpenedEvent)
		return ok
	})
	o1 := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
	if o1.Permission == nil || o1.Permission.AllowRejectMessage {
		t.Fatalf("AllowRejectMessage = %v", o1.Permission)
	}
	if err := r.Respond(ctx, o1.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: "accept", Message: "because"}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(tr.WriteLines(), "\n"), "because") {
		t.Fatal("reject message was written; the approval schema has only decision")
	}
	tr.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":8,"params":{"threadId":"thr","turnId":"t1","itemId":"exec-1","approvalId":"a2","command":"b","availableDecisions":["accept","cancel"]}}`)
	evs = drainUntil(t, r, func(ev runtime.Event) bool {
		o, ok := ev.(runtime.InteractionOpenedEvent)
		return ok && o.ID != o1.ID
	})
	o2 := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
	if o1.ID == o2.ID {
		t.Fatal("approvalId was not part of the interaction id")
	}
	if err := r.Respond(ctx, o2.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: "accept"}}); err != nil {
		t.Fatal(err)
	}
}

func TestAttachKeepsPendingInteraction(t *testing.T) {
	r, tr := openFixture(t, "turn.jsonl")
	ctx := context.Background()
	tr.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":7,"params":{"threadId":"thr","turnId":"t1","itemId":"exec-1","command":"a","availableDecisions":["accept","cancel"]}}`)
	evs := drainUntil(t, r, func(ev runtime.Event) bool {
		_, ok := ev.(runtime.InteractionOpenedEvent)
		return ok
	})
	o := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
	evs = drainUntil(t, r, func(ev runtime.Event) bool {
		cp, ok := ev.(runtime.CheckpointEvent)
		return ok && cp.State.LastSeq > 0
	})
	st := evs[len(evs)-1].(runtime.CheckpointEvent).State
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	tr2 := tr.ResumeFrom(st.LastSeq)
	r2, err := New().Attach(ctx, runtimetest.NewFakeHost(t), tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	if !r2.Caps().Questions && st.AdapterState == nil {
		t.Fatal("attach state missing")
	}
	reopened := drainUntil(t, r2, func(ev runtime.Event) bool {
		re, ok := ev.(runtime.InteractionOpenedEvent)
		return ok && re.ID == o.ID
	})
	re := reopened[len(reopened)-1].(runtime.InteractionOpenedEvent)
	if re.Permission == nil || len(re.Permission.Options) != len(o.Permission.Options) {
		t.Fatalf("reopened card = %+v", re.Permission)
	}
	if re.Permission.Options[0].ID != o.Permission.Options[0].ID || re.NativeRequestID != o.NativeRequestID {
		t.Fatalf("reopened handles = %+v, original = %+v", re.Permission.Options, o.Permission.Options)
	}
	if err := r2.Respond(ctx, o.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: "accept"}}); err != nil {
		t.Fatalf("Respond after Attach: %v writes=%d", err, len(tr2.Writes()))
	}
	if len(tr2.Writes()) == 0 {
		t.Fatal("attach respond wrote nothing")
	}
}

func TestSplitLineSurvivesAttach(t *testing.T) {
	_, r, tr, _ := openScript(t, context.Background(), nil)
	if tr.AckedSeq() != 0 {
		t.Fatalf("adapter acked frames: %d", tr.AckedSeq())
	}
	payload := `{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-z","item":{"type":"agentMessage","id":"m-split","text":"SPLITOK","phase":"final_answer"}}}`
	mid := len(payload) / 2
	seq := tr.PushStdout([]byte(payload[:mid]))
	var st runtime.RunnerState
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for st.LastSeq < seq {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				t.Fatal("event stream closed")
			}
			if cp, ok := ev.(runtime.CheckpointEvent); ok && cp.State.LastSeq >= seq {
				st = cp.State
			}
		case <-timer.C:
			t.Fatal("partial frame was not absorbed into a checkpoint")
		}
	}
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	tr2 := tr.ResumeFrom(st.LastSeq)
	r2, err := New().Attach(context.Background(), runtimetest.NewFakeHost(t), tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	tr2.PushStdout([]byte(payload[mid:] + "\n"))
	ev := waitEvent(t, r2, func(ev runtime.Event) bool {
		msg, ok := ev.(runtime.MessageEvent)
		return ok && strings.Contains(msg.Text, "SPLITOK")
	}).(runtime.MessageEvent)
	if ev.Text != "SPLITOK" {
		t.Fatalf("text = %q", ev.Text)
	}
}

func TestListSessionsNewestAndUnescape(t *testing.T) {
	root := t.TempDir()
	host := runtimetest.NewFakeHost(t)
	host.SetAmbientEnv(map[string]string{"CODEX_HOME": root})
	var newest string
	for d := 1; d <= 30; d++ {
		for i := 0; i < 10; i++ {
			id := strings.Replace("00000000-0000-0000-0000-0000000DDIII", "DDIII", twoDigits(d)+threeDigits(i), 1)
			dir := filepath.Join(root, "sessions", "2026", "11", twoDigits(d))
			body := `{"type":"session_meta","payload":{"cwd":"/home/me/p","model":"gpt","preview":"t"}}` + "\n"
			if d == 30 && i == 9 {
				newest = id
				body = `{"type":"session_meta","payload":{"cwd":"C:\\Users\\me\\proj","model":"gpt-new","preview":"newest"}}` + "\n"
			}
			mkfile(t, filepath.Join(dir, "rollout-2026-11-"+twoDigits(d)+"T00-00-00-"+id+".jsonl"), body)
		}
	}
	got, err := New().ListSessions(context.Background(), host, runtime.SessionFilter{Cwd: `C:\Users\me\proj`, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref.NativeID != newest {
		t.Fatalf("cwd filter listed %+v, newest %s", got, newest)
	}
	if got[0].Cwd != `C:\Users\me\proj` || got[0].Model != "gpt-new" || got[0].Title != "newest" {
		t.Fatalf("session = %+v", got[0])
	}
	all, err := New().ListSessions(context.Background(), host, runtime.SessionFilter{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 5 || all[0].Ref.NativeID != newest {
		t.Fatalf("newest first = %+v want %s", all, newest)
	}
}

func TestQueueWithdrawFalse(t *testing.T) {
	ctx := context.Background()
	lines := append(handshakeLines(),
		`OUT {"id":3,"method":"turn/start"}`,
		`{"id":3,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}`,
		`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`,
		`OUT {"id":4,"method":"thread/queue/add"}`,
		`{"id":4,"result":{"queuedSubmission":{"id":"q-1"}}}`,
		`OUT {"id":5,"method":"thread/queue/delete"}`,
		`{"id":5,"result":{"deleted":false}}`,
	)
	_, r, _, _ := openScript(t, ctx, lines)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "run"}); err != nil {
		t.Fatal(err)
	}
	res, err := r.Send(ctx, runtime.TurnInput{Text: "later", When: runtime.WhenAfterTurn, ClientMsgID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueWithdraw, MessageID: res.MessageID}); err == nil {
		t.Fatal("deleted:false was reported as success")
	}
}

func TestReplayStandardFixtures(t *testing.T) {
	t.Run("steer", func(t *testing.T) {
		r, _ := openFixture(t, "steer.jsonl")
		ctx := context.Background()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "x"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "more", When: runtime.WhenSteer}); err != nil {
			t.Fatal(err)
		}
		assertTurnBalance(t, drainUntil(t, r, func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		}))
		if r.State().ActiveTurnID != "" {
			t.Fatalf("still busy: %s", r.State().ActiveTurnID)
		}
	})
	t.Run("queue", func(t *testing.T) {
		r, _ := openFixture(t, "queue.jsonl")
		ctx := context.Background()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "x"}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "KEEP", When: runtime.WhenAfterTurn, ClientMsgID: "keep-1"}); err != nil {
			t.Fatal(err)
		}
		drop, err := r.Send(ctx, runtime.TurnInput{Text: "DROP", When: runtime.WhenAfterTurn, ClientMsgID: "drop-1"})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = r.Models(ctx) // fixture lists the queue before delete
		if _, err := r.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueWithdraw, MessageID: drop.MessageID}); err != nil {
			t.Fatal(err)
		}
		ends := 0
		evs := drainUntil(t, r, func(ev runtime.Event) bool {
			if _, ok := ev.(runtime.TurnEndedEvent); ok {
				ends++
			}
			return ends >= 2
		})
		var sawClient, sawStarted bool
		for _, ev := range evs {
			switch e := ev.(type) {
			case runtime.MessageEvent:
				if e.ClientMsgID == "keep-1" {
					sawClient = true
				}
			case runtime.QueueEvent:
				if e.State == runtime.QueueStarted && e.ClientMsgID == "keep-1" {
					sawStarted = true
				}
			}
		}
		if !sawClient || !sawStarted {
			t.Fatalf("queued user message client=%v started=%v", sawClient, sawStarted)
		}
		assertTurnBalance(t, evs)
	})
	t.Run("amend", func(t *testing.T) {
		r, _ := openFixture(t, "amend.jsonl")
		ctx := context.Background()
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "x"}); err != nil {
			t.Fatal(err)
		}
		evs := drainUntil(t, r, func(ev runtime.Event) bool {
			_, ok := ev.(runtime.InteractionOpenedEvent)
			return ok
		})
		o := evs[len(evs)-1].(runtime.InteractionOpenedEvent)
		if o.Permission == nil || len(o.Permission.Options) < 2 {
			t.Fatal("amend fixture did not open a permission card")
		}
		var sawAmend bool
		for _, opt := range o.Permission.Options {
			if opt.Kind == runtime.PermAllowAlways {
				sawAmend = true
			}
		}
		if !sawAmend {
			t.Fatalf("amendment option missing: %+v", o.Permission.Options)
		}
		if err := r.Respond(ctx, o.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: o.Permission.Options[0].ID}}); err != nil {
			t.Fatal(err)
		}
		drainUntil(t, r, func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		if _, err := r.Send(ctx, runtime.TurnInput{Text: "next"}); err != nil {
			t.Fatal(err)
		}
		evs = drainUntil(t, r, func(ev runtime.Event) bool {
			_, ok := ev.(runtime.TurnEndedEvent)
			return ok
		})
		assertTurnBalance(t, evs)
	})
}

func TestResumeSendsLaunchOptions(t *testing.T) {
	ctx := context.Background()
	lines := []string{
		`OUT {"id":1,"method":"initialize","params":{}}`,
		`{"id":1,"result":{"userAgent":"codex/0.172.0"}}`,
		`OUT {"method":"initialized"}`,
		`OUT {"id":2,"method":"thread/resume","params":{}}`,
		`{"id":2,"result":{"thread":{"id":"thr-9","path":"/home/me/.codex/sessions/rollout-thr-9.jsonl"},"model":"gpt","approvalPolicy":"untrusted","sandbox":"workspace-write","serviceTier":"default"}}`,
	}
	tr := runtimetest.NewReplayTransport(script(lines...)...)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h"}, nil
	}
	_, err := New().Open(ctx, host, runtime.OpenReq{
		SessionKey:     "s",
		Cwd:            "/home/me/project",
		ResumeNativeID: "thr-9",
		Launcher:       runtime.LauncherConfig{Command: []string{"codex"}},
		Options: runtime.SessionOptions{
			Model:          "gpt",
			PermissionMode: "untrusted",
			SandboxMode:    "workspace-write",
			ServiceTier:    "default",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var resume string
	for _, line := range tr.WriteLines() {
		if strings.Contains(line, "thread/resume") {
			resume = line
		}
	}
	for _, want := range []string{`"model":"gpt"`, `"approvalPolicy":"untrusted"`, `"sandbox":"workspace-write"`, `"serviceTier":"default"`, `"threadId":"thr-9"`} {
		if !strings.Contains(resume, want) {
			t.Fatalf("resume missing %s: %s", want, resume)
		}
	}
}

func TestFixturesNoHostFingerprint(t *testing.T) {
	root := "testdata"
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{"Mac OS", "herdr/", "/private/var/folders", "/var/folders/"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s still contains %s", e.Name(), bad)
			}
		}
	}
}

func openFixture(t *testing.T, name string) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	entries, err := runtimetest.LoadRecording(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	tr := runtimetest.NewReplayTransport(entries...)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h"}, nil
	}
	r, err := New().Open(context.Background(), host, runtime.OpenReq{
		SessionKey: "s", Cwd: "/home/me/project", Launcher: runtime.LauncherConfig{Command: []string{"codex"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return r, tr
}

func drainUntil(t *testing.T, r runtime.Runner, match func(runtime.Event) bool) []runtime.Event {
	t.Helper()
	var out []runtime.Event
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				return out
			}
			out = append(out, ev)
			if match(ev) {
				return out
			}
		case <-timer.C:
			var kinds []string
			for _, ev := range out {
				kinds = append(kinds, fmt.Sprintf("%T", ev))
			}
			t.Fatalf("timed out; events=%s", strings.Join(kinds, ","))
			return out
		}
	}
}

func assertTurnBalance(t *testing.T, evs []runtime.Event) {
	t.Helper()
	starts, ends := 0, 0
	for _, ev := range evs {
		switch ev.(type) {
		case runtime.TurnStartedEvent:
			starts++
		case runtime.TurnEndedEvent:
			ends++
		}
	}
	if starts == 0 || starts != ends {
		t.Fatalf("turn structure starts=%d ends=%d", starts, ends)
	}
}

func eventBrief(evs []runtime.Event) string {
	parts := make([]string, 0, len(evs))
	for _, ev := range evs {
		parts = append(parts, typeName(ev))
	}
	return strings.Join(parts, ",")
}

func typeName(ev runtime.Event) string {
	switch e := ev.(type) {
	case runtime.TurnStartedEvent:
		return "start"
	case runtime.TurnEndedEvent:
		return "end"
	case runtime.MessageEvent:
		return "msg"
	case runtime.InteractionOpenedEvent:
		return "ix"
	case runtime.RawEvent:
		return "raw:" + e.RawType
	default:
		return "ev"
	}
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + itoa(n)
	}
	return itoa(n)
}

func threeDigits(n int) string {
	s := itoa(n)
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func mkfile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReplayOtherFixtures(t *testing.T) {
	for _, name := range []string{"handshake.jsonl"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			entries, err := runtimetest.LoadRecording(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			tr := runtimetest.NewReplayTransport(entries...)
			host := runtimetest.NewFakeHost(t)
			host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
				return runtime.SpawnResult{Transport: tr, HolderID: "h"}, nil
			}
			_, err = New().Open(ctx, host, runtime.OpenReq{
				SessionKey: "s", Cwd: "/home/me/project", Launcher: runtime.LauncherConfig{Command: []string{"codex"}},
			})
			if err == nil || ctx.Err() != nil {
				t.Fatalf("open err=%v ctx=%v", err, ctx.Err())
			}
		})
	}
	for _, name := range []string{"plan.jsonl", "unauth.jsonl", "resume.jsonl", "crash.jsonl"} {
		t.Run(name, func(t *testing.T) {
			_, r, tr, _ := openScript(t, context.Background(), nil)
			entries, err := runtimetest.LoadRecording(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			var threadID string
			for _, e := range entries {
				if e.Dir != "in" {
					continue
				}
				var msg struct {
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				if json.Unmarshal([]byte(e.Line), &msg) != nil || msg.Method == "" {
					continue
				}
				if threadID == "" {
					var p struct {
						ThreadID string `json:"threadId"`
					}
					_ = json.Unmarshal(msg.Params, &p)
					threadID = p.ThreadID
				}
				switch msg.Method {
				case "turn/started", "turn/completed", "item/started", "item/completed", "item/agentMessage/delta", "error":
					line := e.Line
					if threadID != "" {
						line = strings.ReplaceAll(line, threadID, "thr-1")
					}
					tr.PushStdoutLine(line)
				}
			}
			evs := collectFor(t, r, 300*time.Millisecond)
			starts, ends := 0, 0
			for _, ev := range evs {
				switch ev.(type) {
				case runtime.TurnStartedEvent:
					starts++
				case runtime.TurnEndedEvent:
					ends++
				}
			}
			if starts != ends {
				t.Fatalf("%s turn structure starts=%d ends=%d", name, starts, ends)
			}
			if name == "plan.jsonl" && starts == 0 {
				t.Fatal("plan fixture produced no turn")
			}
			if name == "unauth.jsonl" {
				var failed bool
				for _, ev := range evs {
					if end, ok := ev.(runtime.TurnEndedEvent); ok && end.Status == runtime.TurnFailed {
						failed = true
					}
				}
				if !failed {
					t.Fatal("unauth fixture did not fail the turn")
				}
			}
		})
	}
}

func collectFor(t *testing.T, r runtime.Runner, d time.Duration) []runtime.Event {
	t.Helper()
	timer := time.NewTimer(d)
	defer timer.Stop()
	var out []runtime.Event
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				return out
			}
			out = append(out, ev)
		case <-timer.C:
			return out
		}
	}
}

func TestUnsupportedServerRequest(t *testing.T) {
	_, r, tr, transport := openScript(t, context.Background(), nil)
	transport.PushStdoutLine(`{"id":9,"method":"item/tool/call","params":{"threadId":"thr-1","turnId":"t","callId":"c","tool":"custom","arguments":{}}}`)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		joined := strings.Join(tr.WriteLines(), "\n")
		if strings.Contains(joined, "-32601") {
			_ = r
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("unsupported server request was not declined: %v", tr.WriteLines())
}

func TestTurnEndSettlesOpenTool(t *testing.T) {
	_, r, _, transport := openScript(t, context.Background(), nil)
	transport.PushStdoutLine(`{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"inProgress"}}}`)
	transport.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"turn-1","item":{"type":"commandExecution","id":"tool-1","command":"sleep 30","status":"inProgress"}}}`)
	waitEvent(t, r, func(ev runtime.Event) bool {
		s, ok := ev.(runtime.ToolStartedEvent)
		return ok && s.ToolUseID == "tool-1"
	})
	transport.PushStdoutLine(`{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"turn-1","status":"completed","error":null}}}`)
	saw := false
	waitEvent(t, r, func(ev runtime.Event) bool {
		if c, ok := ev.(runtime.ToolCompletedEvent); ok && c.ToolUseID == "tool-1" {
			saw = true
		}
		_, done := ev.(runtime.TurnEndedEvent)
		return done
	})
	if !saw {
		t.Fatal("turn end left the tool open")
	}
}

func TestExitSettlesOpenInteraction(t *testing.T) {
	_, r, _, transport := openScript(t, context.Background(), nil)
	transport.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":7,"params":{"threadId":"thr-1","turnId":"t1","itemId":"exec-1","command":"curl","availableDecisions":["accept","cancel"]}}`)
	waitEvent(t, r, func(ev runtime.Event) bool {
		_, ok := ev.(runtime.InteractionOpenedEvent)
		return ok
	})
	transport.PushExit(1, "killed")
	evs := drainClosed(t, r, 2*time.Second)
	for _, ev := range evs {
		if c, ok := ev.(runtime.InteractionClosedEvent); ok {
			_ = c
			return
		}
	}
	t.Fatalf("exit left the interaction open: %s", eventBrief(evs))
}

func TestAttachRestoresLastFrame(t *testing.T) {
	_, r, tr, _ := openScript(t, context.Background(), nil)
	seq := tr.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"turn-z","item":{"type":"agentMessage","id":"m","text":"x","phase":"final_answer"}}}`)
	cp := waitEvent(t, r, func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		return ok && c.State.LastSeq >= seq
	}).(runtime.CheckpointEvent)
	if err := tr.Detach(); err != nil {
		t.Fatal(err)
	}
	tr2 := tr.ResumeFrom(cp.State.LastSeq)
	r2, err := New().Attach(context.Background(), runtimetest.NewFakeHost(t), tr2, cp.State)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r2.Reconfigure(context.Background(), runtime.SessionOptions{CollaborationMode: runtime.CollaborationPlan}); err != nil {
		t.Fatal(err)
	}
	next := waitEvent(t, r2, func(ev runtime.Event) bool {
		_, ok := ev.(runtime.CheckpointEvent)
		return ok
	}).(runtime.CheckpointEvent)
	if next.State.LastSeq < cp.State.LastSeq {
		t.Fatalf("off-frame checkpoint LastSeq = %d, previous = %d", next.State.LastSeq, cp.State.LastSeq)
	}
}

func TestUnknownModelIsRejected(t *testing.T) {
	ctx := context.Background()
	lines := append(handshakeLines(),
		`OUT {"id":3,"method":"model/list"}`,
		`{"id":3,"result":{"data":[{"id":"gpt-a","displayName":"A","isDefault":true}]}}`,
	)
	_, r, tr, _ := openScript(t, ctx, lines)
	tr.ResetWrites()
	_, err := r.Reconfigure(ctx, runtime.SessionOptions{Model: "no-such-model"})
	if !errors.Is(err, runtime.ErrInvalidOption) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(strings.Join(tr.WriteLines(), "\n"), "thread/settings/update") {
		t.Fatal("unknown model wrote settings")
	}
}

func TestRewindMissingTurnIsNotFound(t *testing.T) {
	ctx := context.Background()
	lines := append(handshakeLines(),
		// codex 0.172 answers an unknown beforeTurnId this way.
		`OUT {"id":3,"method":"thread/revert"}`,
		`{"id":3,"error":{"code":-32600,"message":"turn not found: missing"}}`,
	)
	_, r, _, _ := openScript(t, ctx, lines)
	_, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: "missing"}})
	if !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestStreamingCapsAndDeltas(t *testing.T) {
	_, r, _, transport := openScript(t, context.Background(), nil)
	caps := r.Caps()
	if !caps.StreamThinking || !caps.StreamToolOutput || !caps.SteerWithAttachments {
		t.Fatalf("caps = %+v", caps)
	}
	transport.PushStdoutLine(`{"method":"item/reasoning/summaryTextDelta","params":{"threadId":"thr-1","turnId":"turn-1","itemId":"r1","delta":"think"}}`)
	transport.PushStdoutLine(`{"method":"item/commandExecution/outputDelta","params":{"threadId":"thr-1","turnId":"turn-1","itemId":"c1","delta":"hi"}}`)
	sawThink, sawTool := false, false
	deadline := time.Now().Add(2 * time.Second)
	for !sawThink || !sawTool {
		select {
		case ev := <-r.Events():
			switch ev.(type) {
			case runtime.ThinkingDeltaEvent:
				sawThink = true
			case runtime.ToolOutputDeltaEvent:
				sawTool = true
			}
		case <-time.After(time.Until(deadline)):
			t.Fatalf("thinking=%v tool=%v", sawThink, sawTool)
		}
	}
}

func TestPermissionsDeclineIsEmptyGrant(t *testing.T) {
	_, r, tr, transport := openScript(t, context.Background(), nil)
	transport.PushStdoutLine(`{"id":7,"method":"item/permissions/requestApproval","params":{"threadId":"thr-1","turnId":"t1","itemId":"p1","reason":"net"}}`)
	o := waitEvent(t, r, func(ev runtime.Event) bool {
		_, ok := ev.(runtime.InteractionOpenedEvent)
		return ok
	}).(runtime.InteractionOpenedEvent)
	tr.ResetWrites()
	if err := r.Respond(context.Background(), o.ID, runtime.Resolution{
		Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: "decline"},
	}); err != nil {
		t.Fatal(err)
	}
	wrote := strings.Join(tr.WriteLines(), "\n")
	if strings.Contains(wrote, `"error"`) || !strings.Contains(wrote, `"permissions"`) {
		t.Fatalf("decline write = %s", wrote)
	}
}

func TestUnknownDecisionIsNotAllow(t *testing.T) {
	opt := optionFromName("frobnicate")
	if opt.Kind == runtime.PermAllowOnce || opt.Kind == runtime.PermAllowAlways || opt.Kind == runtime.PermAllowSession {
		t.Fatalf("unknown decision classified as allow: %+v", opt)
	}
	if errors.Is(runtime.ErrInvalidOption, nil) {
		t.Fatal("sentinel")
	}
}
