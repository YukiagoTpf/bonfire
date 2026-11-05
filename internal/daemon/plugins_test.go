package daemon

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// fakePlugin plays a plugin (docs/protocol.md §11.11): it says hello,
// reports its environment and one session, and records the requests it
// gets.
type fakePlugin struct {
	id string
	// A board it reports, and whether its hello announces one.
	board    *pb.Board
	announce bool
	// Reported as the environment's host_version.
	note string

	mu      sync.Mutex
	got     []*pb.Envelope
	cursors []*pb.ItemCursor
}

func (f *fakePlugin) HandleRequest(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	f.mu.Lock()
	f.got = append(f.got, req)
	f.mu.Unlock()
	switch req.Body.(type) {
	case *pb.Envelope_SendMessage:
		return &pb.Envelope{Body: &pb.Envelope_SendResult{SendResult: &pb.SendResult{}}}, nil
	case *pb.Envelope_StartSession:
		return &pb.Envelope{Body: &pb.Envelope_SessionSummary{SessionSummary: &pb.SessionSummary{}}}, nil
	case *pb.Envelope_Interrupt, *pb.Envelope_ResolveInteraction, *pb.Envelope_MoveCard:
		return nil, nil
	}
	return nil, protocol.Errorf(protocol.CodeUnsupported, "unsupported request")
}

func (f *fakePlugin) HandleEvent(context.Context, *pb.Envelope) {}

// requests lists the kinds of request the plugin got.
func (f *fakePlugin) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.got {
		out = append(out, fmt.Sprintf("%T", r.Body))
	}
	return out
}

// serve speaks for the plugin over r and w until the daemon goes away.
func (f *fakePlugin) serve(ctx context.Context, r io.Reader, w io.Writer) error {
	conn := protocol.NewConn(protocol.NewStream(r, w, nil), f, nil)
	runErr := make(chan error, 1)
	go func() { runErr <- conn.Run(ctx) }()
	defer conn.Close("bye")
	hello := &pb.DaemonHello{ProtocolVersion: protocol.Version, DaemonVersion: "fake 1", Envs: []*pb.EnvInfo{{EnvId: f.id}}}
	caps, column := []string{protocol.EnvCapSend, protocol.EnvCapInterrupt}, ""
	if f.board != nil {
		caps, column = append(caps, protocol.EnvCapBoard), f.board.GetColumns()[0].GetId()
	}
	if f.announce {
		hello.Capabilities = []string{protocol.CapBoard}
	}
	reply, err := conn.Call(ctx, &pb.Envelope{Body: &pb.Envelope_DaemonHello{DaemonHello: hello}})
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.cursors = reply.GetDaemonWelcome().GetCursors()
	f.mu.Unlock()
	conn.Notify(ctx, envUpdate(&pb.EnvInfo{EnvId: f.id, Name: "Echo", HostKind: "echo", HostVersion: f.note,
		Status: pb.EnvStatus_ENV_STATUS_ONLINE, Caps: caps, Board: f.board}))
	conn.Notify(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{
		EnvId: f.id, Sessions: []*pb.DaemonSession{{SessionId: "echo:1", Agent: "echo", Title: "hello", BoardColumn: column}}}}})
	select {
	case <-runErr:
	case <-ctx.Done():
	}
	return nil
}

