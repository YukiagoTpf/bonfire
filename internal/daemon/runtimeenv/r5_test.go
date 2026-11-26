package runtimeenv_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// --- helpers ---

func r5StartSession(t *testing.T, env *runtimeenv.Env, cwd, launcher string) *pb.SessionRef {
	t.Helper()
	rep, err := env.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: "runtime", Cwd: cwd, Launcher: launcher}}})
	if err != nil {
		t.Fatal(err)
	}
	return &pb.SessionRef{EnvId: "runtime", SessionId: rep.GetSessionSummary().GetRef().GetSessionId()}
}

func r5Send(env *runtimeenv.Env, ref *pb.SessionRef, text string) error {
	_, err := env.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: text}}})
	return err
}

func r5End(env *runtimeenv.Env, ref *pb.SessionRef) error {
	_, err := env.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref, Force: true}}})
	return err
}

// r5ArmBreaker sets the persisted crash counter so the next Start isolates
// the only session on disk as Faulted.
func r5ArmBreaker(t *testing.T, stateDir string) {
	t.Helper()
	rec := readOnlySessionRecord(t, stateDir)
	rec.AttachAttempts = 2
	b, _ := json.Marshal(rec)
	m, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json"))
	if err := os.WriteFile(m[0], b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// r5Refusal checks that err is a refusal of kind want saying exactly msg.
func r5Refusal(t *testing.T, label string, err error, want pb.Refusal, msg string) {
	t.Helper()
	var pe *protocol.Error
	if !errors.As(err, &pe) {
		t.Fatalf("%s: want refusal %v %q, got %v", label, want, msg, err)
	}
	if pe.Msg.GetCode() != protocol.CodeRefused || pe.Msg.GetRefusal().GetRefusal() != want || pe.Msg.GetMessage() != msg {
		t.Fatalf("%s: want refusal %v %q, got code=%v refusal=%v %q", label, want, msg, pe.Msg.GetCode(), pe.Msg.GetRefusal().GetRefusal(), pe.Msg.GetMessage())
	}
	assertUserFacingChinese(t, label, msg)
}

func r5ReportedIDs(up *recordingUplink) (last map[string]bool, reports int) {
	for _, ev := range up.snapshot() {
		if r := ev.GetSessionsReport(); r != nil {
			reports++
			last = map[string]bool{}
			for _, ds := range r.GetSessions() {
				last[ds.GetSessionId()] = true
			}
		}
	}
	return last, reports
}

func r5Notices(up *recordingUplink, sid string) []string {
	var out []string
	for _, ev := range up.snapshot() {
		if ir := ev.GetItemsReport(); ir != nil && ir.GetSessionId() == sid {
			for _, it := range ir.GetItems() {
				if it.GetKind() == pb.ItemKind_ITEM_KIND_NOTICE {
					out = append(out, it.GetText())
				}
			}
		}
	}
	return out
}

// r5CheckpointOnAttachAdapter checkpoints right after Attach, before the
// runner consumed any frame: a checkpoint at the attach point, not past it,
// as real adapters may emit.
type r5CheckpointOnAttachAdapter struct {
	*fakeAdapter
}

type r5CheckpointOnAttachRunner struct {
	*fakeRunner
	events chan runtime.Event
}

func (r *r5CheckpointOnAttachRunner) Events() <-chan runtime.Event { return r.events }

func (a *r5CheckpointOnAttachAdapter) Attach(ctx context.Context, host runtime.Host, tr runtime.Transport, st runtime.RunnerState) (runtime.Runner, error) {
	r, err := a.fakeAdapter.Attach(ctx, host, tr, st)
	if err != nil {
		return nil, err
	}
	fr := r.(*fakeRunner)
	out := make(chan runtime.Event, 256)
	go func() {
		defer close(out)
		out <- runtime.CheckpointEvent{State: st}
		for ev := range fr.Events() {
			out <- ev
		}
	}()
	return &r5CheckpointOnAttachRunner{fakeRunner: fr, events: out}, nil
}

// --- R5 #3 + R2a/R2c: the breaker stays armed on disk until real progress ---

// A faulted retry that attached takes further messages at once (R5 #3),
// while Faulted and AttachAttempts stay on disk through checkpoints at the
// attach point and persist ticks, and clear only once a checkpoint past it
// persists (R4 #2). The adapter checkpoints at Attach like a real one may,
// and persist ticks run every 50 ms, so clearing too early shows on disk.
func TestR5FaultedRetryKeepsBreakerArmedUntilProgress(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := &r5CheckpointOnAttachAdapter{fakeAdapter: newFakeAdapter(runtime.KindClaude)}
	cfg := runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}, PersistInterval: 50 * time.Millisecond}

	env1, _ := runtimeenv.New(cfg)
	_ = env1.Start(ctx)
	ref := r5StartSession(t, env1, tmp, "claude")
	h := holders.latest()
	time.Sleep(150 * time.Millisecond)
	env1.Shutdown(ctx)
	r5ArmBreaker(t, stateDir)

	env2, _ := runtimeenv.New(cfg)
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)
	if rec := readOnlySessionRecord(t, stateDir); !rec.Faulted || rec.AttachAttempts != 2 {
		t.Fatalf("setup: breaker should have tripped: %+v", rec)
	}
	if err := r5Send(env2, ref, "retry"); err != nil {
		t.Fatalf("faulted retry: %v", err)
	}
	time.Sleep(400 * time.Millisecond) // the attach checkpoint and several persist ticks
	if rec := readOnlySessionRecord(t, stateDir); !rec.Faulted || rec.AttachAttempts != 2 {
		t.Fatalf("breaker disarmed on disk before the retried session got past its attach point: Faulted=%v AttachAttempts=%d", rec.Faulted, rec.AttachAttempts)
	}
	if err := r5Send(env2, ref, "second"); err != nil {
		t.Fatalf("second message after a faulted retry attached: %v", err)
	}
	pushWire(h.tr, wireMsg{Type: "message", TurnID: "t1", Role: "assistant", Text: "ok"})
	deadline := time.After(3 * time.Second)
	for {
		rec := readOnlySessionRecord(t, stateDir)
		if !rec.Faulted && rec.AttachAttempts == 0 && rec.FaultErr == "" {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("breaker still armed after a checkpoint past the attach point: %+v", rec)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// --- R5 #2: nothing partial before Start is done ---

func r5SlowStartEnv(t *testing.T, ctx context.Context) (env *runtimeenv.Env, startDone chan error, sids []string) {
	t.Helper()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	base := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: base, Adapters: []runtime.Adapter{ad}})
	_ = env1.Start(ctx)
	a := r5StartSession(t, env1, tmp, "claude")
	holderA := base.latest().holderID
	b := r5StartSession(t, env1, tmp, "claude")
	time.Sleep(150 * time.Millisecond)
	env1.Shutdown(ctx)

	holders := &wedgeConnectHolders{fakeHolderManager: base, wedged: holderA}
	env, _ = runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad},
		CloseGraceTimeout: 1500 * time.Millisecond, ReconnectBackoff: []time.Duration{time.Hour}})
	startDone = make(chan error, 1)
	go func() { startDone <- env.Start(ctx) }()
	time.Sleep(50 * time.Millisecond)
	return env, startDone, []string{a.GetSessionId(), b.GetSessionId()}
}

