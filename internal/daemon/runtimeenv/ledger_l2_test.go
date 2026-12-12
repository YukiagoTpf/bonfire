package runtimeenv_test

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/integrations/team"
	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

type projectTestUplink struct {
	context func(cwd string, delta bool, since string) *pb.ProjectContextReply
}

func (*projectTestUplink) Notify(context.Context, *pb.Envelope) error { return nil }
func (u *projectTestUplink) ProjectContext(_ context.Context, _, cwd string, delta bool, since string) (*pb.ProjectContextReply, error) {
	return u.context(cwd, delta, since), nil
}

func startLedgerEnv(t *testing.T, cfg runtimeenv.Config, up *projectTestUplink) *runtimeenv.Env {
	t.Helper()
	env, err := runtimeenv.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { env.Shutdown(context.Background()) })
	if up != nil {
		if err := env.Attach(t.Context(), up, nil); err != nil {
			t.Fatal(err)
		}
	}
	return env
}

func startLedgerSession(t *testing.T, e *runtimeenv.Env, m *pb.StartSession) *pb.SessionSummary {
	t.Helper()
	reply, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: m}})
	if err != nil {
		t.Fatal(err)
	}
	return reply.GetSessionSummary()
}

func TestLedgerStartFireKeeperWorkingDirectory(t *testing.T) {
	home := t.TempDir()
	ad := newFakeAdapter(runtime.KindClaude)
	e := startLedgerEnv(t, runtimeenv.Config{HomeDir: home, Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad}}, nil)
	own := startLedgerSession(t, e, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_FIRE_KEEPER})
	want := filepath.Join(home, "fire-keeper")
	info, err := os.Stat(want)
	if own.GetCwd() != want || own.GetRole() != pb.SessionRole_SESSION_ROLE_FIRE_KEEPER || err != nil || !info.IsDir() {
		t.Fatalf("default Fire Keeper: %v, stat %v, %v", own, info, err)
	}
	if goruntime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("default Fire Keeper directory mode = %o", info.Mode().Perm())
	}
	explicit := t.TempDir()
	custom := startLedgerSession(t, e, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_FIRE_KEEPER, Cwd: explicit})
	if custom.GetCwd() != explicit || custom.GetRole() != pb.SessionRole_SESSION_ROLE_FIRE_KEEPER {
		t.Fatal(custom)
	}
}

func TestFireKeeperSwapPreflightAndFirstPrompt(t *testing.T) {
	home := t.TempDir()
	agy, claude := newFakeAdapter(runtime.KindAgy), newFakeAdapter(runtime.KindClaude)
	e := startLedgerEnv(t, runtimeenv.Config{
		HomeDir: home, Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{agy, claude},
	}, nil)
	if !protocol.HasCap(e.Info().GetCaps(), protocol.CapFireKeeperSwap) {
		t.Fatal("runtime did not advertise swap support")
	}
	role := pb.SessionRole_SESSION_ROLE_FIRE_KEEPER
	old := startLedgerSession(t, e, &pb.StartSession{Role: role, Launcher: "agy"})
	note := filepath.Join(old.Cwd, "handoff.md")
	if err := os.WriteFile(note, []byte("open thread"), 0o600); err != nil {
		t.Fatal(err)
	}
	preflight := &pb.StartSession{Role: role, Launcher: "claude", Cwd: old.Cwd, ValidateFireKeeperSwap: true}
	if sum := startLedgerSession(t, e, preflight); sum != nil {
		t.Fatal("preflight launched a session", sum)
	}
	claude.mu.Lock()
	openCount := claude.openCount
	claude.mu.Unlock()
	if openCount != 0 {
		t.Fatal("preflight opened a process")
	}
	prompt := "请先读当前工作目录里的笔记和 handoff.md。"
	start := &pb.StartSession{Role: role, Launcher: "claude", Cwd: old.Cwd, Prompt: prompt}
	got := startLedgerSession(t, e, start)
	claude.mu.Lock()
	defer claude.mu.Unlock()
	data, err := os.ReadFile(note)
	if err != nil || string(data) != "open thread" || got.Cwd != old.Cwd ||
		claude.lastOpenReq.Cwd != old.Cwd || claude.lastSendInput.Text != prompt {
		t.Fatalf("replacement cwd=%q, prompt=%q, notes=%q, error=%v", got.Cwd, claude.lastSendInput.Text, data, err)
	}
}

