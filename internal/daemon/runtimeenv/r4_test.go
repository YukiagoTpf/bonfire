package runtimeenv_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	holderclient "github.com/YukiagoTpf/bonfire/internal/holder/client"
	holderproto "github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// --- R4-1 (High): Clean Restarts Of Idle Session Must Not Trip Crash Breaker ---

func TestR4CleanRestartsOfIdleSessionTripBreaker(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	cfg := runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders,
		Adapters: []runtime.Adapter{ad}, PersistInterval: 50 * time.Millisecond}

	env1, _ := runtimeenv.New(cfg)
	if err := env1.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	time.Sleep(200 * time.Millisecond)
	env1.Shutdown(ctx)
	t.Logf("after first run: AttachAttempts=%d", readOnlySessionRecord(t, stateDir).AttachAttempts)

	for i := 1; i <= 3; i++ {
		ad.mu.Lock()
		before := ad.attachCount
		ad.mu.Unlock()
		env, _ := runtimeenv.New(cfg)
		if err := env.Start(ctx); err != nil {
			t.Fatal(err)
		}
		ad.mu.Lock()
		attached := ad.attachCount > before
		ad.mu.Unlock()
		// The session is idle: no frames. Let a few persist ticks pass, as any
		// daemon that runs longer than a second would.
		time.Sleep(300 * time.Millisecond)
		up := newRecordingUplink()
		_ = env.Attach(ctx, up, nil)
		var status pb.HostStatus
		for _, ev := range up.snapshot() {
			for _, ds := range ev.GetSessionsReport().GetSessions() {
				if ds.SessionId == sid {
					status = ds.GetHostStatus()
				}
			}
		}
		env.Shutdown(ctx)
		rec := readOnlySessionRecord(t, stateDir)
		t.Logf("clean restart %d: attach called=%v status=%v -> on disk AttachAttempts=%d Faulted=%v FaultErr=%q",
			i, attached, status, rec.AttachAttempts, rec.Faulted, rec.FaultErr)
		if rec.Faulted || !attached {
			t.Fatalf("idle session faulted by the crash breaker after %d CLEAN restarts (no crash at all)", i)
		}
	}
}

// --- R4-2 (Medium): Faulted Retry Disarms Breaker Only After Post-Attach Checkpoint ---

func TestR4FaultedRetryDisarmsBreakerBeforeReplay(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env1.Start(ctx)
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	time.Sleep(100 * time.Millisecond)
	env1.Shutdown(ctx)
	rec := readOnlySessionRecord(t, stateDir)
	rec.AttachAttempts = 2
	b, _ := json.Marshal(rec)
	m, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
	_ = os.WriteFile(m[0], b, 0o600)

	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}, PersistInterval: time.Hour})
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)
	if !readOnlySessionRecord(t, stateDir).Faulted {
		t.Fatal("setup: breaker should have tripped")
	}
	// The adapter is now attached but has consumed nothing (no frame pushed).
	ad.mu.Lock()
	ad.sendErr = context.DeadlineExceeded // keep Send from writing anything
	ad.mu.Unlock()
	_, _ = env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "retry"}}})
	got := readOnlySessionRecord(t, stateDir)
	t.Logf("right after the faulted retry attached (no frame replayed yet): Faulted=%v AttachAttempts=%d", got.Faulted, got.AttachAttempts)
	if !got.Faulted && got.AttachAttempts == 0 {
		t.Errorf("breaker disarmed on disk before the adapter replayed anything; a replay panic now needs 2 more daemon crashes to isolate")
	}
}

func r4PiSessionWithTurns(t *testing.T, stateDir, tmp string, holders *fakeHolderManager, piAd *fakeAdapter, ids []string) (*pb.SessionRef, *fakeHolderEntry) {
	t.Helper()
	ctx := context.Background()
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env.Start(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "pi"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	h := holders.latest()
	for _, id := range ids {
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: id, Prompt: "prompt " + id})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: id, Status: "completed"})
	}
	time.Sleep(300 * time.Millisecond)
	env.Shutdown(ctx)
	return ref, h
}

func r4RewindDry(t *testing.T, env *runtimeenv.Env, ref *pb.SessionRef, turnID string) error {
	t.Helper()
	_, err := env.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: turnID, DryRun: true}}})
	return err
}

// --- R4-6 (Low): Legacy Embedded Turns Migrated Before Clearing ---

func TestR4LegacyEmbeddedTurnsLostOnAttach(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.ForkFromTurn = true
	piAd.caps.RewindConversation = true
	ref, _ := r4PiSessionWithTurns(t, stateDir, tmp, holders, piAd, []string{"t1", "t2", "t3"})

	// Turn the on-disk state into the legacy layout.
	tl, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.turns.jsonl"))
	if len(tl) != 1 {
		t.Fatalf("want 1 turns.jsonl, got %d", len(tl))
	}
	var raw map[string]any
	recPath, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*[^l].json"))
	b, _ := os.ReadFile(recPath[0])
	_ = json.Unmarshal(b, &raw)
	raw["turns"] = []map[string]string{{"turn_id": "t1", "prompt": "prompt t1"}, {"turn_id": "t2", "prompt": "prompt t2"}, {"turn_id": "t3", "prompt": "prompt t3"}}
	b, _ = json.Marshal(raw)
	_ = os.WriteFile(recPath[0], b, 0o600)
	_ = os.Remove(tl[0])

	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)
	err := r4RewindDry(t, env2, ref, "t2")
	t.Logf("Rewind(turn_id=t2) on a legacy record after restart: err=%v", err)
	if err != nil {
		t.Errorf("legacy embedded turns not readable after attach: %v", err)
	}
}

// --- R4-7 (Low): Torn Last Line In turns.jsonl Must Not Swallow Next Turn ---

func TestR4TornTurnLogLineSwallowsNextTurn(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.ForkFromTurn = true
	piAd.caps.RewindConversation = true
	ref, h := r4PiSessionWithTurns(t, stateDir, tmp, holders, piAd, []string{"t1"})
	tl, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.turns.jsonl"))
	f, _ := os.OpenFile(tl[0], os.O_WRONLY|os.O_APPEND, 0o600)
	_, _ = f.WriteString(`{"op":"add","turn":{"turn_id":"t2","pro`) // torn write, no newline
	_ = f.Close()

	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env2.Start(ctx)
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t3", Prompt: "prompt t3"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t3", Status: "completed"})
	time.Sleep(300 * time.Millisecond)
	errLive := r4RewindDry(t, env2, ref, "t3")
	env2.Shutdown(ctx)

	env3, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env3.Start(ctx)
	defer env3.Shutdown(ctx)
	errAfter := r4RewindDry(t, env3, ref, "t3")
	b, _ := os.ReadFile(tl[0])
	t.Logf("turn log:\n%s", b)
	t.Logf("Rewind(t3) before restart err=%v, after restart err=%v", errLive, errAfter)
	if errLive == nil && errAfter != nil {
		t.Errorf("turn recorded after a torn line is lost on restart: %v", errAfter)
	}
}

