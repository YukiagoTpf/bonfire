package runtimeenv

import (
	"context"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

type n12FakeRunner struct {
	ref      runtime.SessionRef
	holderID string
	caps     runtime.Caps
	events   chan runtime.Event
}

func (r *n12FakeRunner) Ref() runtime.SessionRef      { return r.ref }
func (r *n12FakeRunner) HolderID() string             { return r.holderID }
func (r *n12FakeRunner) Caps() runtime.Caps           { return r.caps }
func (r *n12FakeRunner) Events() <-chan runtime.Event { return r.events }
func (r *n12FakeRunner) Send(context.Context, runtime.TurnInput) (*runtime.SendResult, error) {
	return &runtime.SendResult{}, nil
}
func (r *n12FakeRunner) Interrupt(context.Context) (*runtime.InterruptResult, error) {
	return &runtime.InterruptResult{}, nil
}
func (r *n12FakeRunner) Respond(context.Context, string, runtime.Resolution) error { return nil }
func (r *n12FakeRunner) QueueAction(context.Context, runtime.QueueActionReq) (*runtime.QueueActionResult, error) {
	return nil, runtime.ErrUnsupported
}
func (r *n12FakeRunner) Reconfigure(context.Context, runtime.SessionOptions) (*runtime.ReconfigureResult, error) {
	return &runtime.ReconfigureResult{}, nil
}
func (r *n12FakeRunner) Compact(context.Context, string) error { return runtime.ErrUnsupported }
func (r *n12FakeRunner) Rewind(context.Context, runtime.RewindReq) (*runtime.RewindResult, error) {
	return nil, runtime.ErrUnsupported
}
func (r *n12FakeRunner) Fork(context.Context, runtime.TurnRef) (runtime.SessionRef, error) {
	return runtime.SessionRef{}, runtime.ErrUnsupported
}
func (r *n12FakeRunner) SideQuestion(context.Context, runtime.SideQuestionReq) (*runtime.SideQuestionResult, error) {
	return nil, runtime.ErrUnsupported
}
func (r *n12FakeRunner) StopTask(context.Context, runtime.StopTaskReq) error {
	return runtime.ErrUnsupported
}
func (r *n12FakeRunner) Models(context.Context) ([]runtime.Model, error)     { return nil, nil }
func (r *n12FakeRunner) Commands(context.Context) ([]runtime.Command, error) { return nil, nil }
func (r *n12FakeRunner) State() runtime.RunnerState {
	return runtime.RunnerState{Ref: r.ref, HolderID: r.holderID}
}
func (r *n12FakeRunner) BackgroundTasks(context.Context) ([]runtime.BackgroundTask, error) {
	return nil, nil
}
func (r *n12FakeRunner) CanIdleRelease() (bool, string)    { return false, "" }
func (r *n12FakeRunner) Close(context.Context, bool) error { return nil }

type n12Adapter struct {
	runners []*n12FakeRunner
}

func (a *n12Adapter) Kind() runtime.Kind { return runtime.KindClaude }
func (a *n12Adapter) MinVersion() string { return "1.0.0" }
func (a *n12Adapter) Caps() runtime.Caps { return runtime.Caps{Resume: true} }
func (a *n12Adapter) Probe(context.Context, runtime.Host, runtime.LauncherConfig) (runtime.ProbeResult, error) {
	return runtime.ProbeResult{Found: true, OK: true}, nil
}
func (a *n12Adapter) Models(context.Context, runtime.Host, runtime.ProbeScope) ([]runtime.Model, error) {
	return nil, nil
}
func (a *n12Adapter) Commands(context.Context, runtime.Host, runtime.ProbeScope) ([]runtime.Command, error) {
	return nil, nil
}
func (a *n12Adapter) ListSessions(context.Context, runtime.Host, runtime.SessionFilter) ([]runtime.NativeSession, error) {
	return nil, nil
}
func (a *n12Adapter) ReadHistory(context.Context, runtime.Host, runtime.SessionRef, string, string) (*runtime.HistoryBatch, error) {
	return nil, runtime.ErrUnsupported
}
func (a *n12Adapter) Open(context.Context, runtime.Host, runtime.OpenReq) (runtime.Runner, error) {
	r := &n12FakeRunner{
		ref:      runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "nat-n12"},
		holderID: "h-n12-dup",
		caps:     runtime.Caps{Resume: true},
		events:   make(chan runtime.Event, 4),
	}
	a.runners = append(a.runners, r)
	return r, nil
}
func (a *n12Adapter) Attach(_ context.Context, _ runtime.Host, _ runtime.Transport, st runtime.RunnerState) (runtime.Runner, error) {
	r := &n12FakeRunner{
		ref:      st.Ref,
		holderID: st.HolderID,
		caps:     runtime.Caps{Resume: true},
		events:   make(chan runtime.Event, 4),
	}
	a.runners = append(a.runners, r)
	return r, nil
}
func (a *n12Adapter) closeAll() {
	for _, r := range a.runners {
		close(r.events)
	}
	a.runners = nil
}