func TestShareManualAndBriefUseNegotiatedAppendOrFirstMessage(t *testing.T) {
	for _, tt := range []struct {
		kind   runtime.Kind
		append bool
	}{
		{runtime.KindClaude, true}, {runtime.KindPi, true}, {runtime.KindCodex, false},
		{runtime.KindAgy, true}, {runtime.KindAgy, false}, {runtime.KindGrok, false},
	} {
		t.Run(string(tt.kind), func(t *testing.T) {
			ad := newFakeAdapter(tt.kind)
			ad.caps.AppendSystemPrompt = tt.append
			home := t.TempDir()
			up := &projectTestUplink{context: func(cwd string, delta bool, _ string) *pb.ProjectContextReply {
				if cwd != home || delta {
					t.Fatalf("context request cwd=%q delta=%v", cwd, delta)
				}
				return &pb.ProjectContextReply{Brief: "project facts"}
			}}
			e := startLedgerEnv(t, runtimeenv.Config{HomeDir: home, Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad}}, up)
			startLedgerSession(t, e, &pb.StartSession{Launcher: string(tt.kind), Cwd: home, Prompt: "do work"})
			ad.mu.Lock()
			defer ad.mu.Unlock()
			for _, context := range []string{"bonfire share", "bonfire-share:", "project facts"} {
				if !strings.Contains(ad.lastOpenReq.AppendSystemPrompt, context) ||
					strings.Contains(ad.lastSendInput.Text, context) == tt.append {
					t.Errorf("append=%v missing or misplaced %q: system=%q prompt=%q", tt.append, context,
						ad.lastOpenReq.AppendSystemPrompt, ad.lastSendInput.Text)
				}
			}
			if !strings.HasSuffix(ad.lastSendInput.Text, "do work") {
				t.Errorf("user prompt lost: %q", ad.lastSendInput.Text)
			}
		})
	}
}

func TestShareManualWaitsForNonSlashMessage(t *testing.T) {
	ad := newFakeAdapter(runtime.KindCodex)
	ad.caps.AppendSystemPrompt = false
	home := t.TempDir()
	e := startLedgerEnv(t, runtimeenv.Config{HomeDir: home, Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad}}, nil)
	s := startLedgerSession(t, e, &pb.StartSession{Launcher: "codex", Cwd: home, Prompt: "/status"})
	ad.mu.Lock()
	first := ad.lastSendInput.Text
	ad.mu.Unlock()
	if first != "/status" {
		t.Fatalf("slash command changed: %q", first)
	}
	for i := range 2 {
		_, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session: s.GetRef(), Text: "do work",
		}}})
		if err != nil {
			t.Fatal(err)
		}
		ad.mu.Lock()
		sent := ad.lastSendInput.Text
		ad.mu.Unlock()
		if strings.Contains(sent, "bonfire share") != (i == 0) || !strings.HasSuffix(sent, "do work") {
			t.Errorf("message %d = %q", i+1, sent)
		}
	}
}

