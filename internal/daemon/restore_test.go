package daemon

import (
	"context"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/agy"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/agent/pi"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	restoredSingle = "ICAP-EARLY: Count from 1 to 500, one number per line, then write a 300-word story. No tools."
	restoredMulti  = "ICAP-MULTI-FIRST: Count from 1 to 500, one number per line.\nICAP-MULTI-SECOND: Then write a 300-word story. No tools."
	escapeKey      = "keys w1:p1 esc"
	clearKeys      = "keys w1:p1 ctrl+e,ctrl+u"
)

type restoreUplink struct {
	fakeUplink
	call func(*pb.RestoreDraft) (*pb.Envelope, error)
}

func (u *restoreUplink) Call(_ context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	return u.call(req.GetRestoreDraft())
}

func TestInterruptRestoresDraft(t *testing.T) {
	for _, tt := range []struct {
		name, code, afterReply string
		taken                  bool
	}{
		{name: "taken", taken: true},
		{name: "not taken"},
		{name: "unsupported", code: protocol.CodeUnsupported},
		{name: "disconnected", code: protocol.CodeDisconnected},
		{name: "dialog while waiting", taken: true, afterReply: "dialog_permission"},
		{name: "local edit while waiting", taken: true, afterReply: "idle_draft"},
	} {
		t.Run(tt.name, func(t *testing.T) { testInterruptRestore(t, tt.code, tt.afterReply, tt.taken) })
	}
}