// --- R4-8 (Low): Truncated >4 KiB Prompt Leaves Prompt Empty (TurnID/Anchor Only) ---

func TestR4TruncatedPromptHandedToAdapter(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.ForkFromTurn = true
	piAd.caps.RewindConversation = true
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)
	rep, _ := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "pi"}}})
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
	h := holders.latest()
	long := ""
	for len(long) < 5000 {
		long += "log line 0123456789 "
	}
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", NativeAnchor: "anc-long", Prompt: long})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	time.Sleep(300 * time.Millisecond)
	if err := r4RewindDry(t, env, ref, "t1"); err != nil {
		t.Fatal(err)
	}
	piAd.mu.Lock()
	got := piAd.rewindReqs[len(piAd.rewindReqs)-1].Target
	piAd.mu.Unlock()
	t.Logf("prompt sent by user: %d bytes; TurnRef handed to adapter: TurnID=%q Anchor=%q PromptLen=%d", len(long), got.TurnID, got.Anchor, len(got.Prompt))
	if got.TurnID != "t1" || got.Anchor != "anc-long" {
		t.Fatalf("expected TurnID=t1 Anchor=anc-long, got %+v", got)
	}
	if got.Prompt != "" {
		t.Errorf("adapter got a truncated prompt (%d bytes) it cannot match against native history; expected empty Prompt for >4 KiB turn", len(got.Prompt))
	}
}

// --- R4-9 (Low): Reconnect Exhaustion Must Confirm Holder Dead Before Sleeping ---

type failingStopHolderManager struct {
	*fakeHolderManager
	mu                sync.Mutex
	stopErr           error
	stops             int
	returnClosedOnCon bool
}

func (m *failingStopHolderManager) Connect(ctx context.Context, holderID string, lastAckSeq uint64) (runtime.Transport, error) {
	m.mu.Lock()
	closed := m.returnClosedOnCon
	m.mu.Unlock()
	if closed {
		tr := runtimetest.NewManualTransport()
		_ = tr.Detach() // closes Frames() immediately without StreamExit -> empty CloseDetached!
		return tr, nil
	}
	return m.fakeHolderManager.Connect(ctx, holderID, lastAckSeq)
}

func (m *failingStopHolderManager) StopHolder(_ context.Context, _ string, _ bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stops++
	return m.stopErr
}

func TestR4ReconnectExhaustionRequiresConfirmedHolderExitBeforeSleeping(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	base := newFakeHolderManager()
	holders := &failingStopHolderManager{
		fakeHolderManager: base,
		stopErr:           errors.New("holder pid still alive"),
	}
	ad := newFakeAdapter(runtime.KindClaude)
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:          tmp,
		StateDir:         stateDir,
		Holders:          holders,
		Adapters:         []runtime.Adapter{ad},
		ReconnectBackoff: []time.Duration{20 * time.Millisecond},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	_ = env.Attach(ctx, up, nil)

	rep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := base.latest()
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "hello"})
	time.Sleep(100 * time.Millisecond)

	// Force repeated empty CloseDetached so reconnect budget exhausts while StopHolder fails.
	holders.mu.Lock()
	holders.returnClosedOnCon = true
	holders.mu.Unlock()
	if err := base.detachLive(h.holderID); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(3 * time.Second)
	for {
		holders.mu.Lock()
		stops := holders.stops
		holders.mu.Unlock()
		rec := readOnlySessionRecord(t, stateDir)
		if stops > 0 && rec.Faulted {
			if rec.Sleeping || rec.State.HolderID == "" {
				t.Fatalf("R4 #9 violated: unconfirmed holder exit transitioned to sleeping or cleared holderID: %+v", rec)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for faulted state after StopHolder failure (stops=%d rec=%+v)", stops, rec)
		case <-time.After(20 * time.Millisecond):
		}
	}

	// Rule 3 MUST still block opening a second writer on sid while holderID is unconfirmed!
	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:                "runtime",
			Cwd:                  tmp,
			Launcher:             "claude",
			ResumeAgentSessionId: sid,
		}},
	}); protocol.CodeOf(err) != protocol.CodeRefused {
		t.Fatalf("R4 #9 violated: expected Rule 3 refusal while holder unconfirmed dead, got %v", err)
	}
}

// --- R4-10 (Low): Rewind Rewrite And TurnStarted Append Are Serialized ---

func TestR4RewindAndTurnStartedSerializeTurnLog(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.RewindConversation = true

	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)
	rep, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "pi"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := rep.GetSessionSummary().GetRef()
	h := holders.latest()

	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "base-1", Prompt: "base 1"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "base-1", Status: "completed"})
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "base-2", Prompt: "base 2"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "base-2", Status: "completed"})
	time.Sleep(150 * time.Millisecond)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			id := fmt.Sprintf("conc-%d", i)
			pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: id, Prompt: "prompt " + id})
			pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: id, Status: "completed"})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_, _ = env.HandleRequest(ctx, &pb.Envelope{
				Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "base-2", DryRun: false}},
			})
			time.Sleep(2 * time.Millisecond)
		}
	}()
	wg.Wait()
	time.Sleep(150 * time.Millisecond)
}

// --- R4-11 (Low): Non-Crash Failures Do Not Accumulate AttachAttempts ---

