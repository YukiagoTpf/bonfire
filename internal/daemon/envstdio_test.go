package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
)

// fakeExtraEnv is a second environment of an environment daemon: what the
// headless runtime beside a WSL herdr environment looks like to its parent.
type fakeExtraEnv struct {
	id    string
	mu    sync.Mutex
	reqs  []*pb.Envelope
	evs   []*pb.Envelope
	cards map[string]bool
	busy  atomic.Bool // has an open session
}

func (f *fakeExtraEnv) ID() string { return f.id }

func (f *fakeExtraEnv) Info() *pb.EnvInfo {
	return &pb.EnvInfo{EnvId: f.id, Name: f.id, Os: "linux", Arch: "amd64", Status: pb.EnvStatus_ENV_STATUS_ONLINE,
		HostKind: "runtime", FilesEnvId: "wsl:Ubuntu"}
}

func (f *fakeExtraEnv) Capabilities() []string {
	return []string{protocol.CapRuntime, protocol.CapLedger}
}

func (f *fakeExtraEnv) Attach(ctx context.Context, up Uplink, _ []*pb.ItemCursor) error {
	up.Notify(ctx, envUpdate(f.Info()))
	return up.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: f.id}}})
}

func (f *fakeExtraEnv) Detach(context.Context) {}

func (f *fakeExtraEnv) HandleRequest(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	if m := req.GetStartSession(); m != nil {
		return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{
			Ref: &pb.SessionRef{EnvId: m.EnvId, SessionId: "claude:headless"},
		}}}, nil
	}
	if q := req.GetCheckFolder(); q != nil {
		return &pb.Envelope{Body: &pb.Envelope_FolderCheck{FolderCheck: &pb.FolderCheck{Dir: q.Dir, RepoRoot: q.Dir, RepoKey: "local:m1:" + q.Dir}}}, nil
	}
	return &pb.Envelope{Body: &pb.Envelope_Ok{Ok: &pb.Ok{}}}, nil
}

func (f *fakeExtraEnv) HandleEvent(_ context.Context, ev *pb.Envelope) {
	f.mu.Lock()
	f.evs = append(f.evs, ev)
	f.mu.Unlock()
}

func (f *fakeExtraEnv) OwnsInteraction(id string) bool { return f.cards[id] }

func (f *fakeExtraEnv) Idle() bool { return !f.busy.Load() }

func (f *fakeExtraEnv) got(what func(*pb.Envelope) bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.reqs {
		if what(e) {
			return true
		}
	}
	for _, e := range f.evs {
		if what(e) {
			return true
		}
	}
	return false
}

func TestRuntimeEnvIDFor(t *testing.T) {
	cfg := &Config{}
	if id := RuntimeEnvIDFor("native", cfg); id != "runtime" {
		t.Fatalf("the machine's own runtime is %q", id)
	}
	if id := RuntimeEnvIDFor("wsl:Ubuntu", cfg); id != "wsl:Ubuntu:runtime" {
		t.Fatalf("a WSL environment's runtime is %q", id)
	}
	cfg.Runtime.EnvID = "runtime-lab"
	if id := RuntimeEnvIDFor("native", cfg); id != "runtime-lab" {
		t.Fatalf("a configured runtime is %q", id)
	}
	if id := RuntimeEnvIDFor("wsl:Ubuntu", cfg); id != "wsl:Ubuntu:runtime-lab" {
		t.Fatalf("a configured WSL runtime is %q", id)
	}
}

