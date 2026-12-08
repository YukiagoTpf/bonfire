package runtimeenv_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
	"github.com/YukiagoTpf/bonfire/internal/runtime/claude"
	"github.com/YukiagoTpf/bonfire/internal/runtime/codex"
	"github.com/YukiagoTpf/bonfire/internal/runtime/runtimetest"
)

type headlessMoveAdapter struct {
	*fakeAdapter
	sessions []runtime.NativeSession
	filters  []runtime.SessionFilter
}

func (a *headlessMoveAdapter) ListSessions(_ context.Context, _ runtime.Host, filter runtime.SessionFilter) ([]runtime.NativeSession, error) {
	a.filters = append(a.filters, filter)
	return a.sessions, nil
}

func TestHeadlessMoveLauncher(t *testing.T) {
	home := t.TempDir()
	claude, codex := newFakeAdapter(runtime.KindClaude), newFakeAdapter(runtime.KindCodex)
	env := startLedgerEnv(t, runtimeenv.Config{
		HomeDir: home, Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{claude, codex},
		Launchers: []runtime.LauncherConfig{
			{Name: "claude-first", Agent: runtime.KindClaude},
			{Name: "claude-second", Agent: runtime.KindClaude},
			{Name: "named", Agent: runtime.KindCodex},
		},
	}, nil)
	for _, tc := range []struct{ name, wantLauncher, wantAgent string }{
		{"", "claude-first", "claude"},
		{"old-terminal-launcher", "claude-first", "claude"},
		{"named", "named", "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := startLedgerSession(t, env, &pb.StartSession{Cwd: home, Launcher: tc.name, Agent: "claude"})
			if got.GetLauncher() != tc.wantLauncher || got.GetAgent() != tc.wantAgent {
				t.Fatalf("launcher/agent = %q/%q, want %q/%q", got.GetLauncher(), got.GetAgent(), tc.wantLauncher, tc.wantAgent)
			}
		})
	}
}

func TestHeadlessMovePreflight(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(home, "project")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, cwd, resume, code string
		change                  func(*pb.StartSession, *runtimeenv.Config, *headlessMoveAdapter)
		wantLookup              bool
	}{
		{name: "cap and qualified id", cwd: cwd, resume: "claude:old", wantLookup: true},
		{name: "bare id", cwd: cwd, resume: "old", wantLookup: true},
		{name: "handoff", cwd: cwd},
		{name: "missing id", cwd: cwd, resume: "missing", wantLookup: true, code: protocol.CodeNotFound},
		{name: "other cwd", cwd: home, resume: "old", wantLookup: true, code: protocol.CodeNotFound},
		{name: "relative dir", cwd: "relative", code: protocol.CodeForbidden},
		{name: "outside allowed dirs", cwd: t.TempDir(), code: protocol.CodeForbidden},
		{name: "missing dir", cwd: filepath.Join(home, "missing"), code: protocol.CodeForbidden},
		{name: "file instead of dir", cwd: file, code: protocol.CodeForbidden},
		{name: "invalid option", cwd: cwd, code: protocol.CodeInvalid, change: func(m *pb.StartSession, _ *runtimeenv.Config, _ *headlessMoveAdapter) {
			m.SandboxMode = "invalid option"
		}},
		{name: "starts disabled", cwd: cwd, code: protocol.CodeForbidden, change: func(_ *pb.StartSession, cfg *runtimeenv.Config, _ *headlessMoveAdapter) {
			cfg.Policy.DisableStartSession = true
		}},
		{name: "sends disabled", cwd: cwd, code: protocol.CodeForbidden, change: func(_ *pb.StartSession, cfg *runtimeenv.Config, _ *headlessMoveAdapter) {
			cfg.Policy.DisableSend = true
		}},
		{name: "unknown agent", cwd: cwd, code: protocol.CodeInvalid, change: func(m *pb.StartSession, _ *runtimeenv.Config, _ *headlessMoveAdapter) {
			m.Agent = "unknown"
		}},
		{name: "adapter disabled", cwd: cwd, code: protocol.CodeUnsupported, change: func(_ *pb.StartSession, cfg *runtimeenv.Config, _ *headlessMoveAdapter) {
			cfg.Adapters = nil
		}},
		{name: "resume unsupported", cwd: cwd, resume: "old", code: protocol.CodeUnsupported, change: func(_ *pb.StartSession, _ *runtimeenv.Config, ad *headlessMoveAdapter) {
			ad.caps.Resume = false
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ad := &headlessMoveAdapter{
				fakeAdapter: newFakeAdapter(runtime.KindClaude),
				sessions: []runtime.NativeSession{{
					Ref: runtime.SessionRef{Agent: runtime.KindClaude, NativeID: "old"},
					Cwd: cwd,
				}},
			}
			holders := newFakeHolderManager()
			cfg := runtimeenv.Config{
				HomeDir: t.TempDir(), Holders: holders, Adapters: []runtime.Adapter{ad},
				Policy: runtimeenv.Policy{AllowedDirs: []string{home}},
			}
			req := &pb.StartSession{
				Cwd: tc.cwd, Agent: "claude", ResumeAgentSessionId: tc.resume, ValidateHeadlessMove: true,
			}
			if tc.change != nil {
				tc.change(req, &cfg, ad)
			}
			env := startLedgerEnv(t, cfg, nil)
			if !protocol.HasCap(env.Info().GetCaps(), protocol.CapHeadlessMove) {
				t.Error("runtime did not advertise headless_move")
			}
			reply, err := env.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: req}})
			if reply != nil || protocol.CodeOf(err) != tc.code || (tc.code == "" && err != nil) {
				t.Errorf("preflight = %v, %v, want nil reply and code %q", reply, err, tc.code)
			}
			if tc.code == protocol.CodeNotFound && (err == nil || !strings.Contains(err.Error(), "这台电脑上 claude 的记录里找不到这段对话")) {
				t.Errorf("missing conversation message = %v", err)
			}
			var want []runtime.SessionFilter
			if tc.wantLookup {
				want = []runtime.SessionFilter{{Cwd: tc.cwd}}
			}
			if !slices.Equal(ad.filters, want) {
				t.Errorf("store queries = %v, want %v", ad.filters, want)
			}
			if holders.latest() != nil || ad.openCount != 0 || ad.sendCount != 0 {
				t.Error("preflight opened a session or sent a message")
			}
		})
	}
}

