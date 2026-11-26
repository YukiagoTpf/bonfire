package runtimeenv_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// wedgeConnectHolders blocks Connect for one holder until ctx is done, like a
// live holder that accepted the socket but never answers the greeting.
type wedgeConnectHolders struct {
	*fakeHolderManager
	wedged string
}

func (w *wedgeConnectHolders) Connect(ctx context.Context, holderID string, last uint64) (runtime.Transport, error) {
	if holderID == w.wedged {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return w.fakeHolderManager.Connect(ctx, holderID, last)
}

// R5-A: daemon.go now runs Env.Start in the background after AddEnv, so the hub
// can Attach while Start is still blocked on a wedged holder (up to 5 s per
// holder). That Attach sends a SessionsReport (a full list per protocol.md
// §11.2) that lacks every session Start has not restored yet; the hub marks
// them not_running, clears Queued, and deletes those with no items.
func TestR5HubAttachDuringSlowStartReportsPartialList(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	base := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: base, Adapters: []runtime.Adapter{ad}})
	_ = env1.Start(ctx)
	start := func() string {
		rep, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: tmp, Launcher: "claude"}}})
		if err != nil {
			t.Fatal(err)
		}
		return rep.GetSessionSummary().GetRef().GetSessionId()
	}
	sidA := start()
	holderA := base.latest().holderID
	sidB := start()
	refB := &pb.SessionRef{EnvId: "runtime", SessionId: sidB}
	if _, err := env1.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: refB}}}); err != nil {
		t.Fatalf("release B: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	env1.Shutdown(ctx)

	holders := &wedgeConnectHolders{fakeHolderManager: base, wedged: holderA}
	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}, CloseGraceTimeout: 3 * time.Second})
	defer env2.Shutdown(ctx)
	startDone := make(chan error, 1)
	go func() { startDone <- env2.Start(ctx) }() // what daemon.go now does
	time.Sleep(50 * time.Millisecond)
	up := newRecordingUplink()
	if err := env2.Attach(ctx, up, nil); err != nil { // hub link comes up meanwhile
		t.Fatal(err)
	}
	// R6 #2: Attach returns at once; the report comes when Start is done,
	// and nothing before it.
	for _, ev := range up.snapshot() {
		if ev.GetSessionsReport() != nil {
			t.Fatal("a SessionsReport went out before Start was done")
		}
	}
	<-startDone
	var first *pb.SessionsReport
	for _, ev := range up.snapshot() {
		if r := ev.GetSessionsReport(); r != nil {
			first = r
			break
		}
	}
	if first == nil {
		t.Fatal("no SessionsReport sent on Attach")
	}
	ids := map[string]bool{}
	for _, ds := range first.GetSessions() {
		ids[ds.GetSessionId()] = true
	}
	t.Logf("first SessionsReport for an Attach made while Start was running: %v (A=%s B=%s)", ids, sidA, sidB)
	if !ids[sidB] || !ids[sidA] {
		t.Errorf("hub got a SessionsReport missing restored sessions (sleeping B present=%v, A present=%v); hub marks the missing ones not_running and deletes item-less ones", ids[sidB], ids[sidA])
	}
}

// R5-B: after a Faulted session's retry attach, s.faulted stays true in memory
// until a checkpoint past connectSeq persists. Any SendMessage in that window
// (a second message while the agent has not produced output yet, or forever if
// the first send produced no frames) is refused with "会话出现异常，请结束会话后重新开始"
// even though the runner is attached and healthy.
func TestR5FaultedRetryRefusesNextSendUntilCheckpoint(t *testing.T) {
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

	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)
	if !readOnlySessionRecord(t, stateDir).Faulted {
		t.Fatal("setup: breaker should have tripped")
	}
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "retry"}}}); err != nil {
		t.Fatalf("first send (faulted retry) failed: %v", err)
	}
	time.Sleep(1500 * time.Millisecond) // a few persist ticks, agent has not answered yet
	_, err = env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "second", Delivery: "after_turn"}}})
	t.Logf("second send right after a successful faulted retry: err=%v", err)
	if err != nil {
		t.Errorf("runner is attached but the next send is refused: %v", err)
	}
}

// R5-G: migrateLegacyTurns only runs on the attach / import / breaker paths.
// A legacy record whose holder is gone (machine reboot) is restored by Start's
// second loop as sleeping and persisted right away without its embedded turns
// and without writing turns.jsonl, so the turns are gone after the next restart.
func TestR5LegacyTurnsLostOnRebootRestorePath(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.ForkFromTurn = true
	piAd.caps.RewindConversation = true
	ref, h := r4PiSessionWithTurns(t, stateDir, tmp, holders, piAd, []string{"t1", "t2", "t3"})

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
	_ = holders.Cleanup(ctx, h.holderID) // the holder vanished (reboot)

	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env2.Start(ctx)
	env2.Shutdown(ctx)

	env3, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env3.Start(ctx)
	defer env3.Shutdown(ctx)
	if _, err := env3.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "wake"}}}); err != nil {
		t.Fatalf("wake: %v", err)
	}
	err := r4RewindDry(t, env3, ref, "t2")
	t.Logf("Rewind(t2) after reboot-restore of a legacy record and one more restart: %v", err)
	if err != nil {
		t.Errorf("legacy embedded turns lost on the reboot/sleeping restore path: %v", err)
	}
}

// R5-B2: deterministic stuck path. The oversized check runs after the faulted
// retry attach; the long message is rejected, no frame ever arrives, and every
// later message is refused with "请结束会话后重新开始" although the runner is live.
func TestR5FaultedRetryThenOversizedLeavesSessionStuck(t *testing.T) {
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

	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}})
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)
	long := make([]byte, (6<<20)+1024)
	for i := range long {
		long[i] = 'a'
	}
	_, err1 := env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: string(long)}}})
	time.Sleep(3 * time.Second)
	_, err2 := env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "short"}}})
	t.Logf("first (too long) err=%v; second (short, 3s later) err=%v", err1, err2)
	if err2 != nil {
		t.Errorf("session stuck after faulted retry + rejected message: %v", err2)
	}
}