func TestWakeSessionRestoresToolManuals(t *testing.T) {
	const keeper = pb.SessionRole_SESSION_ROLE_KEEPER
	const ordinary = pb.SessionRole_SESSION_ROLE_UNSPECIFIED
	const wakeText = "continue working"
	share := agent.ShareHint("bonfire share")
	keeperManuals := share + "\n\n---\n\n" + team.Keeper
	for _, tc := range []struct {
		name   string
		role   pb.SessionRole
		append bool
		want   string
	}{
		{"keeper", keeper, true, keeperManuals},
		{"ordinary", ordinary, true, share},
		{"first message fallback", keeper, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ad := newFakeAdapter(runtime.KindClaude)
			ad.caps.AppendSystemPrompt = tc.append
			home := t.TempDir()
			e := startLedgerEnv(t, runtimeenv.Config{
				HomeDir: home, Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad},
				TeamGuide: func(role pb.SessionRole) string {
					if role == keeper {
						return team.Keeper
					}
					return ""
				},
			}, nil)
			s := startLedgerSession(t, e, &pb.StartSession{Launcher: "claude", Cwd: home, Role: tc.role, Prompt: "start working"})
			ref := s.GetRef()
			if _, err := e.HandleRequest(t.Context(), &pb.Envelope{
				Body: &pb.Envelope_ReleaseSession{ReleaseSession: &pb.ReleaseSession{Session: ref}},
			}); err != nil {
				t.Fatalf("release: %v", err)
			}
			if _, err := e.HandleRequest(t.Context(), &pb.Envelope{
				Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{Session: ref, Text: wakeText}},
			}); err != nil {
				t.Fatalf("wake: %v", err)
			}
			ad.mu.Lock()
			defer ad.mu.Unlock()
			if ad.openCount != 2 || ad.lastOpenReq.ResumeNativeID == "" {
				t.Fatalf("wake must reopen the session with a native ID, opened %d times", ad.openCount)
			}
			if tc.append && ad.lastOpenReq.AppendSystemPrompt != tc.want {
				t.Errorf("wake received the wrong manuals for %v: %q", tc.role, ad.lastOpenReq.AppendSystemPrompt)
			}
			if ad.lastSendInput.Text != wakeText {
				t.Errorf("wake sent %q, want %q", ad.lastSendInput.Text, wakeText)
			}
		})
	}
}

func TestLedgerKeeperDeltaSurvivesRestart(t *testing.T) {
	home := t.TempDir()
	ad := newFakeAdapter(runtime.KindClaude)
	ad.caps.AppendSystemPrompt = true
	cfg := runtimeenv.Config{
		HomeDir: home, StateDir: filepath.Join(home, "runtime"),
		Holders: newFakeHolderManager(), Adapters: []runtime.Adapter{ad},
	}
	var cursors []string
	up := &projectTestUplink{context: func(cwd string, delta bool, since string) *pb.ProjectContextReply {
		if cwd != home {
			t.Fatalf("unexpected cwd %q", cwd)
		}
		if !delta {
			return &pb.ProjectContextReply{Brief: "project background", LastId: "baseline"}
		}
		cursors = append(cursors, since)
		if since == "baseline" {
			return &pb.ProjectContextReply{LastId: "first", Entries: []*pb.LedgerEntry{{
				Id: "first", Source: pb.LedgerSource_LEDGER_SOURCE_GIT, Text: "Fix tests",
			}}}
		}
		return &pb.ProjectContextReply{}
	}}
	env := startLedgerEnv(t, cfg, up)
	session := startLedgerSession(t, env, &pb.StartSession{Cwd: home, Role: pb.SessionRole_SESSION_ROLE_KEEPER})
	ad.mu.Lock()
	ad.sendErr = runtime.ErrUnsupported
	ad.mu.Unlock()
	_, err := env.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
		Session: session.GetRef(), Text: "keep working", ClientMsgId: "refused-turn",
	}}})
	if err == nil {
		t.Fatal("expected the adapter to refuse the turn")
	}
	ad.mu.Lock()
	ad.sendErr = nil
	ad.mu.Unlock()
	send := func(e *runtimeenv.Env, id string) string {
		t.Helper()
		reply, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_SendMessage{SendMessage: &pb.SendMessage{
			Session: session.GetRef(), Text: "keep working", ClientMsgId: id,
		}}})
		if err != nil || reply.GetSendResult().GetDelivery() != pb.Delivery_DELIVERY_YES {
			t.Fatalf("send: %v, %v", reply, err)
		}
		ad.mu.Lock()
		defer ad.mu.Unlock()
		return ad.lastSendInput.Text
	}
	if got := send(env, "first-turn"); !strings.Contains(got, "[git] Fix tests\n\n---\n\nkeep working") {
		t.Errorf("first prompt = %q", got)
	}
	if got := send(env, "second-turn"); got != "keep working" {
		t.Errorf("second prompt = %q", got)
	}
	env.Shutdown(t.Context())
	restarted := startLedgerEnv(t, cfg, up)
	if got := send(restarted, "after-restart"); got != "keep working" {
		t.Errorf("prompt after restart = %q", got)
	}
	if got := strings.Join(cursors, ","); got != "baseline,baseline,first,first" {
		t.Errorf("requested cursors = %q", got)
	}
}