type moveProjectUplink struct{ *recordingUplink }

func (u moveProjectUplink) ProjectContext(context.Context, string, string, bool, string) (*pb.ProjectContextReply, error) {
	return &pb.ProjectContextReply{Brief: "project facts", LastId: "baseline"}, nil
}

func TestHeadlessMoveClaudeTerminalResume(t *testing.T) {
	const id = "00000000-0000-0000-0000-000000000042"
	const sid = "claude:" + id
	for _, role := range []pb.SessionRole{pb.SessionRole_SESSION_ROLE_KEEPER, pb.SessionRole_SESSION_ROLE_LEADER} {
		t.Run(role.String(), func(t *testing.T) {
			home := t.TempDir()
			cwd := filepath.Join(home, "project")
			encode := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString
			config := filepath.Join(home, "claude-config")
			project := filepath.Join(config, "projects", encode(cwd, "-"))
			for _, dir := range []string{cwd, project} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			old, err := os.ReadFile("../../runtime/claude/testdata/history-turns.jsonl")
			if err != nil {
				t.Fatal(err)
			}
			// The fixture has terminal prompt indices and native end records.
			// Add the working directory from the terminal to its first record.
			cwdJSON, err := json.Marshal(cwd)
			if err != nil {
				t.Fatal(err)
			}
			old = []byte(fmt.Sprintf(`{"cwd":%s,%s`, cwdJSON, old[1:]))
			if err := os.WriteFile(filepath.Join(project, id+".jsonl"), old, 0o600); err != nil {
				t.Fatal(err)
			}

			holders := newFakeHolderManager()
			holders.onSpawn = func(h *fakeHolderEntry) {
				h.tr.SetOnWrite(func(p []byte, tr *runtimetest.ReplayTransport) {
					var req struct {
						Type      string `json:"type"`
						RequestID string `json:"request_id"`
					}
					if json.Unmarshal(p, &req) == nil && req.Type == "control_request" {
						tr.PushStdoutLine(fmt.Sprintf(`{"type":"control_response","response":{"subtype":"success","request_id":%q,"response":{}}}`, req.RequestID))
					}
				})
			}
			guide := "Guide for " + role.String()
			env := startLedgerEnv(t, runtimeenv.Config{
				HomeDir: home, FilesEnvID: "native", Holders: holders, Adapters: []runtime.Adapter{claude.New()},
				Environ: func() []string { return []string{"HOME=" + home} },
				Launchers: []runtime.LauncherConfig{{
					Name: "claude", Agent: runtime.KindClaude, Env: map[string]string{"CLAUDE_CONFIG_DIR": config},
				}},
				TeamGuide: func(r pb.SessionRole) string { return "Guide for " + r.String() },
			}, nil)
			up := moveProjectUplink{newRecordingUplink()}
			if err := env.Attach(t.Context(), up, nil); err != nil {
				t.Fatal(err)
			}
			req := &pb.StartSession{Cwd: cwd, Agent: "claude", ResumeAgentSessionId: sid, Role: role}
			req.ValidateHeadlessMove = true
			if sum := startLedgerSession(t, env, req); sum != nil || holders.latest() != nil {
				t.Fatal("terminal Claude preflight opened a session", sum)
			}
			req.ValidateHeadlessMove = false
			got := startLedgerSession(t, env, req)
			if got.GetRef().GetSessionId() != sid || got.GetRole() != role {
				t.Fatalf("resumed session = %v", got)
			}
			h := holders.latest()
			argv := h.spec.Argv
			resumeAt := slices.Index(argv, "--resume")
			promptAt := slices.Index(argv, "--append-system-prompt")
			if resumeAt < 0 || resumeAt+1 >= len(argv) || argv[resumeAt+1] != id || slices.Contains(argv, "--session-id") {
				t.Errorf("Claude argv did not resume %q: %q", id, argv)
			}
			if promptAt < 0 || promptAt+1 >= len(argv) || !strings.Contains(argv[promptAt+1], guide) ||
				!strings.Contains(argv[promptAt+1], "project facts") {
				t.Errorf("Claude resume did not receive its team context: %q", argv)
			}
			if !slices.Contains(prompts(up.snapshot(), sid, false), "Run the build") {
				t.Errorf("terminal prompt missing from items: %q", prompts(up.snapshot(), sid, false))
			}
			assertAnswer := func(answer string) {
				t.Helper()
				up.waitFor(t, answer, func(evs []*pb.Envelope) bool {
					return slices.ContainsFunc(evs, func(ev *pb.Envelope) bool {
						rep := ev.GetItemsReport()
						return rep.GetSessionId() == sid && slices.ContainsFunc(rep.GetItems(), func(it *pb.Item) bool {
							return it.GetRole() == pb.Role_ROLE_ASSISTANT && it.GetText() == answer
						})
					})
				})
			}
			assertAnswer("The report is ready.")
			reply, err := env.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
				Session: got.GetRef(), Text: "Continue from the terminal", ClientMsgId: "follow-up",
			}}})
			if err != nil || reply.GetSendResult().GetDelivery() != pb.Delivery_DELIVERY_YES {
				t.Fatalf("follow-up = %v, %v", reply, err)
			}
			if !slices.ContainsFunc(h.tr.WriteLines(), func(line string) bool {
				return strings.Contains(line, "Continue from the terminal")
			}) {
				t.Fatal("follow-up did not reach the resumed runner")
			}
			req.ValidateHeadlessMove = true
			_, err = env.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: req}})
			if protocol.CodeOf(err) != protocol.CodeRefused {
				t.Fatalf("preflight for an open runtime session = %v, want active writer refusal", err)
			}
		})
	}
}

