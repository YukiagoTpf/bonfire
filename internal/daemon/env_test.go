package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/agent/codex"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// fakeHost is an in-memory herdr.
type fakeHost struct {
	mu     sync.Mutex
	snap   herdr.Snapshot
	procs  map[string]*herdr.ProcessInfo
	screen map[string]string
	sent   []string // "keys pane k1 k2", "prompt pane text", ...
	events chan herdr.Event
	// Called (without the lock) after keys are sent, to change the screen.
	onKeys func(pane string, keys []string)
	// Called (without the lock) after a prompt is sent, e.g. to end the agent.
	onPrompt func(pane, text string)
	// Called (without the lock) after text is typed.
	onInput func(pane, text string)
	// Returned by AgentPrompt after recording the prompt: typing broke midway.
	promptErr error
	lastEnv   map[string]string
}

func newFakeHost() *fakeHost {
	return &fakeHost{procs: map[string]*herdr.ProcessInfo{}, screen: map[string]string{}, events: make(chan herdr.Event, 16)}
}

func (h *fakeHost) setStatus(pane, status string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.snap.Panes {
		if h.snap.Panes[i].PaneID == pane {
			h.snap.Panes[i].AgentStatus = status
		}
	}
}

func (h *fakeHost) setAgent(pane, agent string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.snap.Panes {
		if h.snap.Panes[i].PaneID == pane {
			h.snap.Panes[i].Agent = agent
		}
	}
}

func (h *fakeHost) Ping(context.Context) (*herdr.Pong, error) {
	return &herdr.Pong{Version: "0.9.5"}, nil
}
func (h *fakeHost) Snapshot(context.Context) (*herdr.Snapshot, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A copy the caller may read while the fake changes its own (herdr
	// answers with a fresh snapshot each time).
	s := h.snap
	s.Workspaces = slices.Clone(h.snap.Workspaces)
	s.Tabs = slices.Clone(h.snap.Tabs)
	s.Panes = slices.Clone(h.snap.Panes)
	s.Layouts = slices.Clone(h.snap.Layouts)
	s.Agents = slices.Clone(h.snap.Agents)
	return &s, nil
}
func (h *fakeHost) Watch(ctx context.Context, _ []herdr.Subscription) (<-chan herdr.Event, error) {
	out := make(chan herdr.Event)
	go func() {
		defer close(out)
		for {
			select {
			case ev := <-h.events:
				out <- ev
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}
func (h *fakeHost) ProcessInfo(_ context.Context, pane string) (*herdr.ProcessInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.procs[pane], nil
}
func (h *fakeHost) PaneGet(_ context.Context, pane string) (*herdr.Pane, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.snap.Panes {
		if p.PaneID == pane {
			return &p, nil
		}
	}
	return nil, errors.New("pane is gone")
}
func (h *fakeHost) Read(_ context.Context, p herdr.ReadRequest) (*herdr.ReadResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return &herdr.ReadResult{PaneID: p.PaneID, Text: h.screen[p.PaneID]}, nil
}
func (h *fakeHost) record(s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sent = append(h.sent, s)
}
func (h *fakeHost) SendKeys(_ context.Context, pane string, keys []string) error {
	h.record("keys " + pane + " " + join(keys))
	if h.onKeys != nil {
		h.onKeys(pane, keys)
	}
	return nil
}

func (h *fakeHost) setScreen(pane, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.screen[pane] = text
}

func (h *fakeHost) sentLog() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.sent...)
}
func (h *fakeHost) SendInput(_ context.Context, pane, text string, keys []string) error {
	h.record("input " + pane + " " + text + " " + join(keys))
	if h.onInput != nil {
		h.onInput(pane, text)
	}
	return nil
}
func (h *fakeHost) AgentPrompt(_ context.Context, target, text string) (*herdr.Agent, error) {
	h.record("prompt " + target + " " + text)
	if h.onPrompt != nil {
		h.onPrompt(target, text)
	}
	h.mu.Lock()
	err := h.promptErr
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &herdr.Agent{PaneID: target}, nil
}
func (h *fakeHost) AgentWait(_ context.Context, target string, _ []string, _ time.Duration) (*herdr.Agent, error) {
	return &herdr.Agent{PaneID: target, AgentStatus: herdr.StatusIdle}, nil
}
func (h *fakeHost) WorkspaceCreate(_ context.Context, p herdr.WorkspaceCreate) (*herdr.Created, error) {
	h.record("workspace " + p.Label)
	h.mu.Lock()
	h.lastEnv = p.Env
	h.mu.Unlock()
	return &herdr.Created{Workspace: &herdr.Workspace{WorkspaceID: "w9"}, RootPane: herdr.Pane{PaneID: "w9:p1"}}, nil
}
func (h *fakeHost) TabCreate(_ context.Context, p herdr.TabCreate) (*herdr.Created, error) {
	h.record("tab " + p.WorkspaceID)
	h.mu.Lock()
	h.lastEnv = p.Env
	h.mu.Unlock()
	return &herdr.Created{RootPane: herdr.Pane{PaneID: "w1:p9"}}, nil
}
func (h *fakeHost) PaneClose(_ context.Context, pane string) error {
	h.record("close " + pane)
	return nil
}
func (h *fakeHost) PaneFocus(_ context.Context, pane string) error {
	h.record("focus " + pane)
	return nil
}

func join(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += ","
		}
		out += s
	}
	return out
}

