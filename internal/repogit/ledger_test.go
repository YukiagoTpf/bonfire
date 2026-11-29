package repogit

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestRemoteKey(t *testing.T) {
	for _, tt := range []struct{ remote, want string }{
		{"git@EXAMPLE.COM:org/repo.git", "example.com/org/repo"},
		{"https://name:password@EXAMPLE.COM/org/repo.git/?extra=1#name", "example.com/org/repo"},
		{"ssh://git@EXAMPLE.COM:2200/org/repo.git", "example.com:2200/org/repo"},
		{"https://EXAMPLE.COM:8443/org/repo/", "example.com:8443/org/repo"},
		{"git://example.com/repo.git", "example.com/repo"},
		{`C:\src\repo.git`, ""}, {"/home/me/repo", ""}, {"file:///home/me/repo", ""},
	} {
		if got := RemoteKey(tt.remote); got != tt.want {
			t.Errorf("%q = %q, want %q", tt.remote, got, tt.want)
		}
	}
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	got, err := Run(t.Context(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, got)
	}
	return strings.TrimSpace(got)
}

func initRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	gitRun(t, root, "init", "-b", "main")
	gitRun(t, root, "config", "user.name", "Test Author")
	gitRun(t, root, "config", "user.email", "author@example.com")
	gitRun(t, root, "config", "commit.gpgsign", "false")
	gitRun(t, root, "commit", "--allow-empty", "-m", "baseline")
	return root
}

func TestRepositoryIdentityLocalAndOrigin(t *testing.T) {
	root := initRepo(t)
	sub := filepath.Join(root, "src")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	var c Cache
	outside, ok := c.Lookup(t.Context(), t.TempDir())
	if !ok || outside.Key("machine") != "" {
		t.Fatal(outside, ok)
	}
	local, ok := c.Lookup(t.Context(), sub)
	gitRoot := filepath.FromSlash(gitRun(t, root, "rev-parse", "--show-toplevel"))
	if !ok || local.Root != gitRoot || local.Key("machine") != "local:machine:"+gitRoot {
		t.Fatal(local, ok)
	}
	gitRun(t, root, "remote", "add", "aaa", "https://example.com/unwanted/repo")
	gitRun(t, root, "remote", "add", "origin", "git@EXAMPLE.COM:org/repo.git")
	hosted, ok := c.Lookup(t.Context(), root)
	if !ok || hosted.Root != gitRoot || hosted.Key("machine") != "example.com/org/repo" {
		t.Fatal(hosted, ok)
	}
	still, _ := c.Lookup(t.Context(), sub)
	if still != local {
		t.Fatal("directory lookup was not cached", still)
	}
}

func TestRunDisablesRepositoryFSMonitor(t *testing.T) {
	root := initRepo(t)
	gitRun(t, root, "config", "--local", "core.fsmonitor", "true")
	if got := gitRun(t, root, "config", "--get", "core.fsmonitor"); got != "false" {
		t.Fatalf("Git command sees core.fsmonitor = %q, want false", got)
	}
}

func TestTrackerEnrichesSessionAfterCwdChanges(t *testing.T) {
	tracker := NewTracker("", nil)
	root := initRepo(t)
	gitRoot := filepath.FromSlash(gitRun(t, root, "rev-parse", "--show-toplevel"))
	remoteRoot := initRepo(t)
	gitRun(t, remoteRoot, "remote", "add", "origin", "git@EXAMPLE.COM:org/repo.git")
	remoteGitRoot := filepath.FromSlash(gitRun(t, remoteRoot, "rev-parse", "--show-toplevel"))

	for _, env := range []string{"native", "runtime", "wsl:Example"} {
		for _, tt := range []struct{ cwd, wantKey, wantRoot string }{
			{root, "local:machine:" + gitRoot, gitRoot},
			{remoteRoot, "example.com/org/repo", remoteGitRoot},
			{t.TempDir(), "", ""},
		} {
			s := &pb.DaemonSession{SessionId: "same-session", Cwd: tt.cwd}
			tracker.Enrich(t.Context(), "machine", &pb.SessionsReport{EnvId: env, Sessions: []*pb.DaemonSession{s}})
			if s.RepoKey == nil || s.GetRepoKey() != tt.wantKey || s.GetRepoRoot() != tt.wantRoot {
				t.Errorf("%s cwd %q: key = %q, root = %q", env, tt.cwd, s.GetRepoKey(), s.GetRepoRoot())
			}
		}
	}
}

