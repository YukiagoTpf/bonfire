package runtimeenv_test

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/YukiagoTpf/bonfire/internal/daemon/runtimeenv"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

func worktreeGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := repogit.Run(t.Context(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
	return strings.TrimSpace(out)
}

func writeWorktreeFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeWorktreeRepo(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "main checkout")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	worktreeGit(t, root, "init", "-b", "main")
	worktreeGit(t, root, "config", "user.name", "Test User")
	worktreeGit(t, root, "config", "user.email", "test@example.com")
	writeWorktreeFile(t, filepath.Join(root, "sub", "file"), "base\n")
	worktreeGit(t, root, "add", ".")
	worktreeGit(t, root, "commit", "-m", "base")
	return root
}

func worktreeConfig(t *testing.T) runtimeenv.Config {
	return runtimeenv.Config{HomeDir: t.TempDir(), Holders: newFakeHolderManager(),
		Adapters: []runtime.Adapter{newFakeAdapter(runtime.KindClaude)}}
}

func TestAppWorktreeStart(t *testing.T) {
	root := makeWorktreeRepo(t)
	cwd := filepath.Join(root, "sub")
	worktreeGit(t, root, "tag", "base-tag")
	writeWorktreeFile(t, filepath.Join(cwd, "file"), "next\n")
	worktreeGit(t, root, "commit", "-am", "next")
	cfg := worktreeConfig(t)
	e := startLedgerEnv(t, cfg, nil)
	if !slices.Contains(e.Info().GetCaps(), protocol.EnvCapWorktrees) {
		t.Fatal("worktrees capability is missing")
	}
	up := newRecordingUplink()
	if err := e.Attach(t.Context(), up, nil); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(root, ".bonfire", "worktrees")
	if err := os.MkdirAll(filepath.Join(parent, "feature-one-2"), 0o700); err != nil {
		t.Fatal(err)
	}
	worktreeGit(t, root, "branch", "feature/one")
	s := startLedgerSession(t, e, &pb.StartSession{Cwd: cwd, Launcher: "claude",
		Role: pb.SessionRole_SESSION_ROLE_LEADER, Worktree: &pb.WorktreeRequest{Branch: "feature/one", Base: "base-tag"}})
	dir := filepath.Join(parent, "feature-one-3")
	want := &pb.SessionWorktree{Dir: dir, RepoRoot: root, Branch: "feature/one-3", Base: "base-tag", State: pb.WorktreeState_WORKTREE_STATE_ACTIVE}
	if !proto.Equal(s.GetWorktree(), want) || s.GetCwd() != filepath.Join(dir, "sub") || s.GetWorkspaceName() != filepath.Base(root) {
		t.Fatalf("start: %v, want worktree %v with main workspace and subdir cwd", s, want)
	}
	if got := cfg.Holders.(*fakeHolderManager).latest().spec.Cwd; got != s.GetCwd() {
		t.Fatalf("agent cwd %q, want %q", got, s.GetCwd())
	}
	if got, want := worktreeGit(t, dir, "rev-parse", "HEAD"), worktreeGit(t, root, "rev-parse", "base-tag"); got != want {
		t.Fatalf("worktree HEAD %s, want %s", got, want)
	}
	up.waitFor(t, "active worktree report", worktreeReported(s.GetRef().GetSessionId(), want))
	e.Shutdown(t.Context())
	e = startLedgerEnv(t, cfg, nil)
	up = newRecordingUplink()
	if err := e.Attach(t.Context(), up, nil); err != nil {
		t.Fatal(err)
	}
	up.waitFor(t, "restored worktree report", worktreeReported(s.GetRef().GetSessionId(), want))

	worktreeGit(t, root, "checkout", "--detach", "base-tag")
	for _, tc := range []struct {
		role   pb.SessionRole
		prefix string
	}{{pb.SessionRole_SESSION_ROLE_LEADER, "leader-"}, {pb.SessionRole_SESSION_ROLE_UNSPECIFIED, "session-"}} {
		sum := startLedgerSession(t, e, &pb.StartSession{Cwd: cwd, Launcher: "claude", Role: tc.role, Workspace: "chosen", Worktree: &pb.WorktreeRequest{}})
		w := sum.GetWorktree()
		if !regexp.MustCompile("^"+tc.prefix+"[0-9]{4}-[0-9a-f]{4}$").MatchString(w.GetBranch()) ||
			w.GetBase() != worktreeGit(t, root, "rev-parse", "HEAD") || sum.GetWorkspaceName() != "chosen" {
			t.Fatalf("default branch, detached base and chosen workspace: %v", sum)
		}
	}
	b, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	if err != nil || strings.Count(string(b), "/.bonfire/worktrees/") != 1 {
		t.Fatalf("exclude = %q, err = %v", b, err)
	}
}

