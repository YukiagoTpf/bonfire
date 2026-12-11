package daemon

import (
	"bytes"
	"context"
	"log/slog"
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
	if err := sendTestCodexKey(t, act, "pane-"+paneA); refusalOf(err) != pb.Refusal_REFUSAL_PANE_UNVERIFIED {
		t.Fatalf("startup without a footer authorized a write: %v", err)
	}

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

	// /new changes B's footer while its original resume argv and the
	// shared service hint still name the old thread.
	panes[0].TerminalTitle = "Renamed thread"
	host.procs[paneB].Foreground[0].Argv = []string{"codex", "resume", threadB}
	show(paneB, threadC)
	writeRollout(threadC)
	if err := sendTestCodexKey(t, act, threadB); refusalOf(err) != pb.Refusal_REFUSAL_PANE_UNVERIFIED || !typedNothing(err) {
		t.Fatalf("mismatched footer should refuse before writing: %v", err)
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

func defaultCodexRollouts(t *testing.T, cwd string, ids ...string) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", time.Now().Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		data := `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + cwd + `"}}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, "rollout-x-"+id+".jsonl"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func codexSessionHint(id string) *herdr.AgentSession {
	return &herdr.AgentSession{Agent: "codex", Kind: "id", Value: id, Source: "herdr:codex"}
}

func TestCodexDefaultFollowsHookAfterBonfireResume(t *testing.T) {
	const pane, cwd = "w1:p1", "/home/me/project"
	const oldID = "00000000-0000-7000-8000-000000000001"
	const newID = "00000000-0000-7000-8000-000000000002"
	host := newFakeHost()
	host.snap.Panes = []herdr.Pane{{PaneID: pane, Agent: "codex", Cwd: cwd, AgentSession: codexSessionHint(oldID)}}
	argv := []string{"codex", "resume", oldID}
	host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: os.Getpid(), Argv0: "codex", Argv: argv}}}
	ad := []agent.Adapter{&codex.Adapter{Home: defaultCodexRollouts(t, cwd, oldID, newID)}}
	env := NewEnv("native", host, ad, nil)
	act := NewActions(env, &Config{}, ad, "", "", nil)
	env.KeepLaunches(filepath.Join(t.TempDir(), "launched-panes.json"))
	env.expectLaunch("codex:"+oldID, "codex", pane)
	env.reconcile(t.Context())
	if s := env.sessions["codex:"+oldID]; s == nil || !s.live || !s.launched {
		t.Fatalf("initial launched session = %+v", s)
	}

	// /new changes the service's current conversation but not the TUI's
	// PID, argv or Bonfire's launch record.
	host.snap.Panes[0].AgentSession = codexSessionHint(newID)
	env.reconcile(t.Context())
	if got := env.sessionInPane(pane); got != "codex:"+newID {
		t.Fatalf("after /new, pane has %q", got)
	}
	if err := sendTestCodexKey(t, act, oldID); refusalOf(err) != pb.Refusal_REFUSAL_SESSION_OFFLINE {
		t.Fatalf("previous conversation: %v", err)
	}
	if err := sendTestCodexKey(t, act, newID); err != nil {
		t.Fatalf("current conversation: %v", err)
	}
	if got := strings.Join(host.sentLog(), ";"); got != "keys "+pane+" esc" {
		t.Fatalf("keys = %q", got)
	}
}

