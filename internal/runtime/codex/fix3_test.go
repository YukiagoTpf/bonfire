package codex

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Tests for the third review round. Each one fails when its fix is undone.

const (
	f3Result  = `{"id":%ID%,"result":{"turn":{"id":"%TURN%","status":"inProgress"}}}`
	f3Started = `{"method":"turn/started","params":{"threadId":"thr-1","turn":{"id":"%TURN%","status":"inProgress"}}}`
	f3Done    = `{"method":"turn/completed","params":{"threadId":"thr-1","turn":{"id":"%TURN%","status":"%STATUS%","error":null}}}`
)

func f3line(tmpl string, kv ...string) string {
	for i := 0; i+1 < len(kv); i += 2 {
		tmpl = strings.ReplaceAll(tmpl, kv[i], kv[i+1])
	}
	return tmpl
}

func f3started(turn string) string { return f3line(f3Started, "%TURN%", turn) }

func f3done(turn, status string) string {
	return f3line(f3Done, "%TURN%", turn, "%STATUS%", status)
}

func f3result(p []byte, turn string) string {
	return f3line(f3Result, "%ID%", itoa(rpcIDOf(p)), "%TURN%", turn)
}

// f3buffered returns the events already queued on the runner, without waiting.
func f3buffered(r runtime.Runner) []runtime.Event {
	var out []runtime.Event
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				return out
			}
			out = append(out, ev)
		default:
			return out
		}
	}
}

func f3starts(evs []runtime.Event) []runtime.TurnStartedEvent {
	var out []runtime.TurnStartedEvent
	for _, ev := range evs {
		if s, ok := ev.(runtime.TurnStartedEvent); ok {
			out = append(out, s)
		}
	}
	return out
}

func f3lastCheckpoint(t *testing.T, evs []runtime.Event) runtime.CheckpointEvent {
	t.Helper()
	for i := len(evs) - 1; i >= 0; i-- {
		if cp, ok := evs[i].(runtime.CheckpointEvent); ok {
			return cp
		}
	}
	t.Fatalf("no checkpoint in %s", eventBrief(evs))
	return runtime.CheckpointEvent{}
}

func f3attach(t *testing.T, tr *runtimetest.ReplayTransport, st runtime.RunnerState) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	_ = tr.Detach()
	tr2 := tr.ResumeFrom(st.LastSeq)
	r2, err := New().Attach(context.Background(), runtimetest.NewFakeHost(t), tr2, st)
	if err != nil {
		t.Fatal(err)
	}
	return r2, tr2
}

func f3settingsReply(tr *runtimetest.ReplayTransport) {
	tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "thread/settings/update" {
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		}
	})
}

// --- turn lifecycle (M5) ---

// The turn/start result claims the turn in the read loop: Send returns busy,
// with the user's TurnStarted already on the stream, before turn/started.
func TestFix3SendReturnsBusyFromResult(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			tr.PushStdoutLine(f3result(p, "turn-1"))
		}
	})
	collectFor(t, r, 50*time.Millisecond)
	res, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1", FromTeam: true})
	if err != nil || res.MessageID != "turn-1" {
		t.Fatalf("send = %+v, %v", res, err)
	}
	if got := r.State().ActiveTurnID; got != "turn-1" {
		t.Fatalf("after Send ActiveTurnID = %q", got)
	}
	starts := f3starts(f3buffered(r))
	if len(starts) != 1 {
		t.Fatalf("TurnStarted not on the stream when Send returned: %+v", starts)
	}
	s := starts[0]
	if s.TurnID != "turn-1" || s.Trigger != runtime.TriggerUser || s.AgentInitiated || s.ClientMsgID != "c1" || s.Prompt != "go" || !s.FromTeam || s.NativeAnchor != "turn-1" {
		t.Fatalf("start = %+v", s)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "again"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("second send err = %v", err)
	}
	transport.PushStdoutLine(f3started("turn-1"))
	transport.PushStdoutLine(f3done("turn-1", "completed"))
	evs := drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if n := len(f3starts(evs)); n != 0 {
		t.Fatalf("turn/started announced turn-1 again: %s", eventBrief(evs))
	}
}

// A second Send while the first turn/start has no result yet is refused: two
// in-flight starts would share one claim.
func TestFix3SendBusyWhileStartInFlight(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	wrote := make(chan []byte, 1)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			select {
			case wrote <- append([]byte(nil), p...):
			default:
			}
		}
	})
	done := make(chan error, 1)
	go func() {
		_, err := r.Send(ctx, runtime.TurnInput{Text: "first"})
		done <- err
	}()
	var first []byte
	select {
	case first = <-wrote:
	case <-time.After(2 * time.Second):
		t.Fatal("first turn/start not written")
	}
	short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if _, err := r.Send(short, runtime.TurnInput{Text: "second"}); !errors.Is(err, runtime.ErrTurnBusy) {
		t.Fatalf("second send err = %v", err)
	}
	transport.PushStdoutLine(f3result(first, "turn-1"))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A compaction turn and another agent turn start while the user's turn/start
// is in flight. Only the turn the result names is the user's.
func TestFix3ClaimNeedsResultIDCompactionAndQueue(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "thread/compact/start":
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		case "turn/start":
			tr.PushStdoutLine(f3started("turn-c"))
			tr.PushStdoutLine(f3result(p, "turn-u"))
			tr.PushStdoutLine(f3done("turn-c", "completed"))
			tr.PushStdoutLine(f3started("turn-z"))
			tr.PushStdoutLine(f3done("turn-z", "completed"))
			tr.PushStdoutLine(f3started("turn-u"))
			tr.PushStdoutLine(f3done("turn-u", "completed"))
		}
	})
	if err := r.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go", ClientMsgID: "c1"}); err != nil {
		t.Fatal(err)
	}
	var evs []runtime.Event
	for ends := 0; ends < 3; {
		evs = append(evs, drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })...)
		ends++
	}
	byID := map[string]runtime.TurnStartedEvent{}
	for _, s := range f3starts(evs) {
		byID[s.TurnID] = s
	}
	if s := byID["turn-c"]; s.Trigger != runtime.TriggerCompaction || !s.AgentInitiated {
		t.Fatalf("compaction turn = %+v", s)
	}
	if s := byID["turn-z"]; !s.AgentInitiated || s.ClientMsgID != "" {
		t.Fatalf("other turn claimed as the user's: %+v", s)
	}
	if s := byID["turn-u"]; s.AgentInitiated || s.Trigger != runtime.TriggerUser || s.ClientMsgID != "c1" {
		t.Fatalf("user turn = %+v", s)
	}
}

