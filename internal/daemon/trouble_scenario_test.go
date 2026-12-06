package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Scenario 1 (docs/protocol.md §5.10): a working session whose screen only
// moves the spinner and the clock stalls at 12, 30 and 60 minutes. Real
// screen text or a transcript entry clears it. The same turn then waits 30
// minutes, then 60. A new turn starts again at 12. minutes = 0 stays off.
func TestScenarioStallLadder(t *testing.T) {
	ctx := t.Context()
	cfg, transcript, full := claudeSetup(t, 1)
	host := &stallHost{fakeHost: newFakeHost()}
	const pane = "w1:p1"
	host.snap.Panes = []herdr.Pane{{
		PaneID: pane, Agent: "claude", AgentStatus: herdr.StatusWorking, Cwd: "/home/me/proj",
	}}
	host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 4242, Argv0: "claude"}}}
	env := NewEnv("native", host, []agent.Adapter{&claude.Adapter{ConfigDir: cfg}}, nil)
	start := time.Unix(1_700_000_000, 0).UTC()
	now := start
	env.now = func() time.Time { return now }
	up := &fakeUplink{}
	env.uplink = up

	setScreen := func(body string) {
		t.Helper()
		host.setScreen(pane, "output\n"+body)
	}
	reconcile := func(at time.Duration) {
		t.Helper()
		now = start.Add(at)
		env.reconcile(ctx)
	}
	check := func(since time.Time, step uint32) {
		t.Helper()
		s := env.sessions["claude:s1"]
		if s == nil {
			t.Fatal("session claude:s1 was not reported")
		}
		gotSince, gotStep := s.proto().StalledSinceMs, s.proto().StallStep
		var wantSince int64
		if step != 0 {
			wantSince = since.UnixMilli()
		}
		if gotSince != wantSince || gotStep != step {
			t.Fatalf("at %v: session stall since=%d step=%d, want since=%d step=%d",
				now.Sub(start), gotSince, gotStep, wantSince, step)
		}
		var reported *pb.DaemonSession
		for _, ev := range up.snapshot() {
			for _, row := range ev.GetSessionsReport().GetSessions() {
				if row.SessionId == "claude:s1" {
					reported = row
				}
			}
		}
		if reported == nil || reported.StalledSinceMs != gotSince || reported.StallStep != gotStep {
			t.Fatalf("at %v: last SessionsReport %+v does not match the session stall", now.Sub(start), reported)
		}
	}

	setScreen("✶ Thinking… (0s · ↓ 0 tokens)")
	reconcile(0)
	env.tailAll(ctx)
	if len(host.reads) != 0 {
		t.Fatalf("read the screen before a quiet minute: %d", len(host.reads))
	}
	check(time.Time{}, 0)

	for minute := 1; minute <= 60; minute++ {
		setScreen(fmt.Sprintf("✶ Thinking… (%ds · ↓ %d tokens)", minute*60, minute))
		reconcile(time.Duration(minute) * time.Minute)
		var step uint32
		switch {
		case minute >= 60:
			step = 3
		case minute >= 30:
			step = 2
		case minute >= 12:
			step = 1
		}
		check(start, step)
		if minute == 12 && len(host.reads) != 12 {
			t.Fatalf("screen reads in the first 12 quiet minutes: %d, want 12", len(host.reads))
		}
	}
	reads := len(host.reads)
	reconcile(60*time.Minute + 30*time.Second)
	if len(host.reads) != reads {
		t.Fatal("read the screen again within a minute")
	}
	check(start, 3)

	// A real screen change is progress: the stall clears, and this turn's
	// next stall is the 30-minute gate (step 2), not another 12. Later
	// frames keep that line and only move the spinner and the clock.
	host.setScreen(pane, "output\ntool finished")
	progress := start.Add(61 * time.Minute)
	reconcile(61 * time.Minute)
	check(time.Time{}, 0)
	for minute := 62; minute <= 91; minute++ {
		setScreen(fmt.Sprintf("tool finished\n✶ Thinking… (%dm · ↓ %d tokens)", minute, minute))
		reconcile(time.Duration(minute) * time.Minute)
		var step uint32
		since := time.Time{}
		if minute >= 91 {
			step, since = 2, progress
		}
		check(since, step)
	}

	// A new transcript entry clears it. The next gate in this turn is 60
	// minutes (step 3), not 30.
	now = start.Add(92 * time.Minute)
	if err := os.WriteFile(transcript, full, 0o600); err != nil {
		t.Fatal(err)
	}
	env.tailAll(ctx)
	check(time.Time{}, 0)
	transcriptAt := now
	for _, minute := range []int{93, 122, 151, 152} {
		setScreen(fmt.Sprintf("tool finished\n✶ Thinking… (%dm · ↓ %d tokens)", minute, minute))
		reconcile(time.Duration(minute) * time.Minute)
		var step uint32
		since := time.Time{}
		if minute >= 152 {
			step, since = 3, transcriptAt
		}
		check(since, step)
	}

	// The turn ends, then a new one starts. The first gate is 12 again.
	host.setStatus(pane, herdr.StatusDone)
	reconcile(153 * time.Minute)
	check(time.Time{}, 0)
	host.setStatus(pane, herdr.StatusWorking)
	turned := start.Add(154 * time.Minute)
	reconcile(154 * time.Minute)
	check(time.Time{}, 0)
	for minute := 155; minute <= 166; minute++ {
		setScreen(fmt.Sprintf("tool finished\n✶ Thinking… (%dm · ↓ %d tokens)", minute, minute))
		reconcile(time.Duration(minute) * time.Minute)
		var step uint32
		since := time.Time{}
		if minute >= 166 {
			step, since = 1, turned
		}
		check(since, step)
	}
	if sent := host.sentLog(); len(sent) != 0 {
		t.Fatalf("stall handling wrote to the session: %v", sent)
	}
}