// An environment daemon's messages go to the environment they name; a
// card is answered where it was opened; a keepalive reaches both.
func TestEnvMuxRoutesByEnvironment(t *testing.T) {
	const primary, extra = "wsl:Ubuntu", "wsl:Ubuntu:runtime"
	a := &fakeExtraEnv{id: primary}
	b := &fakeExtraEnv{id: extra, cards: map[string]bool{"ix_b": true}}
	m := &envMux{primary: a, extra: b}
	ctx := context.Background()
	for _, req := range []*pb.Envelope{
		{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: extra}}},
		{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{EnvId: primary}}},
		{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix_b"}}},
		{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix_a"}}},
	} {
		if _, err := m.HandleRequest(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	for _, ev := range []*pb.Envelope{
		{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: extra}}},
		{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: &pb.EnvInfo{EnvId: extra}}}},
		{Body: &pb.Envelope_WatchLive{WatchLive: &pb.WatchLive{Session: &pb.SessionRef{EnvId: primary, SessionId: "claude:a"}}}},
		{Body: &pb.Envelope_TerminalKeepalive{TerminalKeepalive: &pb.TerminalKeepalive{Sessions: []*pb.SessionRef{{EnvId: extra, SessionId: "claude:b"}}}}},
	} {
		m.HandleEvent(ctx, ev)
	}
	for _, tc := range []struct {
		env           *fakeExtraEnv
		what          string
		ok            func(*pb.Envelope) bool
		want, wantNot bool
	}{
		{b, "start in the runtime", func(e *pb.Envelope) bool { return e.GetStartSession() != nil }, true, false},
		{b, "the herdr environment's launchers", func(e *pb.Envelope) bool { return e.GetListLaunchers() != nil }, false, true},
		{b, "its own card", func(e *pb.Envelope) bool { return e.GetResolveInteraction().GetInteractionId() == "ix_b" }, true, false},
		{b, "the herdr environment's card", func(e *pb.Envelope) bool { return e.GetResolveInteraction().GetInteractionId() == "ix_a" }, false, true},
		{b, "its sessions", func(e *pb.Envelope) bool { return e.GetSessionsReport() != nil }, true, false},
		{b, "its update", func(e *pb.Envelope) bool { return e.GetEnvUpdate() != nil }, true, false},
		{b, "a watch on a herdr session", func(e *pb.Envelope) bool { return e.GetWatchLive() != nil }, false, true},
		{b, "the keepalive", func(e *pb.Envelope) bool { return e.GetTerminalKeepalive() != nil }, true, false},
		{a, "the keepalive", func(e *pb.Envelope) bool { return e.GetTerminalKeepalive() != nil }, true, false},
	} {
		if got := tc.env.got(tc.ok); got != tc.want {
			t.Errorf("%s reached %s: %v", tc.what, tc.env.id, got)
		}
	}
	// A card the runtime does not own stays with the herdr environment.
	if a.got(func(e *pb.Envelope) bool { return e.GetResolveInteraction().GetInteractionId() == "ix_a" }) != true {
		t.Error("the herdr environment did not get its card")
	}
}