func TestPluginEnv(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const id = "plugin:echo"
	cfg := &Config{Plugins: []Plugin{
		{Name: "echo", Title: "Echo", Command: []string{"echo-plugin"}},
		{Name: "Echo Two", Command: []string{"x"}}, // bad name
		{Name: "echo", Command: []string{"again"}}, // named twice
		{Name: "none"}, // no command
	}}
	w := NewRemotes(t.TempDir(), false, cfg, nil)
	if len(w.plugins) != 1 {
		t.Fatalf("plugins %v", w.plugins)
	}
	w.every = 20 * time.Millisecond
	w.running = func(context.Context) ([]string, error) { t.Error("asked WSL without distributions"); return nil, nil }
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	w.now = func() time.Time { return time.Unix(0, clock.Load()) }

	plugin := &fakePlugin{id: id}
	var spawned atomic.Int32
	var exit atomic.Value // func(): the current plugin exits on its own
	w.spawn = func(pctx context.Context, r *remoteEnv) (*envProcess, error) {
		if r.plugin == nil || r.plugin.Name != "echo" || r.id != id {
			t.Errorf("spawned %v as %s", r.plugin, r.id)
		}
		spawned.Add(1)
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		cctx, ccancel := context.WithCancel(pctx)
		exit.Store(ccancel)
		done := make(chan error, 1)
		go func() {
			done <- plugin.serve(cctx, inR, outW)
			outW.Close()
		}()
		return &envProcess{stdout: outR, stdin: inW, wait: func() error { err := <-done; ccancel(); return err }}, nil
	}

	native := newActionRig(t)
	link := &HubLink{native: &stack{env: native.env, ix: native.ix, actions: native.act, dialogs: NewScreenDialogs(native.env, native.ix, native.act, nil), live: NewLiveTails(native.env, nil)}, remotes: w, log: w.log}
	if infos := w.infos(); len(infos) != 1 || infos[0].EnvId != id || infos[0].Name != "Echo" || infos[0].HostKind != "plugin" || infos[0].Status != pb.EnvStatus_ENV_STATUS_SLEEPING {
		t.Fatalf("hello envs %v", infos)
	}

	up := &recUplink{}
	w.attach(ctx, up, []*pb.ItemCursor{{EnvId: id, SessionId: "echo:1", Cursor: "7"}, {EnvId: "native", SessionId: "x"}})
	waitFor(t, "the plugin reports", func() bool {
		return up.has(func(e *pb.Envelope) bool {
			env := e.GetEnvUpdate().GetEnv()
			return env.GetEnvId() == id && env.GetStatus() == pb.EnvStatus_ENV_STATUS_ONLINE && slices.Contains(env.GetCaps(), protocol.EnvCapSend)
		}) && up.has(func(e *pb.Envelope) bool {
			return e.GetSessionsReport().GetEnvId() == id && len(e.GetSessionsReport().GetSessions()) == 1
		})
	})
	plugin.mu.Lock()
	cursors := plugin.cursors
	plugin.mu.Unlock()
	if len(cursors) != 1 || cursors[0].GetCursor() != "7" {
		t.Fatalf("the plugin got cursors %v", cursors)
	}

	// Requests for its environment reach it; this machine's policy comes
	// first.
	ref := &pb.SessionRef{EnvId: id, SessionId: "echo:1"}
	send := &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: "hi"}}}
	if reply, err := link.HandleRequest(ctx, send); err != nil || reply.GetSendResult() == nil {
		t.Fatalf("send: %v, %v", reply, err)
	}
	w.policy = Policy{DisableSend: true, DisableStartSession: true}
	if _, err := link.HandleRequest(ctx, send); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("send with sending disabled: %v", err)
	}
	start := &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{EnvId: id, Launcher: "echo"}}}
	if _, err := link.HandleRequest(ctx, start); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("start with starting disabled: %v", err)
	}
	if _, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_Interrupt{Interrupt: &pb.Interrupt{Session: ref}}}); err != nil {
		t.Fatalf("interrupt with sending disabled: %v", err)
	}
	w.policy = Policy{AllowedDirs: []string{"/home/me/work"}}
	start.GetStartSession().Cwd = "/etc"
	if _, err := link.HandleRequest(ctx, start); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("start outside the allowed directories: %v", err)
	}
	start.GetStartSession().Cwd = ""
	if _, err := link.HandleRequest(ctx, start); err != nil {
		t.Fatalf("start without a directory: %v", err)
	}
	if got, want := plugin.requests(), []string{"*bonfirev1.Envelope_SendMessage", "*bonfirev1.Envelope_Interrupt", "*bonfirev1.Envelope_StartSession"}; !slices.Equal(got, want) {
		t.Fatalf("the plugin got %v, want %v", got, want)
	}
	if len(native.host.sentLog()) != 0 {
		t.Fatalf("the native environment was typed into: %v", native.host.sentLog())
	}

	// Its cards are answered there; it cannot report for another
	// environment, or for none.
	r := w.route(id)
	r.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{EnvId: id, Interaction: &pb.Interaction{Id: "ix_p"}}}})
	if link.remoteFor(&pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix_p"}}}) != r {
		t.Fatal("the card's environment is not known")
	}
	r.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: "native"}}})
	r.HandleEvent(ctx, envUpdate(&pb.EnvInfo{EnvId: "native"}))
	r.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_InputIdle{InputIdle: &pb.InputIdle{Known: true}}})
	if up.has(func(e *pb.Envelope) bool {
		return e.GetSessionsReport().GetEnvId() == "native" || e.GetEnvUpdate().GetEnv().GetEnvId() == "native" || e.GetInputIdle() != nil
	}) {
		t.Fatal("a plugin reported for something not its own")
	}

	// It exits on its own: asleep, its sessions and cards gone, and no new
	// one until the rest is over.
	exit.Load().(context.CancelFunc)()
	waitFor(t, "asleep", func() bool {
		return up.has(func(e *pb.Envelope) bool {
			return e.GetEnvUpdate().GetEnv().GetEnvId() == id && e.GetEnvUpdate().GetEnv().GetStatus() == pb.EnvStatus_ENV_STATUS_SLEEPING
		}) && up.has(func(e *pb.Envelope) bool {
			return e.GetSessionsReport() != nil && e.GetSessionsReport().GetEnvId() == id && len(e.GetSessionsReport().GetSessions()) == 0
		}) && up.has(func(e *pb.Envelope) bool { return e.GetInteractionClosed().GetInteractionId() == "ix_p" })
	})
	if _, err := link.HandleRequest(ctx, send); protocol.CodeOf(err) != protocol.CodeEnvOffline {
		t.Fatalf("asleep: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if n := spawned.Load(); n != 1 {
		t.Fatalf("restarted during the rest: %d", n)
	}
	clock.Add(int64(remoteIdleRest + time.Second))
	waitFor(t, "started again", func() bool { return spawned.Load() == 2 })
	w.detach(ctx)
}