// Requests that come while Start still restores sessions see a partial
// session table; they are refused as env_offline with a clear text.
func TestR5RequestsDuringStartAreRefused(t *testing.T) {
	ctx := context.Background()
	env, startDone, sids := r5SlowStartEnv(t, ctx)
	defer env.Shutdown(ctx)
	ref := &pb.SessionRef{EnvId: "runtime", SessionId: sids[1]}
	for label, req := range map[string]*pb.Envelope{
		"send_during_start":           {Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "hi"}}},
		"end_during_start":            {Body: &pb.Envelope_EndSession{EndSession: &pb.EndSession{Session: ref}}},
		"list_launchers_during_start": {Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{}}},
	} {
		_, err := env.HandleRequest(ctx, req)
		r5Refusal(t, label, err, pb.Refusal_REFUSAL_ENV_OFFLINE, "这台电脑上的 bonfire 正在启动，请稍后再试")
	}
	if err := <-startDone; err != nil {
		t.Fatal(err)
	}
	if _, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{}}}); err != nil {
		t.Fatalf("request after Start: %v", err)
	}
}

// The hub link may drop and come back while Start runs. Start reports to
// the uplink attached last, with that link's cursors, and never to one the
// hub has replaced or detached.
func TestR5StartReportsToTheLastAttachOnly(t *testing.T) {
	ctx := context.Background()
	t.Run("detached_and_gone", func(t *testing.T) {
		env, startDone, _ := r5SlowStartEnv(t, ctx)
		defer env.Shutdown(ctx)
		up := newRecordingUplink()
		done := make(chan error, 1)
		go func() { done <- env.Attach(ctx, up, nil) }()
		time.Sleep(50 * time.Millisecond)
		env.Detach(ctx)
		if err := <-startDone; err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Attach still waiting after Start")
		}
		if n := len(up.snapshot()); n != 0 {
			t.Fatalf("Start reported %d envelopes to an uplink the hub had detached", n)
		}
	})
	env, startDone, sids := r5SlowStartEnv(t, ctx)
	defer env.Shutdown(ctx)
	upA, upB := newRecordingUplink(), newRecordingUplink()
	doneA, doneB := make(chan error, 1), make(chan error, 1)
	go func() { doneA <- env.Attach(ctx, upA, nil) }()
	time.Sleep(50 * time.Millisecond)
	env.Detach(ctx)
	go func() { doneB <- env.Attach(ctx, upB, nil) }()
	if err := <-startDone; err != nil {
		t.Fatal(err)
	}
	for name, ch := range map[string]chan error{"A": doneA, "B": doneB} {
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("Attach %s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("Attach %s still waiting after Start", name)
		}
	}
	if n := len(upA.snapshot()); n != 0 {
		t.Fatalf("Start reported %d envelopes to an uplink the hub had detached", n)
	}
	ids, reports := r5ReportedIDs(upB)
	if reports == 0 || !ids[sids[0]] || !ids[sids[1]] {
		t.Fatalf("Start's report to the current uplink is not the full list: %v (want %v)", ids, sids)
	}
}