// A WSL environment daemon serves its headless runtime beside its herdr
// environment: the parent forwards both, and tells the hub when they sleep.
func TestWSLFollowWithRuntime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	home := t.TempDir()
	os.WriteFile(WSLList(home), []byte(`{"distros":["Ubuntu"]}`), 0o600)
	const id, rtID = "wsl:Ubuntu", "wsl:Ubuntu:runtime"

	child, _ := newChildStack(t, id)
	child.run(ctx)
	extra := &fakeExtraEnv{id: rtID, cards: map[string]bool{"ix_rt": true}}

	w := NewRemotes(home, true, &Config{}, nil)
	w.every = 20 * time.Millisecond
	w.running = func(context.Context) ([]string, error) { return []string{"Ubuntu"}, nil }
	var exit atomic.Value // func(): the child exits
	w.spawn = func(pctx context.Context, r *remoteEnv) (*envProcess, error) {
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		cctx, ccancel := context.WithCancel(pctx)
		exit.Store(ccancel)
		done := make(chan error, 1)
		go func() {
			done <- serveParent(cctx, child, extra, inR, outW, nil)
			outW.Close()
		}()
		return &envProcess{stdout: outR, stdin: inW, wait: func() error { err := <-done; ccancel(); return err }}, nil
	}

	native := newActionRig(t)
	link := &HubLink{native: &stack{env: native.env, ix: native.ix, actions: native.act, dialogs: NewScreenDialogs(native.env, native.ix, native.act, nil), live: NewLiveTails(native.env, nil)}, remotes: w, log: w.log}
	up := &recUplink{}
	w.attach(ctx, up, []*pb.ItemCursor{{EnvId: id, SessionId: "claude:s1"}, {EnvId: rtID, SessionId: "claude:h1"}})
	waitFor(t, "the runtime beside WSL reports", func() bool {
		return up.has(func(e *pb.Envelope) bool {
			info := e.GetEnvUpdate().GetEnv()
			return info.GetEnvId() == rtID && info.GetStatus() == pb.EnvStatus_ENV_STATUS_ONLINE && info.GetFilesEnvId() == id
		})
	})

	// Requests reach the environment they name.
	reply, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: rtID, Cwd: "/home/me/proj", Launcher: "claude"}}})
	if err != nil || reply.GetSessionSummary().GetRef().GetSessionId() != "claude:headless" {
		t.Fatalf("start in the WSL runtime: %v, %v", reply, err)
	}
	if _, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{EnvId: id}}}); err != nil {
		t.Fatalf("launchers of the WSL environment: %v", err)
	}
	r := w.route(rtID)
	if r == nil || r.id != id || !r.owns(rtID) || r.owns("native") {
		t.Fatal("the runtime is not routed to the daemon that serves it")
	}
	r.notify(ctx, &pb.Envelope{Body: &pb.Envelope_WatchLive{WatchLive: &pb.WatchLive{Session: &pb.SessionRef{EnvId: rtID, SessionId: "claude:h1"}, On: true}}})
	waitFor(t, "the runtime gets its watch", func() bool {
		return extra.got(func(e *pb.Envelope) bool { return e.GetWatchLive().GetSession().GetEnvId() == rtID })
	})
	// Its cards are answered there, and its reports reach the hub.
	r.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{EnvId: rtID, Interaction: &pb.Interaction{Id: "ix_rt"}}}})
	if link.remoteFor(&pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix_rt"}}}) != r {
		t.Fatal("the runtime's card went elsewhere")
	}
	r.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: rtID, Sessions: []*pb.DaemonSession{{SessionId: "claude:h1"}}}}})
	r.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: "native"}}})
	waitFor(t, "the runtime's sessions reach the hub", func() bool {
		return up.has(func(e *pb.Envelope) bool {
			return e.GetSessionsReport().GetEnvId() == rtID && len(e.GetSessionsReport().GetSessions()) == 1
		})
	})
	if up.has(func(e *pb.Envelope) bool { return e.GetSessionsReport().GetEnvId() == "native" }) {
		t.Fatal("a WSL daemon reported for the native environment")
	}

	// It ends: both environments sleep, the runtime still on the same
	// filesystem, and its card is closed.
	exit.Load().(context.CancelFunc)()
	waitFor(t, "asleep", func() bool {
		return up.has(func(e *pb.Envelope) bool {
			info := e.GetEnvUpdate().GetEnv()
			return info.GetEnvId() == rtID && info.GetStatus() == pb.EnvStatus_ENV_STATUS_SLEEPING && info.GetFilesEnvId() == id
		}) && up.has(func(e *pb.Envelope) bool {
			return e.GetSessionsReport().GetEnvId() == rtID && len(e.GetSessionsReport().GetSessions()) == 0
		}) && up.has(func(e *pb.Envelope) bool {
			return e.GetInteractionClosed().GetInteractionId() == "ix_rt" && e.GetInteractionClosed().GetEnvId() == rtID
		})
	})
	if _, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: rtID}}}); protocol.CodeOf(err) != protocol.CodeEnvOffline {
		t.Fatalf("asleep: %v", err)
	}
	w.detach(ctx)
}

// downHost is herdr that is not running.
type downHost struct{ *fakeHost }

func (h *downHost) Ping(context.Context) (*herdr.Pong, error) {
	return nil, errors.New("herdr is down")
}

func (h *downHost) Snapshot(context.Context) (*herdr.Snapshot, error) {
	return nil, errors.New("herdr is down")
}

func (h *downHost) Watch(context.Context, []herdr.Subscription) (<-chan herdr.Event, error) {
	return nil, errors.New("herdr is down")
}

// idleStack is an environment daemon.s herdr side with herdr down and no
// terminal session: nothing keeps it up.
func idleStack(t *testing.T, ctx context.Context) *stack {
	t.Helper()
	cfg, _, _ := claudeSetup(t, 0)
	ad := []agent.Adapter{&claude.Adapter{ConfigDir: cfg}}
	env := NewEnv("wsl:Ubuntu", &downHost{newFakeHost()}, ad, nil)
	ix := NewInteractions(env, ad, nil)
	act := NewActions(env, &Config{Launchers: DefaultLaunchers()}, ad, t.TempDir(), "bonfire hook", nil)
	st := &stack{env: env, ix: ix, actions: act, dialogs: NewScreenDialogs(env, ix, act, nil), live: NewLiveTails(env, nil)}
	go env.Run(ctx)
	return st
}