// fakeUplink records what the env reports.
type fakeUplink struct {
	mu  sync.Mutex
	evs []*pb.Envelope
}

func (u *fakeUplink) Notify(_ context.Context, ev *pb.Envelope) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.evs = append(u.evs, ev)
	return nil
}

func (u *fakeUplink) snapshot() []*pb.Envelope {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]*pb.Envelope(nil), u.evs...)
}

func (u *fakeUplink) items(sessionID string) (n int, lastCursor string, reports []*pb.ItemsReport) {
	for _, ev := range u.snapshot() {
		if r := ev.GetItemsReport(); r != nil && r.SessionId == sessionID {
			n += len(r.Items)
			lastCursor = r.Cursor
			reports = append(reports, r)
		}
	}
	return
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// claudeSetup creates a Claude config dir with one running session whose
// transcript holds the first `part` bytes of the fixture.
func claudeSetup(t *testing.T, part int) (cfg string, transcript string, full []byte) {
	t.Helper()
	cfg = t.TempDir()
	full, err := os.ReadFile("../agent/claude/testdata/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if part <= 0 || part > len(full) {
		part = len(full)
	}
	transcript = filepath.Join(cfg, "projects", "-home-me-proj", "s1.jsonl")
	os.MkdirAll(filepath.Dir(transcript), 0o755)
	os.WriteFile(transcript, full[:part], 0o644)
	os.MkdirAll(filepath.Join(cfg, "sessions"), 0o755)
	os.WriteFile(filepath.Join(cfg, "sessions", "4242.json"), []byte(`{"pid":4242,"sessionId":"s1","cwd":"/home/me/proj"}`), 0o644)
	return cfg, transcript, full
}

func newTestEnv(t *testing.T, cfg string) (*Env, *fakeHost, context.Context) {
	t.Helper()
	host := newFakeHost()
	host.snap = herdr.Snapshot{
		Workspaces: []herdr.Workspace{{WorkspaceID: "w1", Label: "proj"}},
		Tabs:       []herdr.Tab{{TabID: "w1:t1", Label: "1"}},
		Panes: []herdr.Pane{{PaneID: "w1:p1", WorkspaceID: "w1", TabID: "w1:t1", Agent: "claude",
			AgentStatus: herdr.StatusWorking, Cwd: "/home/me/proj"}},
	}
	host.procs["w1:p1"] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 4242, Argv0: "claude", Argv: []string{"claude"}}}}
	env := NewEnv("native", host, []agent.Adapter{&claude.Adapter{ConfigDir: cfg}}, nil)
	return env, host, runEnv(t, env)
}

