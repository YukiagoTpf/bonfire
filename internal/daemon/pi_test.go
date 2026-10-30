package daemon

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/pi"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func piScreen(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../agent/pi/testdata/screens/" + name + ".ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type piRig struct {
	env      *Env
	host     *fakeHost
	sessions string
	ctx      context.Context
	dialogs  *ScreenDialogs
	act      *Actions
	up       *fakeUplink
}

func newPiRig(t *testing.T) *piRig {
	t.Helper()
	sessions := t.TempDir()
	host := newFakeHost()
	host.snap = herdr.Snapshot{
		Workspaces: []herdr.Workspace{{WorkspaceID: "w1", Label: "proj"}},
		Tabs:       []herdr.Tab{{TabID: "w1:t1"}},
		Panes: []herdr.Pane{{PaneID: "w1:p1", WorkspaceID: "w1", TabID: "w1:t1", Agent: "pi",
			AgentStatus: herdr.StatusIdle, Cwd: "/home/me/proj"}},
	}
	// Pi renames its process, which hides its arguments.
	host.procs["w1:p1"] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 0, Name: "node", Argv0: "pi"}}}
	host.setScreen("w1:p1", piScreen(t, "idle_fresh"))
	ad := []agent.Adapter{&pi.Adapter{SessionsDir: sessions}}
	env := NewEnv("native", host, ad, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go env.Run(ctx)
	up := &fakeUplink{}
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	act := NewActions(env, &Config{Launchers: DefaultLaunchers()}, ad, t.TempDir(), "hook", nil)
	ix := NewInteractions(env, ad, nil)
	dlg := NewScreenDialogs(env, ix, act, nil)
	dlg.SetUplink(ctx, up)
	return &piRig{env: env, host: host, sessions: sessions, ctx: ctx, dialogs: dlg, act: act, up: up}
}

// A Pi session we started writes no file before its first message, and
// its process hides --session-id. It is known by the id we gave it.
func TestPiLaunchedSessionKnownByPane(t *testing.T) {
	r := newPiRig(t)
	r.env.expectLaunch("pi:s1", "pi", "w1:p1")
	r.env.Kick()
	waitFor(t, "launched session", func() bool { return r.env.sessionInPane("w1:p1") == "pi:s1" })
	// The first prompt can be typed before the file exists.
	res, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: &pb.SessionRef{EnvId: "native", SessionId: "pi:s1"}, Text: "hello", ClientMsgId: "m1"})
	if err != nil || res.GetDelivery() != pb.Delivery_DELIVERY_YES {
		t.Fatalf("send before the file exists: %v %v", res, err)
	}

	// The first message: the file appears and items flow.
	data, _ := os.ReadFile("../agent/pi/testdata/session.jsonl")
	data = bytes.Replace(data, []byte(`"cwd":"/home/me/scratch/scratch-pi/proj"`), []byte(`"cwd":"/home/me/proj"`), 1)
	data = bytes.Replace(data, []byte(`"id":"99cdd291-f56b-4cc2-b766-3eaf361e0342"`), []byte(`"id":"s1"`), 1)
	dir := filepath.Join(r.sessions, "--home-me-proj--")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "2026-10-30T16-45-06-381Z_s1.jsonl"), data, 0o644)
	r.env.Kick()
	waitFor(t, "items", func() bool { n, _, _ := r.up.items("pi:s1"); return n == 15 })
	if r.env.sessionInPane("w1:p1") != "pi:s1" {
		t.Fatal("the session must keep its id")
	}
}

// herdr reports an idle Pi pane while an extension's dialog is open, so the
// screen is checked anyway.
func TestPiDialogWhileIdle(t *testing.T) {
	r := newPiRig(t)
	r.env.Kick()
	waitFor(t, "session", func() bool { return r.env.sessionInPane("w1:p1") != "" })
	sid := r.env.sessionInPane("w1:p1")

	r.host.setScreen("w1:p1", piScreen(t, "dialog_select"))
	r.dialogs.scan(r.ctx)
	ix := openedIx(r.up)
	if ix == nil || ix.Session.SessionId != sid || ix.GetDialog().GetQuestion() != "Allow?" {
		t.Fatalf("card %v", ix)
	}
	// Answered on the computer: the dialog is gone, the card closes.
	r.host.setScreen("w1:p1", piScreen(t, "idle_done"))
	r.dialogs.scan(r.ctx)
	if closeReason(r.up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY {
		t.Fatal("card not closed")
	}
}