func worktreeReported(id string, want *pb.SessionWorktree) func([]*pb.Envelope) bool {
	return func(events []*pb.Envelope) bool {
		if row := latestWorktreeSession(events, id); row != nil {
			return proto.Equal(row.GetWorktree(), want)
		}
		return false
	}
}

func latestWorktreeSession(events []*pb.Envelope, id string) *pb.DaemonSession {
	for i := len(events) - 1; i >= 0; i-- {
		if report := events[i].GetSessionsReport(); report != nil {
			for _, row := range report.GetSessions() {
				if row.GetSessionId() == id {
					return row
				}
			}
			return nil
		}
	}
	return nil
}

func TestAppWorktreeStartErrors(t *testing.T) {
	for _, tc := range []struct {
		name, branch, base, code string
		allowOnlySub, openError  bool
	}{
		{name: "invalid branch", branch: "../escape", code: protocol.CodeInvalid},
		{name: "invalid base", branch: "topic", base: "--all", code: protocol.CodeInvalid},
		{name: "base lacks cwd", branch: "topic", base: "without-sub", code: protocol.CodeInvalid},
		{name: "outside allowed dirs", branch: "topic", code: protocol.CodeForbidden, allowOnlySub: true},
		{name: "agent fails", branch: "topic", code: protocol.CodeInternal, openError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := makeWorktreeRepo(t)
			cwd := filepath.Join(root, "sub")
			worktreeGit(t, root, "checkout", "-b", "without-sub")
			worktreeGit(t, root, "rm", "sub/file")
			worktreeGit(t, root, "commit", "-m", "delete sub")
			worktreeGit(t, root, "checkout", "main")
			cfg := worktreeConfig(t)
			ad := cfg.Adapters[0].(*fakeAdapter)
			if tc.openError {
				ad.openErr = errors.New("test adapter open failure")
			}
			if tc.allowOnlySub {
				cfg.Policy.AllowedDirs = []string{cwd}
			}
			e := startLedgerEnv(t, cfg, nil)
			_, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
				Cwd: cwd, Launcher: "claude", Worktree: &pb.WorktreeRequest{Branch: tc.branch, Base: tc.base},
			}}})
			if protocol.CodeOf(err) != tc.code {
				t.Errorf("start error = %v, want %s", err, tc.code)
			}
			if got := worktreeGit(t, root, "branch", "--list", "topic"); got != "" {
				t.Errorf("left branch %q", got)
			}
			if got := worktreeGit(t, root, "worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 1 {
				t.Errorf("left worktree: %s", got)
			}
			path := filepath.Join(root, ".bonfire", "worktrees", "topic")
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("worktree directory remains: %v", err)
			}
			if cfg.Holders.(*fakeHolderManager).latest() != nil {
				t.Error("agent was started")
			}
			if tc.allowOnlySub {
				b, err := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
				if err != nil || strings.Contains(string(b), "/.bonfire/worktrees/") {
					t.Errorf("denied request edited the repository exclude file: %v", err)
				}
			}
		})
	}
}

func TestAppWorktreeAlreadyIgnored(t *testing.T) {
	root := makeWorktreeRepo(t)
	writeWorktreeFile(t, filepath.Join(root, ".gitignore"), "/.bonfire/worktrees/\n")
	exclude := filepath.Join(root, ".git", "info", "exclude")
	before, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatal(err)
	}
	e := startLedgerEnv(t, worktreeConfig(t), nil)
	s := startLedgerSession(t, e, &pb.StartSession{Cwd: root, Launcher: "claude", Worktree: &pb.WorktreeRequest{Branch: "topic"}})
	if s.GetWorktree().GetBase() != "main" {
		t.Fatalf("attached default base: %v", s.GetWorktree())
	}
	after, err := os.ReadFile(exclude)
	if err != nil || string(after) != string(before) {
		t.Fatalf("already ignored: exclude changed from %q to %q, err = %v", before, after, err)
	}
}

func TestAppWorktreeFromLinkedCheckout(t *testing.T) {
	root := makeWorktreeRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	worktreeGit(t, root, "worktree", "add", "-b", "linked", linked)
	e := startLedgerEnv(t, worktreeConfig(t), nil)
	s := startLedgerSession(t, e, &pb.StartSession{Cwd: filepath.Join(linked, "sub"), Launcher: "claude",
		Worktree: &pb.WorktreeRequest{Branch: "app"}})
	w := s.GetWorktree()
	if w.GetRepoRoot() != root || w.GetBase() != "linked" ||
		s.GetCwd() != filepath.Join(root, ".bonfire", "worktrees", "app", "sub") || s.GetWorkspaceName() != filepath.Base(root) {
		t.Fatalf("start in linked checkout: %v", s)
	}
	if out := worktreeGit(t, root, "check-ignore", ".bonfire/worktrees/"); out == "" {
		t.Fatal("main checkout does not ignore worktree directory")
	}
}

