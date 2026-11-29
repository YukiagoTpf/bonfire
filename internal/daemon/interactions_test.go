package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

const (
	hookAsk = `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","tool_use_id":"toolu_1",
		"tool_input":{"questions":[{"question":"Pick a color","header":"Color","multiSelect":false,"options":[{"label":"Red"},{"label":"Blue"}]}]}}`
	hookBash = `{"session_id":"s1","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"npm run migrate"}}`
	hookStop = `{"session_id":"s1","hook_event_name":"Stop"}`
)

type hookRig struct {
	env  *Env
	host *fakeHost
	ix   *Interactions
	srv  *LocalServer
	sock string
	ctx  context.Context
}

const rigLaunch = "launch-1"

func newHookRig(t *testing.T) *hookRig {
	t.Helper()
	cfg, _, _ := claudeSetup(t, 0)
	env, host, ctx := newTestEnv(t, cfg)
	ix := NewInteractions(env, []agent.Adapter{&claude.Adapter{ConfigDir: cfg}}, nil)
	// The hook runs as an agent Bonfire started (docs/protocol.md §12.2).
	t.Setenv("BONFIRE_LAUNCH", rigLaunch)
	ix.knownLaunch = func(tok string) bool { return tok == rigLaunch }
	dir, err := os.MkdirTemp("", "bf") // short path for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	srv, err := ListenLocal(sock, ix, nil)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ctx)
	// Wait until the env knows the session.
	waitFor(t, "session tracked", func() bool { return env.statusOfSession("claude:s1") != "" })
	return &hookRig{env: env, host: host, ix: ix, srv: srv, sock: sock, ctx: ctx}
}

type hookResult struct {
	code int
	out  string
}

func (r *hookRig) runHook(event, input string) chan hookResult {
	done := make(chan hookResult, 1)
	go func() {
		var out bytes.Buffer
		code := RunHook(r.sock, "claude", event, strings.NewReader(input), &out)
		done <- hookResult{code, out.String()}
	}()
	return done
}

func waitHook(t *testing.T, ch chan hookResult) hookResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("hook did not return")
		return hookResult{}
	}
}

func openedIx(up *fakeUplink) *pb.Interaction {
	for _, ev := range up.snapshot() {
		if o := ev.GetInteractionOpened(); o != nil {
			return o.Interaction
		}
	}
	return nil
}

// closeReason returns the latest close reason reported for an interaction.
func closeReason(up *fakeUplink, id string) pb.InteractionCloseReason {
	reason := pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_UNSPECIFIED
	for _, ev := range up.snapshot() {
		if c := ev.GetInteractionClosed(); c != nil && c.InteractionId == id {
			reason = c.Reason
		}
	}
	return reason
}

func TestHookWithoutHubPassesThrough(t *testing.T) {
	r := newHookRig(t)
	res := waitHook(t, r.runHook("PreToolUse", hookAsk))
	if res.code != 0 || res.out != "" {
		t.Fatalf("got %+v, want an immediate empty answer", res)
	}
}

func TestHookWithoutDaemonPassesThrough(t *testing.T) {
	var out bytes.Buffer
	start := time.Now()
	code := RunHook(filepath.Join(t.TempDir(), "none.sock"), "claude", "PreToolUse", strings.NewReader(hookAsk), &out)
	if code != 0 || out.Len() != 0 || time.Since(start) > 3*time.Second {
		t.Fatalf("code %d out %q after %v", code, out.String(), time.Since(start))
	}
}

func TestHookReportOnly(t *testing.T) {
	r := newHookRig(t)
	r.ix.SetUplink(r.ctx, &fakeUplink{})
	res := waitHook(t, r.runHook("Stop", hookStop))
	if res.out != "" {
		t.Fatalf("report hooks print nothing, got %q", res.out)
	}
}