func TestR4NonCrashFailuresDoNotIncrementAttachAttempts(t *testing.T) {
	ctx := context.Background()

	t.Run("reconnect_attach_errors_do_not_increment", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)

		env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
		_ = env1.Start(ctx)
		_, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}})
		if err != nil {
			t.Fatal(err)
		}
		env1.Shutdown(ctx)

		// Restart with repeated normal Attach errors during reconnect loop.
		ad.mu.Lock()
		ad.attachErr = errors.New("temporary protocol handshake error")
		ad.mu.Unlock()
		env2, _ := runtimeenv.New(runtimeenv.Config{
			HomeDir:          tmp,
			StateDir:         stateDir,
			Holders:          holders,
			Adapters:         []runtime.Adapter{ad},
			ReconnectBackoff: []time.Duration{15 * time.Millisecond, 15 * time.Millisecond, 15 * time.Millisecond},
		})
		_ = env2.Start(ctx)
		time.Sleep(200 * time.Millisecond)
		env2.Shutdown(ctx)

		rec := readOnlySessionRecord(t, stateDir)
		if rec.AttachAttempts != 0 || rec.Faulted {
			t.Fatalf("R4 #11 violated: non-crash Attach errors accumulated crash breaker count: attempts=%d faulted=%v", rec.AttachAttempts, rec.Faulted)
		}
	})

	t.Run("import_timeout_does_not_increment", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		_ = os.MkdirAll(filepath.Join(stateDir, "sessions"), 0o700)
		spool := runtimetest.NewManualTransport()
		pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "m1"})
		pushWire(spool, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "m2"})

		holders := newFakeHolderManager()
		holders.holders["h-to-11"] = &fakeHolderEntry{
			holderID:         "h-to-11",
			sessionKey:       "s_to_11",
			tr:               spool,
			alive:            false,
			completedUnacked: true,
		}
		rec := runtimeenv.SessionRecord{
			Version:    1,
			SessionKey: "s_to_11",
			SessionID:  "claude:to-11",
			State: runtime.RunnerState{
				Version:  1,
				Ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "to-11"},
				HolderID: "h-to-11",
				Cwd:      tmp,
			},
		}
		b, _ := json.Marshal(rec)
		_ = os.WriteFile(filepath.Join(stateDir, "sessions", "s_to_11.json"), b, 0o600)

		ad := newFakeAdapter(runtime.KindClaude)
		ad.hangAfterFirstFrame = true
		env, _ := runtimeenv.New(runtimeenv.Config{
			HomeDir:       tmp,
			StateDir:      stateDir,
			Holders:       holders,
			Adapters:      []runtime.Adapter{ad},
			ImportTimeout: 100 * time.Millisecond,
		})
		_ = env.Start(ctx)
		env.Shutdown(ctx)

		after := readOnlySessionRecord(t, stateDir)
		if after.AttachAttempts != 0 || after.Faulted {
			t.Fatalf("R4 #11 violated: import timeout left AttachAttempts=%d Faulted=%v, want 0/false", after.AttachAttempts, after.Faulted)
		}
	})
}

// --- Mutation Killers: N6, N8, N35 (Real Flows Only — Zero Manual JSON Edits) ---

func copySessionDirSnapshot(t *testing.T, srcStateDir string) string {
	t.Helper()
	dstStateDir := filepath.Join(t.TempDir(), "runtime")
	dstSess := filepath.Join(dstStateDir, "sessions")
	if err := os.MkdirAll(dstSess, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(srcStateDir, "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(srcStateDir, "sessions", ent.Name()))
		if rerr != nil {
			t.Fatal(rerr)
		}
		if werr := os.WriteFile(filepath.Join(dstSess, ent.Name()), data, 0o600); werr != nil {
			t.Fatal(werr)
		}
	}
	return dstStateDir
}

func TestR4MutationCrashBreakerRealFlows(t *testing.T) {
	ctx := context.Background()

	// Kills N6-attach-no-increment: simulate two real crashes right after Start
	// (no Shutdown, no checkpoint) by snapshotting disk state before Shutdown ->
	// 3rd Start MUST trip the breaker without calling ad.Attach!
	t.Run("crash_before_checkpoint_increments_and_trips_N6", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir1 := filepath.Join(tmp, "runtime1")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)

		env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir1, Holders: holders, Adapters: []runtime.Adapter{ad}, PersistInterval: time.Hour})
		_ = env1.Start(ctx)
		if _, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}}); err != nil {
			t.Fatal(err)
		}
		env1.Shutdown(ctx)

		// Crash #1: Start persists AttachAttempts=1; snapshot disk BEFORE Shutdown.
		env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir1, Holders: holders, Adapters: []runtime.Adapter{ad}, PersistInterval: time.Hour})
		if err := env2.Start(ctx); err != nil {
			t.Fatal(err)
		}
		snap1 := copySessionDirSnapshot(t, stateDir1)
		env2.Shutdown(ctx)
		if got := readOnlySessionRecord(t, snap1).AttachAttempts; got != 1 {
			t.Fatalf("N6 violated: real Start did not persist AttachAttempts=1 before checkpoint, got %d", got)
		}

		// Crash #2: Start on snap1 persists AttachAttempts=2; snapshot BEFORE Shutdown.
		env3, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: snap1, Holders: holders, Adapters: []runtime.Adapter{ad}, PersistInterval: time.Hour})
		if err := env3.Start(ctx); err != nil {
			t.Fatal(err)
		}
		snap2 := copySessionDirSnapshot(t, snap1)
		env3.Shutdown(ctx)
		if got := readOnlySessionRecord(t, snap2).AttachAttempts; got != 2 {
			t.Fatalf("N6 violated: 2nd crashed Start did not persist AttachAttempts=2, got %d", got)
		}

		// 3rd Start on snap2 MUST trip Faulted WITHOUT calling ad.Attach!
		ad.mu.Lock()
		before := ad.attachCount
		ad.mu.Unlock()
		env4, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: snap2, Holders: holders, Adapters: []runtime.Adapter{ad}, PersistInterval: time.Hour})
		if err := env4.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer env4.Shutdown(ctx)
		ad.mu.Lock()
		after := ad.attachCount
		ad.mu.Unlock()
		if after != before || !readOnlySessionRecord(t, snap2).Faulted {
			t.Fatalf("N6 violated: expected breaker to isolate on 3rd Start (attach %d->%d faulted=%v)", before, after, readOnlySessionRecord(t, snap2).Faulted)
		}
	})

	// Kills N8-shutdown-no-attempt-reset: PersistInterval=1h so persistTick never
	// fires; clean Shutdown MUST reset AttachAttempts to 0 on disk across 3 restarts.
	t.Run("clean_shutdown_before_persist_tick_resets_attempts_N8", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)
		cfg := runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}, PersistInterval: time.Hour}

		env1, _ := runtimeenv.New(cfg)
		_ = env1.Start(ctx)
		if _, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}}); err != nil {
			t.Fatal(err)
		}
		env1.Shutdown(ctx)

		for i := 1; i <= 3; i++ {
			env, _ := runtimeenv.New(cfg)
			if err := env.Start(ctx); err != nil {
				t.Fatal(err)
			}
			env.Shutdown(ctx)
			rec := readOnlySessionRecord(t, stateDir)
			if rec.AttachAttempts != 0 || rec.Faulted {
				t.Fatalf("N8 violated: clean shutdown %d left AttachAttempts=%d Faulted=%v", i, rec.AttachAttempts, rec.Faulted)
			}
		}
	})

	// Kills N35-checkpoint-no-attempt-reset: after Start persists AttachAttempts=1,
	// a real CheckpointEvent resets AttachAttempts=0 on disk BEFORE any Shutdown!
	t.Run("checkpoint_resets_attempts_before_crash_N35", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)
		cfg := runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}, PersistInterval: time.Hour}

		env1, _ := runtimeenv.New(cfg)
		_ = env1.Start(ctx)
		if _, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}}); err != nil {
			t.Fatal(err)
		}
		h := holders.latest()
		env1.Shutdown(ctx)

		env2, _ := runtimeenv.New(cfg)
		if err := env2.Start(ctx); err != nil {
			t.Fatal(err)
		}
		seq := pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t-reset", Prompt: "alive"})
		deadline := time.After(3 * time.Second)
		for h.tr.AckedSeq() < seq {
			select {
			case <-deadline:
				t.Fatal("timed out waiting for post-attach checkpoint ack")
			case <-time.After(10 * time.Millisecond):
			}
		}
		// Snapshot disk BEFORE Shutdown (simulating a crash AFTER a healthy checkpoint).
		snapAfterCP := copySessionDirSnapshot(t, stateDir)
		env2.Shutdown(ctx)
		if got := readOnlySessionRecord(t, snapAfterCP).AttachAttempts; got != 0 {
			t.Fatalf("N35 violated: persisted checkpoint did not reset AttachAttempts on disk (got %d)", got)
		}
	})
}