func TestScanGitFirstParentAndBoundedCatchup(t *testing.T) {
	root := initRepo(t)
	base, entries, err := Scan(t.Context(), root, "")
	if err != nil || base == "" || len(entries) != 0 {
		t.Fatal(base, entries, err)
	}
	gitRun(t, root, "switch", "-c", "side")
	gitRun(t, root, "commit", "--allow-empty", "-m", "side commit")
	gitRun(t, root, "switch", "main")
	gitRun(t, root, "merge", "--no-ff", "side", "-m", "merge")
	for i := range 52 {
		gitRun(t, root, "commit", "--allow-empty", "-m", fmt.Sprintf("change %d", i))
	}
	next, first, err := Scan(t.Context(), root, base)
	if err != nil || len(first) != 50 {
		t.Fatal(len(first), err)
	}
	if first[0].Subject != "merge" || first[49].Subject != "change 48" ||
		first[0].Author != "Test Author" || strings.Contains(first[0].Author, "@") {
		t.Fatal(first[0], first[49])
	}
	head, rest, err := Scan(t.Context(), root, next)
	if err != nil || len(rest) != 3 || rest[0].Subject != "change 49" || rest[2].Subject != "change 51" {
		t.Fatal(rest, err)
	}
	if last, rest, err := Scan(t.Context(), root, head); err != nil || last != head || len(rest) != 0 {
		t.Fatal(last, rest, err)
	}
	gitRun(t, root, "branch", "default")
	gitRun(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/default")
	gitRun(t, root, "switch", "default")
	gitRun(t, root, "commit", "--allow-empty", "-m", "custom default")
	if _, rest, err := Scan(t.Context(), root, head); err != nil || len(rest) != 1 || rest[0].Subject != "custom default" {
		t.Fatal(rest, err)
	}
}

func TestTrackerReportsWhenSessionEndsAndRetainsCursor(t *testing.T) {
	root := initRepo(t)
	file := filepath.Join(t.TempDir(), "cursors.json")
	tracker := NewTracker(file, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	reports := make(chan *pb.ReportGitCommits, 2)
	go func() {
		defer close(done)
		tracker.Run(ctx, func(env string) bool { return env == "runtime" }, func(_ context.Context, m *pb.ReportGitCommits) error {
			reports <- m
			return nil
		})
	}()
	t.Cleanup(func() { cancel(); <-done })

	due := func(head string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		poll := time.NewTicker(10 * time.Millisecond)
		defer poll.Stop()
		for {
			tracker.mu.Lock()
			last := tracker.locations["runtime\x00"+root].Head
			tracker.mu.Unlock()
			if last == head {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("cursor is %q, want %q", last, head)
			case <-poll.C:
			}
		}
	}

	report := &pb.SessionsReport{EnvId: "runtime", Sessions: []*pb.DaemonSession{{
		SessionId: "keeper", RepoKey: proto.String("example.com/project"), RepoRoot: proto.String(root),
	}}}
	tracker.Observe(report)
	due(gitRun(t, root, "rev-parse", "HEAD"))
	gitRun(t, root, "commit", "--allow-empty", "-m", "next")
	head := gitRun(t, root, "rev-parse", "HEAD")
	tracker.Observe(&pb.SessionsReport{EnvId: "runtime"})
	due(head)
	select {
	case got := <-reports:
		if len(got.Commits) != 1 || got.Commits[0].Id != head || got.Commits[0].Subject != "next" || got.RepoRoot != root {
			t.Fatal(got)
		}
	default:
		t.Fatal("missing commit report")
	}
	reloaded := NewTracker(file, nil)
	if got := reloaded.locations["runtime\x00"+root].Head; got != head {
		t.Fatalf("persisted cursor = %q, want %q", got, head)
	}
}
