package daemon

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
)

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