// --- Mutation Killer N42: EndSession Does Not Ignore StopHolder Errors (+ Permission Guidance) ---

func TestR4MutationEndSessionPreservesSessionWhenStopHolderFails(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	base := newFakeHolderManager()
	holders := &failingStopHolderManager{
		fakeHolderManager: base,
		stopErr:           errors.New("holder refused to exit"),
	}
	ad := newFakeAdapter(runtime.KindClaude)

	env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env1.Start(ctx)
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := rep.GetSessionSummary().GetRef()
	env1.Shutdown(ctx)

	ad.mu.Lock()
	ad.attachErr = errors.New("attach failed")
	ad.mu.Unlock()
	env2, _ := runtimeenv.New(runtimeenv.Config{
		HomeDir:          tmp,
		StateDir:         stateDir,
		Holders:          holders,
		Adapters:         []runtime.Adapter{ad},
		ReconnectBackoff: []time.Duration{time.Hour},
	})
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)

	// 1. Generic StopHolder error: EndSession MUST return error and keep record!
	_, err = env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, Force: true}}})
	if err == nil || protocol.CodeOf(err) != protocol.CodeInternal || !strings.Contains(err.Error(), "后台进程") {
		t.Fatalf("N42 violated: EndSession ignored StopHolder failure: err=%v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
	if len(matches) != 1 {
		t.Fatalf("N42 violated: session record deleted despite StopHolder error (matches=%d)", len(matches))
	}

	// 2. Permission error (EPERM / ACCESS_DENIED): MUST explain permission issue, not "请稍后重试"!
	holders.mu.Lock()
	holders.stopErr = fmt.Errorf("signal pid: %w", os.ErrPermission)
	holders.mu.Unlock()
	_, err = env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, Force: true}}})
	if err == nil || protocol.CodeOf(err) != protocol.CodeForbidden || !strings.Contains(err.Error(), "权限") || strings.Contains(err.Error(), "稍后重试") {
		t.Fatalf("R4 permission error violated: expected CodeForbidden mentioning 权限 without 稍后重试, got %v", err)
	}
}

// --- Mutation Killer N10: handleConsumePanic Drains Events() So Producer Never Deadlocks ---

type panicBurstRunner struct {
	*fakeRunner
	customEvents chan runtime.Event
}

func (r *panicBurstRunner) Events() <-chan runtime.Event { return r.customEvents }

type panicBurstAdapter struct {
	*fakeAdapter
	evCh chan runtime.Event
}

func (a *panicBurstAdapter) Open(ctx context.Context, host runtime.Host, req runtime.OpenReq) (runtime.Runner, error) {
	r, err := a.fakeAdapter.Open(ctx, host, req)
	if err != nil {
		return nil, err
	}
	return &panicBurstRunner{fakeRunner: r.(*fakeRunner), customEvents: a.evCh}, nil
}

type panickingNoticeFileStore struct {
	inboxStatFileStore
}

func (p *panickingNoticeFileStore) Annotate(items []*pb.Item) {
	for _, it := range items {
		if strings.Contains(it.Text, "TRIGGER_PANIC_N10") {
			panic("injected N10 panic")
		}
	}
}