// TestSpawnPlugin runs a real plugin process: this test binary, playing
// one in TestHelperPlugin.
func TestSpawnPlugin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	home := t.TempDir()
	cfg := &Config{Plugins: []Plugin{{
		Name:    "helper",
		Command: []string{os.Args[0], "-test.run=^TestHelperPlugin$"},
		Env:     map[string]string{"BONFIRE_TEST_PLUGIN": "1", "BONFIRE_ENV_ID": "plugin:spoofed"},
	}}}
	w := NewRemotes(home, false, cfg, nil)
	w.every = 20 * time.Millisecond
	up := &recUplink{}
	w.attach(ctx, up, nil)
	defer w.detach(ctx)
	dir := PluginDir(home, "helper")
	waitFor(t, "the plugin reports", func() bool {
		return up.has(func(e *pb.Envelope) bool {
			env := e.GetEnvUpdate().GetEnv()
			return env.GetEnvId() == "plugin:helper" && env.GetStatus() == pb.EnvStatus_ENV_STATUS_ONLINE && env.GetHostVersion() == dir
		})
	})
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("plugin directory: %v, %v", fi, err)
		}
	}
}

// TestHelperPlugin is the plugin TestSpawnPlugin runs.
func TestHelperPlugin(t *testing.T) {
	if os.Getenv("BONFIRE_TEST_PLUGIN") != "1" {
		t.Skip("run by TestSpawnPlugin")
	}
	wd, _ := os.Getwd()
	dir := os.Getenv("BONFIRE_PLUGIN_DIR")
	note := dir
	// Getwd resolves symlinks (macOS's /var is /private/var); compare the
	// directories themselves.
	if !sameDir(wd, dir) {
		note = "ran in " + wd
	}
	fmt.Fprintln(os.Stderr, "helper plugin up")
	(&fakePlugin{id: os.Getenv("BONFIRE_ENV_ID"), note: note}).serve(context.Background(), os.Stdin, os.Stdout)
	// Leave before the test framework writes to stdout.
	os.Exit(0)
}

