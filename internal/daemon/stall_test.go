package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

type stallHost struct {
	*fakeHost
	reads []herdr.ReadRequest
}

// A hub resync can replay older items in batches with different boundaries.
type shortTranscriptBatches struct{ agent.Transcript }

func (r shortTranscriptBatches) Read(int64) (*agent.Batch, error) {
	return r.Transcript.Read(2048)
}

func TestStallConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, minutes := range []int{0, 1, 12} {
		if err := os.WriteFile(path, []byte(fmt.Sprintf("[stall]\nminutes = %d\n", minutes)), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(path)
		if err != nil || cfg.Stall.Minutes == nil || *cfg.Stall.Minutes != minutes {
			t.Fatalf("loading stall minutes %d: cfg=%v err=%v", minutes, cfg, err)
		}
	}
}

func TestStallCapability(t *testing.T) {
	st, _ := newChildStack(t, "native")
	if !slices.Contains(newHubLink(nil, st, nil).hello().GetCapabilities(), protocol.CapStall) {
		t.Fatal("native DaemonHello lacks stall")
	}
}

func TestHerdrStallDisabled(t *testing.T) {
	st, fake := newChildStack(t, "native")
	host := &stallHost{fakeHost: fake}
	env := st.env
	env.host, env.stallMinutes = host, new(0)
	now := time.Unix(1000, 0)
	env.now = func() time.Time { return now }
	env.reconcile(t.Context())
	now = now.Add(24 * time.Hour)
	env.reconcile(t.Context())
	if ds := env.sessions["claude:s1"].proto(); ds.StallStep != 0 || ds.StalledSinceMs != 0 || len(host.reads) != 0 {
		t.Fatalf("disabled: step=%d since=%d reads=%d", ds.StallStep, ds.StalledSinceMs, len(host.reads))
	}
}

func TestHerdrStallWaitsForAnswer(t *testing.T) {
	st, fake := newChildStack(t, "native")
	host := &stallHost{fakeHost: fake}
	host.snap.Agents = []herdr.Agent{{PaneID: "w1:p1", AgentStatus: herdr.StatusWorking}}
	st.env.host = host
	now := time.Unix(1000, 0)
	st.env.now = func() time.Time { return now }
	st.env.reconcile(t.Context())
	host.snap.Agents[0].AgentStatus = herdr.StatusBlocked
	st.env.reconcile(t.Context())
	now = now.Add(20 * time.Minute)
	st.env.reconcile(t.Context())
	s := st.env.sessions["claude:s1"]
	if ds := s.proto(); ds.StallStep != 0 || ds.StalledSinceMs != 0 || len(host.reads) != 0 {
		t.Fatalf("waiting for an answer: step=%d since=%d reads=%d", ds.StallStep, ds.StalledSinceMs, len(host.reads))
	}
	answered := now
	host.snap.Agents[0].AgentStatus = herdr.StatusWorking
	st.env.reconcile(t.Context())
	now = now.Add(12 * time.Minute)
	st.env.reconcile(t.Context())
	if ds := s.proto(); ds.StallStep != 1 || ds.StalledSinceMs != answered.UnixMilli() {
		t.Fatalf("after the answer: step=%d since=%d, want step 1 since %d", ds.StallStep, ds.StalledSinceMs, answered.UnixMilli())
	}
}

func TestHerdrStallHostTransitions(t *testing.T) {
	st, host := newChildStack(t, "native")
	host.snap.Agents = []herdr.Agent{{PaneID: "w1:p1", AgentStatus: herdr.StatusWorking}}
	a := &host.snap.Agents[0]
	start := time.Unix(1000, 0)
	now := start
	st.env.now = func() time.Time { return now }
	check := func(minute int, step uint32) {
		t.Helper()
		now = start.Add(time.Duration(minute) * time.Minute)
		st.env.reconcile(t.Context())
		if got := st.env.sessions["claude:s1"].proto().StallStep; got != step {
			t.Fatalf("at minute %d: step %d, want %d", minute, got, step)
		}
	}
	check(0, 0)
	check(12, 1)
	a.AgentStatus = herdr.StatusBlocked
	check(13, 0)
	check(80, 0)
	a.AgentStatus = herdr.StatusWorking
	check(81, 0)
	check(93, 0)
	check(111, 2)
	// A blocked/working change coalesced between two snapshots is progress.
	a.StateChangeSeq += 2
	check(112, 0)
	check(142, 0)
	check(172, 3)
	// A completed turn in the same gap resets the backoff.
	a.CompletionSeq++
	check(173, 0)
	check(185, 1)
}