func TestR4MutationPanicDrainsEventsToUnblockProducer(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	evCh := make(chan runtime.Event, 1) // tiny 1-slot buffer!
	ad := &panicBurstAdapter{fakeAdapter: newFakeAdapter(runtime.KindClaude), evCh: evCh}
	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: stateDir,
		Holders:  holders,
		Adapters: []runtime.Adapter{ad},
		Files:    &panickingNoticeFileStore{},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)

	if _, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	}); err != nil {
		t.Fatal(err)
	}

	producerDone := make(chan struct{})
	go func() {
		defer close(producerDone)
		defer close(evCh)
		evCh <- runtime.ToolCompletedEvent{ToolUseID: "tu-panic", Output: "bonfire-share:TRIGGER_PANIC_N10"}
		for i := 0; i < 8; i++ {
			evCh <- runtime.MessageEvent{Role: runtime.RoleAssistant, Text: fmt.Sprintf("post-panic-%d", i)}
		}
	}()

	select {
	case <-producerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("N10 violated: producer goroutine blocked on Events() after consumeEvents panic (handleConsumePanic did not drain Events)")
	}
	deadline := time.After(2 * time.Second)
	for {
		if readOnlySessionRecord(t, stateDir).Faulted {
			break
		}
		select {
		case <-deadline:
			t.Fatal("setup: expected consumeEvents panic to mark session Faulted on disk")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// --- Mutation Killer N15: fallbackImportHistory Preserves BufferedItems For Non-Resumable Session ---

func TestR4MutationFallbackPreservesBufferedItemsForNonResumableSession(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	ad.caps.Resume = false
	ad.caps.ReadNativeHistory = false

	env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env1.Start(ctx)
	rep, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	sid := rep.GetSessionSummary().GetRef().GetSessionId()
	h := holders.latest()
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "precious-buffered-answer"})
	time.Sleep(150 * time.Millisecond)
	env1.Shutdown(ctx)

	// Make spool completed_unacked AND unreadable so Start hits fallbackImportHistory!
	holders.mu.Lock()
	h.alive = false
	h.completedUnacked = true
	h.terminated = false
	holders.connectErr = errors.New("corrupted spool file")
	holders.mu.Unlock()

	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer env2.Shutdown(ctx)

	up := newRecordingUplink()
	if err := env2.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range up.snapshot() {
		if ir := ev.GetItemsReport(); ir != nil && ir.SessionId == sid {
			for _, it := range ir.Items {
				if it.Text == "precious-buffered-answer" {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("N15 violated: fallbackImportHistory dropped rec.BufferedItems on unreadable non-resumable spool")
	}
}

// --- Mutation Killers N19b, N20, N33: Turn Resolution & Fork Persistence ---

func TestR4MutationTurnResolutionDupIDAfterRestartDupAnchorAndForkRestart(t *testing.T) {
	ctx := context.Background()

	// Kills N19b-rebuild-dup-first-wins: duplicate TurnID loaded from turns.jsonl
	// after daemon restart MUST still be marked ambiguous and return CodeNotFound!
	t.Run("duplicate_turn_id_stays_ambiguous_after_restart_N19b", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		piAd := newFakeAdapter(runtime.KindPi)
		piAd.caps.RewindConversation = true
		ref, _ := r4PiSessionWithTurns(t, stateDir, tmp, holders, piAd, []string{"dup-1", "dup-1"})

		env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
		_ = env2.Start(ctx)
		defer env2.Shutdown(ctx)

		err := r4RewindDry(t, env2, ref, "dup-1")
		if protocol.CodeOf(err) != protocol.CodeNotFound {
			t.Fatalf("N19b violated: duplicate TurnID after restart must return CodeNotFound, got %v", err)
		}
	})

	// Kills N20-anchor-first-match: two turns sharing the same NativeAnchor MUST
	// return CodeNotFound on Anchor lookup instead of picking the first match!
	t.Run("duplicate_anchor_returns_not_found_N20", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		piAd := newFakeAdapter(runtime.KindPi)
		piAd.caps.RewindConversation = true
		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
		_ = env.Start(ctx)
		defer env.Shutdown(ctx)
		rep, _ := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "pi"}}})
		ref := rep.GetSessionSummary().GetRef()
		h := holders.latest()

		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "a1", NativeAnchor: "same-anc", Prompt: "one"})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "a1", Status: "completed"})
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "a2", NativeAnchor: "same-anc", Prompt: "two"})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "a2", Status: "completed"})
		time.Sleep(150 * time.Millisecond)

		_, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, Anchor: "same-anc", DryRun: true}},
		})
		if protocol.CodeOf(err) != protocol.CodeNotFound {
			t.Fatalf("N20 violated: duplicate Anchor lookup must return CodeNotFound, got %v", err)
		}
	})

	// Kills N33-fork-no-rewrite: forked session's inherited turns MUST survive
	// daemon restart (persisted to forked session's turns.jsonl)!
	t.Run("forked_session_turns_survive_restart_N33", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		piAd := newFakeAdapter(runtime.KindPi)
		piAd.caps.ForkFromTurn = true
		piAd.caps.RewindConversation = true

		env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
		_ = env1.Start(ctx)
		rep, _ := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "pi"}}})
		origRef := rep.GetSessionSummary().GetRef()
		h := holders.latest()
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "f1", Prompt: "first"})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "f1", Status: "completed"})
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "f2", Prompt: "second"})
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "f2", Status: "completed"})
		time.Sleep(150 * time.Millisecond)

		forkRep, err := env1.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: origRef, TurnId: "f2"}},
		})
		if err != nil {
			t.Fatalf("ForkSession: %v", err)
		}
		forkedRef := forkRep.GetSessionSummary().GetRef()
		env1.Shutdown(ctx)

		env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
		_ = env2.Start(ctx)
		defer env2.Shutdown(ctx)

		if err := r4RewindDry(t, env2, forkedRef, "f1"); err != nil {
			t.Fatalf("N33 violated: forked session inherited turns were not persisted across restart: %v", err)
		}
	})
}

// --- User-Facing Chinese Error Sweep Test (Zero English Sentences Reaching App) ---

var (
	reASCIIWord    = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_-]*`)
	reEnglishChain = regexp.MustCompile(`[A-Za-z]{2,}\s+[A-Za-z]{2,}`)
	// Allowlisted proper nouns, agent/launcher/model names, and CLI commands permitted in Chinese UI text.
	allowedASCIITokens = map[string]bool{
		"bonfire":          true,
		"update":           true,
		"doctor":           true,
		"agent":            true,
		"claude":           true,
		"codex":            true,
		"pi":               true,
		"grok":             true,
		"agy":              true,
		"pdf":              true,
		"missing-launcher": true,
	}
)

func assertUserFacingChinese(t *testing.T, label, msg string) {
	t.Helper()
	if strings.TrimSpace(msg) == "" {
		t.Errorf("%s: empty user-facing message", label)
		return
	}
	if strings.Contains(msg, `"`) {
		t.Errorf("%s: contains English double quote: %q", label, msg)
	}
	for _, forbidden := range []string{"bytes", "MiB", "KiB", "pi: spawn:", "/Users/", "sk-secret", "API_KEY"} {
		if strings.Contains(msg, forbidden) {
			t.Errorf("%s: leaked forbidden token %q in %q", label, forbidden, msg)
		}
	}
	// Strip allowed multi-word commands before checking for English sentences.
	cleaned := strings.ReplaceAll(msg, "bonfire update", "")
	cleaned = strings.ReplaceAll(cleaned, "bonfire doctor", "")
	if reEnglishChain.MatchString(cleaned) {
		t.Errorf("%s: contains English sentence in user-facing message: %q", label, msg)
	}
	for _, w := range reASCIIWord.FindAllString(cleaned, -1) {
		if !allowedASCIITokens[strings.ToLower(w)] {
			t.Errorf("%s: contains non-allowlisted ASCII word %q in user-facing message: %q", label, w, msg)
		}
	}
}

type failingFileStore struct {
	inboxStatFileStore
	fetchable bool
	shareErr  error
	putErr    error
	readErr   error
}

func (f *failingFileStore) Fetchable(string) bool { return f.fetchable }
func (f *failingFileStore) Share(string) (*pb.Attachment, error) {
	return nil, f.shareErr
}
func (f *failingFileStore) Put(*pb.PutFile) (bool, error)           { return false, f.putErr }
func (f *failingFileStore) Read(*pb.ReadBlob) (*pb.BlobPart, error) { return nil, f.readErr }