// helloParent is the other end of an environment daemon.s stdio: it only
// has to welcome it, and says when the daemon first reports.
type helloParent struct{ ready chan struct{} }

func (helloParent) HandleRequest(context.Context, *pb.Envelope) (*pb.Envelope, error) {
	return &pb.Envelope{Body: &pb.Envelope_DaemonWelcome{DaemonWelcome: &pb.DaemonWelcome{}}}, nil
}

func (p helloParent) HandleEvent(context.Context, *pb.Envelope) {
	select {
	case p.ready <- struct{}{}:
	default:
	}
}

// An open headless session keeps the environment daemon up, idle or not;
// with nothing open it still lets the distribution sleep.
func TestEnvDaemonStaysForOpenHeadlessSessions(t *testing.T) {
	every, after := idleCheckEvery, idleExitAfter
	idleCheckEvery, idleExitAfter = 20*time.Millisecond, 80*time.Millisecond
	t.Cleanup(func() { idleCheckEvery, idleExitAfter = every, after })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := idleStack(t, ctx)
	rt := &fakeExtraEnv{id: "wsl:Ubuntu:runtime"}
	rt.busy.Store(true)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- serveParent(ctx, st, rt, inR, outW, nil)
		outW.Close()
	}()
	ready := make(chan struct{}, 1)
	parent := protocol.NewConn(protocol.NewStream(outR, inW, inW), helloParent{ready: ready}, nil)
	go parent.Run(ctx)
	defer parent.Close("bye")
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the environment daemon ended: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("the environment daemon never reported")
	}
	select {
	case err := <-done:
		t.Fatalf("exited with an open headless session: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	rt.busy.Store(false)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("did not exit with nothing open")
	}
}

// A folder checked in the runtime environment is watched for commits, as
// one checked in the herdr environment is.
func TestEnvMuxWatchesRuntimeCheckouts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ledger-git.json")
	m := &envMux{primary: &fakeExtraEnv{id: "wsl:Ubuntu"}, extra: &fakeExtraEnv{id: "wsl:Ubuntu:runtime"}, ledger: repogit.NewTracker(file, nil)}
	if _, err := m.HandleRequest(context.Background(), &pb.Envelope{Body: &pb.Envelope_CheckFolder{CheckFolder: &pb.CheckFolder{EnvId: "wsl:Ubuntu:runtime", Dir: "/home/me/proj"}}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), `"Env":"wsl:Ubuntu:runtime"`) || !strings.Contains(string(data), `"/home/me/proj"`) {
		t.Fatalf("git cursor file: %s, %v", data, err)
	}
}

// An environment daemon's second environment belongs to it: it cannot
// answer for an environment of the machine itself.
func TestRemoteEnvExtraMustBelongToIt(t *testing.T) {
	ctx := context.Background()
	r := &remoteEnv{id: "wsl:Ubuntu", w: &Remotes{log: slog.Default()}, ixs: map[string]string{}}
	hello := &pb.DaemonHello{ProtocolVersion: protocol.Version, Envs: []*pb.EnvInfo{
		{EnvId: "wsl:Ubuntu"}, {EnvId: "wsl:Ubuntu:runtime"}, {EnvId: "native"}, {EnvId: "runtime"},
	}}
	if _, err := r.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: hello}}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"wsl:Ubuntu": true, "wsl:Ubuntu:runtime": true, "native": false, "runtime": false} {
		if got := r.owns(id); got != want {
			t.Errorf("owns %s = %v", id, got)
		}
	}
	// What the daemon reports later replaces what it said in its hello.
	r.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_EnvUpdate{EnvUpdate: &pb.EnvUpdate{Env: &pb.EnvInfo{EnvId: "wsl:Ubuntu:runtime", Name: "Headless"}}}})
	r.mu.Lock()
	info := r.extra["wsl:Ubuntu:runtime"]
	r.mu.Unlock()
	if info.GetName() != "Headless" {
		t.Fatalf("remembered %v", info)
	}
}
