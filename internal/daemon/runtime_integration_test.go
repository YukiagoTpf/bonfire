package daemon

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

// Compile-time assertions that *runtimeenv.Env directly satisfies HubLink's
// Environment and interactionOwner interfaces with zero wrapper boilerplate.
var (
	_ Environment      = (*runtimeenv.Env)(nil)
	_ interactionOwner = (*runtimeenv.Env)(nil)
)

func TestLoadConfigRuntimeSection(t *testing.T) {
	// Default: runtime is ON and has 5 default launchers when queried.
	cfg, err := LoadConfig(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Runtime.IsEnabled() {
		t.Fatal("[runtime] must be enabled by default")
	}
	if off, err := LoadConfig(writeConfig(t, "[runtime]\nenabled = false\n")); err != nil || off.Runtime.IsEnabled() {
		t.Fatalf("explicit enabled = false must keep the runtime off: %v, %v", off.Runtime, err)
	}
	if on, err := LoadConfig(writeConfig(t, "[runtime]\nenabled = true\n")); err != nil || !on.Runtime.IsEnabled() {
		t.Fatalf("explicit enabled = true must keep the runtime on: %v, %v", on.Runtime, err)
	}
	if cfg.Runtime.EffectiveEnvID() != "runtime" {
		t.Fatalf("EffectiveEnvID = %q, want runtime", cfg.Runtime.EffectiveEnvID())
	}
	if cfg.Runtime.EffectiveIdleTimeout() != 30*time.Minute {
		t.Fatalf("EffectiveIdleTimeout = %v, want 30m", cfg.Runtime.EffectiveIdleTimeout())
	}
	if got := cfg.Runtime.EffectiveLaunchers(); len(got) != 5 {
		t.Fatalf("default runtime launchers = %d, want 5", len(got))
	}

	// Custom [runtime] config.
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(`
[runtime]
enabled = true
env_id = "runtime-lab"
idle_timeout_minutes = 45

[[runtime.launchers]]
name = "claude-custom"
agent = "claude"
command = ["claude", "-p", "--output-format", "stream-json"]
env = { ANTHROPIC_BASE_URL = "https://gateway.example.com" }
description = "Custom Claude"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Runtime.IsEnabled() || cfg.Runtime.EffectiveEnvID() != "runtime-lab" || cfg.Runtime.EffectiveIdleTimeout() != 45*time.Minute {
		t.Fatalf("unexpected runtime config: %+v", cfg.Runtime)
	}
	ls := cfg.Runtime.EffectiveLaunchers()
	if len(ls) != 1 || ls[0].Name != "claude-custom" || ls[0].Env["ANTHROPIC_BASE_URL"] != "https://gateway.example.com" {
		t.Fatalf("unexpected custom runtime launchers: %+v", ls)
	}

	// Reject env_id = "native" (Decision R5).
	bad := filepath.Join(t.TempDir(), "bad.toml")
	_ = os.WriteFile(bad, []byte("[runtime]\nenabled = true\nenv_id = \"native\"\n"), 0o600)
	if _, err := LoadConfig(bad); err == nil {
		t.Fatal(`LoadConfig must reject [runtime] env_id = "native"`)
	}
}

// writeConfig writes a config file with the given contents and returns its path.
func writeConfig(t *testing.T, contents string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTeamAuthRuntimeTokenAndSpoofRejection(t *testing.T) {
	r := newTeamRig(t)
	r.act.SetRuntimeCaller(func(tok string) (string, string, bool) {
		if tok == "rt-secret-token" {
			return "runtime", "claude:rt-sess-1", true
		}
		return "", "", false
	})

	dir, err := os.MkdirTemp("", "btrt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	srv, err := ListenLocal(sock, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.team = r.act.Team
	go srv.Serve(r.ctx)

	hub := &hubFake{}
	if err := r.env.Attach(r.ctx, hub, nil); err != nil {
		t.Fatal(err)
	}

	op := teamOp(t, &pb.TeamRequest{Op: &pb.TeamRequest_Status{Status: &pb.TeamStatus{}}})

	// 1. Valid BONFIRE_SESSION_TOKEN authenticates to ("runtime", "claude:rt-sess-1").
	resp, err := Team(sock, TeamLocalRequest{
		EnvID:        "runtime",
		SessionID:    "claude:rt-sess-1",
		SessionToken: "rt-secret-token",
		Op:           op,
	}, 0)
	if err != nil || resp.Error != "" {
		t.Fatalf("valid runtime token failed: resp=%+v err=%v", resp, err)
	}
	if got := hub.last(); got.EnvId != "runtime" || got.SessionId != "claude:rt-sess-1" {
		t.Fatalf("hub saw %+v, want runtime/claude:rt-sess-1", got)
	}

	// 2. Wrong token MUST be rejected (even with a valid-looking SessionID or Pane!).
	before := len(hub.got)
	resp, err = Team(sock, TeamLocalRequest{
		EnvID:        "runtime",
		SessionID:    "claude:rt-sess-1",
		SessionToken: "wrong-token",
		Pane:         "w1:p1",
		Op:           op,
	}, 0)
	if err != nil || !strings.Contains(resp.Error, "invalid session token") || len(hub.got) != before {
		t.Fatalf("bad token must be rejected: resp=%+v err=%v", resp, err)
	}

	// 3. Spoofed SessionID without token and without herdr pane MUST be rejected.
	resp, err = Team(sock, TeamLocalRequest{
		EnvID:     "runtime",
		SessionID: "claude:rt-sess-1",
		Op:        op,
	}, 0)
	if err != nil || !strings.Contains(resp.Error, "only from an agent session") || len(hub.got) != before {
		t.Fatalf("unauthenticated SessionID must be rejected: resp=%+v err=%v", resp, err)
	}

	// 4. Legacy herdr pane path still works untouched.
	resp, err = Team(sock, TeamLocalRequest{Pane: "w1:p1", Op: op}, 0)
	if err != nil || resp.Error != "" {
		t.Fatalf("legacy herdr path regressed: resp=%+v err=%v", resp, err)
	}
	if got := hub.last(); got.EnvId != "native" || got.SessionId != "claude:s1" {
		t.Fatalf("legacy hub request = %+v, want native/claude:s1", got)
	}
}

type probeStubAdapter struct {
	kind runtime.Kind
	min  string
	res  runtime.ProbeResult
	err  error
}

func (p *probeStubAdapter) Kind() runtime.Kind { return p.kind }
func (p *probeStubAdapter) MinVersion() string { return p.min }
func (p *probeStubAdapter) Caps() runtime.Caps { return runtime.Caps{} }
func (p *probeStubAdapter) Probe(context.Context, runtime.Host, runtime.LauncherConfig) (runtime.ProbeResult, error) {
	if p.err != nil {
		return runtime.ProbeResult{}, p.err
	}
	return p.res, nil
}
func (p *probeStubAdapter) Models(context.Context, runtime.Host, runtime.ProbeScope) ([]runtime.Model, error) {
	return nil, nil
}
func (p *probeStubAdapter) Commands(context.Context, runtime.Host, runtime.ProbeScope) ([]runtime.Command, error) {
	return nil, nil
}
func (p *probeStubAdapter) ListSessions(context.Context, runtime.Host, runtime.SessionFilter) ([]runtime.NativeSession, error) {
	return nil, runtime.ErrUnsupported
}
func (p *probeStubAdapter) ReadHistory(context.Context, runtime.Host, runtime.SessionRef, string, string) (*runtime.HistoryBatch, error) {
	return nil, runtime.ErrUnsupported
}
func (p *probeStubAdapter) Open(context.Context, runtime.Host, runtime.OpenReq) (runtime.Runner, error) {
	return nil, runtime.ErrUnsupported
}
func (p *probeStubAdapter) Attach(context.Context, runtime.Host, runtime.Transport, runtime.RunnerState) (runtime.Runner, error) {
	return nil, runtime.ErrUnsupported
}

func TestDoctorRuntimeAdapterProbe(t *testing.T) {
	d := fakeDoctor(
		map[string]string{"herdr": "/bin/herdr", "claude": "/bin/claude"},
		map[string]string{"/bin/claude --version": "2.1.325\n", "/bin/herdr integration status": integrations},
		"0.9.5",
	)
	d.Client = func(string) *http.Client { return http.DefaultClient }
	d.RuntimeAdapters = []runtime.Adapter{
		&probeStubAdapter{kind: runtime.KindClaude, min: "2.1.325", res: runtime.ProbeResult{Found: true, Version: "2.1.325", MinVersion: "2.1.325", OK: true}},
		&probeStubAdapter{kind: runtime.KindCodex, min: "0.172.0", res: runtime.ProbeResult{Found: true, Version: "0.160.0", MinVersion: "0.172.0", OK: false, Notes: []string{"below minimum"}}},
		&probeStubAdapter{kind: runtime.KindPi, min: "1.6.0", res: runtime.ProbeResult{Found: false, MinVersion: "1.6.0", OK: false}},
	}

	r := d.Check(context.Background())
	if it := item(r, "runtime:claude"); it.State != "ok" || it.Detail != "2.1.325" {
		t.Fatalf("runtime:claude = %+v, want ok 2.1.325", it)
	}
	if it := item(r, "runtime:codex"); it.State != "fail" || !strings.Contains(it.Detail, "0.160.0") || !strings.Contains(it.Fix, "0.172.0") {
		t.Fatalf("runtime:codex = %+v, want fail with version/fix", it)
	}
	if it := item(r, "runtime:pi"); it.State != "info" || !strings.Contains(it.Detail, "not installed") {
		t.Fatalf("runtime:pi = %+v, want info not installed", it)
	}

	// B10: runtime probe results must NOT mix into herdr's SetupCheck (no duplicate "claude",
	// and herdr's codex stays found=false instead of picking up runtime's 0.160.0 probe).
	seenCounts := map[string]int{}
	for _, ag := range r.Setup.GetAgents() {
		seenCounts[ag.GetName()]++
		if ag.GetName() == "codex" && ag.GetFound() {
			t.Fatalf("herdr SetupCheck leaked runtime codex probe: %+v", ag)
		}
	}
	if seenCounts["claude"] != 1 || seenCounts["codex"] != 1 || seenCounts["pi"] != 1 {
		t.Fatalf("herdr SetupCheck agent counts = %v, want 1 each (no duplicates from runtime probe)", seenCounts)
	}
	if r.RuntimeSetup == nil || len(r.RuntimeSetup.GetAgents()) != 3 {
		t.Fatalf("RuntimeSetup = %+v, want 3 probed runtime agents", r.RuntimeSetup)
	}
	if got := r.RuntimeSetup.GetAgents()[1]; got.GetName() != "codex" || !got.GetFound() || got.GetVersion() != "0.160.0" {
		t.Fatalf("RuntimeSetup codex = %+v, want found 0.160.0", got)
	}

	// B10: runtimeenv.RefreshSetup populates rtEnv's own SetupCheck and AgentInfo.Version.
	home := t.TempDir()
	cfg, err := LoadConfig(filepath.Join(home, "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Enabled = new(bool)
	*cfg.Runtime.Enabled = true
	rtEnv, err := BuildRuntimeEnv(home, cfg, cfg.Runtime.EffectiveEnvID(), "native", NewFiles(home), d.RuntimeAdapters, noopHolderMgr{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sc := rtEnv.RefreshSetup(context.Background())
	if sc == nil || len(sc.GetAgents()) != 3 {
		t.Fatalf("RefreshSetup = %+v, want 3 agents", sc)
	}
	info := rtEnv.Info()
	if info.GetSetup() == nil || len(info.GetSetup().GetAgents()) != 3 {
		t.Fatalf("rtEnv.Info().Setup = %+v", info.GetSetup())
	}
	foundClaudeVer := ""
	for _, ag := range info.GetAgents() {
		if ag.GetKind() == "claude" {
			foundClaudeVer = ag.GetVersion()
		}
	}
	if foundClaudeVer != "2.1.325" {
		t.Fatalf("rtEnv AgentInfo(claude).Version = %q, want 2.1.325", foundClaudeVer)
	}
}

func TestFilesRuntimeStoreAndReadBlob(t *testing.T) {
	home := t.TempDir()
	f := NewFiles(home)

	id, err := f.StoreBlob("image/png", []byte("png-bytes"))
	if err != nil || len(id) != 32 {
		t.Fatalf("StoreBlob = (%q, %v)", id, err)
	}
	ctype, data, err := f.ReadBlobBytes("claude:s1", id)
	if err != nil || ctype != "image/png" || string(data) != "png-bytes" {
		t.Fatalf("ReadBlobBytes = (%q, %q, %v)", ctype, string(data), err)
	}
	dir := f.InboxDir("claude:s1")
	if dir == "" || !strings.HasPrefix(dir, filepath.Join(home, "inbox")) {
		t.Fatalf("InboxDir = %q", dir)
	}
}

type noopHolderMgr struct{}

func (noopHolderMgr) Spawn(_ context.Context, _ string, _ runtime.LaunchSpec) (runtime.SpawnResult, error) {
	return runtime.SpawnResult{Transport: runtimetest.NewManualTransport(), HolderID: "h-coexist"}, nil
}
func (noopHolderMgr) Connect(_ context.Context, _ string, _ uint64) (runtime.Transport, error) {
	return nil, runtime.ErrNotFound
}
func (noopHolderMgr) Scan(_ context.Context) ([]runtimeenv.SurvivingHolder, error) { return nil, nil }
func (noopHolderMgr) Cleanup(_ context.Context, _ string) error                    { return nil }

func TestHubLinkCoexistenceHerdrAndRuntime(t *testing.T) {
	home := t.TempDir()
	cfg, err := LoadConfig(filepath.Join(home, "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Enabled = new(bool)
	*cfg.Runtime.Enabled = true
	files := NewFiles(home)
	ad := &probeStubAdapter{kind: runtime.KindClaude, min: "2.1.325"}
	rtEnv, err := BuildRuntimeEnv(home, cfg, cfg.Runtime.EffectiveEnvID(), "native", files, []runtime.Adapter{ad}, noopHolderMgr{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := rtEnv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer rtEnv.Shutdown(ctx)

	native := &fakeLocalEnv{id: "native", caps: []string{protocol.CapTerminal}}
	link := newHubLink(nil, native, nil)
	if err := link.AddEnv(rtEnv); err != nil {
		t.Fatalf("AddEnv(rtEnv): %v", err)
	}

	hello := link.hello()
	if !slices.Contains(hello.Capabilities, protocol.CapTerminal) || !slices.Contains(hello.Capabilities, protocol.CapRuntime) {
		t.Fatalf("hello capabilities = %v, want both terminal and runtime", hello.Capabilities)
	}
	if len(hello.Envs) != 2 || hello.Envs[0].EnvId != "native" || hello.Envs[1].EnvId != "runtime" {
		t.Fatalf("hello envs = %+v", hello.Envs)
	}
	if hello.Envs[1].GetFilesEnvId() != "native" {
		t.Fatalf("runtime env files_env_id = %q, want native", hello.Envs[1].GetFilesEnvId())
	}

	// Route ListLaunchers for env_id="runtime" to runtimeenv without hitting native.
	rep, err := link.HandleRequest(ctx, &pb.Envelope{
		Body: &pb.Envelope_ListLaunchers{ListLaunchers: &pb.ListLaunchers{EnvId: "runtime"}},
	})
	if err != nil || len(rep.GetLauncherList().GetLaunchers()) != 1 || rep.GetLauncherList().GetLaunchers()[0].Name != "claude" {
		t.Fatalf("ListLaunchers(runtime) = (%+v, %v)", rep, err)
	}
	if len(native.reqs) != 0 {
		t.Fatalf("native should not have seen runtime request: %d", len(native.reqs))
	}
}

func TestDoctorProbeErrorRedactsRawDetailsAndPaths(t *testing.T) {
	d := fakeDoctor(
		map[string]string{"herdr": "/bin/herdr"},
		map[string]string{"/bin/herdr integration status": integrations},
		"0.9.5",
	)
	d.Client = func(string) *http.Client { return http.DefaultClient }
	d.RuntimeAdapters = []runtime.Adapter{
		&probeStubAdapter{
			kind: runtime.KindClaude,
			min:  "2.1.325",
			err:  errors.New("exec /Users/alice/.local/bin/claude failed: ANTHROPIC_API_KEY=sk-secret-token"),
		},
		&probeStubAdapter{
			kind: runtime.KindCodex,
			min:  "0.172.0",
			res:  runtime.ProbeResult{Found: true, Version: "0.160.0", MinVersion: "0.172.0", OK: false, Notes: []string{"raw English note /Users/alice/secret"}},
		},
	}

	r := d.Check(context.Background())
	if it := item(r, "runtime:claude"); it.State != "fail" || strings.Contains(it.Detail, "alice") || strings.Contains(it.Detail, "sk-secret") {
		t.Fatalf("doctor item leaked raw probe error: %+v", it)
	}
	if it := item(r, "runtime:codex"); it.State != "fail" || strings.Contains(it.Detail, "alice") || strings.Contains(it.Detail, "raw English") {
		t.Fatalf("doctor item leaked raw probe notes: %+v", it)
	}
	for _, note := range r.RuntimeSetup.GetNotes() {
		if strings.Contains(note, "alice") || strings.Contains(note, "sk-secret") || strings.Contains(note, "probe failed") || strings.Contains(note, "raw English") {
			t.Fatalf("RuntimeSetup note leaked raw English/path/secret: %q", note)
		}
	}
}

type recordingRuntimeUplink struct {
	mu  sync.Mutex
	got []*pb.Envelope
}

func (r *recordingRuntimeUplink) Notify(_ context.Context, ev *pb.Envelope) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, ev)
	return nil
}

func (r *recordingRuntimeUplink) snapshot() []*pb.Envelope {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got)
}

// The hub link may attach while rtEnv.Start still runs in the background
// (daemon.go). SessionsReport is the full session list, so nothing may be
// reported before Start has restored every session (R5 #2): Attach waits,
// and Start reports to it when done.
func TestRuntimeEnvAttachBeforeBackgroundStartSyncsSessions(t *testing.T) {
	home := t.TempDir()
	cfg, err := LoadConfig(filepath.Join(home, "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Enabled = new(bool)
	*cfg.Runtime.Enabled = true
	ad := &probeStubAdapter{kind: runtime.KindClaude, min: "2.1.325"}
	rtEnv, err := BuildRuntimeEnv(home, cfg, cfg.Runtime.EffectiveEnvID(), "native", NewFiles(home), []runtime.Adapter{ad}, noopHolderMgr{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	defer rtEnv.Shutdown(ctx)

	up := &recordingRuntimeUplink{}
	// Attach before Start only remembers the hub and returns (R6 #2): the
	// hub link is never held up by a slow Start.
	attached := make(chan error, 1)
	go func() { attached <- rtEnv.Attach(ctx, up, nil) }()
	select {
	case err := <-attached:
		if err != nil {
			t.Fatalf("Attach: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Attach before Start waited for Start")
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(up.snapshot()); n != 0 {
		t.Fatalf("Attach before Start sent %d envelopes; the session list is not restored yet", n)
	}
	if err := rtEnv.Start(ctx); err != nil {
		t.Fatalf("Start after Attach: %v", err)
	}
	var envUpdate, sessions bool
	for _, ev := range up.snapshot() {
		envUpdate = envUpdate || ev.GetEnvUpdate() != nil
		sessions = sessions || ev.GetSessionsReport() != nil
	}
	if !envUpdate || !sessions {
		t.Fatalf("Start did not report to the uplink attached before it: EnvUpdate=%v SessionsReport=%v", envUpdate, sessions)
	}
}
