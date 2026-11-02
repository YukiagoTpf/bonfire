package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestDraftLatestEditWins(t *testing.T) {
	r := newTermRig(t)
	key := sessionKey(r.ref)
	save := func(dev *Device, text string, at int64) {
		t.Helper()
		if err := r.saveDraft(dev, &pb.SaveDraft{Session: r.ref, Text: text, EditedAtMs: at}); err != nil {
			t.Fatal(err)
		}
	}
	draft := func() *pb.Draft { return r.fleet.session(key).GetDraft() }

	n := r.fleet.count(func(*pb.Envelope) bool { return true })
	save(phoneA, "", 50)
	if got := r.fleet.count(func(*pb.Envelope) bool { return true }); got != n {
		t.Fatal("clearing a draft nobody saved must not publish")
	}
	save(phoneA, "fix the tests", 100)
	waitFor(t, "draft", func() bool { return draft().GetText() == "fix the tests" })
	if d := draft(); d.DeviceId != phoneA.ID || d.DeviceName != "Fold" || d.EditedAtMs != 100 {
		t.Fatalf("draft %v", d)
	}
	// An edit made earlier on another device arrives late: dropped.
	save(phoneB, "fix", 90)
	save(phoneB, "fix the tests, then", 120)
	waitFor(t, "newer draft", func() bool { return draft().GetText() == "fix the tests, then" })
	// Sent: the empty draft stays, so the old text cannot come back.
	save(phoneB, "", 130)
	waitFor(t, "cleared", func() bool { d := draft(); return d.GetText() == "" && d.GetEditedAtMs() == 130 })
	save(phoneA, "fix the tests, then", 125)
	if draft().GetText() != "" {
		t.Fatal("an older draft came back after sending")
	}

	// The daemon's reports keep it, and so does a restart.
	save(phoneA, "next", 200)
	r.d.send(t, sessionsReport(&pb.DaemonSession{SessionId: "claude:a", Agent: "claude", Title: "renamed", PaneId: "p1", HostStatus: pb.HostStatus_HOST_STATUS_WORKING}))
	waitFor(t, "report", func() bool { return r.fleet.session(key).Title == "renamed" })
	if draft().GetText() != "next" {
		t.Fatal("a report dropped the draft")
	}
	h2, err := New(r.store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := h2.sessions[key].sum.GetDraft(); d.GetText() != "next" || d.GetEditedAtMs() != 200 {
		t.Fatalf("after restart %v", d)
	}

	err = r.saveDraft(phoneA, &pb.SaveDraft{Session: r.ref, Text: strings.Repeat("x", maxDraft+1), EditedAtMs: 300})
	if protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("a huge draft: %v", err)
	}
	err = r.saveDraft(phoneA, &pb.SaveDraft{Session: &pb.SessionRef{MachineId: r.dev.ID, EnvId: "native", SessionId: "claude:zz"}, Text: "x", EditedAtMs: 300})
	if protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("no such session: %v", err)
	}
}

func TestReturnToComputer(t *testing.T) {
	r := newTermRig(t)
	r.answerers = 1
	// phone A drives the terminal; one card waits on a hook, one is read
	// off the screen.
	a := newMirror()
	if err := r.subscribeTerminal(a, phoneA, r.ref, 0, &pb.TerminalSubscribe{Control: &pb.TerminalSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	r.open(t)
	r.open(t)
	openQuestion(r.d, t, "ix_hook")
	r.d.send(t, &pb.Envelope{Body: &pb.Envelope_InteractionOpened{InteractionOpened: &pb.InteractionOpened{
		EnvId: "native",
		Interaction: &pb.Interaction{
			Id: "ix_screen", Session: &pb.SessionRef{SessionId: "claude:a"}, Via: pb.InteractionVia_INTERACTION_VIA_SCREEN,
			Content: &pb.Interaction_Dialog{Dialog: &pb.Dialog{Question: "Trust this folder?"}},
		},
	}}})
	waitFor(t, "cards", func() bool { return r.fleet.ix("ix_hook") != nil && r.fleet.ix("ix_screen") != nil })

	// From phone B, which only had the session page open.
	got, err := r.returnToComputer(phoneB, &pb.ReturnToComputer{Session: r.ref, Focus: true})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Released || got.HandedBack != 1 || !got.Focused {
		t.Fatalf("result %v", got)
	}
	if o := r.open(t); o.Control != nil {
		t.Fatalf("the pane must go back to watching: %v", o)
	}
	waitFor(t, "driver let go", func() bool {
		st := lastState(a)
		return st.Mode == pb.TerminalMode_TERMINAL_MODE_MIRROR && st.DriverDeviceId == ""
	})
	if res := <-r.d.resolves; res.InteractionId != "ix_hook" || res.GetResolution().GetHandBack() == nil {
		t.Fatalf("the hook's card must be handed back: %v", res)
	}
	if ix := r.fleet.ix("ix_hook"); ix.State != pb.InteractionState_INTERACTION_STATE_HANDED_BACK || ix.ResolvedBy.GetDeviceId() != phoneB.ID {
		t.Fatalf("hook card %v", ix)
	}
	if ix := r.fleet.ix("ix_screen"); ix.State != pb.InteractionState_INTERACTION_STATE_PENDING {
		t.Fatalf("a card from the screen is in the terminal already: %v", ix)
	}
	select {
	case f := <-r.d.focuses:
		if f.Session.GetSessionId() != "claude:a" {
			t.Fatalf("focus %v", f)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no focus")
	}

	// Again, without focus: nothing left to do.
	got, err = r.returnToComputer(phoneB, &pb.ReturnToComputer{Session: r.ref})
	if err != nil || got.Released || got.HandedBack != 0 || got.Focused {
		t.Fatalf("second time %v %v", got, err)
	}
	r.d.disconnect()
	waitFor(t, "offline", func() bool { return !r.fleet.machine(r.dev.ID).Online })
	if _, err := r.returnToComputer(phoneB, &pb.ReturnToComputer{Session: r.ref, Focus: true}); protocol.CodeOf(err) != protocol.CodeEnvOffline {
		t.Fatalf("machine offline: %v", err)
	}
}
