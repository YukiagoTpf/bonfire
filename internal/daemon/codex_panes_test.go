package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestCodexPaneOwnership(t *testing.T) {
	const (
		paneA   = "w1:p1"
		paneB   = "w1:p2"
		cwd     = "/home/me/project"
		threadA = "019abcde-0000-7000-8000-000000000001"
		threadB = "019abcde-0000-7000-8000-000000000002"
		threadC = "019abcde-0000-7000-8000-000000000003"
	)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[tui]\nstatus_line = [\"thread-id\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	day := time.Now()
	dir := filepath.Join(home, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRollout := func(id string) {
		t.Helper()
		data := `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + cwd + `"}}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, "rollout-x-"+id+".jsonl"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report := &herdr.AgentSession{Agent: "codex", Kind: "id", Value: threadB, Source: "herdr:codex"}
	host := newFakeHost()
	for _, p := range []string{paneA, paneB} {
		host.snap.Panes = append(host.snap.Panes, herdr.Pane{PaneID: p, Agent: "codex", AgentStatus: herdr.StatusIdle, Cwd: cwd})
		host.procs[p] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: os.Getpid(), Argv0: "codex", Argv: []string{"codex"}}}}
	}
	fixture, err := os.ReadFile("../agent/codex/testdata/screens/thread_id.ansi.txt")
	if err != nil {
		t.Fatal(err)
	}
	show := func(pane, thread string) {
		host.setScreen(pane, strings.ReplaceAll(string(fixture), "00000000-0000-7000-8000-000000000001", thread))
	}
	ad := &codex.Adapter{Home: home}
	env := NewEnv("native", host, []agent.Adapter{ad}, nil)
	act := NewActions(env, &Config{}, []agent.Adapter{ad}, "", "", nil)
	assertPane := func(pane, id string) {
		t.Helper()
		if got := env.sessionInPane(pane); got != "codex:"+id {
			t.Fatalf("%s maps to %q, want %s", pane, got, id)
		}
	}
	check := func(thread string) (string, error) {
		pane, _, err := act.pane(t.Context(), "codex:"+thread)
		return pane, err
	}
	assertBlocked := func(thread string) {
		t.Helper()
		_, err := check(thread)
		pe, ok := err.(*protocol.Error)
		if !ok || pe.Msg.GetRefusal().GetRefusal() != pb.Refusal_REFUSAL_PANE_UNVERIFIED {
			t.Fatalf("expected unverified refusal for %s, got %v", thread, err)
		}
		env.mu.Lock()
		defer env.mu.Unlock()
		for _, s := range env.sessionsReportLocked().GetSessionsReport().GetSessions() {
			if s.SessionId == "codex:"+thread && s.PaneId == "" && s.HostStatus == pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED {
				return
			}
		}
		t.Fatalf("missing unverified summary for %s", thread)
	}

	// Initially A is in startup and has neither a footer nor a rollout.
	panes := host.snap.Panes
	host.snap.Panes = panes[:1]
	env.reconcile(t.Context())
	assertPane(paneA, "pane-"+paneA)

	// The service posts B's native ID to A. The screens name both panes,
	// including the new thread in A whose first turn has not started yet.
	host.snap.Panes = panes
	panes[0].AgentSession = report
	show(paneA, threadA)
	show(paneB, threadB)
	writeRollout(threadB)
	env.reconcile(t.Context())
	assertPane(paneB, threadB)
	assertPane(paneA, threadA)
	if got := env.sessions["codex:"+threadA].renamed; got != "codex:pane-"+paneA {
		t.Fatalf("provisional rename = %q", got)
	}
	if pane, err := check(threadB); err != nil || pane != paneB {
		t.Fatalf("write guard for B = %q, %v", pane, err)
	}

	// A title change has no effect. The same foreground TUI in B can
	// resume C without changing its original argv or the hook hint.
	panes[0].TerminalTitle = "Renamed thread"
	host.procs[paneB].Foreground[0].Argv = []string{"codex", "resume", threadB}
	show(paneB, threadC)
	writeRollout(threadC)
	if pane, err := check(threadB); err == nil {
		t.Fatalf("allowed a write to stale B in %q", pane)
	}
	env.reconcile(t.Context())
	assertPane(paneA, threadA)
	assertPane(paneB, threadC)

	// Two verified claims still conflict. Closing one resolves the
	// conflict only because the survivor still displays C.
	show(paneA, threadC)
	env.reconcile(t.Context())
	assertBlocked(threadC)
	if err := act.SendKeys(t.Context(), &pb.SendKeys{Session: &pb.SessionRef{SessionId: "codex:" + threadC}, Keys: []string{"enter"}}); !typedNothing(err) {
		t.Fatalf("ambiguous key send = %v", err)
	}
	host.snap.Panes = panes[1:]
	env.reconcile(t.Context())
	assertPane(paneB, threadC)
	host.setScreen(paneB, "")
	env.reconcile(t.Context())
	assertBlocked(threadC)
	show(paneB, threadC)
	env.reconcile(t.Context())
	if err := act.SendKeys(t.Context(), &pb.SendKeys{Session: &pb.SessionRef{SessionId: "codex:" + threadC}, Keys: []string{"esc"}}); err != nil {
		t.Fatalf("verified key send: %v", err)
	}

	// Closing B while A has only the stale service report for B
	// cannot let A inherit B's conversation.
	host.snap.Panes = panes[:1]
	host.setScreen(paneA, "")
	env.reconcile(t.Context())
	assertBlocked(threadB)
	// Restarting the daemon loses its in-memory proof, but the dedicated
	// footer setting still prevents a stale report from being trusted.
	restarted := NewEnv("native", host, []agent.Adapter{ad}, nil)
	restarted.reconcile(t.Context())
	if !restarted.ambiguousSession("codex:" + threadB) {
		t.Fatal("a restart trusted the stale service report")
	}
	if got := host.sentLog(); len(got) != 1 || got[0] != "keys "+paneB+" esc" {
		t.Fatalf("unexpected writes: %v", got)
	}
}