func TestCodexDefaultResumesInNewPane(t *testing.T) {
	const oldPane, newPane, cwd, id = "w1:p1", "w1:p2", "/home/me/project", "legacy-id"
	host := newFakeHost()
	for i, pane := range []string{oldPane, newPane} {
		host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 1100 + i, Argv0: "codex", Argv: []string{"codex", "resume", "--last"}}}}
	}
	panes := []herdr.Pane{
		{PaneID: oldPane, Agent: "codex", Cwd: cwd, AgentSession: codexSessionHint(id)},
		{PaneID: newPane, Agent: "codex", Cwd: cwd, AgentSession: codexSessionHint(id)},
	}
	ad := []agent.Adapter{&codex.Adapter{Home: defaultCodexRollouts(t, cwd, id)}}
	env := NewEnv("native", host, ad, nil)
	act := NewActions(env, &Config{}, ad, "", "", nil)
	host.snap.Panes = panes[:1]
	env.reconcile(t.Context())
	if err := sendTestCodexKey(t, act, id); err != nil {
		t.Fatalf("original pane: %v", err)
	}
	host.snap.Panes = nil
	env.reconcile(t.Context())
	host.snap.Panes = panes[1:]
	env.reconcile(t.Context())
	if err := sendTestCodexKey(t, act, id); err != nil {
		t.Fatalf("resumed in new pane: %v", err)
	}
	if got := strings.Join(host.sentLog(), ";"); got != "keys "+oldPane+" esc;keys "+newPane+" esc" {
		t.Fatalf("keys = %q", got)
	}
}

func TestF18CodexDefaultDuplicateClaims(t *testing.T) {
	const paneA, paneB, cwd, id = "w1:p1", "w1:p2", "/home/me/project", "legacy-id"
	const sid = "codex:" + id
	host := newFakeHost()
	panes := []herdr.Pane{
		{PaneID: paneA, Agent: "codex", AgentStatus: herdr.StatusWorking, Cwd: cwd, AgentSession: codexSessionHint(id)},
		{PaneID: paneB, Agent: "codex", AgentStatus: herdr.StatusWorking, Cwd: cwd, AgentSession: codexSessionHint(id)},
	}
	for i, pane := range panes {
		host.procs[pane.PaneID] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 1100 + i, Argv0: "codex"}}}
	}
	ad := []agent.Adapter{&codex.Adapter{Home: defaultCodexRollouts(t, cwd, id, "different-id")}}
	var log bytes.Buffer
	env := NewEnv("native", host, ad, slog.New(slog.NewTextHandler(&log, nil)))
	now := time.Now()
	env.now = func() time.Time { return now }
	act := NewActions(env, &Config{}, ad, "", "", nil)
	up := &fakeUplink{}
	env.uplink = up
	reported := func() *pb.DaemonSession {
		events := up.snapshot()
		for i := len(events) - 1; i >= 0; i-- {
			if report := events[i].GetSessionsReport(); report != nil {
				for _, s := range report.GetSessions() {
					if s.SessionId == sid {
						return s
					}
				}
				return nil
			}
		}
		return nil
	}
	host.snap.Panes = panes[:1]
	env.reconcile(t.Context())
	env.tailAll(t.Context())
	if err := env.reportSessions(t.Context()); err != nil {
		t.Fatal(err)
	}
	history := reported().GetHistory()
	if history == "" || reported().GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING {
		t.Fatalf("initial session report: %v", reported())
	}
	binding := env.terminalBinding(sid)
	host.snap.Panes = panes
	env.reconcile(t.Context())
	if s := reported(); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED || s.GetPaneId() != "" || s.GetHistory() != history {
		t.Fatalf("duplicate claim report: %v", s)
	}
	if strings.Contains(log.String(), "session ended") {
		t.Fatalf("ambiguity logged an end: %s", &log)
	}
	if err := sendTestCodexKey(t, act, id); refusalOf(err) != pb.Refusal_REFUSAL_PANE_UNVERIFIED || !typedNothing(err) {
		t.Fatalf("duplicate claim did not refuse the key: %v", err)
	}
	if reason := binding.endReason(env.terminalBinding(sid)); reason != "pane_unverified" {
		t.Fatalf("existing control binding ended with %q", reason)
	}
	host.snap.Panes = panes[1:]
	env.reconcile(t.Context())
	if s := reported(); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_WORKING || s.GetPaneId() != paneB || s.GetHistory() != history {
		t.Fatalf("sole surviving claim: %v", s)
	}

	// Distinct default claims can coexist in the same directory.
	host.snap.Panes = panes
	panes[0].AgentSession = codexSessionHint("different-id")
	env.reconcile(t.Context())
	if err := sendTestCodexKey(t, act, "different-id"); refusalOf(err) != pb.Refusal_REFUSAL_PANE_UNVERIFIED {
		t.Fatalf("new claim in the recently conflicted directory: %v", err)
	}
	for _, d := range []time.Duration{20 * time.Second, 20 * time.Second, 5 * time.Second} {
		now = now.Add(d)
		env.reconcile(t.Context())
	}
	for _, id := range []string{id, "different-id"} {
		if err := sendTestCodexKey(t, act, id); err != nil {
			t.Fatalf("distinct claim %s: %v", id, err)
		}
	}
	if got := strings.Join(host.sentLog(), ";"); got != "keys "+paneB+" esc;keys "+paneA+" esc" {
		t.Fatalf("keys = %q", got)
	}

	panes[0].AgentSession = codexSessionHint(id)
	env.reconcile(t.Context())
	host.snap.Panes = nil
	env.reconcile(t.Context())
	if s := reported(); s.GetHostStatus() != pb.HostStatus_HOST_STATUS_PANE_UNVERIFIED {
		t.Fatalf("a last claim within the grace period was lost: %v", s)
	}
	now = now.Add(paneAmbiguityGrace)
	env.reconcile(t.Context())
	if s := reported(); s != nil || strings.Count(log.String(), "msg=\"session ended\" env=native session="+sid+"\n") != 1 {
		t.Fatalf("lost all claims: report=%v, log=%s", s, &log)
	}
}