// If Start cannot read the session records it reports nothing (an empty
// list would make the hub drop every session) and says so to requests.
func TestR5StartFailureRefusesAndReportsNothing(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "sessions"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindClaude)}})
	defer env.Shutdown(ctx)
	up := newRecordingUplink()
	attached := make(chan error, 1)
	go func() { attached <- env.Attach(ctx, up, nil) }()
	time.Sleep(50 * time.Millisecond)
	if err := env.Start(ctx); err == nil {
		t.Fatal("Start read session records from a file")
	}
	select {
	case err := <-attached:
		if err != nil {
			t.Fatalf("Attach: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Attach still waiting after Start failed")
	}
	if n := len(up.snapshot()); n != 0 {
		t.Fatalf("reported %d envelopes after Start failed", n)
	}
	_, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{}}})
	r5Refusal(t, "request_after_start_failed", err, pb.Refusal_REFUSAL_ENV_OFFLINE, "这台电脑上的 bonfire 没能读出会话记录，请在电脑上重启 bonfire 后再试")
}

// --- R5 #8: EndSession on a wedged holder answers early, finishes later ---

type r5GatedStopHolders struct {
	*fakeHolderManager
	mu    sync.Mutex
	gate  chan struct{}
	err   error
	calls int
}

func (m *r5GatedStopHolders) set(gate chan struct{}, err error) {
	m.mu.Lock()
	m.gate, m.err = gate, err
	m.mu.Unlock()
}

func (m *r5GatedStopHolders) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func (m *r5GatedStopHolders) StopHolder(ctx context.Context, _ string, _ bool) error {
	m.mu.Lock()
	m.calls++
	gate, err := m.gate, m.err
	m.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

// r5DegradedSession leaves one attach-failed session (runner nil, holder
// kept) in a started env with an uplink attached.
func r5DegradedSession(t *testing.T, holders runtimeenv.HolderManager, base *fakeHolderManager, ad *fakeAdapter) (*runtimeenv.Env, *pb.SessionRef, *recordingUplink, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	env1, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: base, Adapters: []runtime.Adapter{ad}})
	_ = env1.Start(ctx)
	ref := r5StartSession(t, env1, tmp, "claude")
	time.Sleep(100 * time.Millisecond)
	env1.Shutdown(ctx)
	ad.mu.Lock()
	ad.attachErr = errors.New("attach failed")
	ad.mu.Unlock()
	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad},
		ReconnectBackoff: []time.Duration{time.Hour}})
	if err := env2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	ad.mu.Lock()
	ad.attachErr = nil
	ad.mu.Unlock()
	up := newRecordingUplink()
	if err := env2.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	return env2, ref, up, stateDir
}

