package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestAgyScreenDenial(t *testing.T) {
	const pane = "w1:p1"
	const reason = "skip the command, just create note.md"
	read := func(parts ...string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(append([]string{"..", "agent", "agy", "testdata"}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	base := read("ask", "perm-cmd.ansi")
	unselected := strings.Replace(base, "> 1. Yes, run command", "  1. Yes, run command", 1)
	moved := []string{
		strings.Replace(unselected, "  2. Yes,", "> 2. Yes,", 1),
		strings.Replace(unselected, "  3. Yes,", "> 3. Yes,", 1),
		strings.Replace(unselected, "  4. No,", "> 4. No,", 1),
	}
	empty := read("ask", "perm-cmd-no-amend.ansi")
	filled := read("ask", "perm-cmd-no-typed.ansi")
	idle := read("idle.ansi")
	for _, tc := range []struct {
		name, afterTab string
		want           []string
		refusal        pb.Refusal
	}{
		{"native editor", empty, []string{"input " + pane + " " + reason + " ", "keys " + pane + " enter"}, 0},
		{"missing editor falls back", moved[2], []string{"keys " + pane + " enter", "prompt " + pane + " " + reason}, 0},
		{"existing local draft", filled, nil, pb.Refusal_REFUSAL_INPUT_DRAFT},
		{"different approval", strings.ReplaceAll(moved[2], "out.txt", "changed.txt"), nil, pb.Refusal_REFUSAL_NOT_CONFIRMED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			host := newFakeHost()
			host.snap.Panes = []herdr.Pane{{PaneID: pane, Agent: "agy", AgentStatus: herdr.StatusBlocked, Cwd: "/home/me/project"}}
			host.procs[pane] = &herdr.ProcessInfo{PaneID: pane, Foreground: []herdr.Process{{PID: 23, Name: "agy"}}}
			adapters := []agent.Adapter{&agy.Adapter{BrainDir: t.TempDir()}}
			env := NewEnv("native", host, adapters, nil)
			act := NewActions(env, &Config{Launchers: DefaultLaunchers()}, adapters, t.TempDir(), "", nil)
			dialogs := NewScreenDialogs(env, NewInteractions(env, adapters, nil), act, nil)
			up := &fakeUplink{}
			dialogs.SetUplink(ctx, up)
			host.setScreen(pane, base)
			env.reconcile(ctx)
			dialogs.scan(ctx)
			card := openedIx(up)
			if !card.GetPermission().GetAllowRejectMessage() {
				t.Fatalf("expected command approval with reason, got %v", card)
			}
			row := 0
			host.onKeys = func(_ string, keys []string) {
				for _, key := range keys {
					switch key {
					case "down":
						host.setScreen(pane, moved[row])
						row++
					case "tab":
						host.setScreen(pane, tc.afterTab)
					case "enter":
						host.setScreen(pane, idle)
					default:
						t.Fatalf("unexpected key %q", key)
					}
				}
			}
			host.onInput = func(_, _ string) { host.setScreen(pane, filled) }
			handled, err := dialogs.Resolve(ctx, card.Id, &pb.Resolution{Decision: &pb.Resolution_Permission{
				Permission: &pb.PermissionDecision{Message: reason},
			}})
			if !handled || tc.refusal == 0 && err != nil || refusalOf(err) != tc.refusal {
				t.Fatalf("resolve = %v, %v, want refusal %v", handled, err, tc.refusal)
			}
			want := append([]string{"keys " + pane + " down", "keys " + pane + " down", "keys " + pane + " down", "keys " + pane + " tab"}, tc.want...)
			if got := host.sentLog(); !slices.Equal(got, want) {
				t.Fatalf("pane mutations = %v, want %v", got, want)
			}
			closed := closeReason(up, card.Id)
			if tc.refusal == 0 && closed != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED || tc.refusal != 0 && (closed != 0 || !dialogs.Pending(card.Id)) {
				t.Fatalf("card close reason = %v, refusal = %v", closed, tc.refusal)
			}
		})
	}
}