func sendTestCodexKey(t *testing.T, act *Actions, id string) error {
	t.Helper()
	return act.SendKeys(t.Context(), &pb.SendKeys{Session: &pb.SessionRef{SessionId: "codex:" + id}, Keys: []string{"esc"}})
}

func TestCodexApprovalKeepsVerifiedPane(t *testing.T) {
	const pane = "w1:p1"
	const sid = "codex:00000000-0000-7000-8000-000000000001"
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[tui]\nstatus_line = [\"thread-id\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	host := newFakeHost()
	host.snap.Panes = []herdr.Pane{{PaneID: pane, TerminalID: "term-1", Agent: "codex", Cwd: "/home/me/project", AgentStatus: herdr.StatusIdle}}
	host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: os.Getpid(), Argv0: "codex"}}}
	host.setScreen(pane, codexScreen(t, "thread_id_composer_border"))
	ad := []agent.Adapter{&codex.Adapter{Home: home}}
	env := NewEnv("native", host, ad, nil)
	now := time.Now()
	env.now = func() time.Time { return now }
	action := NewActions(env, &Config{}, ad, "", "", nil)
	dialogs := NewScreenDialogs(env, NewInteractions(env, ad, nil), action, nil)
	up := &fakeUplink{}
	dialogs.SetUplink(t.Context(), up)
	env.reconcile(t.Context())
	if got := env.sessionInPane(pane); got != sid {
		t.Fatalf("bordered footer got %q", got)
	}

	terms := NewTerminals(env, nil, "", "", func(ctx context.Context, id string) (string, error) {
		target, _, _, err := action.resolvePane(ctx, id, "", true)
		return target, err
	}, nil)
	terms.start = func(context.Context, herdr.TerminalOptions) (termProc, error) {
		p := &fakeProc{msgs: make(chan herdr.TerminalMessage, 8), done: make(chan struct{})}
		p.frame(true, "terminal")
		return p, nil
	}
	ref := &pb.SessionRef{SessionId: sid}
	open := func() {
		t.Helper()
		st, err := terms.Open(t.Context(), &pb.TerminalOpen{Session: ref, Control: &pb.TerminalSize{Cols: 80, Rows: 24}})
		if err != nil || st.GetMode() != pb.TerminalMode_TERMINAL_MODE_CONTROL {
			t.Fatalf("control = %v, %v", st, err)
		}
	}
	t.Cleanup(func() { terms.Close(sid) })
	open()
	binding := env.terminalBinding(sid)

	now = now.Add(time.Second)
	host.setScreen(pane, codexScreen(t, "thread_id_approval"))
	env.reconcile(t.Context())
	if got := env.statusOfSession(sid); got != herdr.StatusBlocked {
		t.Fatalf("approval status = %q", got)
	}
	terms.checkControllers()
	if held := env.terminalBinding(sid); held != binding {
		t.Fatalf("approval invalidated the control binding: %+v", held)
	}
	open() // the existing controller is reusable
	terms.Close(sid)
	open() // a fresh controller can also verify the still-visible approval
	dialogs.scan(t.Context())
	card := lastOpened(up)
	if card.GetPermission().GetToolName() != "exec" {
		t.Fatalf("approval card = %v", card)
	}
	// The first sighting had recent proof. Keeping that very same
	// approval on screen keeps the card usable while the user decides.
	now = now.Add(time.Minute)
	env.reconcile(t.Context())
	if env.unverifiedPane(sid) {
		t.Fatal("the unchanged approval lost its verified pane")
	}
	if _, _, err := action.pane(t.Context(), sid); refusalOf(err) != pb.Refusal_REFUSAL_PANE_UNVERIFIED {
		t.Fatalf("generic writer could use approval proof: %v", err)
	}
	host.procs[pane].Foreground[0].PID++
	answer := &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{Allow: true}}}
	if _, err := dialogs.Resolve(t.Context(), card.Id, answer); refusalOf(err) != pb.Refusal_REFUSAL_PANE_UNVERIFIED {
		t.Fatalf("approval in a replacement process: %v", err)
	}
	host.procs[pane].Foreground[0].PID--
	if handled, err := dialogs.Resolve(t.Context(), card.Id, answer); !handled || err != nil {
		t.Fatalf("approval resolution: handled=%t, %v", handled, err)
	}
	if got := host.sentLog(); len(got) != 1 || got[0] != "keys "+pane+" enter" {
		t.Fatalf("approval keys = %v", got)
	}
}