func TestR5EndSessionFinishesSlowHolderStopInBackground(t *testing.T) {
	ctx := context.Background()
	base := newFakeHolderManager()
	holders := &r5GatedStopHolders{fakeHolderManager: base}
	env, ref, up, stateDir := r5DegradedSession(t, holders, base, newFakeAdapter(runtime.KindClaude))
	defer env.Shutdown(ctx)
	sid := ref.GetSessionId()

	for round, stopErr := range []error{errors.New("holder refused to exit"), fmt.Errorf("signal pid: %w", os.ErrPermission)} {
		gate := make(chan struct{})
		holders.set(gate, stopErr)
		before := holders.callCount()
		start := time.Now()
		if err := r5End(env, ref); err != nil {
			t.Fatalf("round %d: EndSession on a slow holder stop: %v", round, err)
		}
		if took := time.Since(start); took > 3500*time.Millisecond {
			t.Fatalf("round %d: EndSession waited %v for the holder to stop", round, took)
		}
		r5Refusal(t, "send_while_ending", r5Send(env, ref, "hello"), pb.Refusal_REFUSAL_SESSION_OFFLINE, "会话正在结束")
		if err := r5End(env, ref); err != nil {
			t.Fatalf("round %d: second EndSession while ending: %v", round, err)
		}
		if got := holders.callCount() - before; got != 1 {
			t.Fatalf("round %d: StopHolder called %d times for one ending", round, got)
		}
		close(gate)
		want := "结束会话失败，后台进程仍在运行，请稍后重试。"
		if errors.Is(stopErr, os.ErrPermission) {
			want = "没有权限停止后台进程，请在电脑上以对应账号或管理员权限手动结束进程。"
		}
		up.waitFor(t, "end failure notice", func([]*pb.Envelope) bool {
			for _, n := range r5Notices(up, sid) {
				if n == want {
					return true
				}
			}
			return false
		})
		assertUserFacingChinese(t, fmt.Sprintf("end_failed_notice_%d", round), want)
		if ids, _ := r5ReportedIDs(up); !ids[sid] {
			t.Fatalf("round %d: session left SessionsReport although its holder was not stopped", round)
		}
		if _, err := os.Stat(filepath.Join(stateDir, "sessions")); err != nil {
			t.Fatal(err)
		}
		_ = readOnlySessionRecord(t, stateDir) // still on disk
	}

	// A holder that stops: the session goes, record and all.
	holders.set(nil, nil)
	if err := r5End(env, ref); err != nil {
		t.Fatalf("EndSession: %v", err)
	}
	up.waitFor(t, "session gone", func([]*pb.Envelope) bool {
		ids, _ := r5ReportedIDs(up)
		return ids != nil && !ids[sid]
	})
	if m, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.json")); len(m) != 0 {
		t.Fatalf("session record left after EndSession: %v", m)
	}
}

// The same background ending, answered synchronously when the holder
// stops in time: errors come back as the reply, with no notice.
func TestR5EndSessionQuickFailureAnswersInReply(t *testing.T) {
	ctx := context.Background()
	base := newFakeHolderManager()
	holders := &r5GatedStopHolders{fakeHolderManager: base}
	env, ref, up, _ := r5DegradedSession(t, holders, base, newFakeAdapter(runtime.KindClaude))
	defer env.Shutdown(ctx)
	holders.set(nil, errors.New("holder refused to exit"))
	err := r5End(env, ref)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Msg.GetCode() != protocol.CodeInternal || pe.Msg.GetMessage() != "结束会话失败，后台进程仍在运行，请稍后重试。" {
		t.Fatalf("quick StopHolder failure: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if n := r5Notices(up, ref.GetSessionId()); len(n) != 0 {
		t.Fatalf("failure answered in the reply was also posted as a notice: %v", n)
	}
}

// --- U4 and the retry texts ---

// A send retries an attach-failed session. When the holder cannot be
// reached the user is told to try later; when it is gone and the session
// cannot resume, that the session ended.
func TestR5RetryOnGoneHolderSaysSessionEnded(t *testing.T) {
	ctx := context.Background()
	base := newFakeHolderManager()
	ad := newFakeAdapter(runtime.KindClaude)
	ad.caps.Resume = false
	env, ref, _, _ := r5DegradedSession(t, base, base, ad)
	defer env.Shutdown(ctx)

	base.mu.Lock()
	base.connectErr = errors.New("dial unix: connection refused")
	base.mu.Unlock()
	r5Refusal(t, "retry_unreachable", r5Send(env, ref, "hello"), pb.Refusal_REFUSAL_SESSION_OFFLINE, "暂时连不上这个会话，请稍后再试或结束会话")

	base.mu.Lock()
	base.connectErr = fmt.Errorf("holder: %w", runtime.ErrNotFound)
	base.mu.Unlock()
	r5Refusal(t, "retry_holder_gone", r5Send(env, ref, "hello"), pb.Refusal_REFUSAL_SESSION_OFFLINE, "会话已结束")
}

// --- R4b: Start does not wait for a wedged untracked holder ---

func TestR5StartDoesNotWaitForWedgedUntrackedCleanup(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	base := newFakeHolderManager()
	base.holders["h-untracked"] = &fakeHolderEntry{holderID: "h-untracked", sessionKey: "s_gone", tr: runtimetest.NewManualTransport(), alive: true}
	holders := &r5GatedStopHolders{fakeHolderManager: base}
	holders.set(make(chan struct{}), nil) // never released: a wedged holder
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: holders, Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindClaude)}})
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- env.Start(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Start still waiting for the cleanup of a wedged untracked holder")
	}
	if took := time.Since(start); took > 2500*time.Millisecond {
		t.Fatalf("Start took %v with a wedged untracked holder", took)
	}
	if holders.callCount() != 1 {
		t.Fatalf("untracked holder not stopped (calls=%d)", holders.callCount())
	}
	env.Shutdown(ctx)
}