// A queued message starts its turn while the user's turn/start is in flight.
func TestFix3QueuedTurnIsNotClaimed(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	first := true
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/start":
			if first {
				first = false
				tr.PushStdoutLine(f3result(p, "turn-1"))
				return
			}
			tr.PushStdoutLine(f3started("turn-q"))
			tr.PushStdoutLine(f3result(p, "turn-b"))
		case "thread/queue/add":
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{"queuedSubmission":{"id":"q-1"}}}`)
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "later", When: runtime.WhenAfterTurn, ClientMsgID: "cq"}); err != nil {
		t.Fatal(err)
	}
	transport.PushStdoutLine(f3done("turn-1", "completed"))
	drainUntil(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.TurnEndedEvent); return ok })
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "two", ClientMsgID: "c2"}); err != nil {
		t.Fatal(err)
	}
	evs := collectFor(t, r, 100*time.Millisecond)
	starts := f3starts(evs)
	if len(starts) == 0 || starts[0].TurnID != "turn-q" || starts[0].Trigger != runtime.TriggerQueuedMessage || !starts[0].AgentInitiated {
		t.Fatalf("queued turn = %+v", starts)
	}
}

// Interrupt returns as soon as turn/completed arrives, not at its timeout.
func TestFix3InterruptWakesOnTurnCompleted(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/start":
			tr.PushStdoutLine(f3result(p, "turn-1"))
			tr.PushStdoutLine(f3started("turn-1"))
		case "turn/interrupt":
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
			go func() {
				time.Sleep(150 * time.Millisecond)
				tr.PushStdoutLine(f3done("turn-1", "interrupted"))
			}()
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res, err := r.Interrupt(ctx)
	if err != nil || res.Unconfirmed {
		t.Fatalf("interrupt = %+v, %v", res, err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("Interrupt waited %v after turn/completed", took)
	}
}

// turn/started and turn/completed may both beat the turn/start result. The
// late result must not reopen the finished turn, and a repeated
// turn/completed must not end it twice.
func TestFix3LateResultAndRepeatedCompletion(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			tr.PushStdoutLine(f3started("turn-1"))
			tr.PushStdoutLine(f3done("turn-1", "completed"))
			tr.PushStdoutLine(f3result(p, "turn-1"))
			tr.PushStdoutLine(f3done("turn-1", "completed"))
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	evs := collectFor(t, r, 150*time.Millisecond)
	starts, ends := countTurns(evs)
	if starts != 1 || ends != 1 {
		t.Fatalf("starts=%d ends=%d (%s)", starts, ends, eventBrief(evs))
	}
	if got := r.State().ActiveTurnID; got != "" {
		t.Fatalf("late result reopened %q", got)
	}
	if ok, why := r.CanIdleRelease(); !ok {
		t.Fatalf("idle release refused: %s", why)
	}
}

// A compaction turn starts and ends before the turn/start result names the
// same turn. The finished turn is not opened again for the user's Send.
func TestFix3ResultForFinishedTurnDoesNotReopen(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "thread/compact/start":
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
		case "turn/start":
			tr.PushStdoutLine(f3started("turn-1"))
			tr.PushStdoutLine(f3done("turn-1", "completed"))
			tr.PushStdoutLine(f3result(p, "turn-1"))
		}
	})
	if err := r.Compact(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	evs := collectFor(t, r, 150*time.Millisecond)
	if starts, ends := countTurns(evs); starts != 1 || ends != 1 {
		t.Fatalf("starts=%d ends=%d (%s)", starts, ends, eventBrief(evs))
	}
	if ok, why := r.CanIdleRelease(); !ok || r.State().ActiveTurnID != "" {
		t.Fatalf("finished turn reopened: active=%q idle=%v %s", r.State().ActiveTurnID, ok, why)
	}
}

// A turn/completed for a turn that never started announces nothing.
func TestFix3NoOrphanTurnEnded(t *testing.T) {
	_, r, _, transport := openScript(t, context.Background(), nil)
	transport.PushStdoutLine(f3done("turn-x", "completed"))
	evs := collectFor(t, r, 100*time.Millisecond)
	if _, ends := countTurns(evs); ends != 0 {
		t.Fatalf("orphan TurnEnded: %s", eventBrief(evs))
	}
}

// --- RPC ids (M4, L16) ---

// A write that fails after the session is bound still moves the next id into
// a checkpoint, so Attach cannot hand that id out again.
func TestFix3FailedWriteIDSurvivesAttach(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	collectFor(t, r, 50*time.Millisecond)
	tr.FailNextWrite(context.DeadlineExceeded)
	if _, err := r.Models(ctx); err == nil {
		t.Fatal("precondition: write should fail")
	}
	cp := f3lastCheckpoint(t, collectFor(t, r, 100*time.Millisecond))
	r2, tr2 := f3attach(t, tr, cp.State)
	var got int
	tr2.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "model/list" {
			got = rpcIDOf(p)
			x.PushStdoutLine(`{"id":` + itoa(got) + `,"result":{"data":[]}}`)
		}
	})
	if _, err := r2.Models(ctx); err != nil {
		t.Fatal(err)
	}
	if got <= 3 {
		t.Fatalf("after Attach model/list used id %d; id 3 went out before the restart", got)
	}
}

// --- close (M6) ---

func TestFix3GracefulCloseMidTurn(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		if methodOf(p) == "turn/start" {
			tr.PushStdoutLine(f3result(p, "turn-1"))
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(ctx, false); err != nil {
		t.Fatal(err)
	}
	var end runtime.TurnEndedEvent
	var closed runtime.SessionClosedEvent
	for _, ev := range drainClosed(t, r, 2*time.Second) {
		switch e := ev.(type) {
		case runtime.TurnEndedEvent:
			end = e
		case runtime.SessionClosedEvent:
			closed = e
		}
	}
	if closed.Reason != runtime.CloseNormal || end.Status != runtime.TurnInterrupted {
		t.Fatalf("Close(false) mid-turn: closed=%s turn=%s", closed.Reason, end.Status)
	}
}

// The Close intent is in the checkpoint: an exit read after a daemon restart
// is still the kill the user asked for, not a crash.
func TestFix3CloseIntentSurvivesAttach(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	cp := f3lastCheckpoint(t, collectFor(t, r, 50*time.Millisecond))
	var st map[string]any
	if err := json.Unmarshal(cp.State.AdapterState, &st); err != nil {
		t.Fatal(err)
	}
	st["closing"], st["forced"] = true, true
	cp.State.AdapterState, _ = json.Marshal(st)
	r2, tr2 := f3attach(t, tr, cp.State)
	tr2.PushExit(-1, "killed")
	var closed runtime.SessionClosedEvent
	for _, ev := range drainClosed(t, r2, 2*time.Second) {
		if e, ok := ev.(runtime.SessionClosedEvent); ok {
			closed = e
		}
	}
	if closed.Reason != runtime.CloseKilled {
		t.Fatalf("closed = %s", closed.Reason)
	}
}

// --- approval policy (H2) ---

func TestFix3GranularOnlyWhenReported(t *testing.T) {
	ctx := context.Background()
	r, tr := openWith(t, runtime.SessionOptions{}, "")
	if slices.Contains(r.Caps().PermissionModes, "granular") {
		t.Fatalf("granular offered without flags: %v", r.Caps().PermissionModes)
	}
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{PermissionMode: "granular"}); !errors.Is(err, runtime.ErrInvalidOption) {
		t.Fatalf("err = %v", err)
	}
	if len(tr.WriteLines()) != 0 {
		t.Fatalf("wrote %v", tr.WriteLines())
	}
	// The session reports granular later: the mode becomes selectable.
	tr.PushStdoutLine(`{"method":"thread/settings/updated","params":{"threadId":"thr-1","threadSettings":{"model":"m","approvalPolicy":{"granular":{"sandbox_approval":true,"rules":false,"skill_approval":true,"request_permissions":false,"mcp_elicitations":true}},"sandboxPolicy":{"type":"dangerFullAccess"},"activePermissionProfile":null}}}`)
	meta := waitEvent(t, r, func(ev runtime.Event) bool {
		m, ok := ev.(runtime.SessionMetaEvent)
		return ok && m.Caps != nil
	}).(runtime.SessionMetaEvent)
	if !slices.Contains(meta.Caps.PermissionModes, "granular") || meta.PermissionMode != "granular" {
		t.Fatalf("meta = %+v caps=%v", meta, meta.Caps.PermissionModes)
	}
	cp := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.CheckpointEvent); return ok }).(runtime.CheckpointEvent)
	// Switch away and back after a daemon restart: the same flags go out.
	r2, tr2 := f3attach(t, tr, cp.State)
	if !slices.Contains(r2.Caps().PermissionModes, "granular") {
		t.Fatalf("attach lost granular: %v", r2.Caps().PermissionModes)
	}
	f3settingsReply(tr2)
	if _, err := r2.Reconfigure(ctx, runtime.SessionOptions{PermissionMode: "granular"}); err != nil {
		t.Fatal(err)
	}
	p := paramsOf(t, tr2.WriteLines(), "thread/settings/update")
	if !strings.Contains(string(p["approvalPolicy"]), `"skill_approval":true`) || !strings.Contains(string(p["approvalPolicy"]), `"mcp_elicitations":true`) {
		t.Fatalf("approvalPolicy = %s", p["approvalPolicy"])
	}
}

func TestFix3OpenRejectsUnknownApproval(t *testing.T) {
	host := runtimetest.NewFakeHost(t)
	_, err := New().Open(context.Background(), host, runtime.OpenReq{
		SessionKey: "s", Cwd: "/home/me/project",
		Launcher: runtime.LauncherConfig{Command: []string{"codex"}},
		Options:  runtime.SessionOptions{PermissionMode: "sometimes"},
	})
	if !errors.Is(err, runtime.ErrInvalidOption) || host.SpawnCount() != 0 {
		t.Fatalf("err = %v spawns = %d", err, host.SpawnCount())
	}
}

// --- sandbox (M3, L17) ---

const f3WorkspaceNet = `{"type":"workspaceWrite","writableRoots":["/home/me/extra"],"networkAccess":true,"excludeTmpdirEnvVar":false,"excludeSlashTmp":false}`

// A mode the session never reported is selected by its built-in profile, so
// Codex fills it from the user's config. A mode it did report comes back with
// that exact policy.
func TestFix3SandboxSwitchKeepsReportedPolicies(t *testing.T) {
	ctx := context.Background()
	r, tr := openWith(t, runtime.SessionOptions{}, `{"id":2,"result":{"thread":{"id":"thr-1"},"model":"m","approvalPolicy":"on-request","sandbox":`+f3WorkspaceNet+`,"activePermissionProfile":null}}`)
	f3settingsReply(tr)
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{SandboxMode: "read-only"}); err != nil {
		t.Fatal(err)
	}
	p := paramsOf(t, tr.WriteLines(), "thread/settings/update")
	if string(p["permissions"]) != `":read-only"` || p["sandboxPolicy"] != nil {
		t.Fatalf("read-only update = %v", p)
	}
	tr.PushStdoutLine(`{"method":"thread/settings/updated","params":{"threadId":"thr-1","threadSettings":{"model":"m","approvalPolicy":"on-request","sandboxPolicy":{"type":"readOnly","networkAccess":false},"activePermissionProfile":{"id":":read-only","extends":null}}}}`)
	waitEvent(t, r, func(ev runtime.Event) bool {
		m, ok := ev.(runtime.SessionMetaEvent)
		return ok && m.SandboxMode == "read-only"
	})
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{SandboxMode: "workspace-write"}); err != nil {
		t.Fatal(err)
	}
	p = paramsOf(t, tr.WriteLines(), "thread/settings/update")
	if !strings.Contains(string(p["sandboxPolicy"]), `"networkAccess":true`) || !strings.Contains(string(p["sandboxPolicy"]), "/home/me/extra") {
		t.Fatalf("back to workspace-write = %v", p)
	}
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{SandboxMode: "danger-full-access"}); err != nil {
		t.Fatal(err)
	}
	p = paramsOf(t, tr.WriteLines(), "thread/settings/update")
	if string(p["permissions"]) != `":danger-full-access"` {
		t.Fatalf("danger-full-access update = %v", p)
	}
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{SandboxMode: "sandbox-of-my-own"}); !errors.Is(err, runtime.ErrInvalidOption) {
		t.Fatalf("unknown sandbox err = %v", err)
	}
}

// A user-defined permissions profile is reported as its own mode, is the only
// sandbox mode offered, is not replaced by a SandboxPolicy, and is asked for
// again on resume.
func TestFix3UserProfileIsKept(t *testing.T) {
	ctx := context.Background()
	r, tr := openWith(t, runtime.SessionOptions{}, `{"id":2,"result":{"thread":{"id":"thr-1"},"model":"m","approvalPolicy":"on-request","sandbox":{"type":"workspaceWrite","writableRoots":[],"networkAccess":false,"excludeTmpdirEnvVar":false,"excludeSlashTmp":false},"activePermissionProfile":{"id":"dev","extends":":workspace"}}}`)
	if got := r.State().Options.SandboxMode; got != "permissions:dev" {
		t.Fatalf("mode = %q", got)
	}
	if got := r.Caps().SandboxModes; !slices.Equal(got, []string{"permissions:dev"}) {
		t.Fatalf("sandbox modes = %v", got)
	}
	f3settingsReply(tr)
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{SandboxMode: "read-only"}); !errors.Is(err, runtime.ErrUnsupported) {
		t.Fatalf("switch away from profile err = %v", err)
	}
	if len(tr.WriteLines()) != 0 {
		t.Fatalf("wrote %v", tr.WriteLines())
	}
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{SandboxMode: "permissions:dev"}); err != nil {
		t.Fatal(err)
	}
	if p := paramsOf(t, tr.WriteLines(), "thread/settings/update"); string(p["permissions"]) != `"dev"` || p["sandboxPolicy"] != nil {
		t.Fatalf("profile update = %v", p)
	}

	resume := f3openResume(t, runtime.SessionOptions{PermissionMode: "on-request", SandboxMode: "permissions:dev"})
	if string(resume["permissions"]) != `"dev"` || resume["sandbox"] != nil {
		t.Fatalf("resume = %v", resume)
	}
}

// An external sandbox is reported, offered and re-selected with its own
// policy, and never sent to thread/resume as a SandboxMode string.
func TestFix3ExternalSandbox(t *testing.T) {
	ctx := context.Background()
	ext := `{"type":"externalSandbox","networkAccess":"enabled"}`
	r, tr := openWith(t, runtime.SessionOptions{}, `{"id":2,"result":{"thread":{"id":"thr-1"},"model":"m","approvalPolicy":"never","sandbox":`+ext+`,"activePermissionProfile":null}}`)
	if got := r.State().Options.SandboxMode; got != "external-sandbox" {
		t.Fatalf("mode = %q", got)
	}
	if !slices.Contains(r.Caps().SandboxModes, "external-sandbox") {
		t.Fatalf("sandbox modes = %v", r.Caps().SandboxModes)
	}
	f3settingsReply(tr)
	tr.ResetWrites()
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{SandboxMode: "external-sandbox"}); err != nil {
		t.Fatal(err)
	}
	if p := paramsOf(t, tr.WriteLines(), "thread/settings/update"); !strings.Contains(string(p["sandboxPolicy"]), `"externalSandbox"`) {
		t.Fatalf("update = %v", p)
	}
	resume := f3openResume(t, runtime.SessionOptions{SandboxMode: "external-sandbox", PermissionMode: "granular"})
	if resume["sandbox"] != nil || resume["permissions"] != nil || resume["approvalPolicy"] != nil {
		t.Fatalf("resume = %v", resume)
	}
}

// f3openResume opens a resumed thread and returns the thread/resume params.
func f3openResume(t *testing.T, opts runtime.SessionOptions) map[string]json.RawMessage {
	t.Helper()
	tr := runtimetest.NewReplayTransport(script(
		`OUT {"id":1,"method":"initialize","params":{}}`,
		`{"id":1,"result":{}}`,
		`OUT {"method":"initialized"}`,
		`OUT {"id":2,"method":"thread/resume","params":{}}`,
		`{"id":2,"result":{"thread":{"id":"thr-9"},"model":"m","approvalPolicy":"never","sandbox":{"type":"dangerFullAccess"}}}`,
	)...)
	host := runtimetest.NewFakeHost(t)
	host.OnSpawn = func(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
		return runtime.SpawnResult{Transport: tr, HolderID: "h"}, nil
	}
	if _, err := New().Open(context.Background(), host, runtime.OpenReq{
		SessionKey: "s", Cwd: "/home/me/project", ResumeNativeID: "thr-9",
		Launcher: runtime.LauncherConfig{Command: []string{"codex"}},
		Options:  opts,
	}); err != nil {
		t.Fatal(err)
	}
	return paramsOf(t, tr.WriteLines(), "thread/resume")
}

// --- pending cards across a restart (H1) ---

func TestFix3StoredCardKeepsCommandOnce(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":7,"params":{"threadId":"thr-1","turnId":"t1","itemId":"exec-1","command":"rm -rf build-UNIQUE","reason":"cleanup","availableDecisions":["accept",{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["rm","-rf","build-AMEND"]}},"cancel"]}}`)
	o := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	cp := waitEvent(t, r, func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		return ok && strings.Contains(string(c.State.AdapterState), o.ID)
	}).(runtime.CheckpointEvent)
	blob := string(cp.State.AdapterState)
	if n := strings.Count(blob, "build-UNIQUE"); n != 1 {
		t.Fatalf("command stored %d times: %s", n, blob)
	}
	if n := strings.Count(blob, "build-AMEND"); n != 1 {
		t.Fatalf("amendment stored %d times: %s", n, blob)
	}
	r2, tr2 := f3attach(t, tr, cp.State)
	re := waitEvent(t, r2, func(ev runtime.Event) bool {
		x, ok := ev.(runtime.InteractionOpenedEvent)
		return ok && x.ID == o.ID
	}).(runtime.InteractionOpenedEvent)
	o.EventMeta, re.EventMeta = runtime.EventMeta{}, runtime.EventMeta{}
	ob, _ := json.Marshal(o)
	rb, _ := json.Marshal(re)
	if string(ob) != string(rb) {
		t.Fatalf("re-announced card differs:\n%s\n%s", ob, rb)
	}
	tr2.ResetWrites()
	if err := r2.Respond(ctx, re.ID, runtime.Resolution{Kind: runtime.InteractionPermission, Permission: &runtime.PermissionDecision{OptionID: re.Permission.Options[1].ID}}); err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(tr2.WriteLines(), "\n"); !strings.Contains(w, `"decision":{"acceptWithExecpolicyAmendment"`) {
		t.Fatalf("amendment reply = %s", w)
	}
}

