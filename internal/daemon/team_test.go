package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/agent/claude"
	"github.com/YukiagoTpf/bonfire/internal/host/herdr"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// hubFake answers the daemon's team requests the way the hub would.
type hubFake struct {
	fakeUplink
	mu    sync.Mutex
	got   []*pb.TeamRequest
	reply func(*pb.TeamRequest) (*pb.Envelope, error)
}

func (h *hubFake) Call(ctx context.Context, req *pb.Envelope) (*pb.Envelope, error) {
	tr := req.GetTeamRequest()
	h.mu.Lock()
	h.got = append(h.got, tr)
	h.mu.Unlock()
	if h.reply != nil {
		return h.reply(tr)
	}
	return &pb.Envelope{Body: &pb.Envelope_TeamReply{TeamReply: &pb.TeamReply{Message: "ok"}}}, nil
}

func (h *hubFake) last() *pb.TeamRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.got) == 0 {
		return nil
	}
	return h.got[len(h.got)-1]
}

func teamOp(t *testing.T, op *pb.TeamRequest) []byte {
	t.Helper()
	b, err := protojson.Marshal(op)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTeamRequestGoesToHub(t *testing.T) {
	r := newTeamRig(t)
	dir, err := os.MkdirTemp("", "bt") // short path for the socket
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

	status := teamOp(t, &pb.TeamRequest{Op: &pb.TeamRequest_Status{Status: &pb.TeamStatus{}}})
	ask := func(launch, pane string, op []byte) *TeamLocalResponse {
		t.Helper()
		resp, err := Team(sock, TeamLocalRequest{Launch: launch, Pane: pane, Op: op}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// Not connected to the hub.
	if resp := ask("", "w1:p1", status); !strings.Contains(resp.Error, "not connected") {
		t.Fatalf("no hub: %+v", resp)
	}
	hub := &hubFake{}
	if err := r.env.Attach(r.ctx, hub, nil); err != nil {
		t.Fatal(err)
	}

	// By the pane: the session the user started in w1:p1.
	resp := ask("", "w1:p1", status)
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	var reply pb.TeamReply
	if err := protojson.Unmarshal(resp.Reply, &reply); err != nil || reply.Message != "ok" {
		t.Fatalf("reply %s: %v", resp.Reply, err)
	}
	if got := hub.last(); got.EnvId != "native" || got.SessionId != "claude:s1" || got.GetStatus() == nil {
		t.Fatalf("request to the hub %v", got)
	}
	// By the launch token Bonfire gave the process.
	r.act.team.started("tok1", "w1:p1", nil)
	if resp := ask("tok1", "", status); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	// Neither: refused before the hub sees it.
	n := len(hub.got)
	if resp := ask("nope", "w9:p9", status); !strings.Contains(resp.Error, "only from an agent session") || len(hub.got) != n {
		t.Fatalf("unknown caller: %+v", resp)
	}
	if resp := ask("", "w1:p1", []byte(`{"nope":{}}`)); resp.Error == "" {
		t.Fatal("a bad op must fail")
	}
	// The hub's refusals reach the agent in words.
	hub.reply = func(*pb.TeamRequest) (*pb.Envelope, error) {
		return nil, protocol.Errorf(protocol.CodeForbidden, "only your own team")
	}
	if resp := ask("", "w1:p1", status); resp.Error != "only your own team" {
		t.Fatalf("hub error: %+v", resp)
	}
	// Teams off on this machine.
	r.cfg.Team.Disable = true
	if resp := ask("", "w1:p1", status); !strings.Contains(resp.Error, "off") {
		t.Fatalf("teams off: %+v", resp)
	}
}

func TestTeamWaitFor(t *testing.T) {
	wait := func(s uint32) *pb.TeamRequest {
		return &pb.TeamRequest{Op: &pb.TeamRequest_Wait{Wait: &pb.TeamWait{TimeoutS: s}}}
	}
	if d := TeamWaitFor(wait(30)); d != 30*time.Second {
		t.Fatal(d)
	}
	if d := TeamWaitFor(wait(0)); d != teamWaitMax {
		t.Fatal(d)
	}
	if d := TeamWaitFor(wait(5000)); d != teamWaitMax {
		t.Fatal(d)
	}
	if d := TeamWaitFor(&pb.TeamRequest{Op: &pb.TeamRequest_Done{Done: &pb.TeamDone{}}}); d != 0 {
		t.Fatal(d)
	}
}

func TestOrch2LegacyLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "team.json")
	legacy := `{"launches":{"token":"p2"},"panes":{"p1":{"role":"leader","tab":"a"},"p2":{"role":"worker","tab":"a","parent":"p1"}}}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	s := loadTeamState(path)
	if !s.Panes["p1"].CloseTab || !s.Panes["p2"].Split || s.Panes["p2"].Anchor != "p1" || s.launchPane("token") != "p2" {
		t.Fatal("lost local layout or identity")
	}
	s.saveLocked()
	b, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(b), `"role"`) || strings.Contains(string(b), `"parent"`) {
		t.Fatalf("rewritten layout %s: %v", b, err)
	}
}

func TestTeamStateKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "team.json")
	s := loadTeamState(path)
	s.started("tok", "w1:p2", &teamPane{Split: true, Tab: "w1:t2", Anchor: "w1:p1"})
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.Local)
	if err := s.spawn(now, 1); err != nil {
		t.Fatal(err)
	}
	s = loadTeamState(path)
	if p, ok := s.pane("w1:p2"); !ok || p.Anchor != "w1:p1" || s.launchPane("tok") != "w1:p2" {
		t.Fatalf("not kept: %+v", s)
	}
	if err := s.spawn(now, 1); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("day's limit: %v", err)
	}
	if err := s.spawn(now.Add(24*time.Hour), 1); err != nil {
		t.Fatalf("a new day: %v", err)
	}
	// No limit unless one is set: max_spawns_per_day 0 or left out.
	for range 1000 {
		if err := s.spawn(now.Add(24*time.Hour), (TeamConfig{}).maxSpawnsPerDay()); err != nil {
			t.Fatalf("no day's limit by default: %v", err)
		}
	}
	s.prune(s.mark(), func(string) bool { return false })
	if _, ok := s.pane("w1:p2"); ok || s.launchPane("tok") != "" {
		t.Fatal("gone panes are forgotten")
	}
}

// runClaude has Claude session sid run in pane, as the fake process pid.
func (r *teamRig) runClaude(t *testing.T, pane string, pid int, sid string) {
	t.Helper()
	os.WriteFile(filepath.Join(r.claudeDir, "sessions", fmt.Sprintf("%d.json", pid)),
		[]byte(fmt.Sprintf(`{"pid":%d,"sessionId":%q,"cwd":"/home/me/proj"}`, pid, sid)), 0o644)
	r.host.mu.Lock()
	for i := range r.host.snap.Panes {
		if r.host.snap.Panes[i].PaneID == pane {
			r.host.snap.Panes[i].Agent, r.host.snap.Panes[i].AgentStatus, r.host.snap.Panes[i].Cwd = "claude", herdr.StatusIdle, "/home/me/proj"
		}
	}
	r.host.procs[pane] = &herdr.ProcessInfo{Foreground: []herdr.Process{{PID: pid, Argv0: "claude", Argv: []string{"claude"}}}}
	r.host.mu.Unlock()
	r.env.Kick()
}

// reportedIn is the latest report's session in pane, or nil.
func reportedIn(up *fakeUplink, pane string) *pb.DaemonSession {
	evs := up.snapshot()
	for i := len(evs) - 1; i >= 0; i-- {
		if r := evs[i].GetSessionsReport(); r != nil {
			for _, ds := range r.Sessions {
				if ds.PaneId == pane {
					return ds
				}
			}
			return nil
		}
	}
	return nil
}

func TestTeamReportsOmitLayout(t *testing.T) {
	r := newTeamRig(t)
	leader := r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_LEADER, TaskTitle: "a"})
	worker := r.mustStart(t, &pb.StartSession{Role: pb.SessionRole_SESSION_ROLE_WORKER, ParentPaneId: leader, TaskTitle: "b"})
	r.runClaude(t, leader, 5001, "s2")
	r.runClaude(t, worker, 5002, "s3")
	place := func(up *fakeUplink, pane string, role pb.SessionRole, parent string) func() bool {
		return func() bool {
			ds := reportedIn(up, pane)
			return ds != nil && ds.TeamRole == role && ds.TeamParentPane == parent
		}
	}
	reports := func(up *fakeUplink) {
		t.Helper()
		waitFor(t, "worker without hints", place(up, worker, pb.SessionRole_SESSION_ROLE_UNSPECIFIED, ""))
		waitFor(t, "leader without hints", place(up, leader, pb.SessionRole_SESSION_ROLE_UNSPECIFIED, ""))
		// The user's own session in a pane the team did not open.
		waitFor(t, "no place for the user's session", place(up, "w1:p1", pb.SessionRole_SESSION_ROLE_UNSPECIFIED, ""))
	}
	up := &fakeUplink{}
	if err := r.env.Attach(r.ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	reports(up)

	// A new daemon on the same state directory, over the same herdr.
	env := NewEnv("native", r.host, []agent.Adapter{&claude.Adapter{ConfigDir: r.claudeDir}}, nil)
	ctx := runEnv(t, env)
	r.env, r.ctx = env, ctx
	r.act = NewActions(env, r.cfg, nil, r.stateDir, "hook", nil)
	up = &fakeUplink{}
	if err := env.Attach(ctx, up, nil); err != nil {
		t.Fatal(err)
	}
	reports(up)

	// The worker's pane closes: its place goes with it.
	r.host.PaneClose(ctx, worker)
	env.Kick()
	waitFor(t, "the closed pane forgotten", func() bool { _, ok := r.act.team.pane(worker); return !ok })
	if _, ok := loadTeamState(filepath.Join(r.stateDir, teamFile)).pane(worker); ok {
		t.Fatal("the closed pane is still in team.json")
	}
	if _, ok := r.act.team.pane(leader); !ok {
		t.Fatal("the leader's pane is still open")
	}
}

func TestTeamPruneSparesNewPanes(t *testing.T) {
	s := loadTeamState("")
	s.started("tok1", "w1:p2", &teamPane{CloseTab: true})
	mark := s.mark() // the snapshot is taken here
	s.started("tok2", "w1:p3", &teamPane{Split: true, Anchor: "w1:p2"})
	// The snapshot has neither: only the pane written before it goes.
	s.prune(mark, func(string) bool { return false })
	if _, ok := s.pane("w1:p2"); ok {
		t.Fatal("a pane gone by the snapshot is forgotten")
	}
	if p, ok := s.pane("w1:p3"); !ok || !p.Split || p.Anchor != "w1:p2" || s.launchPane("tok2") != "w1:p3" {
		t.Fatalf("a pane opened after the snapshot is kept: %+v", p)
	}
}