// --- R5 #6: legacy turns move into turns.jsonl when records are loaded ---

func TestR5LegacyTurnsMovedToTurnLogOnLoad(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.RewindConversation = true
	ref, h := r4PiSessionWithTurns(t, stateDir, tmp, holders, piAd, []string{"t1", "t2"})
	tl, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.turns.jsonl"))
	recPath, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*[^l].json"))
	var raw map[string]any
	b, _ := os.ReadFile(recPath[0])
	_ = json.Unmarshal(b, &raw)
	raw["turns"] = []map[string]string{{"turn_id": "t1", "prompt": "prompt t1"}, {"turn_id": "t2", "prompt": "prompt t2"}}
	b, _ = json.Marshal(raw)
	_ = os.WriteFile(recPath[0], b, 0o600)
	_ = os.Remove(tl[0])
	_ = holders.Cleanup(ctx, h.holderID) // the holder vanished (reboot)

	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env.Start(ctx)
	if _, err := os.Stat(tl[0]); err != nil {
		t.Fatalf("legacy turns not moved into turns.jsonl on load: %v", err)
	}
	env.Shutdown(ctx)
	b, _ = os.ReadFile(recPath[0])
	if strings.Contains(string(b), `"turns"`) {
		t.Fatalf("record still embeds the turns it moved to turns.jsonl")
	}
	env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)
	if err := r5Send(env2, ref, "wake"); err != nil {
		t.Fatal(err)
	}
	if err := r4RewindDry(t, env2, ref, "t1"); err != nil {
		t.Fatalf("moved turn not found after restart: %v", err)
	}
}

// --- R5 #7: Fork says Fork ---

func TestR5ForkMissingTurnSaysFork(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	piAd := newFakeAdapter(runtime.KindPi)
	piAd.caps.ForkFromTurn = true
	piAd.caps.RewindConversation = true
	holders := newFakeHolderManager()
	env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: holders, Adapters: []runtime.Adapter{piAd}})
	_ = env.Start(ctx)
	defer env.Shutdown(ctx)
	ref := r5StartSession(t, env, tmp, "pi")
	h := holders.latest()
	pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", NativeAnchor: "a1", Prompt: "one"})
	pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
	time.Sleep(150 * time.Millisecond)
	for label, tc := range map[string]struct {
		req  *pb.Envelope
		want string
	}{
		"fork_missing_turn":     {&pb.Envelope{Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref, TurnId: "nope"}}}, "找不到要分叉的那一轮对话"},
		"fork_anchor_mismatch":  {&pb.Envelope{Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref, TurnId: "t1", Anchor: "other"}}}, "要分叉的轮次与锚点不匹配"},
		"fork_missing_anchor":   {&pb.Envelope{Body: &pb.Envelope_ForkSession{ForkSession: &pb.ForkSession{Session: ref, Anchor: "nope"}}}, "找不到要分叉的对话位置"},
		"rewind_missing_turn":   {&pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, TurnId: "nope"}}}, "找不到要回退的那一轮对话"},
		"rewind_missing_anchor": {&pb.Envelope{Body: &pb.Envelope_Rewind{Rewind: &pb.Rewind{Session: ref, Anchor: "nope"}}}, "找不到要回退的对话位置"},
	} {
		_, err := env.HandleRequest(ctx, tc.req)
		var pe *protocol.Error
		if !errors.As(err, &pe) || pe.Msg.GetCode() != protocol.CodeNotFound || pe.Msg.GetMessage() != tc.want {
			t.Errorf("%s: want CodeNotFound %q, got %v", label, tc.want, err)
			continue
		}
		assertUserFacingChinese(t, label, tc.want)
	}
}