func TestFix3LongCommandIsCutAndMarked(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	long := "echo " + strings.Repeat("x", 3*maxStoredText)
	tr.PushStdoutLine(`{"method":"item/commandExecution/requestApproval","id":7,"params":{"threadId":"thr-1","turnId":"t1","itemId":"exec-1","command":"` + long + `","availableDecisions":["accept","cancel"]}}`)
	o := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	if o.Permission.Input != long {
		t.Fatal("the live card must show the whole command")
	}
	cp := waitEvent(t, r, func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		return ok && strings.Contains(string(c.State.AdapterState), o.ID)
	}).(runtime.CheckpointEvent)
	if n := len(cp.State.AdapterState); n > 8<<10 {
		t.Fatalf("AdapterState = %d bytes", n)
	}
	r2, _ := f3attach(t, tr, cp.State)
	re := waitEvent(t, r2, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok }).(runtime.InteractionOpenedEvent)
	in := re.Permission.Input
	if !strings.HasPrefix(in, "echo xxx") || !strings.Contains(in, "[cut: ") || len(in) > maxStoredText || re.Permission.Summary != in {
		t.Fatalf("stored command = %d bytes, summary match %v, tail %q", len(in), re.Permission.Summary == in, in[max(0, len(in)-40):])
	}
}