func TestScenarioStallDisabled(t *testing.T) {
	ctx := t.Context()
	cfg, _, _ := claudeSetup(t, 1)
	host := &stallHost{fakeHost: newFakeHost()}
	const pane = "w1:p1"
	host.snap.Panes = []herdr.Pane{{
		PaneID: pane, Agent: "claude", AgentStatus: herdr.StatusWorking, Cwd: "/home/me/proj",
	}}
	host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 4242, Argv0: "claude"}}}
	env := NewEnv("native", host, []agent.Adapter{&claude.Adapter{ConfigDir: cfg}}, nil)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[stall]\nminutes = 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(path)
	if err != nil || loaded.Stall.Minutes == nil || *loaded.Stall.Minutes != 0 {
		t.Fatalf("config minutes = 0: %+v %v", loaded, err)
	}
	env.stallMinutes = loaded.Stall.Minutes
	start := time.Unix(1_700_000_000, 0).UTC()
	now := start
	env.now = func() time.Time { return now }
	host.setScreen(pane, "output\n✶ Thinking… (1s)")
	for _, at := range []time.Duration{0, 12 * time.Minute, time.Hour, 24 * time.Hour} {
		now = start.Add(at)
		host.setScreen(pane, fmt.Sprintf("output\n✶ Thinking… (%s)", at))
		env.reconcile(ctx)
		s := env.sessions["claude:s1"]
		if s == nil {
			t.Fatal("session missing")
		}
		if since, step := s.proto().StalledSinceMs, s.proto().StallStep; since != 0 || step != 0 {
			t.Fatalf("at %v with minutes = 0: since=%d step=%d", at, since, step)
		}
	}
	if len(host.reads) != 0 {
		t.Fatalf("disabled stall read the screen %d times", len(host.reads))
	}
	if sent := host.sentLog(); len(sent) != 0 {
		t.Fatalf("disabled stall wrote to the session: %v", sent)
	}
}