func TestR4UserFacingErrorsContainNoEnglishSentences(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	ad.caps.Resume = false
	ad.caps.Interrupt = false
	ad.caps.QueueSendNow = false
	ad.caps.WithdrawQueued = false
	ad.caps.ClearQueue = false
	ad.caps.Compact = false
	ad.caps.RewindConversation = false
	ad.caps.RewindFiles = false
	ad.caps.StopAllTasks = false
	ad.caps.StopSingleTask = false
	ad.caps.Fork = false
	ad.caps.ForkFromTurn = false
	ad.caps.Import = false
	ad.caps.SideQuestion = false
	ad.caps.IdleRelease = false

	env, err := runtimeenv.New(runtimeenv.Config{
		HomeDir:   tmp,
		StateDir:  stateDir,
		Holders:   holders,
		Adapters:  []runtime.Adapter{ad},
		Launchers: []runtime.LauncherConfig{{Name: "claude", Agent: runtime.KindClaude}, {Name: "codex", Agent: runtime.KindCodex}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)

	checkReqErr := func(label string, req *pb.Envelope) {
		t.Helper()
		_, rerr := env.HandleRequest(ctx, req)
		if rerr == nil {
			t.Errorf("%s: expected error, got nil", label)
			return
		}
		var pe *protocol.Error
		if !errors.As(rerr, &pe) {
			t.Errorf("%s: expected *protocol.Error, got %T (%v)", label, rerr, rerr)
			return
		}
		assertUserFacingChinese(t, label, pe.Msg.GetMessage())
	}

	// Open one live session for session-scoped error paths.
	rep, err := env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := rep.GetSessionSummary().GetRef()
	missingRef := &pb.SessionRef{EnvId: "runtime", SessionId: "claude:does-not-exist"}

	// Top-level & StartSession validation errors.
	checkReqErr("nil_request", nil)
	checkReqErr("terminal_open", &pb.Envelope{Body: &pb.Envelope_TerminalOpen{TerminalOpen: &pb.TerminalOpen{}}})
	checkReqErr("unknown_request", &pb.Envelope{})
	checkReqErr("put_file_no_store", &pb.Envelope{Body: &pb.Envelope_PutFile{PutFile: &pb.PutFile{}}})
	checkReqErr("read_blob_no_store", &pb.Envelope{Body: &pb.Envelope_ReadBlob{ReadBlob: &pb.ReadBlob{}}})
	checkReqErr("start_missing_launcher", &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{Cwd: tmp, Launcher: "missing-launcher"}}})
	checkReqErr("start_unregistered_agent", &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{Cwd: tmp, Launcher: "codex"}}})
	checkReqErr("start_relative_cwd", &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{Cwd: "rel/path", Launcher: "claude"}}})
	checkReqErr("start_bad_option", &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{Cwd: tmp, Launcher: "claude", Model: "bad option with space"}}})
	checkReqErr("start_bad_file_id", &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{Cwd: tmp, Launcher: "claude", Attachments: []*pb.Attachment{{BlobId: "../bad"}}}}})
	checkReqErr("start_resume_unsupported", &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{Cwd: tmp, Launcher: "claude", ResumeAgentSessionId: "claude:old"}}})

	// SendMessage error paths (including pure text vs image, overflow, ErrAnswerBehindOutput, all sentinels).
	checkReqErr("send_empty", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref}}})
	checkReqErr("send_missing_session", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: missingRef, Text: "hi"}}})
	checkReqErr("send_oversized_text", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: strings.Repeat("a", (6<<20)+1024)}}})
	checkReqErr("send_oversized_image", &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "img", Attachments: []*pb.Attachment{{BlobId: "b", Name: "x.png", Mime: "image/png", Size: 5 << 20}}}}})

	// Adapter sentinel & wrapped errors via mapRuntimeError.
	sentinelCases := []struct {
		name string
		err  error
	}{
		{"holder_missing_wrapped_by_pi", fmt.Errorf("pi: spawn: %w", runtimeenv.ErrHolderBinaryMissing)},
		{"input_queue_overflow", &holderclient.WriteError{Kind: holderproto.ErrorInputQueueOverflow, Message: "queue full"}},
		{"answer_behind_output", fmt.Errorf("adapter write: %w", holderclient.ErrAnswerBehindOutput)},
		{"err_unsupported", fmt.Errorf("pi: %w", runtime.ErrUnsupported)},
		{"err_not_found", fmt.Errorf("claude: %w", runtime.ErrNotFound)},
		{"err_ix_expired", runtime.ErrInteractionExpired},
		{"err_invalid_option", runtime.ErrInvalidOption},
		{"err_invalid_attachment", runtime.ErrInvalidAttachment},
		{"err_session_in_use", runtime.ErrSessionInUse},
		{"err_turn_busy", runtime.ErrTurnBusy},
		{"err_session_closed", runtime.ErrSessionClosed},
		{"err_pinned_option", runtime.ErrPinnedOption},
		{"err_no_active_turn", runtime.ErrNoActiveTurn},
		{"err_auth_required", runtime.ErrAuthRequired},
		{"err_version_too_old", runtime.ErrVersionTooOld},
		{"err_deadline", context.DeadlineExceeded},
		{"err_unknown_with_path_and_secret", errors.New("pi: spawn: /Users/alice/app failed API_KEY=sk-secret")},
	}
	for _, tc := range sentinelCases {
		ad.mu.Lock()
		ad.sendErr = tc.err
		ad.mu.Unlock()
		checkReqErr("send_"+tc.name, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "test"}}})
	}
	ad.mu.Lock()
	ad.sendErr = nil
	ad.mu.Unlock()

	// Session-missing and unsupported-capability paths.
	checkReqErr("interrupt_unsupported", &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}}})
	checkReqErr("queue_send_now", &pb.Envelope{Body: &pb.Envelope_QueueAction{QueueAction: &pb.QueueAction{Session: ref, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_SEND_NOW}}})
	checkReqErr("queue_withdraw", &pb.Envelope{Body: &pb.Envelope_QueueAction{QueueAction: &pb.QueueAction{Session: ref, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_WITHDRAW}}})
	checkReqErr("queue_clear", &pb.Envelope{Body: &pb.Envelope_QueueAction{QueueAction: &pb.QueueAction{Session: ref, Action: pb.QueueActionKind_QUEUE_ACTION_KIND_CLEAR}}})
	checkReqErr("queue_unknown", &pb.Envelope{Body: &pb.Envelope_QueueAction{QueueAction: &pb.QueueAction{Session: ref}}})
	checkReqErr("set_options_missing", &pb.Envelope{Body: &pb.Envelope_SetSessionOptions{SetSessionOptions: &pb.SetSessionOptions{Session: missingRef}}})
	checkReqErr("compact_unsupported", &pb.Envelope{Body: &pb.Envelope_Compact{Compact: &pb.Compact{Session: ref}}})
	checkReqErr("rewind_unsupported", &pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref}}})
	checkReqErr("stop_all_tasks", &pb.Envelope{Body: &pb.Envelope_StopBackgroundTask{StopBackgroundTask: &pb.StopBackgroundTask{Session: ref, All: true}}})
	checkReqErr("stop_one_task", &pb.Envelope{Body: &pb.Envelope_StopBackgroundTask{StopBackgroundTask: &pb.StopBackgroundTask{Session: ref}}})
	checkReqErr("end_missing", &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: missingRef}}})
	checkReqErr("list_models_missing_sess", &pb.Envelope{Body: &pb.Envelope_ListModels{ListModels: &pb.ListModels{Session: missingRef}}})
	checkReqErr("list_models_missing_launcher", &pb.Envelope{Body: &pb.Envelope_ListModels{ListModels: &pb.ListModels{Launcher: "missing-launcher"}}})
	checkReqErr("list_models_unreg_agent", &pb.Envelope{Body: &pb.Envelope_ListModels{ListModels: &pb.ListModels{Launcher: "codex"}}})
	checkReqErr("list_commands_missing", &pb.Envelope{Body: &pb.Envelope_ListCommands{ListCommands: &pb.ListCommands{Session: missingRef}}})
	checkReqErr("list_changes_unconfigured", &pb.Envelope{Body: &pb.Envelope_ListChanges{ListChanges: &pb.ListChanges{Session: ref}}})
	checkReqErr("list_files_unconfigured", &pb.Envelope{Body: &pb.Envelope_ListFiles{ListFiles: &pb.ListFiles{Session: ref}}})
	checkReqErr("fetch_file_unconfigured", &pb.Envelope{Body: &pb.Envelope_FetchFile{FetchFile: &pb.FetchFile{Session: ref, Path: "a.png"}}})
	checkReqErr("source_items_missing", &pb.Envelope{Body: &pb.Envelope_SourceItemsRequest{SourceItemsRequest: &pb.SourceItemsRequest{Session: missingRef}}})
	checkReqErr("source_item_full_missing_sess", &pb.Envelope{Body: &pb.Envelope_SourceItemFull{SourceItemFull: &pb.SourceItemFull{Session: missingRef, Source: "x"}}})
	checkReqErr("source_item_full_missing_src", &pb.Envelope{Body: &pb.Envelope_SourceItemFull{SourceItemFull: &pb.SourceItemFull{Session: ref, Source: "x"}}})
	checkReqErr("fork_unsupported", &pb.Envelope{Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref}}})
	checkReqErr("fork_turn_unsupported", &pb.Envelope{Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref, TurnId: "t1"}}})
	checkReqErr("import_unsupported", &pb.Envelope{Body: &pb.Envelope_ListImportableSessions{ListImportableSessions: &pb.ListImportableSessions{Agent: "claude"}}})
	checkReqErr("side_question_unsupported", &pb.Envelope{Body: &pb.Envelope_SideQuestion{SideQuestion: &pb.SideQuestion{Session: ref, Question: "why?"}}})
	checkReqErr("release_missing", &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: missingRef}}})
	checkReqErr("release_unsupported", &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}})

	// Interaction errors (handback, not found, invalid resolution).
	checkReqErr("ix_handback", &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix1", Resolution: &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}}}}})
	checkReqErr("ix_not_found", &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix-missing"}}})

	h := holders.latest()
	pushWire(h.tr, wireMsg{Type: "perm_req", TurnID: "t1", NativeKey: "p-audit", Tool: "Bash", Summary: "ls"})
	time.Sleep(100 * time.Millisecond)
	ixID := runtime.InteractionID(ref.SessionId, h.holderID, "p-audit")
	checkReqErr("ix_nil_resolution", &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: ixID}}})
	checkReqErr("ix_wrong_kind", &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: ixID, Resolution: &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{}}}}}})
	checkReqErr("ix_bad_option", &pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: ixID, Resolution: &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{OptionId: "bogus"}}}}}})

	// Rewind turn-not-found and FetchFile error paths on a second env with Files + Rewind enabled.
	fs := &failingFileStore{fetchable: false, shareErr: os.ErrNotExist, putErr: errors.New("raw disk err /Users/alice"), readErr: errors.New("raw read err /Users/alice")}
	ad2 := newFakeAdapter(runtime.KindClaude)
	ad2.caps.RewindConversation = true
	ad2.caps.IdleRelease = true
	env2, _ := runtimeenv.New(runtimeenv.Config{
		HomeDir:  tmp,
		StateDir: filepath.Join(tmp, "runtime2"),
		Holders:  newFakeHolderManager(),
		Adapters: []runtime.Adapter{ad2},
		Files:    fs,
	})
	_ = env2.Start(ctx)
	rep2, _ := env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}})
	ref2 := rep2.GetSessionSummary().GetRef()
	for label, req := range map[string]*pb.Envelope{
		"rewind_missing_turn":   {Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref2, TurnId: "nope"}}},
		"rewind_missing_anchor": {Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref2, Anchor: "nope"}}},
		"fetch_empty_path":      {Body: &pb.Envelope_FetchFile{FetchFile: &pb.FetchFile{Session: ref2, Path: ""}}},
		"fetch_unfetchable":     {Body: &pb.Envelope_FetchFile{FetchFile: &pb.FetchFile{Session: ref2, Path: "a.txt"}}},
		"put_file_err":          {Body: &pb.Envelope_PutFile{PutFile: &pb.PutFile{Session: ref2}}},
		"read_blob_err":         {Body: &pb.Envelope_ReadBlob{ReadBlob: &pb.ReadBlob{}}},
	} {
		_, rerr := env2.HandleRequest(ctx, req)
		var pe *protocol.Error
		if !errors.As(rerr, &pe) {
			t.Errorf("%s: expected *protocol.Error, got %v", label, rerr)
			continue
		}
		assertUserFacingChinese(t, label, pe.Msg.GetMessage())
	}
	fs.fetchable = true
	if _, rerr := env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_FetchFile{FetchFile: &pb.FetchFile{Session: ref2, Path: "unmentioned.png"}}}); rerr != nil {
		var pe *protocol.Error
		if errors.As(rerr, &pe) {
			assertUserFacingChinese(t, "fetch_unmentioned", pe.Msg.GetMessage())
		}
	}
	// Shutdown error path.
	env2.Shutdown(ctx)
	if _, rerr := env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}}); rerr != nil {
		var pe *protocol.Error
		if errors.As(rerr, &pe) {
			assertUserFacingChinese(t, "start_shutting_down", pe.Msg.GetMessage())
		}
	}

	// BuildSetupCheck notes must also be concise Chinese without raw English/paths/env!
	sc := runtimeenv.BuildSetupCheck([]runtimeenv.AgentProbeSummary{
		{
			Launcher: runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude},
			Err:      errors.New("exec /Users/alice/.local/bin/claude: API_KEY=sk-secret permission denied"),
		},
		{
			Launcher: runtime.LauncherConfig{Name: "codex", Agent: runtime.KindCodex},
			Result:   runtime.ProbeResult{Found: true, Version: "0.150.0", MinVersion: "0.172.0", OK: false, Notes: []string{"below minimum version in /Users/alice"}},
		},
		{
			Launcher: runtime.LauncherConfig{Name: "pi", Agent: runtime.KindPi},
			Result:   runtime.ProbeResult{Found: true, OK: false, Notes: []string{"missing rpc flag"}},
		},
	}, time.Now())
	if len(sc.Notes) != 3 {
		t.Fatalf("expected 3 SetupCheck notes, got %v", sc.Notes)
	}
	for i, note := range sc.Notes {
		assertUserFacingChinese(t, fmt.Sprintf("setup_check_note_%d", i), note)
	}
}