// --- history cursor (M7) ---

func f3history(t *testing.T, cursor string, pages ...string) (*runtime.HistoryBatch, *runtimetest.ReplayExecStream, error) {
	t.Helper()
	host := runtimetest.NewFakeHost(t)
	entries := []runtimetest.RecordingEntry{
		{T: 1, Dir: "out", Line: `{"id":1,"method":"initialize"}`},
		{T: 2, Dir: "in", Line: `{"id":1,"result":{}}`},
		{T: 3, Dir: "out", Line: `{"method":"initialized"}`},
	}
	for i, page := range pages {
		id := itoa(2 + i)
		entries = append(entries,
			runtimetest.RecordingEntry{T: int64(6 + 2*i), Dir: "out", Line: `{"id":` + id + `,"method":"thread/turns/list"}`},
			runtimetest.RecordingEntry{T: int64(7 + 2*i), Dir: "in", Line: `{"id":` + id + `,"result":` + page + `}`},
		)
	}
	s := host.QueueExec(entries...)
	b, err := New().ReadHistory(context.Background(), host, runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "thr-1"}, "", cursor)
	return b, s, err
}

func f3turn(id, status, text string) string {
	return `{"id":"` + id + `","status":"` + status + `","items":[{"type":"agentMessage","id":"m-` + id + `","text":"` + text + `"}]}`
}