func TestPluginCheck(t *testing.T) {
	for name, ok := range map[string]bool{"echo": true, "my-tracker2": true, "": false, "Echo": false, "-x": false, "a b": false, "a:b": false} {
		if err := (Plugin{Name: name, Command: []string{"x"}}).check(); (err == nil) != ok {
			t.Errorf("%q: %v", name, err)
		}
	}
}

// sameDir reports whether a and b are the same directory, symlinks
// resolved.
func sameDir(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// TestPluginBoard: a plugin's board reaches the hub when its hello
// announces it, and so do moves of its cards (docs/protocol.md §11.11).
func TestPluginBoard(t *testing.T) {
	board := &pb.Board{Columns: []*pb.BoardColumn{{Id: "todo", Name: "待处理", Droppable: true}, {Id: "done", Name: "完成", Terminal: true}}}
	for _, announce := range []bool{true, false} {
		t.Run(fmt.Sprint("announce=", announce), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			const id = "plugin:echo"
			w := NewRemotes(t.TempDir(), false, &Config{Plugins: []Plugin{{Name: "echo", Command: []string{"echo-plugin"}}}}, nil)
			w.every = 20 * time.Millisecond
			plugin := &fakePlugin{id: id, board: board, announce: announce}
			w.spawn = func(pctx context.Context, r *remoteEnv) (*envProcess, error) {
				inR, inW := io.Pipe()
				outR, outW := io.Pipe()
				cctx, ccancel := context.WithCancel(pctx)
				done := make(chan error, 1)
				go func() {
					done <- plugin.serve(cctx, inR, outW)
					outW.Close()
				}()
				return &envProcess{stdout: outR, stdin: inW, wait: func() error { err := <-done; ccancel(); return err }}, nil
			}
			native := newActionRig(t)
			link := &HubLink{native: &stack{env: native.env, ix: native.ix, actions: native.act, dialogs: NewScreenDialogs(native.env, native.ix, native.act, nil), live: NewLiveTails(native.env, nil)}, remotes: w, log: w.log}
			up := &recUplink{}
			w.attach(ctx, up, nil)
			defer w.detach(ctx)
			waitFor(t, "the plugin reports", func() bool {
				return up.has(func(e *pb.Envelope) bool { return len(e.GetSessionsReport().GetSessions()) == 1 })
			})
			var env *pb.EnvInfo
			var column string
			up.mu.Lock()
			for _, e := range up.evs {
				if u := e.GetEnvUpdate().GetEnv(); u.GetStatus() == pb.EnvStatus_ENV_STATUS_ONLINE {
					env = u
				}
				if s := e.GetSessionsReport().GetSessions(); len(s) == 1 {
					column = s[0].GetBoardColumn()
				}
			}
			up.mu.Unlock()
			shown := env.GetBoard() != nil || slices.Contains(env.GetCaps(), protocol.EnvCapBoard) || column != ""
			if shown != announce || announce && (len(env.GetBoard().GetColumns()) != 2 || column != "todo") {
				t.Fatalf("env %v, column %q", env, column)
			}

			move := &pb.Envelope{Body: &pb.Envelope_MoveCard{MoveCard: &pb.MoveCard{Session: &pb.SessionRef{EnvId: id, SessionId: "echo:1"}, Column: "todo"}}}
			_, err := link.HandleRequest(ctx, move)
			if !announce {
				if protocol.CodeOf(err) != protocol.CodeUnsupported {
					t.Fatalf("move without a board: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("move: %v", err)
			}
			w.policy = Policy{DisableSend: true}
			if _, err := link.HandleRequest(ctx, move); protocol.CodeOf(err) != protocol.CodeForbidden {
				t.Fatalf("move with sending disabled: %v", err)
			}
			if got := plugin.requests(); !slices.Equal(got, []string{"*bonfirev1.Envelope_MoveCard"}) {
				t.Fatalf("the plugin got %v", got)
			}
		})
	}
}