// runEnv runs env until the test ends, and waits for it to stop before
// the test's directories are removed: a reconcile under way still writes
// into them (team.json, the launches file).
func runEnv(t *testing.T, env *Env) context.Context {
	t.Helper()
	// All of a test's directories go in one cleanup, registered by its
	// first TempDir. Cleanups run last first: register that one before
	// ours.
	t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	go env.Run(ctx)
	t.Cleanup(func() {
		cancel()
		<-env.stopped
	})
	return ctx
}

// holdEnv parks Env.Run so a test can change host state without a
// concurrent reconcile. Release from a cleanup or defer.
func holdEnv(t *testing.T, env *Env, ctx context.Context) func() {
	t.Helper()
	started := make(chan struct{})
	gate := make(chan struct{})
	errc := make(chan error, 1)
	go func() {
		errc <- env.do(ctx, func() {
			close(started)
			<-gate
		})
	}()
	waitFor(t, "env held", func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	return func() {
		close(gate)
		if err := <-errc; err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
}

func countFixtureItems(t *testing.T, data []byte) int {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x.jsonl")
	os.WriteFile(path, data, 0o644)
	b, err := claude.OpenTranscript(path, "", "").Read(1 << 30)
	if err != nil {
		t.Fatal(err)
	}
	return len(b.Items)
}

func TestEnvReportsSessionsAndItems(t *testing.T) {
	cfg, transcript, full := claudeSetup(t, 0)
	half := len(full) / 2
	os.WriteFile(transcript, full[:half], 0o644)
	env, host, ctx := newTestEnv(t, cfg)
	up := &fakeUplink{}
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "sessions report", func() bool {
		for _, ev := range up.snapshot() {
			if r := ev.GetSessionsReport(); r != nil && len(r.Sessions) == 1 {
				s := r.Sessions[0]
				return s.SessionId == "claude:s1" && s.HostStatus == pb.HostStatus_HOST_STATUS_WORKING && s.WorkspaceName == "proj" && s.Cwd == "/home/me/proj"
			}
		}
		return false
	})
	wantHalf := countFixtureItems(t, full[:half])
	waitFor(t, "first items", func() bool { n, _, _ := up.items("claude:s1"); return n == wantHalf })
	_, _, reports := up.items("claude:s1")
	if reports[0].PrevCursor != "" {
		t.Fatalf("first report must start from the beginning, got prev %q", reports[0].PrevCursor)
	}

	f, _ := os.OpenFile(transcript, os.O_APPEND|os.O_WRONLY, 0)
	f.Write(full[half:])
	f.Close()
	wantAll := countFixtureItems(t, full)
	waitFor(t, "all items", func() bool { n, _, _ := up.items("claude:s1"); return n == wantAll })
	_, last, reports := up.items("claude:s1")
	for i := 1; i < len(reports); i++ {
		if reports[i].PrevCursor != reports[i-1].Cursor {
			t.Fatalf("report %d does not continue the previous one: %q vs %q", i, reports[i].PrevCursor, reports[i-1].Cursor)
		}
	}

	// done → idle without us touching the pane: someone looked at it.
	host.setStatus("w1:p1", herdr.StatusDone)
	env.Kick()
	waitFor(t, "done status", func() bool {
		for _, ev := range up.snapshot() {
			if r := ev.GetSessionsReport(); r != nil && len(r.Sessions) == 1 && r.Sessions[0].HostStatus == pb.HostStatus_HOST_STATUS_DONE {
				return true
			}
		}
		return false
	})
	host.setStatus("w1:p1", herdr.StatusIdle)
	env.Kick()
	waitFor(t, "pane seen", func() bool {
		for _, ev := range up.snapshot() {
			if ev.GetPaneSeen().GetSessionId() == "claude:s1" {
				return true
			}
		}
		return false
	})

	// Reattach with the hub's cursor at the end: nothing is sent twice.
	env.Detach(ctx)
	up2 := &fakeUplink{}
	hist := reports[len(reports)-1].History
	env.Attach(ctx, up2, []*pb.ItemCursor{{EnvId: "native", SessionId: "claude:s1", History: hist, Cursor: last}})
	time.Sleep(3 * tailEvery)
	if n, _, _ := up2.items("claude:s1"); n != 0 {
		t.Fatalf("reattach resent %d items", n)
	}
}

func TestEnvResyncFromHubCursor(t *testing.T) {
	cfg, _, full := claudeSetup(t, 0)
	env, _, ctx := newTestEnv(t, cfg)
	up := &fakeUplink{}
	env.Attach(ctx, up, nil)
	want := countFixtureItems(t, full)
	waitFor(t, "items", func() bool { n, _, _ := up.items("claude:s1"); return n == want })

	// The hub lost everything after the start: it asks to resend from "".
	_, _, reports := up.items("claude:s1")
	env.HandleItemsAck(ctx, &pb.ItemsAck{EnvId: "native", SessionId: "claude:s1", History: reports[0].History, Cursor: "", Resync: true})
	waitFor(t, "resent items", func() bool { n, _, _ := up.items("claude:s1"); return n == 2*want })
}

func TestTruncate(t *testing.T) {
	long := make([]byte, maxToolText+100)
	for i := range long {
		long[i] = 'x'
	}
	long[maxToolText-1] = 0xE4 // a multi-byte rune straddling the cut
	long[maxToolText] = 0xB8
	long[maxToolText+1] = 0xAD
	in := []*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_RESULT, Text: string(long)},
		{Kind: pb.ItemKind_ITEM_KIND_TEXT, Text: string(long)},
	}
	out := truncate(in)
	if len(out[0].Text) >= maxToolText || out[0].FullSize != uint64(len(long)) {
		t.Fatalf("tool result not truncated: %d bytes, full %d", len(out[0].Text), out[0].FullSize)
	}
	if out[1] != in[1] {
		t.Fatal("text under the text limit must be passed through")
	}
	if len(in[0].Text) != len(long) {
		t.Fatal("truncate must not modify its input")
	}
	// A to-do list stays whole, for the hub to read; other inputs are cut.
	calls := truncate([]*pb.Item{
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, ToolKind: pb.ToolKind_TOOL_KIND_TASKS, ToolInput: string(long)},
		{Kind: pb.ItemKind_ITEM_KIND_TOOL_USE, ToolKind: pb.ToolKind_TOOL_KIND_RUN, ToolInput: string(long)},
	})
	if len(calls[0].ToolInput) != len(long) {
		t.Fatalf("to-do input cut to %d bytes", len(calls[0].ToolInput))
	}
	if len(calls[1].ToolInput) >= maxToolText {
		t.Fatalf("tool input not truncated: %d bytes", len(calls[1].ToolInput))
	}
}

