package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/agy"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestAgyNativeSetupAndLauncher(t *testing.T) {
	cfg, err := LoadConfig(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	l, ok := cfg.Launcher("agy")
	if !ok || l.Agent != "agy" || !slices.Equal(l.Command, []string{"agy"}) {
		t.Errorf("native agy launcher = %+v", l)
	}
	for _, tt := range []struct{ status, state, fix string }{
		{"current (v4)", "ok", ""},
		{"not installed", "fail", "herdr integration install antigravity-cli"},
	} {
		t.Run(tt.status, func(t *testing.T) {
			d := fakeDoctor(
				map[string]string{"herdr": "/bin/herdr", "agy": "/bin/agy"},
				map[string]string{
					"/bin/agy --version":            "1.5.20\n",
					"/bin/herdr integration status": "antigravity-cli: " + tt.status + " (/home/me/hooks/agy.sh)\n",
				}, "0.9.5")
			r := d.Check(t.Context())
			a := item(r, "agy")
			if a.State != tt.state || a.Fix != tt.fix {
				t.Errorf("agy check = %+v", a)
			}
			for _, agent := range r.Setup.Agents {
				if agent.Name == "agy" && agent.Found && agent.Version == "1.5.20" && agent.HooksOk == (tt.state == "ok") {
					return
				}
			}
			t.Errorf("agy setup missing or incorrect: %v", r.Setup.Agents)
		})
	}
}

func TestAgyPaneActions(t *testing.T) {
	const pane = "w1:p1"
	const id = "46934fc3-c557-4b17-87a1-88596307f0b2"
	const source = "herdr:antigravity_cli"
	ctx := t.Context()
	host := newFakeHost()
	host.snap.Panes = []herdr.Pane{{PaneID: pane, Agent: "agy", AgentStatus: herdr.StatusIdle, Cwd: "/home/me/project"}}
	host.procs[pane] = &herdr.ProcessInfo{PaneID: pane, Foreground: []herdr.Process{{PID: 23, Name: "agy"}}}
	adapters := []agent.Adapter{&agy.Adapter{BrainDir: t.TempDir()}}
	env := NewEnv("native", host, adapters, nil)
	act := NewActions(env, &Config{Launchers: DefaultLaunchers()}, adapters, t.TempDir(), "", nil)
	env.reconcile(ctx)
	if got := env.sessionInPane(pane); got != "agy:pane-"+pane {
		t.Fatalf("provisional agy session = %q", got)
	}
	host.snap.Panes[0].AgentSession = &herdr.AgentSession{Agent: "agy", Kind: "id", Source: source, Value: id}
	env.reconcile(ctx)
	if got := env.sessionInPane(pane); got != "agy:"+id {
		t.Fatalf("named agy session = %q", got)
	}
	ref := &pb.SessionRef{EnvId: "native", SessionId: "agy:" + id}
	send := &pb.SendMessage{Session: ref, Text: "read example.txt", ClientMsgId: "one"}
	setScreen := func(name string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "agent", "agy", "testdata", name+".ansi"))
		if err != nil {
			t.Fatal(err)
		}
		host.setScreen(pane, string(data))
	}
	ensureRefused := func(want pb.Refusal) {
		t.Helper()
		_, err := act.SendMessage(ctx, send)
		var pe *protocol.Error
		if !errors.As(err, &pe) || pe.Msg.GetRefusal().GetRefusal() != want || len(host.sent) != 0 {
			t.Fatalf("send = %v, pane mutations = %v", err, host.sent)
		}
	}
	setScreen("trust")
	ensureRefused(pb.Refusal_REFUSAL_DIALOG_OPEN)
	up := &fakeUplink{}
	dialogs := NewScreenDialogs(env, NewInteractions(env, adapters, nil), act, nil)
	dialogs.SetUplink(ctx, up)
	dialogs.scan(ctx)
	card := openedIx(up)
	if card.GetSession().GetSessionId() != ref.GetSessionId() || card.GetDialog().GetHeader() != "Accessing workspace" {
		t.Fatalf("workspace trust card = %v", card)
	}
	setScreen("model-overlay")
	ensureRefused(pb.Refusal_REFUSAL_DIALOG_OPEN)
	setScreen("draft")
	ensureRefused(pb.Refusal_REFUSAL_INPUT_DRAFT)
	setScreen("idle")
	host.snap.Panes[0].AgentSession = &herdr.AgentSession{Agent: "agy", Kind: "id", Source: source, Value: "6275d233-1947-4000-8b19-38d1394816d4"}
	ensureRefused(pb.Refusal_REFUSAL_PANE_CHANGED)
	host.snap.Panes[0].AgentSession = &herdr.AgentSession{Agent: "agy", Kind: "id", Source: source, Value: id}
	host.procs[pane] = &herdr.ProcessInfo{PaneID: pane, Foreground: []herdr.Process{{PID: 24, Name: "agy"}}}
	ensureRefused(pb.Refusal_REFUSAL_PANE_CHANGED)
	host.procs[pane] = &herdr.ProcessInfo{PaneID: pane, Foreground: []herdr.Process{{PID: 23, Name: "agy"}}}
	for range 2 {
		res, err := act.SendMessage(ctx, send)
		if err != nil || res.GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Fatalf("send = %v, %v", res, err)
		}
	}
	host.setStatus(pane, herdr.StatusWorking)
	env.reconcile(ctx)
	if got := env.statusOfSession(ref.GetSessionId()); got != herdr.StatusWorking {
		t.Fatalf("working agy state = %q", got)
	}
	if err := act.Interrupt(ctx, &pb.Interrupt{Session: ref}); err != nil {
		t.Fatal(err)
	}
	host.setStatus(pane, herdr.StatusDone)
	env.reconcile(ctx)
	if err := act.EndSession(ctx, &pb.EndSession{Session: ref}); err != nil {
		t.Fatal(err)
	}
	want := []string{"prompt w1:p1 read example.txt", "keys w1:p1 esc", "prompt w1:p1 /exit"}
	if !slices.Equal(host.sent, want) {
		t.Fatalf("pane mutations = %v, want %v", host.sent, want)
	}
}