func f3texts(evs []runtime.Event) []string {
	var out []string
	for _, ev := range evs {
		if m, ok := ev.(runtime.MessageEvent); ok {
			out = append(out, m.Text)
		}
	}
	return out
}

func TestFix3HistoryAfterCursor(t *testing.T) {
	b, s, err := f3history(t, "after:turn-1",
		`{"data":[`+f3turn("turn-1", "completed", "one")+`],"nextCursor":"p2"}`,
		`{"data":[`+f3turn("turn-2", "completed", "two")+`,`+f3turn("turn-3", "inProgress", "three")+`],"nextCursor":null}`,
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := f3texts(b.Events); !slices.Equal(got, []string{"two"}) || b.Cursor != "after:turn-2" || b.Reset {
		t.Fatalf("batch texts=%v cursor=%q reset=%v", got, b.Cursor, b.Reset)
	}
	if w := strings.Join(s.WriteLines(), "\n"); !strings.Contains(w, `"cursor":"p2"`) || strings.Contains(w, `"cursor":"turn-1"`) {
		t.Fatalf("writes = %s", w)
	}
}

func TestFix3HistoryAnchorGoneResets(t *testing.T) {
	b, _, err := f3history(t, "after:turn-9",
		`{"data":[`+f3turn("turn-1", "completed", "one")+`],"nextCursor":null}`,
		`{"data":[`+f3turn("turn-1", "completed", "one")+`],"nextCursor":null}`,
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := f3texts(b.Events); !b.Reset || !slices.Equal(got, []string{"one"}) || b.Cursor != "after:turn-1" {
		t.Fatalf("batch texts=%v cursor=%q reset=%v", got, b.Cursor, b.Reset)
	}
}

func TestFix3HistoryCursorKinds(t *testing.T) {
	b, s, err := f3history(t, "page:srv-1", `{"data":[],"nextCursor":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if b.Cursor != "page:srv-1" || len(b.Events) != 0 {
		t.Fatalf("empty last page cursor = %q", b.Cursor)
	}
	if w := strings.Join(s.WriteLines(), "\n"); !strings.Contains(w, `"cursor":"srv-1"`) {
		t.Fatalf("writes = %s", w)
	}
	b, _, err = f3history(t, "", `{"data":[`+f3turn("turn-1", "completed", "one")+`],"nextCursor":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if b.Cursor != "after:turn-1" || !slices.Equal(f3texts(b.Events), []string{"one"}) {
		t.Fatalf("last page: texts=%v cursor=%q", f3texts(b.Events), b.Cursor)
	}
	b, _, err = f3history(t, "", `{"data":[`+f3turn("turn-1", "inProgress", "partial")+`],"nextCursor":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Events) != 0 || b.Cursor != "" {
		t.Fatalf("running turn read: texts=%v cursor=%q", f3texts(b.Events), b.Cursor)
	}
	if _, _, err := f3history(t, "turn-9"); !errors.Is(err, runtime.ErrInvalidOption) {
		t.Fatalf("bare turn id cursor err = %v", err)
	}
}

// A thread that is not loaded is resumed once, then listed. A thread another
// process writes reads as ErrSessionInUse; one with no rollout as empty.
func TestFix3HistoryResumesOnlyWhenNotLoaded(t *testing.T) {
	read := func(resume string) (*runtime.HistoryBatch, *runtimetest.ReplayExecStream, error) {
		host := runtimetest.NewFakeHost(t)
		s := host.QueueExec(
			runtimetest.RecordingEntry{T: 1, Dir: "out", Line: `{"id":1,"method":"initialize"}`},
			runtimetest.RecordingEntry{T: 2, Dir: "in", Line: `{"id":1,"result":{}}`},
			runtimetest.RecordingEntry{T: 3, Dir: "out", Line: `{"method":"initialized"}`},
			runtimetest.RecordingEntry{T: 4, Dir: "out", Line: `{"id":2,"method":"thread/turns/list"}`},
			runtimetest.RecordingEntry{T: 5, Dir: "in", Line: `{"id":2,"error":{"code":-32600,"message":"thread not loaded: thr-1"}}`},
			runtimetest.RecordingEntry{T: 6, Dir: "out", Line: `{"id":3,"method":"thread/resume"}`},
			runtimetest.RecordingEntry{T: 7, Dir: "in", Line: `{"id":3,` + resume + `}`},
			runtimetest.RecordingEntry{T: 8, Dir: "out", Line: `{"id":4,"method":"thread/turns/list"}`},
			runtimetest.RecordingEntry{T: 9, Dir: "in", Line: `{"id":4,"result":{"data":[` + f3turn("turn-1", "completed", "one") + `],"nextCursor":null}}`},
		)
		b, err := New().ReadHistory(context.Background(), host, runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "thr-1"}, "", "")
		return b, s, err
	}
	b, s, err := read(`"result":{"thread":{"id":"thr-1"}}`)
	if err != nil || !slices.Equal(f3texts(b.Events), []string{"one"}) {
		t.Fatalf("after resume: %v %v", b, err)
	}
	if w := strings.Join(s.WriteLines(), "\n"); strings.Count(w, "thread/resume") != 1 || !strings.Contains(w, `"excludeTurns":true`) {
		t.Fatalf("writes = %s", w)
	}
	if _, _, err := read(`"error":{"code":-32600,"message":"thread thr-1 already has an active writer"}`); !errors.Is(err, runtime.ErrSessionInUse) {
		t.Fatalf("active writer err = %v", err)
	}
	b, _, err = read(`"error":{"code":-32600,"message":"no rollout found for thread id thr-1"}`)
	if err != nil || len(b.Events) != 0 {
		t.Fatalf("no rollout: %v %v", b, err)
	}
}

func TestFix3PassiveCallsTimeOut(t *testing.T) {
	old := passiveTimeout
	passiveTimeout = 100 * time.Millisecond
	defer func() { passiveTimeout = old }()
	host := runtimetest.NewFakeHost(t)
	host.QueueExec(runtimetest.RecordingEntry{T: 1, Dir: "out", Line: `{"id":1,"method":"initialize"}`})
	done := make(chan error, 1)
	go func() {
		_, err := New().ReadHistory(context.Background(), host, runtime.SessionRef{Agent: runtime.KindCodex, NativeID: "thr-1"}, "", "")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("silent app-server returned no error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ReadHistory did not give up on a silent app-server")
	}
}

func TestFix3ListSessionsSortsByUpdate(t *testing.T) {
	host := runtimetest.NewFakeHost(t)
	s := host.QueueExec(
		runtimetest.RecordingEntry{T: 1, Dir: "out", Line: `{"id":1,"method":"initialize"}`},
		runtimetest.RecordingEntry{T: 2, Dir: "in", Line: `{"id":1,"result":{}}`},
		runtimetest.RecordingEntry{T: 3, Dir: "out", Line: `{"method":"initialized"}`},
		runtimetest.RecordingEntry{T: 4, Dir: "out", Line: `{"id":2,"method":"thread/list"}`},
		runtimetest.RecordingEntry{T: 5, Dir: "in", Line: `{"id":2,"result":{"data":[],"nextCursor":null}}`},
	)
	if _, err := New().ListSessions(context.Background(), host, runtime.SessionFilter{}); err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(s.WriteLines(), "\n"); !strings.Contains(w, `"sortKey":"updated_at"`) {
		t.Fatalf("thread/list = %s", w)
	}
}

func TestFix3HistoryIDIsThreadID(t *testing.T) {
	_, r, _, _ := openScript(t, context.Background(), nil)
	bound := waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.SessionBoundEvent); return ok }).(runtime.SessionBoundEvent)
	if bound.HistoryID != "thr-1" || r.State().HistoryID != "thr-1" {
		t.Fatalf("history id = %q / %q", bound.HistoryID, r.State().HistoryID)
	}
}

// --- tools and history items (L14) ---

func TestFix3McpToolLiveAndHistory(t *testing.T) {
	_, r, _, transport := openScript(t, context.Background(), nil)
	start := `{"type":"mcpToolCall","id":"m1","server":"docs","tool":"search","status":"inProgress","arguments":{"q":"cats"},"result":null,"error":null}`
	done := `{"type":"mcpToolCall","id":"m1","server":"docs","tool":"search","status":"completed","arguments":{"q":"cats"},"result":{"content":[{"type":"text","text":"found it"}],"structuredContent":null,"_meta":null},"error":null}`
	failed := `{"type":"mcpToolCall","id":"m2","server":"docs","tool":"search","status":"failed","arguments":{},"result":null,"error":{"message":"server gone"}}`
	transport.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"t","item":` + start + `}}`)
	transport.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"t","item":` + done + `}}`)
	transport.PushStdoutLine(`{"method":"item/started","params":{"threadId":"thr-1","turnId":"t","item":` + failed + `}}`)
	transport.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"t","item":` + failed + `}}`)
	var live []runtime.Event
	for _, ev := range collectFor(t, r, 150*time.Millisecond) {
		switch ev.(type) {
		case runtime.ToolStartedEvent, runtime.ToolCompletedEvent:
			live = append(live, ev)
		}
	}
	hist := append(historyEvents("t", []json.RawMessage{json.RawMessage(done)}, time.Unix(0, 0)),
		historyEvents("t", []json.RawMessage{json.RawMessage(failed)}, time.Unix(0, 0))...)
	for name, evs := range map[string][]runtime.Event{"live": live, "history": hist} {
		if len(evs) != 4 {
			t.Fatalf("%s tool events = %s", name, eventBrief(evs))
		}
		s, _ := evs[0].(runtime.ToolStartedEvent)
		c, _ := evs[1].(runtime.ToolCompletedEvent)
		f, _ := evs[3].(runtime.ToolCompletedEvent)
		if s.Summary != "docs/search" || !strings.Contains(s.InputJSON, `"q":"cats"`) {
			t.Fatalf("%s start = %+v", name, s)
		}
		if c.Output != "found it" || c.IsError {
			t.Fatalf("%s done = %+v", name, c)
		}
		if f.Output != "server gone" || !f.IsError {
			t.Fatalf("%s failed = %+v", name, f)
		}
	}
}

// --- fork (M9, L10) ---

func f3forkScript(t *testing.T, extra ...string) (runtime.Runner, *runtimetest.ReplayTransport) {
	t.Helper()
	_, r, tr, _ := openScript(t, context.Background(), append(handshakeLines(), extra...))
	tr.ResetWrites()
	return r, tr
}

func TestFix3ForkParams(t *testing.T) {
	ctx := context.Background()
	r, tr := f3forkScript(t,
		`OUT {"id":3,"method":"thread/fork"}`,
		`{"id":3,"result":{"thread":{"id":"thr-fork"}}}`,
		`OUT {"id":4,"method":"thread/unsubscribe"}`,
		`{"id":4,"result":{"status":"unsubscribed"}}`,
	)
	if _, err := r.Fork(ctx, runtime.TurnRef{Anchor: "turn-7"}); err != nil {
		t.Fatal(err)
	}
	p := paramsOf(t, tr.WriteLines(), "thread/fork")
	if string(p["deferGoalContinuation"]) != "true" || string(p["excludeTurns"]) != "true" || string(p["lastTurnId"]) != `"turn-7"` {
		t.Fatalf("thread/fork params = %v", p)
	}
}

func TestFix3ForkByPrompt(t *testing.T) {
	ctx := context.Background()
	turns := `{"data":[` +
		`{"id":"turn-1","items":[{"type":"userMessage","id":"u1","content":[{"type":"text","text":"build it"}]}]},` +
		`{"id":"turn-2","items":[{"type":"userMessage","id":"u2","content":[{"type":"text","text":"other"}]}]},` +
		`{"id":"turn-3","items":[{"type":"userMessage","id":"u3","content":[{"type":"text","text":"build it"}]}]}` +
		`],"nextCursor":null}`
	r, tr := f3forkScript(t,
		`OUT {"id":3,"method":"thread/turns/list"}`,
		`{"id":3,"result":`+turns+`}`,
		`OUT {"id":4,"method":"thread/fork"}`,
		`{"id":4,"result":{"thread":{"id":"thr-fork"}}}`,
		`OUT {"id":5,"method":"thread/unsubscribe"}`,
		`{"id":5,"result":{"status":"unsubscribed"}}`,
		`OUT {"id":6,"method":"thread/turns/list"}`,
		`{"id":6,"result":`+turns+`}`,
	)
	if _, err := r.Fork(ctx, runtime.TurnRef{Prompt: " build it ", Skip: 1}); err != nil {
		t.Fatal(err)
	}
	if p := paramsOf(t, tr.WriteLines(), "thread/fork"); string(p["lastTurnId"]) != `"turn-1"` {
		t.Fatalf("Skip 1 forked at %s", p["lastTurnId"])
	}
	tr.ResetWrites()
	if _, err := r.Fork(ctx, runtime.TurnRef{Prompt: "never said"}); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("unknown prompt err = %v", err)
	}
	if _, err := r.Fork(ctx, runtime.TurnRef{Skip: 2}); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("skip without prompt err = %v", err)
	}
	for _, l := range tr.WriteLines() {
		if methodOf([]byte(l)) == "thread/fork" {
			t.Fatalf("forked without a matching turn: %v", tr.WriteLines())
		}
	}
}