// Codex writes its rollout only when the first turn starts. Until then the
// session has a stand-in id; when the real one appears the session is
// renamed, not ended and replaced.
func TestProvisionalSessionIsRenamed(t *testing.T) {
	home := t.TempDir()
	host := newFakeHost()
	host.snap = herdr.Snapshot{
		Workspaces: []herdr.Workspace{{WorkspaceID: "w1", Label: "proj"}},
		Tabs:       []herdr.Tab{{TabID: "w1:t1", Label: "1"}},
		Panes: []herdr.Pane{{PaneID: "w1:p1", WorkspaceID: "w1", TabID: "w1:t1", Agent: "codex",
			AgentStatus: herdr.StatusBlocked, Cwd: "/home/me/proj"}},
	}
	host.procs["w1:p1"] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 0, Argv0: "codex", Argv: []string{"codex"}}}}
	env := NewEnv("native", host, []agent.Adapter{&codex.Adapter{Home: home}}, nil)
	ctx := runEnv(t, env)
	up := &fakeUplink{}
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	// The pane index can change before the uplink sees its report.
	waitForReport := func(sessionID string) *pb.SessionsReport {
		var report *pb.SessionsReport
		waitFor(t, "sessions report for "+sessionID, func() bool {
			for _, ev := range slices.Backward(up.snapshot()) {
				r := ev.GetSessionsReport()
				if slices.ContainsFunc(r.GetSessions(), func(s *pb.DaemonSession) bool {
					return s.SessionId == sessionID
				}) {
					report = r
					return true
				}
			}
			return false
		})
		return report
	}
	env.expectPane("w1:p1", "codex")
	waitForReport("codex:pane-w1:p1")

	// The first turn starts: the rollout appears.
	day := time.Now()
	dir := filepath.Join(home, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rollout-x-s-real.jsonl"),
		[]byte(`{"timestamp":"2026-10-30T14:07:35Z","type":"session_meta","payload":{"id":"s-real","cwd":"/home/me/proj"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.Kick()
	last := waitForReport("codex:s-real")
	if got := env.sessionInPane("w1:p1"); got != "codex:s-real" {
		t.Fatalf("session in pane = %q, want codex:s-real", got)
	}
	if len(last.Sessions) != 1 {
		t.Fatalf("report %v", last)
	}
	s := last.Sessions[0]
	if s.SessionId != "codex:s-real" || s.RenamedFrom != "codex:pane-w1:p1" || !s.LaunchedByBonfire || s.ContinuedBy != "" {
		t.Fatalf("session %+v", s)
	}
}

// Two Codex panes in one directory both find the same rollout. Neither is
// tracked, so nothing gets typed into the wrong one.
func TestSessionInTwoPanesIsNotTracked(t *testing.T) {
	home := t.TempDir()
	day := time.Now()
	dir := filepath.Join(home, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "rollout-x-s1.jsonl"),
		[]byte(`{"timestamp":"2026-10-30T14:07:35Z","type":"session_meta","payload":{"id":"s1","cwd":"/home/me/proj"}}`+"\n"), 0o644)
	host := newFakeHost()
	host.snap = herdr.Snapshot{Workspaces: []herdr.Workspace{{WorkspaceID: "w1", Label: "proj"}}, Tabs: []herdr.Tab{{TabID: "w1:t1"}}}
	for _, p := range []string{"w1:p1", "w1:p2"} {
		host.snap.Panes = append(host.snap.Panes, herdr.Pane{PaneID: p, WorkspaceID: "w1", TabID: "w1:t1", Agent: "codex", AgentStatus: herdr.StatusIdle, Cwd: "/home/me/proj"})
		host.procs[p] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: 0, Argv0: "codex"}}}
	}
	env := NewEnv("native", host, []agent.Adapter{&codex.Adapter{Home: home}}, nil)
	env.reconcile(t.Context())
	if a, b := env.sessionInPane("w1:p1"), env.sessionInPane("w1:p2"); a != "" || b != "" {
		t.Fatalf("tracked %q / %q", a, b)
	}
	if _, _, _, live := env.lookup("codex:s1"); live {
		t.Fatal("an ambiguous session must not accept writes")
	}

	// The surviving claim is evaluated the same way as after a restart.
	host.mu.Lock()
	host.snap.Panes = host.snap.Panes[:1]
	host.mu.Unlock()
	env.reconcile(t.Context())
	if env.ambiguousSession("codex:s1") || env.sessionInPane("w1:p1") != "codex:s1" {
		t.Fatal("the only remaining claim did not recover")
	}
}

// The panes Bonfire started agents in outlive a restart of the daemon.
func TestKeepLaunches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launched-panes.json")
	r := newHookRig(t)
	r.env.KeepLaunches(path)
	r.env.expectLaunch("pi:s9", "pi", "w1:p1")
	again := newHookRig(t)
	again.env.KeepLaunches(path)
	if got := again.env.launchedSession("w1:p1"); got != "s9" {
		t.Fatalf("after a restart: %q", got)
	}
}

func TestKeepLaunchesIgnoresRev2ProofRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launched-panes.json")
	data := `{"w1:p1":"legacy-session","w1:p2":{"codex_session_id":"old-guess","pid":0}}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	env := NewEnv("native", newFakeHost(), nil, nil)
	env.KeepLaunches(path)
	if got := env.launchedSession("w1:p1"); got != "legacy-session" {
		t.Fatalf("legacy launch = %q", got)
	}
	if got := env.launchedSession("w1:p2"); got != "" {
		t.Fatalf("rev2 guessed launch = %q", got)
	}
}