// --- user texts the R4 audit did not reach ---

func TestR5UserFacingTextsAudit(t *testing.T) {
	ctx := context.Background()

	// EndSession, answered in the reply.
	t.Run("end_session", func(t *testing.T) {
		base := newFakeHolderManager()
		holders := &failingStopHolderManager{fakeHolderManager: base, stopErr: errors.New("holder refused to exit")}
		env, ref, _, _ := r5DegradedSession(t, holders, base, newFakeAdapter(runtime.KindClaude))
		defer env.Shutdown(ctx)
		for _, stopErr := range []error{errors.New("holder refused to exit"), fmt.Errorf("kill: %w", os.ErrPermission)} {
			holders.mu.Lock()
			holders.stopErr = stopErr
			holders.mu.Unlock()
			var pe *protocol.Error
			if err := r5End(env, ref); !errors.As(err, &pe) {
				t.Fatalf("EndSession with failing StopHolder: %v", err)
			} else {
				assertUserFacingChinese(t, "end_session_"+pe.Msg.GetCode(), pe.Msg.GetMessage())
			}
		}
	})

	// ReleaseSession refusals.
	t.Run("release_busy", func(t *testing.T) {
		tmp := t.TempDir()
		holders := newFakeHolderManager()
		ad := newFakeAdapter(runtime.KindClaude)
		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: holders, Adapters: []runtime.Adapter{ad}})
		_ = env.Start(ctx)
		defer env.Shutdown(ctx)
		ref := r5StartSession(t, env, tmp, "claude")
		release := func() error {
			_, err := env.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}})
			return err
		}
		h := holders.latest()
		pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t1", Prompt: "work"})
		time.Sleep(100 * time.Millisecond)
		r5Refusal(t, "release_while_working", release(), pb.Refusal_REFUSAL_BUSY, "会话正在工作或等待回复，暂时不能休眠")
		pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t1", Status: "completed"})
		time.Sleep(100 * time.Millisecond)
		ad.mu.Lock()
		ad.canIdle, ad.canIdleReason = false, "background shell running"
		ad.mu.Unlock()
		r5Refusal(t, "release_refused_by_agent", release(), pb.Refusal_REFUSAL_BUSY, "会话当前无法休眠，请稍后再试")
	})

	// The notice listing background tasks lost when a session ends.
	t.Run("lost_tasks_notice", func(t *testing.T) {
		tmp := t.TempDir()
		evCh := make(chan runtime.Event, 4)
		ad := &panicBurstAdapter{fakeAdapter: newFakeAdapter(runtime.KindClaude), evCh: evCh}
		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: filepath.Join(tmp, "runtime"), Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad}})
		_ = env.Start(ctx)
		defer env.Shutdown(ctx)
		up := newRecordingUplink()
		_ = env.Attach(ctx, up, nil)
		ref := r5StartSession(t, env, tmp, "claude")
		evCh <- runtime.SessionClosedEvent{Reason: runtime.CloseCrashed, LostTasks: []runtime.BackgroundTask{
			{TaskID: "bash_1", Kind: runtime.BgShell, Description: "启动开发服务器"},
			{TaskID: "wake_2", Kind: runtime.BgSchedule},
			{TaskID: "sub_3", Kind: runtime.BgAgent, Description: "查资料"},
			{TaskID: "x_4", Kind: "custom-kind"},
		}}
		close(evCh)
		up.waitFor(t, "lost tasks notice", func([]*pb.Envelope) bool { return len(r5Notices(up, ref.GetSessionId())) > 0 })
		notice := r5Notices(up, ref.GetSessionId())[0]
		want := "会话已结束，未完成的后台任务已停止：启动开发服务器（后台命令）、定时唤醒、查资料（子 agent）、后台任务"
		if notice != want {
			t.Fatalf("lost tasks notice %q, want %q", notice, want)
		}
		assertUserFacingChinese(t, "lost_tasks_notice", notice)
	})

	// Fixed texts on paths a black-box test cannot reach on demand.
	t.Run("fixed_texts", func(t *testing.T) {
		for label, text := range runtimeenv.UserTextsForTest() {
			assertUserFacingChinese(t, label, text)
		}
		var pe *protocol.Error
		if err := runtimeenv.ReattachClosedSessionForTest(); !errors.As(err, &pe) || pe.Msg.GetMessage() != "会话当前不可用" {
			t.Fatalf("retry of a session closed meanwhile: %v", err)
		}
		assertUserFacingChinese(t, "retry_session_closed_meanwhile", pe.Msg.GetMessage())
	})
}