// The fork's own notifications (MCP startup before thread/fork returns, or
// stragglers after) stay off the parent's timeline; another thread's do not.
func TestFix3ForkChildEventsHidden(t *testing.T) {
	ctx := context.Background()
	_, r, _, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "thread/fork":
			tr.PushStdoutLine(`{"method":"mcpServer/startupStatus/updated","params":{"threadId":"thr-fork","name":"docs","status":"starting","error":null}}`)
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{"thread":{"id":"thr-fork"}}}`)
		case "thread/unsubscribe":
			tr.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{"status":"unsubscribed"}}`)
		}
	})
	if _, err := r.Fork(ctx, runtime.TurnRef{}); err != nil {
		t.Fatal(err)
	}
	transport.PushStdoutLine(`{"method":"thread/status/changed","params":{"threadId":"thr-fork","status":{"type":"idle"}}}`)
	transport.PushStdoutLine(`{"method":"thread/status/changed","params":{"threadId":"thr-agent","status":{"type":"active"}}}`)
	var visible, hidden []string
	for _, ev := range collectFor(t, r, 150*time.Millisecond) {
		if raw, ok := ev.(runtime.RawEvent); ok {
			if raw.Visible {
				visible = append(visible, string(raw.Payload))
			} else if strings.Contains(string(raw.Payload), "thr-fork") {
				hidden = append(hidden, raw.RawType)
			}
		}
		if m, ok := ev.(runtime.SessionMetaEvent); ok && m.McpServers != nil {
			t.Fatalf("fork's MCP status reached the parent: %+v", m.McpServers)
		}
	}
	if len(hidden) != 2 || len(visible) != 1 || !strings.Contains(visible[0], "thr-agent") {
		t.Fatalf("hidden=%v visible=%v", hidden, visible)
	}
}

