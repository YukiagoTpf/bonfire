package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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
)

// recUplink records what reaches the hub.
type recUplink struct {
	mu  sync.Mutex
	evs []*pb.Envelope
}

func (u *recUplink) Notify(_ context.Context, ev *pb.Envelope) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.evs = append(u.evs, ev)
	return nil
}

func (u *recUplink) has(f func(*pb.Envelope) bool) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.ContainsFunc(u.evs, f)
}

// newChildStack is the environment a bonfire inside WSL would serve.
func newChildStack(t *testing.T, id string) (*stack, *fakeHost) {
	t.Helper()
	cfg, _, _ := claudeSetup(t, 0)
	host := newFakeHost()
	host.snap = herdr.Snapshot{
		Workspaces: []herdr.Workspace{{WorkspaceID: "w1", Label: "proj"}},
		Tabs:       []herdr.Tab{{TabID: "w1:t1", Label: "1"}},
		Panes: []herdr.Pane{{PaneID: "w1:p1", WorkspaceID: "w1", TabID: "w1:t1", Agent: "claude",
			AgentStatus: herdr.StatusWorking, Cwd: "/home/me/proj"}},
	}
	host.procs["w1:p1"] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 4242, Argv0: "claude", Argv: []string{"claude"}}}}
	ad := []agent.Adapter{&claude.Adapter{ConfigDir: cfg}}
	env := NewEnv(id, host, ad, nil)
	ix := NewInteractions(env, ad, nil)
	act := NewActions(env, &Config{Launchers: DefaultLaunchers()}, ad, t.TempDir(), "bonfire hook", nil)
	return &stack{env: env, ix: ix, actions: act, dialogs: NewScreenDialogs(env, ix, act, nil), live: NewLiveTails(env, nil)}, host
}

func TestWSLFollow(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	home := t.TempDir()
	os.WriteFile(WSLList(home), []byte(`{"distros":["Ubuntu"]}`), 0o600)
	const id = "wsl:Ubuntu"

	child, childHost := newChildStack(t, id)
	child.actions.cfg.Policy.AllowedDirs = []string{home}
	child.run(ctx)

	// wsl.exe, played by pipes and serveParent.
	var spawned atomic.Int32
	var exit atomic.Value // func(): the current child exits on its own
	w := NewRemotes(home, true, &Config{}, nil)
	w.every = 20 * time.Millisecond
	w.running = func(context.Context) ([]string, error) { return []string{"Ubuntu"}, nil }
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	w.now = func() time.Time { return time.Unix(0, clock.Load()) }
	w.spawn = func(pctx context.Context, r *remoteEnv) (*envProcess, error) {
		if r.distro != "Ubuntu" || r.id != id {
			t.Errorf("spawned %s as %s", r.distro, r.id)
		}
		spawned.Add(1)
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		cctx, ccancel := context.WithCancel(pctx)
		exit.Store(ccancel)
		done := make(chan error, 1)
		go func() {
			done <- serveParent(cctx, child, nil, inR, outW, nil)
			outW.Close()
		}()
		return &envProcess{stdout: outR, stdin: inW, wait: func() error { err := <-done; ccancel(); return err }}, nil
	}

	native := newActionRig(t)
	native.cfg.Policy.AllowedDirs = []string{t.TempDir()}
	link := &HubLink{native: &stack{env: native.env, ix: native.ix, actions: native.act, dialogs: NewScreenDialogs(native.env, native.ix, native.act, nil), live: NewLiveTails(native.env, nil)}, remotes: w, log: w.log}
	if infos := w.infos(); len(infos) != 1 || infos[0].EnvId != id || infos[0].Status != pb.EnvStatus_ENV_STATUS_SLEEPING {
		t.Fatalf("hello envs %v", infos)
	}

	up := &recUplink{}
	w.attach(ctx, up, []*pb.ItemCursor{{EnvId: id, SessionId: "claude:s1"}, {EnvId: "native", SessionId: "x"}})
	waitFor(t, "the WSL environment reports", func() bool {
		return up.has(func(e *pb.Envelope) bool {
			return e.GetEnvUpdate().GetEnv().GetEnvId() == id && e.GetEnvUpdate().GetEnv().GetStatus() == pb.EnvStatus_ENV_STATUS_ONLINE
		}) && up.has(func(e *pb.Envelope) bool {
			return e.GetSessionsReport().GetEnvId() == id && len(e.GetSessionsReport().GetSessions()) == 1
		})
	})

	// Requests go to the environment they name, by env_id or session.
	if !up.has(func(e *pb.Envelope) bool {
		info := e.GetEnvUpdate().GetEnv()
		return info.GetEnvId() == id && slices.Contains(info.GetCaps(), protocol.EnvCapFolders)
	}) {
		t.Error("WSL did not advertise folder browsing")
	}
	dir := filepath.Join(home, "child")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	browsed, err := link.HandleRequest(ctx, browseRequest(id, home+string(filepath.Separator)))
	if got := browsed.GetFolderList().GetFolders(); err != nil || len(got) != 1 || got[0].Path != dir {
		t.Errorf("WSL folder completion: %v, %v", got, err)
	}
	checked, err := link.HandleRequest(ctx, checkRequest(id, dir))
	if err != nil || checked.GetFolderCheck().GetDir() != dir {
		t.Errorf("WSL folder check: %v, %v", checked, err)
	}
	reply, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{EnvId: id}}})
	if err != nil || len(reply.GetLauncherList().GetLaunchers()) == 0 {
		t.Fatalf("launchers: %v, %v", reply, err)
	}
	ref := &pb.SessionRef{EnvId: id, SessionId: "claude:s1"}
	if _, err := link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_SendKeys{SendKeys: &pb.SendKeys{Session: ref, Keys: []string{"esc"}}}}); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(childHost.sentLog(), func(s string) bool { return strings.Contains(s, "esc") }) {
		t.Fatalf("keys did not reach WSL: %v", childHost.sentLog())
	}
	if len(native.host.sentLog()) != 0 {
		t.Fatalf("keys reached the native environment: %v", native.host.sentLog())
	}

	// Cards are answered where they were opened; reports for another
	// environment are dropped.
	r := w.route(id)
	r.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{EnvId: id, Interaction: &pb.Interaction{Id: "ix_w"}}}})
	if link.remoteFor(&pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix_w"}}}) != r {
		t.Fatal("the card's environment is not known")
	}
	if link.remoteFor(&pb.Envelope{Body: &pb.Envelope_ResolveInteraction{ResolveInteraction: &pb.ResolveInteraction{InteractionId: "ix_native"}}}) != nil {
		t.Fatal("an unknown card went to WSL")
	}
	r.HandleEvent(ctx, &pb.Envelope{Body: &pb.Envelope_SessionsReport{SessionsReport: &pb.SessionsReport{EnvId: "native"}}})
	if up.has(func(e *pb.Envelope) bool {
		return e.GetSessionsReport() != nil && e.GetSessionsReport().GetEnvId() == "native"
	}) {
		t.Fatal("a WSL daemon reported for the native environment")
	}

	// It exits on its own: asleep, its sessions and cards gone, and no new
	// one until the rest is over.
	exit.Load().(context.CancelFunc)()
	waitFor(t, "asleep", func() bool {
		return up.has(func(e *pb.Envelope) bool {
			return e.GetEnvUpdate().GetEnv().GetEnvId() == id && e.GetEnvUpdate().GetEnv().GetStatus() == pb.EnvStatus_ENV_STATUS_SLEEPING
		}) && up.has(func(e *pb.Envelope) bool {
			return e.GetSessionsReport() != nil && e.GetSessionsReport().GetEnvId() == id && len(e.GetSessionsReport().GetSessions()) == 0
		}) && up.has(func(e *pb.Envelope) bool { return e.GetInteractionClosed().GetInteractionId() == "ix_w" })
	})
	_, err = link.HandleRequest(ctx, &pb.Envelope{Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{EnvId: id}}})
	if protocol.CodeOf(err) != protocol.CodeEnvOffline {
		t.Fatalf("asleep: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if n := spawned.Load(); n != 1 {
		t.Fatalf("restarted during the rest: %d", n)
	}
	clock.Add(int64(remoteIdleRest + time.Second))
	waitFor(t, "started again", func() bool { return spawned.Load() == 2 })

	// The hub connection drops and comes back: started again at once.
	w.detach(ctx)
	w.attach(ctx, up, nil)
	waitFor(t, "started after reconnecting", func() bool { return spawned.Load() == 3 })
	w.detach(ctx)
}

