package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func claudePair(t *testing.T) (*rev1Rig, *Actions, func(int, string)) {
	t.Helper()
	const cwd = "/home/me/proj"
	r := newRev1Rig(t, nil)
	config := t.TempDir()
	dir := filepath.Join(config, "sessions")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writePID := func(pid int, id string) {
		t.Helper()
		record := fmt.Sprintf(`{"pid":%d,"sessionId":%q,"cwd":%q}`, pid, id, cwd)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(pid)+".json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	adapters := []agent.Adapter{&claude.Adapter{ConfigDir: config}}
	r.env = NewEnv("native", r.host, adapters, nil)
	r.env.uplink = r.link
	for i, pane := range []string{"w1:p1", "w1:p2"} {
		r.host.snap.Panes = append(r.host.snap.Panes, herdr.Pane{PaneID: pane, TerminalID: "term-" + pane,
			Agent: "claude", Cwd: cwd, AgentStatus: herdr.StatusWorking})
		r.host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 4242 + i, Argv0: "claude"}}}
	}
	act := NewActions(r.env, &Config{}, adapters, "", "", nil)
	return r, act, writePID
}

func requireClaudeWritable(t *testing.T, r *rev1Rig, act *Actions) {
	t.Helper()
	const id = "claude:c"
	if s := r.summaryByID(t, id); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING || s.GetPaneId() != "w1:p2" {
		t.Fatalf("the other Claude pane changed state: %v", s)
	}
	if err := act.SendKeys(t.Context(), &pb.SendKeys{Session: &pb.SessionRef{SessionId: id}, Keys: []string{"esc"}}); err != nil {
		t.Fatalf("the other Claude pane refused a write: %v", err)
	}
	if sent := r.host.sentLog(); len(sent) != 1 || sent[0] != "keys w1:p2 esc" {
		t.Fatalf("unexpected writes: %q", sent)
	}
}

func TestF18Rev3ClaudeClearKeepsPaneAndContinuation(t *testing.T) {
	r, act, writePID := claudePair(t)
	writePID(4242, "a")
	writePID(4243, "c")
	r.env.reconcile(t.Context())
	r.flush(t)
	if s := r.summaryByID(t, "claude:a"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING {
		t.Fatalf("the original Claude session was not working: %v", s)
	}
	writePID(4242, "b") // /clear updates the PID file in place.
	r.env.reconcile(t.Context())
	r.flush(t)
	requireClaudeWritable(t, r, act)
	if s := r.summaryByID(t, "claude:b"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING || s.GetPaneId() != "w1:p1" {
		t.Fatalf("the new Claude session did not take the original pane: %v", s)
	}
	if s := r.summaryByID(t, "claude:a"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING ||
		s.GetContinuedBy() != "claude:b" || s.GetTrouble() != nil {
		t.Fatalf("Claude /clear did not continue the old session: %v", s)
	}
}

func TestF18Rev3ClaudeStartupDoesNotHideOtherPane(t *testing.T) {
	r, act, writePID := claudePair(t)
	writePID(4243, "c") // The other Claude process has not written its PID file.
	r.env.reconcile(t.Context())
	r.flush(t)
	requireClaudeWritable(t, r, act)
}

func (r *rev1Rig) restart(t *testing.T, ad agent.Adapter) {
	t.Helper()
	if err := r.link.Close("restart daemon"); err != nil {
		t.Fatal(err)
	}
	r.env = NewEnv("native", r.host, []agent.Adapter{ad}, nil)
	r.connect(t)
}

func TestF18Rev3CleanFirstReportHoldsMissingClaim(t *testing.T) {
	r := newRev1Rig(t, nil)
	r.host.instance("same-server")
	r.step(t, "z")
	r.step(t, "z", "y")
	r.restart(t, r.env.adapters["codex"])
	now := time.Unix(1800000000, 0)
	r.env.now = func() time.Time { return now }
	r.step(t, "w", "y")
	for _, id := range []string{"w", "y", "z"} {
		requireRev2Unverified(t, r, id)
	}
	for _, d := range []time.Duration{20 * time.Second, 20 * time.Second, 5 * time.Second} {
		now = now.Add(d)
		r.step(t, "w", "y")
	}
	requireRev2QuietEnd(t, r, "z")
	if s := r.summary(t, "w"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING || s.GetPaneId() != "w1:p1" {
		t.Fatalf("stable first claim did not recover: %v", s)
	}
}

func TestF18Rev3ContinuousFlapExpiresMissingClaim(t *testing.T) {
	r := newRev1Rig(t, nil)
	start := time.Unix(1800000000, 0)
	now := start
	r.env.now = func() time.Time { return now }
	r.step(t, "x", "x")
	for i := 1; i <= 18; i++ {
		now = start.Add(min(time.Duration(i)*20*time.Second, 6*time.Minute-time.Second))
		id := []string{"y", "z"}[i%2]
		r.step(t, id, id)
	}
	requireRev2Unverified(t, r, "x")
	now = start.Add(6 * time.Minute)
	r.step(t, "y", "y")
	requireRev2QuietEnd(t, r, "x")
	requireRev2Unverified(t, r, "y")
}

func TestF18Rev3ConfirmedRestartIncludesHeldClaims(t *testing.T) {
	r := newRev1Rig(t, nil)
	r.host.instance("server-a")
	r.step(t, "z")
	r.step(t, "z", "w")
	r.restart(t, r.env.adapters["codex"])
	r.step(t, "y", "y")
	requireRev2Unverified(t, r, "z")
	requireRev2Unverified(t, r, "w")
	r.host.instance("")
	r.step(t, "y", "y")
	requireRev2Unverified(t, r, "z")
	requireRev2Unverified(t, r, "w")
	r.host.instance("server-b")
	r.step(t)
	z, w := r.summary(t, "z").GetTrouble(), r.summary(t, "w").GetTrouble()
	if z.GetBatchId() == "" || z.GetBatchId() != w.GetBatchId() || z.GetBatchSize() != 2 || w.GetBatchSize() != 2 {
		t.Fatalf("confirmed restart failed to batch both previously working sessions: %v / %v", z, w)
	}
}

func TestF18Rev3FooterUnverifiedDoesNotHoldMissingClaim(t *testing.T) {
	r := newRev1Rig(t, nil)
	r.host.instance("same-server")
	r.step(t, "z")
	ad := r.env.adapters["codex"].(*codex.Adapter)
	if err := os.WriteFile(filepath.Join(ad.Home, "config.toml"), []byte("[tui]\nstatus_line = [\"thread-id\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.restart(t, ad)
	r.step(t, "y", "y")
	requireRev2Unverified(t, r, "y")
	if s := r.summary(t, "z"); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_NOT_RUNNING ||
		s.GetTrouble().GetKind() != pb.SessionTroubleKind_SESSION_TROUBLE_KIND_INTERRUPTED {
		t.Fatalf("an unrelated footer claim held the missing session: %v", s)
	}
}