// --- rewind (L20) ---

func TestFix3RewindNotFoundOnlyWhenServerSaysSo(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		msg  string
		want bool
	}{
		{"thread not found: thr-1", true},
		{"no rollout found for thread id thr-1", true},
		{"turn not found: turn-9", true},
		{"model not found: gpt-x", false},
		{"rollout file not found on disk", false},
	} {
		r, _ := f3forkScript(t,
			`OUT {"id":3,"method":"thread/revert"}`,
			`{"id":3,"error":{"code":-32600,"message":"`+tc.msg+`"}}`,
		)
		_, err := r.Rewind(ctx, runtime.RewindReq{Target: runtime.TurnRef{TurnID: "turn-9"}})
		if errors.Is(err, runtime.ErrNotFound) != tc.want || err == nil {
			t.Fatalf("%q: err = %v", tc.msg, err)
		}
	}
}

// --- interactions (L15, L18, L23) ---

func TestFix3NetworkDenyIsSaved(t *testing.T) {
	opts := permissionOptions([]byte(`[{"applyNetworkPolicyAmendment":{"network_policy_amendment":{"host":"example.com","action":"deny"}}}]`))
	if len(opts) != 1 || opts[0].Kind != runtime.PermDenyAlways {
		t.Fatalf("deny rule option = %+v", opts)
	}
}