func TestAppWorktreeRejectsSymlinkParent(t *testing.T) {
	root := makeWorktreeRepo(t)
	foreign := t.TempDir()
	if err := os.Symlink(foreign, filepath.Join(root, ".bonfire")); err != nil {
		t.Fatal(err)
	}
	e := startLedgerEnv(t, worktreeConfig(t), nil)
	_, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_StartSession{StartSession: &pb.StartSession{
		Cwd: root, Launcher: "claude", Worktree: &pb.WorktreeRequest{Branch: "topic"},
	}}})
	if protocol.CodeOf(err) != protocol.CodeForbidden {
		t.Fatalf("start through symlink: %v", err)
	}
	if entries, err := os.ReadDir(foreign); err != nil || len(entries) != 0 {
		t.Fatalf("foreign directory changed: %v, %v", entries, err)
	}
}

func TestAppWorktreeResumeEnded(t *testing.T) {
	root := makeWorktreeRepo(t)
	cfg := worktreeConfig(t)
	e := startLedgerEnv(t, cfg, nil)
	up := newRecordingUplink()
	if err := e.Attach(t.Context(), up, nil); err != nil {
		t.Fatal(err)
	}
	s := startLedgerSession(t, e, &pb.StartSession{Cwd: filepath.Join(root, "sub"), Launcher: "claude",
		Worktree: &pb.WorktreeRequest{Branch: "topic"}})
	if _, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_EndSession{
		EndSession: &pb.EndSession{Session: s.GetRef(), Force: true},
	}}); err != nil {
		t.Fatal(err)
	}
	up.waitFor(t, "closed worktree", func(events []*pb.Envelope) bool {
		return latestWorktreeSession(events, s.GetRef().GetSessionId()).GetHostStatus() == pb.HostStatus_HOST_STATUS_NOT_RUNNING
	})
	e.Shutdown(t.Context())
	e = startLedgerEnv(t, cfg, nil)
	resumed := startLedgerSession(t, e, &pb.StartSession{Cwd: s.GetCwd(), Launcher: "claude",
		ResumeAgentSessionId: s.GetRef().GetSessionId()})
	if !proto.Equal(resumed.GetWorktree(), s.GetWorktree()) || resumed.GetCwd() != s.GetCwd() ||
		resumed.GetWorkspaceName() != s.GetWorkspaceName() {
		t.Fatalf("resume changed worktree: started %v, resumed %v", s, resumed)
	}
	if got := worktreeGit(t, root, "worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 2 {
		t.Errorf("resume created another checkout: %s", got)
	}
}