// R5 #3, "startReconnect 照这个分开": a faulted session whose retry attached
// is a normal live session that reconnects on its own after its holder
// connection drops, with the breaker still armed on disk until progress.
func TestR5FaultedRetryReconnectsAfterDetach(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := &r5CheckpointOnAttachAdapter{fakeAdapter: newFakeAdapter(runtime.KindClaude)}
	cfg := runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad},
		PersistInterval: 50 * time.Millisecond, ReconnectBackoff: []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}}
	env1, _ := runtimeenv.New(cfg)
	_ = env1.Start(ctx)
	ref := r5StartSession(t, env1, tmp, "claude")
	h := holders.latest()
	time.Sleep(150 * time.Millisecond)
	env1.Shutdown(ctx)
	r5ArmBreaker(t, stateDir)

	env2, _ := runtimeenv.New(cfg)
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)
	if err := r5Send(env2, ref, "retry"); err != nil {
		t.Fatalf("faulted retry: %v", err)
	}
	ad.mu.Lock()
	attached := ad.attachCount
	ad.mu.Unlock()
	if err := holders.detachLive(h.holderID); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	for {
		ad.mu.Lock()
		n := ad.attachCount
		ad.mu.Unlock()
		if n > attached {
			break
		}
		select {
		case <-deadline:
			t.Fatal("a faulted session whose retry attached did not reconnect after its connection dropped")
		case <-time.After(20 * time.Millisecond):
		}
	}
	time.Sleep(200 * time.Millisecond)
	if rec := readOnlySessionRecord(t, stateDir); !rec.Faulted {
		t.Fatalf("reconnect disarmed the breaker before any progress: %+v", rec)
	}
	if err := r5Send(env2, ref, "after reconnect"); err != nil {
		t.Fatalf("send after reconnect: %v", err)
	}
}

