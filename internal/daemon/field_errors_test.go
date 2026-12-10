package daemon

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type startupScreenHost struct {
	*fakeHost
	reads int
}

func (h *startupScreenHost) Read(ctx context.Context, req herdr.ReadRequest) (*herdr.ReadResult, error) {
	h.reads++
	if h.reads == 2 {
		return &herdr.ReadResult{PaneID: req.PaneID, Text: "starting up"}, nil
	}
	return h.fakeHost.Read(ctx, req)
}

func TestFirstPromptRetriesOnlyBeforeTyping(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "screen changes between reads"},
		{name: "write outcome unknown", err: errors.New("connection reset")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const pane = "w1:p1"
			host := &startupScreenHost{fakeHost: newFakeHost()}
			host.snap.Panes = []herdr.Pane{{PaneID: pane, Agent: "claude", AgentStatus: herdr.StatusIdle, Cwd: "/home/me/project"}}
			host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 4242, Argv0: "claude", Argv: []string{"claude", "--session-id", "example"}}}}
			host.setScreen(pane, screenOf(t, "idle_fresh"))
			host.promptErr = tc.err
			adapters := []agent.Adapter{&claude.Adapter{ConfigDir: t.TempDir()}}
			env := NewEnv("native", host, adapters, nil)
			act := NewActions(env, &Config{}, adapters, "", "", nil)
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			env.reconcile(ctx)
			act.firstPrompt(ctx, "claude:example", pane, nil, "first message", nil)
			if got := host.sentLog(); len(got) != 1 || got[0] != "prompt w1:p1 first message" {
				t.Fatalf("prompt writes = %v, want one", got)
			}
			if ctx.Err() != nil {
				t.Fatal("first prompt kept retrying until the deadline")
			}
		})
	}
}

func TestFirstPromptTimeoutPreservesTextAsDraft(t *testing.T) {
	r := newActionRig(t)
	r.host.setScreen("w1:p1", "starting up")
	var draft *pb.RestoreDraft
	up := &restoreUplink{call: func(req *pb.RestoreDraft) (*pb.Envelope, error) {
		draft = req
		return &pb.Envelope{Body: &pb.Envelope_RestoreDraftResult{RestoreDraftResult: &pb.RestoreDraftResult{Taken: true}}}, nil
	}}
	if err := r.env.Attach(r.ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(r.ctx, 50*time.Millisecond)
	defer cancel()
	r.act.firstPrompt(ctx, "claude:s1", "w1:p1", nil, "first message", nil)
	if draft.GetSessionId() != "claude:s1" || draft.GetEnvId() != "native" || draft.GetText() != "first message" {
		t.Fatalf("restored draft = %v", draft)
	}
	if got := r.host.sentLog(); len(got) != 0 {
		t.Fatalf("typed into the unready pane: %v", got)
	}
}

type delayedClearHost struct {
	*fakeHost
	paintAt time.Time
	empty   string
}

func (h *delayedClearHost) SendKeys(ctx context.Context, pane string, keys []string) error {
	if h.paintAt.IsZero() {
		h.paintAt = time.Now().Add(100 * time.Millisecond)
	}
	return h.fakeHost.SendKeys(ctx, pane, keys)
}

func (h *delayedClearHost) Read(ctx context.Context, req herdr.ReadRequest) (*herdr.ReadResult, error) {
	if !h.paintAt.IsZero() && !time.Now().Before(h.paintAt) {
		return &herdr.ReadResult{PaneID: req.PaneID, Text: h.empty}, nil
	}
	return h.fakeHost.Read(ctx, req)
}

func TestClearRestoredPromptWaitsForTerminalRepaint(t *testing.T) {
	const pane = "w1:p1"
	host := &delayedClearHost{fakeHost: newFakeHost(), empty: screenOf(t, "interrupt_empty")}
	host.setScreen(pane, screenOf(t, "interrupt_restored"))
	ad := &claude.Adapter{}
	env := NewEnv("native", host, []agent.Adapter{ad}, nil)
	act := NewActions(env, &Config{}, []agent.Adapter{ad}, "", "", nil)
	if err := act.clearRestoredPrompt(t.Context(), pane, ad, restoredSingle); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got := host.sentLog(); len(got) != 1 || got[0] != clearKeys {
		t.Fatalf("clear keys = %v, want one group", got)
	}
}

func TestAmbiguityWarningIsCoalescedWhenSnapshotsFlap(t *testing.T) {
	host := newFakeHost()
	panes := []herdr.Pane{
		{PaneID: "w1:p1", Agent: "codex", Cwd: "/home/me/project"},
		{PaneID: "w1:p2", Agent: "codex", Cwd: "/home/me/project"},
	}
	for _, pane := range panes {
		host.procs[pane.PaneID] = &herdr.ProcessInfo{Foreground: []herdr.Process{{Argv0: "codex", Argv: []string{"codex", "resume", "example"}}}}
	}
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn}))
	env := NewEnv("native", host, []agent.Adapter{&codex.Adapter{Home: t.TempDir()}}, logger)
	now := time.Now()
	env.now = func() time.Time { return now }
	const sid = "codex:example"
	const warning = "session seen in several panes; not tracking it"
	for range 3 {
		host.snap.Panes = panes
		env.reconcile(t.Context())
		if _, _, _, live := env.lookup(sid); live || !env.ambiguousSession(sid) {
			t.Fatal("tracking an ambiguous session")
		}
		host.snap.Panes = panes[:1]
		env.reconcile(t.Context())
		if pane, _, _, live := env.lookup(sid); pane != panes[0].PaneID || !live {
			t.Fatal("unique pane did not recover")
		}
		now = now.Add(time.Second)
	}
	if count := strings.Count(log.String(), warning); count != 1 {
		t.Fatalf("warned %d times for one flapping session, want 1", count)
	}
	now = now.Add(5 * time.Minute)
	host.snap.Panes = panes
	env.reconcile(t.Context())
	if count := strings.Count(log.String(), warning); count != 2 {
		t.Fatalf("warned %d times after recurrence, want 2", count)
	}
}