func TestHeadlessMoveCodexTerminalPreflight(t *testing.T) {
	const id = "00000000-0000-0000-0000-000000000042"
	home, cwd := t.TempDir(), t.TempDir()
	store := filepath.Join(home, "codex-store")
	writeRollout := func(day, id string) {
		t.Helper()
		dir := filepath.Join(store, "sessions", "2026", "01", day)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		body := fmt.Appendf(nil, `{"type":"session_meta","payload":{"id":%q,"cwd":%q}}`+"\n", id, cwd)
		if err := os.WriteFile(filepath.Join(dir, "rollout-"+day+"-"+id+".jsonl"), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeRollout("01", id)
	// The ordinary Codex session listing only returns the latest 50.
	for i := range 51 {
		writeRollout("02", fmt.Sprintf("00000000-0000-0000-0000-%012d", 100+i))
	}
	holders := newFakeHolderManager()
	env := startLedgerEnv(t, runtimeenv.Config{
		HomeDir: home, Holders: holders, Adapters: []runtime.Adapter{codex.New()},
		Environ: func() []string { return []string{"HOME=" + home} },
		Launchers: []runtime.LauncherConfig{{
			Name: "codex", Agent: runtime.KindCodex, Env: map[string]string{"CODEX_HOME": store},
		}},
	}, nil)
	req := &pb.StartSession{Cwd: cwd, Agent: "codex", ResumeAgentSessionId: id, ValidateHeadlessMove: true}
	if sum := startLedgerSession(t, env, req); sum != nil || holders.latest() != nil {
		t.Fatal("terminal Codex preflight opened a session", sum)
	}
	req.Cwd = home
	_, err := env.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: req}})
	if protocol.CodeOf(err) != protocol.CodeNotFound {
		t.Fatalf("Codex preflight for a different cwd = %v, want not_found", err)
	}
}