// --- Addendum (2026-11-25): Default Busy Delivery Prefers WhenAfterTurn ---

func TestR4BusyDefaultDeliveryPrefersAfterTurnAndFallsBack(t *testing.T) {
	ctx := context.Background()

	t.Run("prefers_after_turn_over_adapter_steer_default_and_honors_explicit_steer", func(t *testing.T) {
		tmp := t.TempDir()
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)
		ad.caps.QueueAfterTurn = true
		ad.caps.Steer = true
		ad.caps.BusyDefault = runtime.WhenSteer // adapter prefers steer, runtimeenv must still default to after_turn!

		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: holders, Adapters: []runtime.Adapter{ad}})
		_ = env.Start(ctx)
		defer env.Shutdown(ctx)

		rep, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := rep.GetSessionSummary().GetBusyDefault(); got != string(runtime.WhenAfterTurn) {
			t.Fatalf("SessionSummary.BusyDefault = %q, want %q", got, runtime.WhenAfterTurn)
		}
		ref := rep.GetSessionSummary().GetRef()
		h := holders.latest()

		// Idle session with empty delivery -> WhenNowIfIdle.
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "idle msg"}},
		}); err != nil {
			t.Fatal(err)
		}
		ad.mu.Lock()
		if got := ad.sendInputs[len(ad.sendInputs)-1].When; got != runtime.WhenNowIfIdle {
			ad.mu.Unlock()
			t.Fatalf("idle send When = %q, want %q", got, runtime.WhenNowIfIdle)
		}
		ad.mu.Unlock()

		// Make session busy.
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t-busy", Prompt: "working"})
		time.Sleep(100 * time.Millisecond)

		// Busy session with omitted delivery -> MUST default to WhenAfterTurn!
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "follow up"}},
		}); err != nil {
			t.Fatal(err)
		}
		ad.mu.Lock()
		if got := ad.sendInputs[len(ad.sendInputs)-1].When; got != runtime.WhenAfterTurn {
			ad.mu.Unlock()
			t.Fatalf("busy default When = %q, want %q", got, runtime.WhenAfterTurn)
		}
		ad.mu.Unlock()

		// Explicit delivery="steer" -> MUST pass WhenSteer!
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "interrupt now", Delivery: string(runtime.WhenSteer)}},
		}); err != nil {
			t.Fatal(err)
		}
		ad.mu.Lock()
		if got := ad.sendInputs[len(ad.sendInputs)-1].When; got != runtime.WhenSteer {
			ad.mu.Unlock()
			t.Fatalf("explicit steer When = %q, want %q", got, runtime.WhenSteer)
		}
		ad.mu.Unlock()
	})

	t.Run("falls_back_to_steer_when_after_turn_unsupported", func(t *testing.T) {
		tmp := t.TempDir()
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindCodex)
		ad.caps.QueueAfterTurn = false
		ad.caps.Steer = true
		ad.caps.BusyDefault = runtime.WhenSteer

		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: holders, Adapters: []runtime.Adapter{ad}})
		_ = env.Start(ctx)
		defer env.Shutdown(ctx)

		rep, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "codex"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := rep.GetSessionSummary().GetBusyDefault(); got != string(runtime.WhenSteer) {
			t.Fatalf("SessionSummary.BusyDefault = %q, want %q", got, runtime.WhenSteer)
		}
		ref := rep.GetSessionSummary().GetRef()
		h := holders.latest()
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t-busy", Prompt: "working"})
		time.Sleep(100 * time.Millisecond)

		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "steer fallback"}},
		}); err != nil {
			t.Fatal(err)
		}
		ad.mu.Lock()
		if got := ad.sendInputs[len(ad.sendInputs)-1].When; got != runtime.WhenSteer {
			ad.mu.Unlock()
			t.Fatalf("steer fallback When = %q, want %q", got, runtime.WhenSteer)
		}
		ad.mu.Unlock()
	})

	t.Run("falls_back_to_now_if_idle_when_neither_busy_mode_supported", func(t *testing.T) {
		tmp := t.TempDir()
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindPi)
		ad.caps.QueueAfterTurn = false
		ad.caps.Steer = false
		ad.caps.BusyDefault = ""

		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: holders, Adapters: []runtime.Adapter{ad}})
		_ = env.Start(ctx)
		defer env.Shutdown(ctx)

		rep, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "pi"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := rep.GetSessionSummary().GetBusyDefault(); got != string(runtime.WhenNowIfIdle) {
			t.Fatalf("SessionSummary.BusyDefault = %q, want %q", got, runtime.WhenNowIfIdle)
		}
		ref := rep.GetSessionSummary().GetRef()
		h := holders.latest()
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t-busy", Prompt: "working"})
		time.Sleep(100 * time.Millisecond)

		// Without sendErr, verify fallback selects WhenNowIfIdle; then verify ErrTurnBusy maps cleanly.
		if _, err := env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "now-if-idle check"}},
		}); err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		ad.mu.Lock()
		if got := ad.sendInputs[len(ad.sendInputs)-1].When; got != runtime.WhenNowIfIdle {
			ad.mu.Unlock()
			t.Fatalf("now_if_idle fallback When = %q, want %q", got, runtime.WhenNowIfIdle)
		}
		ad.sendErr = runtime.ErrTurnBusy
		ad.mu.Unlock()
		_, err = env.HandleRequest(ctx, &pb.Envelope{
			Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "blocked"}},
		})
		if protocol.CodeOf(err) != protocol.CodeRefused {
			t.Fatalf("expected busy refusal when neither busy mode supported, got %v", err)
		}
	})
}