type scrolledCodexHost struct {
	*fakeHost
	live string
	last herdr.ReadRequest
}

func (h *scrolledCodexHost) Read(ctx context.Context, req herdr.ReadRequest) (*herdr.ReadResult, error) {
	h.last = req
	if req.Source == herdr.SourceRecent {
		return &herdr.ReadResult{PaneID: req.PaneID, Text: h.live, Truncated: true}, nil
	}
	return h.fakeHost.Read(ctx, req)
}

func TestCodexScrolledPaneReadsLiveFooter(t *testing.T) {
	const pane, thread = "w1:p1", "00000000-0000-7000-8000-000000000001"
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[tui]\nstatus_line = [\"thread-id\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	screen := codexScreen(t, "thread_id_composer_border")
	host := &scrolledCodexHost{fakeHost: newFakeHost(), live: screen}
	host.snap.Panes = []herdr.Pane{{PaneID: pane, Agent: "codex", Cwd: "/home/me/project", Scroll: &herdr.Scroll{ViewportRows: 24}}}
	host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: os.Getpid(), Argv0: "codex"}}}
	host.setScreen(pane, screen)
	ad := []agent.Adapter{&codex.Adapter{Home: home}}
	env := NewEnv("native", host, ad, nil)
	act := NewActions(env, &Config{}, ad, "", "", nil)
	env.reconcile(t.Context())
	before := env.terminalBinding("codex:" + thread)
	host.snap.Panes[0].Scroll.OffsetFromBottom = 3
	host.setScreen(pane, strings.ReplaceAll(screen, thread, "00000000-0000-7000-8000-000000000002"))
	env.reconcile(t.Context())
	if after := env.terminalBinding("codex:" + thread); before.paneID != pane || after != before {
		t.Fatalf("binding while scrolled = %+v, originally %+v", after, before)
	}
	if host.last.Source != herdr.SourceRecent || host.last.Format != herdr.FormatANSI || host.last.Lines != 24 {
		t.Fatalf("identity read = %+v", host.last)
	}
	if _, _, _, err := act.resolvePane(t.Context(), "codex:"+thread, "", true); err != nil {
		t.Fatalf("terminal ownership while scrolled: %v", err)
	}
}