func TestAppWorktreeRemove(t *testing.T) {
	for _, name := range []string{"merged", "dirty", "unmerged", "force", "foreign", "gone", "retargeted", "replaced", "base gone", "remote contains commits", "branch kept"} {
		t.Run(name, func(t *testing.T) {
			root := makeWorktreeRepo(t)
			cfg := worktreeConfig(t)
			e := startLedgerEnv(t, cfg, nil)
			up := newRecordingUplink()
			if err := e.Attach(t.Context(), up, nil); err != nil {
				t.Fatal(err)
			}
			base := ""
			if name == "base gone" || name == "branch kept" || name == "remote contains commits" {
				worktreeGit(t, root, "branch", "original")
				base = "original"
			}
			s := startLedgerSession(t, e, &pb.StartSession{Cwd: root, Launcher: "claude",
				Worktree: &pb.WorktreeRequest{Branch: "topic", Base: base}})
			w := s.GetWorktree()
			if w == nil {
				t.Fatal("missing worktree")
			}
			dir := w.GetDir()
			req := &pb.RemoveWorktree{EnvId: e.ID(), Dir: dir, Branch: w.GetBranch(), Base: w.GetBase()}
			remove := func() (*pb.WorktreeResult, error) {
				reply, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_RemoveWorktree{RemoveWorktree: req}})
				return reply.GetWorktreeResult(), err
			}
			_, busy := remove()
			r5Refusal(t, "remove active worktree", busy, pb.Refusal_REFUSAL_BUSY, "会话仍在运行，暂时不能删除工作树")
			if _, err := e.HandleRequest(t.Context(), &pb.Envelope{Body: &pb.Envelope_EndSession{
				EndSession: &pb.EndSession{Session: s.GetRef(), Force: true},
			}}); err != nil {
				t.Fatal(err)
			}
			up.waitFor(t, "session ended", func(events []*pb.Envelope) bool {
				row := latestWorktreeSession(events, s.GetRef().GetSessionId())
				return row != nil && row.GetHostStatus() == pb.HostStatus_HOST_STATUS_NOT_RUNNING
			})

			dirty, unmerged := uint32(0), uint32(0)
			wantKept := name == "branch kept" || name == "remote contains commits"
			switch name {
			case "merged", "unmerged", "base gone", "force", "branch kept", "remote contains commits":
				writeWorktreeFile(t, filepath.Join(dir, "sub", "file"), "topic commit\n")
				worktreeGit(t, dir, "commit", "-am", "topic")
			}
			switch name {
			case "merged":
				worktreeGit(t, root, "merge", "--ff-only", w.GetBranch())
			case "dirty":
				writeWorktreeFile(t, filepath.Join(dir, "dirty"), "untracked")
				dirty = 1
			case "unmerged":
				unmerged = 1
			case "base gone":
				worktreeGit(t, root, "branch", "-d", base)
				unmerged = 1
			case "remote contains commits":
				worktreeGit(t, root, "update-ref", "refs/remotes/origin/topic", w.GetBranch())
				worktreeGit(t, root, "branch", "-d", base)
			case "force":
				writeWorktreeFile(t, filepath.Join(dir, "dirty"), "untracked")
				req.Force = true
			case "foreign":
				req.Dir, req.Force = t.TempDir(), true
			case "gone":
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
			case "retargeted":
				worktreeGit(t, dir, "checkout", "-b", "other")
				req.Force = true
			case "replaced":
				worktreeGit(t, root, "worktree", "remove", dir)
				worktreeGit(t, root, "worktree", "add", dir, w.GetBranch())
				req.Force = true
			case "branch kept":
				worktreeGit(t, root, "branch", "-f", base, w.GetBranch())
			}
			result, err := remove()
			if name == "foreign" || name == "retargeted" || name == "replaced" {
				if protocol.CodeOf(err) != protocol.CodeForbidden {
					t.Errorf("unowned worktree: %v, %v", result, err)
				}
				if _, err := os.Stat(dir); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err != nil || result.GetDone() != (dirty == 0 && unmerged == 0) || result.GetBranchKept() != wantKept {
				t.Fatalf("remove: %v, %v", result, err)
			}
			if !result.GetDone() {
				if result.GetUncommittedFiles() != dirty || result.GetUnmergedCommits() != unmerged {
					t.Fatalf("remove counts: %v, want %d dirty and %d unmerged", result, dirty, unmerged)
				}
				if _, err := os.Stat(dir); err != nil {
					t.Fatal(err)
				}
				if worktreeGit(t, root, "branch", "--list", "topic") == "" {
					t.Fatal("refusal deleted branch")
				}
				return
			}
			if _, err := os.Lstat(dir); !os.IsNotExist(err) {
				t.Errorf("worktree directory remains: %v", err)
			}
			if got := worktreeGit(t, root, "branch", "--list", "topic"); (got != "") != wantKept {
				t.Errorf("branch after removal = %q, want kept %v", got, wantKept)
			}
			if got := worktreeGit(t, root, "worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 1 {
				t.Errorf("left registration: %s", got)
			}
			want := proto.Clone(w).(*pb.SessionWorktree)
			want.State = pb.WorktreeState_WORKTREE_STATE_REMOVED
			up.waitFor(t, "removed worktree report", worktreeReported(s.GetRef().GetSessionId(), want))
			e.Shutdown(t.Context())
			e = startLedgerEnv(t, cfg, nil)
			up = newRecordingUplink()
			if err := e.Attach(t.Context(), up, nil); err != nil {
				t.Fatal(err)
			}
			up.waitFor(t, "restored removed worktree report", worktreeReported(s.GetRef().GetSessionId(), want))
			again, err := remove()
			if err != nil || !proto.Equal(again, result) {
				t.Fatalf("retry after restart: %v, %v, want %v", again, err, result)
			}
			if name == "merged" {
				next := startLedgerSession(t, e, &pb.StartSession{Cwd: root, Launcher: "claude",
					Worktree: &pb.WorktreeRequest{Branch: w.GetBranch()}})
				if next.GetWorktree().GetBranch() != "topic-2" {
					t.Fatalf("reused old removal path: %v", next)
				}
			}
		})
	}
}