// A faulted session whose retry attached and that then sleeps (idle
// release) runs on no holder any more: the breaker armed for that holder
// goes, on disk too, and waking it starts clean.
func TestR5FaultedRetryThenSleepDropsArmedBreaker(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	holders := newFakeHolderManager()
	ad := &r5CheckpointOnAttachAdapter{fakeAdapter: newFakeAdapter(runtime.KindClaude)}
	cfg := runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad}, PersistInterval: 50 * time.Millisecond}
	env1, _ := runtimeenv.New(cfg)
	_ = env1.Start(ctx)
	ref := r5StartSession(t, env1, tmp, "claude")
	time.Sleep(150 * time.Millisecond)
	env1.Shutdown(ctx)
	r5ArmBreaker(t, stateDir)

	env2, _ := runtimeenv.New(cfg)
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)
	if err := r5Send(env2, ref, "retry"); err != nil {
		t.Fatalf("faulted retry: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if rec := readOnlySessionRecord(t, stateDir); !rec.Faulted {
		t.Fatalf("setup: breaker should still be armed: %+v", rec)
	}
	if _, err := env2.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}}}); err != nil {
		t.Fatalf("release: %v", err)
	}
	deadline := time.After(3 * time.Second)
	for {
		rec := readOnlySessionRecord(t, stateDir)
		if rec.Sleeping {
			if rec.Faulted {
				t.Fatalf("sleeping session still marked faulted on disk: %+v", rec)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatalf("session did not go to sleep: %+v", rec)
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err := r5Send(env2, ref, "wake"); err != nil {
		t.Fatalf("wake: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if rec := readOnlySessionRecord(t, stateDir); rec.Faulted || rec.Sleeping {
		t.Fatalf("woken session marked faulted (or still sleeping) on disk: %+v", rec)
	}
}

// R5 #6, when turns.jsonl cannot be written at load: the legacy turns stay
// in the session record, and the first turn log written for the session
// holds them before the new turn.
func TestR5LegacyTurnsKeptWhenTurnLogCannotBeWritten(t *testing.T) {
	t.Cleanup(func() { runtimeenv.FailTurnLogWritesForTest(false) })
	for _, newTurn := range []bool{false, true} {
		ctx := context.Background()
		tmp := t.TempDir()
		stateDir := filepath.Join(tmp, "runtime")
		holders := newFakeHolderManager()
		piAd := newFakeAdapter(runtime.KindPi)
		piAd.caps.RewindConversation = true
		ref, h := r4PiSessionWithTurns(t, stateDir, tmp, holders, piAd, []string{"t1", "t2"})
		tl, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*.turns.jsonl"))
		recPath, _ := filepath.Glob(filepath.Join(stateDir, "sessions", "*[^l].json"))
		var raw map[string]any
		b, _ := os.ReadFile(recPath[0])
		_ = json.Unmarshal(b, &raw)
		raw["turns"] = []map[string]string{{"turn_id": "t1", "prompt": "prompt t1"}, {"turn_id": "t2", "prompt": "prompt t2"}}
		b, _ = json.Marshal(raw)
		_ = os.WriteFile(recPath[0], b, 0o600)
		_ = os.Remove(tl[0])

		runtimeenv.FailTurnLogWritesForTest(true)
		env, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
		_ = env.Start(ctx)
		runtimeenv.FailTurnLogWritesForTest(false)
		if _, err := os.Stat(tl[0]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("setup: turns.jsonl written although writes fail: %v", err)
		}
		want := []string{"t1", "t2"}
		if newTurn {
			pushWire(h.tr, wireMsg{Type: "turn_start", TurnID: "t3", Prompt: "prompt t3"})
			pushWire(h.tr, wireMsg{Type: "turn_end", TurnID: "t3", Status: "completed"})
			time.Sleep(300 * time.Millisecond)
			want = append(want, "t3")
		}
		env.Shutdown(ctx)

		env2, _ := runtimeenv.New(runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{piAd}})
		_ = env2.Start(ctx)
		for _, id := range want {
			if err := r4RewindDry(t, env2, ref, id); err != nil {
				t.Errorf("newTurn=%v: turn %s lost after turns.jsonl could not be written at load: %v", newTurn, id, err)
			}
		}
		env2.Shutdown(ctx)
	}
}

// R5 #3, a faulted retry that attached, then its holder vanished (no exit
// frame, reconnects end at once, StopHolder confirms it gone): the session
// sleeps with the breaker for that holder dropped on disk, and waking it
// starts a clean holder with nothing armed.
func TestR5FaultedRetryThenHolderGoneSleepsUnarmed(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "runtime")
	base := newFakeHolderManager()
	holders := &failingStopHolderManager{fakeHolderManager: base}
	ad := &r5CheckpointOnAttachAdapter{fakeAdapter: newFakeAdapter(runtime.KindClaude)}
	cfg := runtimeenv.Config{HomeDir: tmp, StateDir: stateDir, Holders: holders, Adapters: []runtime.Adapter{ad},
		PersistInterval: 50 * time.Millisecond, ReconnectBackoff: []time.Duration{20 * time.Millisecond}}
	env1, _ := runtimeenv.New(cfg)
	_ = env1.Start(ctx)
	ref := r5StartSession(t, env1, tmp, "claude")
	h := base.latest()
	time.Sleep(150 * time.Millisecond)
	env1.Shutdown(ctx)
	r5ArmBreaker(t, stateDir)

	env2, _ := runtimeenv.New(cfg)
	_ = env2.Start(ctx)
	defer env2.Shutdown(ctx)
	if err := r5Send(env2, ref, "retry"); err != nil {
		t.Fatalf("faulted retry: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	holders.mu.Lock()
	holders.returnClosedOnCon = true
	holders.mu.Unlock()
	if err := base.detachLive(h.holderID); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	for {
		rec := readOnlySessionRecord(t, stateDir)
		if rec.Sleeping {
			if rec.Faulted {
				t.Fatalf("session asleep on no holder still marked faulted on disk: %+v", rec)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatalf("session did not go to sleep after its holder vanished: %+v", rec)
		case <-time.After(20 * time.Millisecond):
		}
	}
	holders.mu.Lock()
	holders.returnClosedOnCon = false
	holders.mu.Unlock()
	if err := r5Send(env2, ref, "wake"); err != nil {
		t.Fatalf("wake: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if rec := readOnlySessionRecord(t, stateDir); rec.Faulted || rec.Sleeping {
		t.Fatalf("woken session marked faulted (or still sleeping) on disk: %+v", rec)
	}
}