func TestHookAnsweredRemotely(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	r.ix.SetUplink(r.ctx, up)
	ch := r.runHook("PreToolUse", hookAsk)

	var ix *pb.Interaction
	waitFor(t, "interaction opened", func() bool { ix = openedIx(up); return ix != nil })
	if ix.GetSession().GetSessionId() != "claude:s1" || ix.GetQuestion() == nil {
		t.Fatalf("interaction %v", ix)
	}
	res := &pb.Resolution{Decision: &pb.Resolution_Answers{Answers: &pb.Answers{Answers: []*pb.Answer{{Question: "Pick a color", Selected: []string{"Blue"}}}}}}
	if err := r.ix.Resolve(r.ctx, ix.Id, res); err != nil {
		t.Fatal(err)
	}
	got := waitHook(t, ch)
	var out map[string]map[string]any
	if err := json.Unmarshal([]byte(got.out), &out); err != nil || out["hookSpecificOutput"]["permissionDecision"] != "allow" {
		t.Fatalf("hook output %q: %v", got.out, err)
	}
	if closeReason(up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_RESOLVED {
		t.Fatal("hub was not told the interaction was resolved")
	}
	if err := r.ix.Resolve(r.ctx, ix.Id, res); protocol.CodeOf(err) != protocol.CodeExpired {
		t.Fatalf("second answer: %v, want expired", err)
	}
}

func TestPermissionAnsweredOnComputer(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	r.ix.SetUplink(r.ctx, up)
	r.host.setStatus("w1:p1", herdr.StatusBlocked) // Claude shows its dialog
	r.env.Kick()
	ch := r.runHook("PermissionRequest", hookBash)
	var ix *pb.Interaction
	waitFor(t, "interaction opened", func() bool { ix = openedIx(up); return ix != nil })
	time.Sleep(2 * localAnswerPoll) // let the poll see "blocked"

	r.host.setStatus("w1:p1", herdr.StatusWorking) // answered in the terminal
	r.env.Kick()
	got := waitHook(t, ch)
	if got.out != "" {
		t.Fatalf("after a local answer the hook must print nothing, got %q", got.out)
	}
	if closeReason(up, ix.Id) != pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_ANSWERED_LOCALLY {
		t.Fatal("hub was not told the dialog was answered on the computer")
	}
}

func TestHookProcessGone(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	r.ix.SetUplink(r.ctx, up)
	c, err := net.Dial("unix", r.sock)
	if err != nil {
		t.Fatal(err)
	}
	writeJSON(c, HookRequest{Kind: "hook", Agent: "claude", Event: "PreToolUse", Launch: rigLaunch, Attempt: "a1", Input: json.RawMessage(hookAsk)})
	var ix *pb.Interaction
	waitFor(t, "interaction opened", func() bool { ix = openedIx(up); return ix != nil })
	c.Close() // Esc in Claude kills the hook
	waitFor(t, "hook exit reported", func() bool {
		return closeReason(up, ix.Id) == pb.InteractionCloseReason_INTERACTION_CLOSE_REASON_HOOK_EXITED
	})
	if r.ix.Pending(ix.Id) {
		t.Fatal("interaction still pending after its hook died")
	}
}

func TestReconnectAnnouncesOpenInteractions(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	r.ix.SetUplink(r.ctx, up)
	ch := r.runHook("PreToolUse", hookAsk)
	var ix *pb.Interaction
	waitFor(t, "interaction opened", func() bool { ix = openedIx(up); return ix != nil })

	up2 := &fakeUplink{}
	r.ix.SetUplink(r.ctx, up2)
	if again := openedIx(up2); again == nil || again.Id != ix.Id {
		t.Fatalf("reconnect did not re-announce %s", ix.Id)
	}
	r.ix.Resolve(r.ctx, ix.Id, &pb.Resolution{Decision: &pb.Resolution_HandBack{HandBack: &pb.HandBack{}}})
	if got := waitHook(t, ch); got.out != "" {
		t.Fatalf("hand back must print nothing, got %q", got.out)
	}
}

// A hook without a launch token Bonfire gave out (an agent started outside
// Bonfire, or by a daemon that did not keep its tokens) passes through:
// the terminal asks, no card opens.
func TestHookUnknownLaunchPassesThrough(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	r.ix.SetUplink(r.ctx, up)
	for _, tok := range []string{"", "forged"} {
		t.Setenv("BONFIRE_LAUNCH", tok)
		res := waitHook(t, r.runHook("PreToolUse", hookAsk))
		if res.code != 0 || res.out != "" {
			t.Fatalf("token %q: got %+v, want a silent pass", tok, res)
		}
	}
	if openedIx(up) != nil {
		t.Fatal("no card may open for an unknown launch")
	}
}

// The daemon knows the tokens it put into the agents it started, also
// after a restart (team.json).
func TestKnownLaunch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "team.json")
	a := &Actions{team: loadTeamState(path)}
	a.team.started("tok", "w1:p1", nil)
	b := &Actions{team: loadTeamState(path)}
	if !b.knownLaunch("tok") || b.knownLaunch("other") || b.knownLaunch("") {
		t.Fatal("knownLaunch")
	}
}

// A destructive hook card is allowed once at most: a session rule from
// Claude's hook would let later such commands through without a card.
func TestHookDestructiveOnlyOnce(t *testing.T) {
	r := newHookRig(t)
	up := &fakeUplink{}
	r.ix.SetUplink(r.ctx, up)
	ch := r.runHook("PermissionRequest", strings.Replace(hookBash, "npm run migrate", "rm -rf build", 1))
	var ix *pb.Interaction
	waitFor(t, "interaction opened", func() bool { ix = openedIx(up); return ix != nil })
	if !ix.GetPermission().GetDestructive() {
		t.Fatalf("card %v", ix)
	}
	session := &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{Allow: true, Scope: pb.PermissionScope_PERMISSION_SCOPE_SESSION}}}
	if err := r.ix.Resolve(r.ctx, ix.Id, session); protocol.CodeOf(err) != protocol.CodeInvalid {
		t.Fatalf("session scope: %v, want invalid", err)
	}
	once := &pb.Resolution{Decision: &pb.Resolution_Permission{Permission: &pb.PermissionDecision{Allow: true, Scope: pb.PermissionScope_PERMISSION_SCOPE_ONCE}}}
	if err := r.ix.Resolve(r.ctx, ix.Id, once); err != nil {
		t.Fatal(err)
	}
	if got := waitHook(t, ch); strings.Contains(got.out, "updatedPermissions") || !strings.Contains(got.out, `"allow"`) {
		t.Fatalf("hook output %q", got.out)
	}
}