func TestParseDistros(t *testing.T) {
	utf16le := []byte{0xFF, 0xFE}
	for _, r := range "Ubuntu\r\nDebian\r\n" {
		utf16le = append(utf16le, byte(r), 0)
	}
	for _, out := range [][]byte{utf16le, []byte("Ubuntu\nDebian\n")} {
		if got := parseDistros(out); !slices.Equal(got, []string{"Ubuntu", "Debian"}) {
			t.Errorf("%q: got %q", out, got)
		}
	}
}

func TestWSLHolderInstallScriptUsesProtocolMajor(t *testing.T) {
	script := WSLHolderInstallScript()
	if !strings.Contains(script, "bonfire-holder-1.new") || !strings.Contains(script, "bonfire-holder-1") {
		t.Fatalf("holder install script: %q", script)
	}
	// It goes to wsl.exe as one argument of a Windows command line, which
	// escapes double quotes and a backslash before one; like
	// WSLInstallScript it has neither quote, and no backslash at its end.
	for _, s := range []string{script, WSLInstallScript} {
		if strings.ContainsAny(s, `"'`) || strings.HasSuffix(s, `\`) {
			t.Fatalf("script with quotes: %q", s)
		}
	}
}

// The script runs the holder it is given and installs it only when it
// speaks this daemon's protocol, exactly (10 is not 1).
func TestWSLHolderInstallScriptChecksTheProtocol(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs the script with sh")
	}
	for major, installs := range map[int]bool{1: true, 2: false, 10: false} {
		t.Run(fmt.Sprint(major), func(t *testing.T) {
			home := t.TempDir()
			holder := fmt.Sprintf("#!/bin/sh\necho 'bonfire-holder dist-x (holder %d.0.0, protocol %d)'\n", major, major)
			cmd := exec.Command("sh", "-c", WSLHolderInstallScript())
			cmd.Env = append(os.Environ(), "HOME="+home)
			cmd.Stdin = strings.NewReader(holder)
			out, err := cmd.CombinedOutput()
			installed := filepath.Join(home, ".bonfire", "bin", "bonfire-holder-1")
			b, readErr := os.ReadFile(installed)
			if installs {
				if err != nil || readErr != nil || string(b) != holder {
					t.Fatalf("not installed: %v %s; %q %v", err, out, b, readErr)
				}
			} else if err == nil || readErr == nil || !strings.Contains(string(out), "does not speak holder protocol 1") {
				t.Fatalf("a holder for protocol %d was installed: %v %s", major, err, out)
			}
			if _, err := os.Stat(installed + ".new"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the download was left behind: %v", err)
			}
		})
	}
}