func TestFix3InterruptAnswersPermissionsWithEmptyGrant(t *testing.T) {
	ctx := context.Background()
	_, r, tr, transport := openScript(t, ctx, nil)
	transport.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/start":
			x.PushStdoutLine(f3result(p, "turn-1"))
			x.PushStdoutLine(f3started("turn-1"))
			x.PushStdoutLine(`{"method":"item/permissions/requestApproval","id":8,"params":{"threadId":"thr-1","turnId":"turn-1","itemId":"perm-1","cwd":"/home/me/project","reason":"net","permissions":{"network":{"enabled":true},"fileSystem":null}}}`)
		case "turn/interrupt":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{}}`)
			x.PushStdoutLine(f3done("turn-1", "interrupted"))
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, r, func(ev runtime.Event) bool { _, ok := ev.(runtime.InteractionOpenedEvent); return ok })
	tr.ResetWrites()
	if _, err := r.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	for _, l := range tr.WriteLines() {
		if rpcIDOf([]byte(l)) == 8 {
			if !strings.Contains(l, `"result":{"permissions":{},"scope":"turn"}`) {
				t.Fatalf("permissions cancel = %s", l)
			}
			return
		}
	}
	t.Fatalf("no answer to the permissions request: %v", tr.WriteLines())
}

func TestFix3CancelReplyPerKind(t *testing.T) {
	for detail, want := range map[string]string{
		"command":     `{"decision":"cancel"}`,
		"file":        `{"decision":"cancel"}`,
		"permissions": `{"permissions":{},"scope":"turn"}`,
		"form":        `{"_meta":null,"action":"cancel","content":null}`,
	} {
		got, ok := cancelReply(&openIx{detail: detail})
		b, _ := json.Marshal(got)
		if !ok || string(b) != want {
			t.Fatalf("%s cancel = %s %v", detail, b, ok)
		}
	}
	if _, ok := cancelReply(&openIx{detail: "question"}); ok {
		t.Fatal("request_user_input has no cancel answer in the schema")
	}
}

// --- queue (L19) and withdraw checkpoint ---

func TestFix3QueueTextBoundedAndWithdrawAfterAttach(t *testing.T) {
	ctx := context.Background()
	_, r, tr, _ := openScript(t, ctx, nil)
	tr.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		switch methodOf(p) {
		case "turn/start":
			x.PushStdoutLine(f3result(p, "turn-1"))
		case "thread/queue/add":
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{"queuedSubmission":{"id":"q-1"}}}`)
		}
	})
	if _, err := r.Send(ctx, runtime.TurnInput{Text: "go"}); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("长", 2000)
	if _, err := r.Send(ctx, runtime.TurnInput{Text: long, When: runtime.WhenAfterTurn, ClientMsgID: "cq"}); err != nil {
		t.Fatal(err)
	}
	cp := waitEvent(t, r, func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		return ok && strings.Contains(string(c.State.AdapterState), `"q-1"`)
	}).(runtime.CheckpointEvent)
	if n := len(cp.State.AdapterState); n > 2<<10 {
		t.Fatalf("AdapterState = %d bytes with one queued message", n)
	}
	r2, tr2 := f3attach(t, tr, cp.State)
	tr2.SetOnWrite(func(p []byte, x *runtimetest.ReplayTransport) {
		if methodOf(p) == "thread/queue/delete" {
			x.PushStdoutLine(`{"id":` + itoa(rpcIDOf(p)) + `,"result":{"deleted":true}}`)
		}
	})
	res, err := r2.QueueAction(ctx, runtime.QueueActionReq{Kind: runtime.QueueWithdraw, MessageID: "q-1", Text: long})
	if err != nil || res.WithdrawnText != long {
		t.Fatalf("withdraw after attach = %d bytes, %v", len(res.WithdrawnText), err)
	}
	// Withdraw leaves a checkpoint without the entry, after the cancel event.
	evs := collectFor(t, r2, 150*time.Millisecond)
	cancelled := -1
	for i, ev := range evs {
		if q, ok := ev.(runtime.QueueEvent); ok && q.State == runtime.QueueCancelled {
			cancelled = i
		}
	}
	if cancelled < 0 {
		t.Fatalf("no cancel event: %s", eventBrief(evs))
	}
	for _, ev := range evs[cancelled:] {
		if c, ok := ev.(runtime.CheckpointEvent); ok && !strings.Contains(string(c.State.AdapterState), `"q-1"`) {
			return
		}
	}
	t.Fatalf("no checkpoint after the withdraw: %s", eventBrief(evs))
}

// --- collaboration mode and Attach caps ---

func TestFix3CollabOnlyReportsCaps(t *testing.T) {
	_, r, _, _ := openScript(t, context.Background(), nil)
	if _, err := r.Reconfigure(context.Background(), runtime.SessionOptions{CollaborationMode: runtime.CollaborationPlan}); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, r, func(ev runtime.Event) bool {
		m, ok := ev.(runtime.SessionMetaEvent)
		return ok && m.Caps != nil && m.Caps.Questions && m.CollaborationMode == runtime.CollaborationPlan
	})
}

func TestFix3AttachKeepsQuestionsFromPlan(t *testing.T) {
	_, r, tr, _ := openScript(t, context.Background(), nil)
	tr.PushStdoutLine(`{"method":"item/completed","params":{"threadId":"thr-1","turnId":"t","item":{"type":"plan","id":"p1","text":"plan"}}}`)
	cp := waitEvent(t, r, func(ev runtime.Event) bool {
		c, ok := ev.(runtime.CheckpointEvent)
		return ok && strings.Contains(string(c.State.AdapterState), `"questions_live":true`)
	}).(runtime.CheckpointEvent)
	r2, _ := f3attach(t, tr, cp.State)
	if !r2.Caps().Questions {
		t.Fatal("Attach dropped Caps.Questions of a session that asked a plan")
	}
}

// --- models (L12) ---

func TestFix3ModelsArePaged(t *testing.T) {
	ctx := context.Background()
	r, tr := f3forkScript(t,
		`OUT {"id":3,"method":"model/list"}`,
		`{"id":3,"result":{"data":[{"id":"gpt-a","displayName":"GPT A"}],"nextCursor":"2"}}`,
		`OUT {"id":4,"method":"model/list"}`,
		`{"id":4,"result":{"data":[{"id":"gpt-b","displayName":"GPT B"}],"nextCursor":null}}`,
		`OUT {"id":5,"method":"thread/settings/update"}`,
		`{"id":5,"result":{}}`,
	)
	if _, err := r.Reconfigure(ctx, runtime.SessionOptions{Model: "GPT B"}); err != nil {
		t.Fatal(err)
	}
	var lists []string
	for _, l := range tr.WriteLines() {
		if methodOf([]byte(l)) == "model/list" {
			lists = append(lists, l)
		}
	}
	if len(lists) != 2 || !strings.Contains(lists[1], `"cursor":"2"`) {
		t.Fatalf("model/list writes = %v", lists)
	}
	if p := paramsOf(t, tr.WriteLines(), "thread/settings/update"); string(p["model"]) != `"gpt-b"` {
		t.Fatalf("model = %s", p["model"])
	}
}
