package main

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func buildTeam(t *testing.T, op string, args ...string) (*pb.TeamRequest, error) {
	t.Helper()
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	fs.Bool("json", false, "")
	return teamOps[op](fs, args)
}

func TestTeamArgs(t *testing.T) {
	req, err := buildTeam(t, "spawn", "--role", "worker", "write", "the", "parser", "--title", "parser", "--dir", "../proj-parser")
	if err != nil {
		t.Fatal(err)
	}
	s := req.GetSpawn()
	want, _ := filepath.Abs("../proj-parser")
	if s.Role != pb.SessionRole_SESSION_ROLE_WORKER || s.Prompt != "write the parser" || s.Title != "parser" || s.Cwd != want {
		t.Fatalf("spawn %v", s)
	}
	if req, _ := buildTeam(t, "spawn", "-machine", "my-mac", "-dir", "src", "x"); req.GetSpawn().Cwd != "src" {
		t.Fatalf("another machine's directory stays as given: %v", req)
	}
	if _, err := buildTeam(t, "spawn", "-role", "keeper", "x"); err == nil {
		t.Fatal("keepers are not spawned")
	}

	if join, err := buildTeam(t, "spawn", "--role", "leader", "--task", "group", "review"); err != nil || join.GetSpawn().GetTaskId() != "group" {
		t.Fatalf("spawn in task %v %v", join, err)
	}

	req, _ = buildTeam(t, "wait", "a", "b", "-until", "needs", "-timeout", "9000")
	if w := req.GetWait(); len(w.Sessions) != 2 || w.Until != pb.TeamWaitUntil_TEAM_WAIT_UNTIL_NEEDS || w.TimeoutS != 600 {
		t.Fatalf("wait %v", w)
	}
	req, _ = buildTeam(t, "wait")
	if w := req.GetWait(); w.Until != pb.TeamWaitUntil_TEAM_WAIT_UNTIL_ANY || w.TimeoutS != 600 {
		t.Fatalf("wait defaults %v", w)
	}

	if req, _ := buildTeam(t, "send", "parser", "use", "the", "lexer"); req.GetSend().Session != "parser" || req.GetSend().Text != "use the lexer" {
		t.Fatalf("send %v", req)
	}
	if req, _ := buildTeam(t, "escalate", "-card", "ix1"); req.GetEscalate().InteractionId != "ix1" {
		t.Fatalf("escalate card %v", req)
	}
	if _, err := buildTeam(t, "escalate", "-card", "ix1", "and", "words"); err == nil {
		t.Fatal("a question or a card, not both")
	}
	t.Setenv("BONFIRE_HOME", t.TempDir())
	f := filepath.Join(t.TempDir(), "plan.html")
	if err := os.WriteFile(f, []byte("<p>plan</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	req, err = buildTeam(t, "escalate", "-file", f, "which", "plan?", "-file", f)
	if err != nil {
		t.Fatal(err)
	}
	if e := req.GetEscalate(); e.Text != "which plan?" || len(e.Attachments) != 2 || e.Attachments[0].Name != "plan.html" || e.Attachments[0].BlobId == "" {
		t.Fatalf("escalate with files %v", e)
	}
	if _, err := buildTeam(t, "escalate", "-file", filepath.Join(t.TempDir(), "gone.png"), "q"); err == nil {
		t.Fatal("a missing file fails before asking")
	}
	if req, _ := buildTeam(t, "brief", "-now", "testing", "-ask", ""); req.GetBrief().Now != "testing" {
		t.Fatalf("brief %v", req)
	}
	if req, _ := buildTeam(t, "done", "merged", "into", "team/parser"); req.GetDone().Outcome != "merged into team/parser" {
		t.Fatalf("done %v", req)
	}
	if _, err := buildTeam(t, "stop"); err == nil {
		t.Fatal("stop needs a session")
	}
}

func TestFindCard(t *testing.T) {
	q := &pb.Interaction{Id: "ix-abc", Content: &pb.Interaction_Permission{Permission: &pb.PermissionRequest{ToolName: "Bash"}}}
	members := []*pb.TeamMember{{Open: []*pb.Interaction{q}}, {Open: []*pb.Interaction{{Id: "ix-abd"}}}}
	if _, err := findCard(members, "ix-ab"); err == nil {
		t.Fatal("ambiguous prefix")
	}
	ix, err := findCard(members, "ix-abc")
	if err != nil || ix != q {
		t.Fatal(ix, err)
	}
	res, err := resolution(ix, []string{"allow"})
	if err != nil || !res.GetPermission().GetAllow() {
		t.Fatal(res, err)
	}
	if _, err := findCard(members, "zz"); err == nil {
		t.Fatal("no such card")
	}
}

func TestTeamEnvIdentity(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "custom.sock")
	t.Setenv("BONFIRE_SOCKET", sockPath)
	t.Setenv("BONFIRE_ENV_ID", "runtime")
	t.Setenv("BONFIRE_SESSION_ID", "claude:s42")
	t.Setenv("BONFIRE_SESSION_TOKEN", "tok-abc")
	t.Setenv("BONFIRE_LAUNCH", "")
	t.Setenv("HERDR_PANE_ID", "")

	sock, req, err := teamTarget([]byte(`{"status":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if sock != sockPath {
		t.Fatalf("sock = %q, want %q", sock, sockPath)
	}
	if req.EnvID != "runtime" || req.SessionID != "claude:s42" || req.SessionToken != "tok-abc" {
		t.Fatalf("unexpected TeamLocalRequest: %+v", req)
	}

	// Fallback to BONFIRE_HOME + legacy HERDR_PANE_ID when BONFIRE_SOCKET is unset.
	home := t.TempDir()
	t.Setenv("BONFIRE_SOCKET", "")
	t.Setenv("BONFIRE_HOME", home)
	t.Setenv("BONFIRE_SESSION_TOKEN", "")
	t.Setenv("HERDR_PANE_ID", "w1:p2")
	sock, req, err = teamTarget([]byte(`{"status":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	wantSock := filepath.Join(home, "run", "daemon.sock")
	if sock != wantSock || req.Pane != "w1:p2" || req.SessionToken != "" {
		t.Fatalf("legacy fallback got sock=%q req=%+v", sock, req)
	}
}