func testInterruptRestore(t *testing.T, code, afterReply string, taken bool) {
	t.Helper()
	r := newActionRig(t)
	const pane = "w1:p1"
	empty, bounced := screenOf(t, "interrupt_empty"), screenOf(t, "interrupt_restored_multiline")
	r.host.setScreen(pane, empty)
	if _, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: restoredMulti}); err != nil {
		t.Fatal(err)
	}
	got := make(chan *pb.RestoreDraft, 1)
	allowReply := make(chan struct{}, 1)
	up := &restoreUplink{call: func(req *pb.RestoreDraft) (*pb.Envelope, error) {
		got <- req
		select {
		case <-allowReply:
		case <-r.ctx.Done():
			return nil, r.ctx.Err()
		}
		if code != "" {
			return nil, protocol.Errorf(code, "restore unavailable")
		}
		return &pb.Envelope{Body: &pb.Envelope_RestoreDraftResult{RestoreDraftResult: &pb.RestoreDraftResult{Taken: taken}}}, nil
	}}
	if err := r.env.Attach(r.ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	partial := screenOf(t, "interrupt_multiline_partial_clear")
	clears := 0
	r.host.onKeys = func(pane string, keys []string) {
		switch keys[0] {
		case "esc":
			if taken && afterReply == "" {
				timer := time.AfterFunc(125*time.Millisecond, func() { r.host.setScreen(pane, bounced) })
				t.Cleanup(func() { timer.Stop() })
			} else {
				r.host.setScreen(pane, bounced)
			}
		case "ctrl+e":
			clears++
			if clears == 3 {
				r.host.setScreen(pane, empty)
			} else {
				// Removing the empty last line does not change the parsed draft.
				r.host.setScreen(pane, partial)
			}
		}
	}
	before := len(r.host.sentLog())
	done := make(chan error, 1)
	go func() { done <- r.act.Interrupt(r.ctx, &pb.Interrupt{Session: s1}) }()
	select {
	case req := <-got:
		if req.GetEnvId() != s1.GetEnvId() || req.GetSessionId() != s1.GetSessionId() || req.GetText() != restoredMulti {
			t.Fatalf("restore request = %v", req)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("interrupt never asked the hub to take the draft")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("interrupt waited for the hub")
	}
	if got := r.host.sentLog()[before:]; !slices.Equal(got, []string{escapeKey}) {
		t.Fatalf("keys before hub reply = %v", got)
	}
	wantScreen := bounced
	if afterReply != "" {
		wantScreen = screenOf(t, afterReply)
		r.host.setScreen(pane, wantScreen)
	}
	allowReply <- struct{}{}
	unlock := r.act.lockTyping(s1.GetSessionId())
	defer unlock()
	want := []string{escapeKey}
	if taken && afterReply == "" {
		want = append(want, clearKeys, clearKeys, clearKeys)
		wantScreen = empty
	}
	if got := r.host.sentLog()[before:]; !slices.Equal(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	if got, _ := r.host.Read(r.ctx, herdr.ReadRequest{PaneID: pane}); got.Text != wantScreen {
		t.Fatal("interrupt left an unexpected screen")
	}
}

func TestInterruptOnDialogPressesKeysWithoutWatching(t *testing.T) {
	r := newActionRig(t)
	const pane = "w1:p1"
	r.act.noteTyped(s1.GetSessionId(), restoredSingle)
	var asked atomic.Int32
	up := &restoreUplink{call: func(*pb.RestoreDraft) (*pb.Envelope, error) {
		asked.Add(1)
		return &pb.Envelope{Body: &pb.Envelope_RestoreDraftResult{RestoreDraftResult: &pb.RestoreDraftResult{Taken: true}}}, nil
	}}
	if err := r.env.Attach(r.ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	r.host.setScreen(pane, screenOf(t, "dialog_permission"))
	if err := r.act.Interrupt(r.ctx, &pb.Interrupt{Session: s1}); err != nil {
		t.Fatalf("interrupt on a dialog = %v", err)
	}
	// Esc cancels the dialog; the restored prompt shows up afterwards but
	// was not watched for, so it stays in the terminal.
	r.host.setScreen(pane, screenOf(t, "interrupt_restored"))
	time.Sleep(interruptRestoreWait + 200*time.Millisecond)
	if got := r.host.sentLog(); !slices.Equal(got, []string{escapeKey}) {
		t.Fatalf("keys = %v, want only the interrupt", got)
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("restore requests = %d, want none", n)
	}
}

type interruptReadHost struct {
	*fakeHost
	reads atomic.Int32
}

func (h *interruptReadHost) Read(ctx context.Context, req herdr.ReadRequest) (*herdr.ReadResult, error) {
	h.reads.Add(1)
	return h.fakeHost.Read(ctx, req)
}

func TestInterruptDoesNotWatchOtherAgents(t *testing.T) {
	for _, ad := range []agent.Adapter{&codex.Adapter{Home: t.TempDir()}, &pi.Adapter{SessionsDir: t.TempDir()}, &agy.Adapter{BrainDir: t.TempDir()}} {
		t.Run(ad.Kind(), func(t *testing.T) {
			const pane = "w1:p1"
			host := &interruptReadHost{fakeHost: newFakeHost()}
			host.snap.Panes = []herdr.Pane{{PaneID: pane, Agent: ad.Kind(), AgentStatus: herdr.StatusWorking, Cwd: "/home/me/proj"}}
			host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 4242, Argv0: ad.Kind(), Name: ad.Kind()}}}
			data, err := os.ReadFile("../agent/" + ad.Kind() + "/testdata/screens/interrupt_empty.ansi.txt")
			if err != nil {
				t.Fatal(err)
			}
			host.setScreen(pane, string(data))
			env := NewEnv("native", host, []agent.Adapter{ad}, nil)
			act := NewActions(env, &Config{}, []agent.Adapter{ad}, "", "", nil)
			env.reconcile(t.Context())
			sid := env.sessionInPane(pane)
			if sid == "" {
				t.Fatal("no session")
			}
			act.noteTyped(sid, restoredSingle)
			reads := host.reads.Load()
			if err := act.Interrupt(t.Context(), &pb.Interrupt{Session: &pb.SessionRef{EnvId: env.ID, SessionId: sid}}); err != nil {
				t.Fatal(err)
			}
			if _, ok := ad.(agent.PromptRestorer); ok {
				t.Fatal("only Claude may start a restore watcher")
			}
			if got := host.reads.Load() - reads; got != 0 {
				t.Fatalf("screen reads = %d, want none", got)
			}
			if got := host.sentLog(); !slices.Equal(got, []string{escapeKey}) {
				t.Fatalf("keys = %v", got)
			}
		})
	}
}

func TestSendMessageClearsBouncedDraft(t *testing.T) {
	r := newActionRig(t)
	const pane = "w1:p1"
	r.act.noteTyped(s1.GetSessionId(), restoredSingle)
	r.host.setScreen(pane, screenOf(t, "interrupt_restored"))
	empty := screenOf(t, "interrupt_empty")
	r.host.onKeys = func(pane string, _ []string) { r.host.setScreen(pane, empty) }
	if res, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "follow up"}); err != nil || res.GetDelivery() != pb.Delivery_DELIVERY_YES {
		t.Fatalf("send with bounced draft = %v, %v", res, err)
	}
	want := []string{clearKeys, "prompt w1:p1 follow up"}
	if got := r.host.sentLog(); !slices.Equal(got, want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	r.host.setScreen(pane, screenOf(t, "idle_draft"))
	if _, err := r.act.SendMessage(r.ctx, &pb.SendMessage{Session: s1, Text: "again"}); refusalOf(err) != pb.Refusal_REFUSAL_INPUT_DRAFT {
		t.Fatalf("send with foreign draft = %v", err)
	}
	if got := r.host.sentLog(); !slices.Equal(got, want) {
		t.Fatalf("foreign draft caused pane writes: %v", got)
	}
}