func (h *stallHost) Read(ctx context.Context, r herdr.ReadRequest) (*herdr.ReadResult, error) {
	h.reads = append(h.reads, r)
	return h.fakeHost.Read(ctx, r)
}

func TestHerdrStallReports(t *testing.T) {
	ctx := t.Context()
	cfg, transcript, full := claudeSetup(t, 1)
	host := &stallHost{fakeHost: newFakeHost()}
	const pane = "w1:p1"
	host.snap.Panes = []herdr.Pane{{PaneID: pane, Agent: "claude", AgentStatus: herdr.StatusWorking, Cwd: "/home/me/proj"}}
	host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 4242, Argv0: "claude"}}}
	env := NewEnv("native", host, []agent.Adapter{&claude.Adapter{ConfigDir: cfg}}, nil)
	start := time.Unix(1000, 0)
	now := start
	env.now = func() time.Time { return now }
	up := &fakeUplink{}
	env.uplink = up
	reconcileAt := func(elapsed time.Duration) {
		now = start.Add(elapsed)
		env.reconcile(ctx)
	}
	wantReport := func(count int, since int64, step uint32) {
		t.Helper()
		var sessions []*pb.DaemonSession
		for _, ev := range up.snapshot() {
			sessions = append(sessions, ev.GetSessionsReport().GetSessions()...)
		}
		if len(sessions) != count {
			t.Fatalf("at %v: got %d session reports, want %d", now.Sub(start), len(sessions), count)
		}
		if s := sessions[count-1]; s.StalledSinceMs != since || s.StallStep != step {
			t.Fatalf("at %v: got stall (%d, %d), want (%d, %d)", now.Sub(start), s.StalledSinceMs, s.StallStep, since, step)
		}
	}

	reconcileAt(0)
	env.tailAll(ctx)
	for minute := 1; minute <= 12; minute++ {
		host.setScreen(pane, fmt.Sprintf("output\n✶ Thinking… (%ds · ↓ %d tokens)", minute*60, minute))
		reconcileAt(time.Duration(minute) * time.Minute)
		reconcileAt(time.Duration(minute)*time.Minute + time.Second)
	}
	wantReport(2, start.UnixMilli(), 1)
	if len(host.reads) != 12 {
		t.Fatalf("got %d screen reads over 12 quiet minutes, want 12", len(host.reads))
	}
	for _, read := range host.reads {
		if read.PaneID != pane || read.Source != herdr.SourceVisible || read.Format != herdr.FormatText {
			t.Fatalf("unexpected screen request: %+v", read)
		}
	}
	host.setScreen(pane, "output\ntool finished")
	reconcileAt(13 * time.Minute)
	wantReport(3, 0, 0)
	reconcileAt(42 * time.Minute)
	wantReport(3, 0, 0)
	reconcileAt(43 * time.Minute)
	wantReport(4, start.Add(13*time.Minute).UnixMilli(), 2)

	now = start.Add(44 * time.Minute)
	if err := os.WriteFile(transcript, full, 0600); err != nil {
		t.Fatal(err)
	}
	env.tailAll(ctx)
	wantReport(5, 0, 0)
	reads := len(host.reads)
	reconcileAt(44*time.Minute + 30*time.Second)
	if len(host.reads) != reads {
		t.Fatal("read the screen within a minute of transcript progress")
	}
	reconcileAt(104 * time.Minute)
	wantReport(6, start.Add(44*time.Minute).UnixMilli(), 3)
	host.setStatus(pane, herdr.StatusDone)
	reconcileAt(105 * time.Minute)
	wantReport(7, 0, 0)
	host.setStatus(pane, herdr.StatusWorking)
	reconcileAt(106 * time.Minute)
	reconcileAt(118 * time.Minute)
	wantReport(9, start.Add(106*time.Minute).UnixMilli(), 1)
	s := env.sessions["claude:s1"]
	s.tr = shortTranscriptBatches{s.adapter.OpenTranscript(transcript, s.tr.History(), "")}
	s.prevCursor, s.nextSeq = "", 1
	env.tailAll(ctx)
	wantReport(9, start.Add(106*time.Minute).UnixMilli(), 1)
	if sent := host.sentLog(); len(sent) != 0 {
		t.Fatalf("stall detector wrote to the host: %v", sent)
	}
}