type n12HolderMgr struct {
	tr *runtimetest.ReplayTransport
}

func (m *n12HolderMgr) Spawn(context.Context, string, runtime.LaunchSpec) (runtime.SpawnResult, error) {
	return runtime.SpawnResult{Transport: runtimetest.NewManualTransport(), HolderID: "h-spawn"}, nil
}
func (m *n12HolderMgr) Connect(context.Context, string, uint64) (runtime.Transport, error) {
	return m.tr, nil
}
func (m *n12HolderMgr) Scan(context.Context) ([]SurvivingHolder, error) { return nil, nil }
func (m *n12HolderMgr) Cleanup(context.Context, string) error           { return nil }

// Kills N12-reattach-no-activeNative: reattachSessionLocked MUST re-claim
// e.activeNative[s.ref.SessionID()] so StartSession(resume) is rejected by Rule 3.
func TestR4MutationReattachRestoresActiveNative(t *testing.T) {
	ctx := context.Background()
	tr := runtimetest.NewManualTransport()
	ad := &n12Adapter{}
	env, err := New(Config{
		HomeDir:  t.TempDir(),
		StateDir: t.TempDir(),
		Holders:  &n12HolderMgr{tr: tr},
		Adapters: []runtime.Adapter{ad},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ad.closeAll()
		sctx, scancel := context.WithTimeout(ctx, 2*time.Second)
		defer scancel()
		env.Shutdown(sctx)
	}()

	ref := runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "nat-n12"}
	s := &rtSession{
		key:          "s_n12",
		id:           ref.SessionID(),
		ref:          ref,
		adapter:      ad,
		launcher:     runtime.LauncherConfig{Name: "claude", Agent: runtime.KindClaude},
		cwd:          t.TempDir(),
		holderID:     "h-n12",
		caps:         runtime.Caps{Resume: true},
		attachFailed: true,
		bgTasks:      map[string]runtime.BackgroundTask{},
		turnByID:     map[string]int{},
	}
	env.mu.Lock()
	env.sessions[s.id] = s
	env.byKey[s.key] = s
	// Deliberately leave env.activeNative[s.id] unset prior to reattach!
	env.mu.Unlock()

	s.sendMu.Lock()
	rerr := env.reattachSessionLocked(ctx, s, false)
	s.sendMu.Unlock()
	if rerr != nil {
		t.Fatalf("reattachSessionLocked: %v", rerr)
	}

	_, err = env.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
			EnvId:                "runtime",
			Cwd:                  t.TempDir(),
			Launcher:             "claude",
			ResumeAgentSessionId: ref.SessionID(),
		}},
	})
	if protocol.CodeOf(err) != protocol.CodeRefused {
		t.Fatalf("N12 violated: StartSession(resume) succeeded after reattach (activeNative not reserved): err=%v", err)
	}
}
