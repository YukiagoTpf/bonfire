package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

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

func TestTeamStateKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "team.json")
	s := loadTeamState(path)
	s.started("tok", "w1:p2", &teamPane{Role: "worker", Tab: "w1:t2", Parent: "w1:p1"})
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.Local)
	if err := s.spawn(now, 1); err != nil {
		t.Fatal(err)
	}
	s = loadTeamState(path)
	if p, ok := s.pane("w1:p2"); !ok || p.Parent != "w1:p1" || s.launchPane("tok") != "w1:p2" {
		t.Fatalf("not kept: %+v", s)
	}
	if err := s.spawn(now, 1); protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("day's limit: %v", err)
	}
	if err := s.spawn(now.Add(24*time.Hour), 1); err != nil {
		t.Fatalf("a new day: %v", err)
	}
	s.prune(func(string) bool { return false })
	if _, ok := s.pane("w1:p2"); ok || s.launchPane("tok") != "" {
		t.Fatal("gone panes are forgotten")
	}
}
