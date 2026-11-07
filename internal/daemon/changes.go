package daemon

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// What a session's directory has changed, as git sees it: the changes
// page (docs/features.md §3.6).

const (
	maxChangedFiles  = 100
	maxChangesBytes  = 1 << 20  // all the diffs of one list
	maxUntrackedText = 64 << 10 // a new file shown whole
	gitTimeout       = 15 * time.Second
)

// ListChanges lists what the session's directory changed against the last
// commit, and the files git does not track yet.
func (a *Actions) ListChanges(ctx context.Context, m *pb.ListChanges) (*pb.ChangeList, error) {
	_, _, ident, _ := a.env.lookup(m.GetSession().GetSessionId())
	if ident == nil || ident.Cwd == "" {
		return nil, protocol.Errorf(protocol.CodeNotFound, "no such session")
	}
	return gitChanges(ctx, ident.Cwd)
}

func gitChanges(ctx context.Context, dir string) (*pb.ChangeList, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return &pb.ChangeList{Note: "这台电脑上没有 git"}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	git := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.quotepath=off"}, args...)...)
		sysproc.HideWindow(cmd)
		return cmd.Output()
	}
	top, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return &pb.ChangeList{Note: "这个目录不在 git 仓库里"}, nil
	}
	root := strings.TrimSpace(string(top))
	status, err := git("status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeInternal, "git status: %v", err)
	}
	diffs := map[string]fileDiff{}
	out, err := git("diff", "HEAD", "--no-color", "--no-ext-diff", "--find-renames", "-U3")
	if err != nil {
		// No commit yet: what is staged is all there is.
		out, _ = git("diff", "--cached", "--no-color", "--no-ext-diff", "-U3")
	}
	for _, d := range splitDiff(out) {
		diffs[d.path] = d
	}
	list := &pb.ChangeList{}
	total := 0
	for _, e := range parseStatus(status) {
		if len(list.Files) == maxChangedFiles {
			list.More = true
			break
		}
		f := &pb.ChangedFile{Path: e.path, Status: e.status}
		if e.status == "untracked" {
			f.Diff, f.Binary = untrackedDiff(filepath.Join(root, filepath.FromSlash(e.path)))
		} else if d, ok := diffs[e.path]; ok {
			f.Diff, f.Binary = d.hunks, d.binary
		}
		f.LinesAdded, f.LinesRemoved = agent.DiffDelta(f.Diff)
		if total += len(f.Diff); total > maxChangesBytes {
			f.Diff = "" // counted, not shown
		}
		list.Files = append(list.Files, f)
	}
	return list, nil
}

type statusEntry struct{ path, status string }

// parseStatus reads `git status --porcelain=v1 -z`: "XY path", and for
// renames and copies the old path as the next field.
func parseStatus(b []byte) []statusEntry {
	var out []statusEntry
	fields := bytes.Split(b, []byte{0})
	for i := 0; i < len(fields); i++ {
		f := string(fields[i])
		if len(f) < 4 {
			continue
		}
		xy, path := f[:2], f[3:]
		st := "modified"
		switch {
		case xy == "??":
			st = "untracked"
		case xy == "!!":
			continue
		case strings.ContainsAny(xy, "RC"):
			st = "renamed"
			i++ // the old path
		case strings.Contains(xy, "D"):
			st = "deleted"
		case strings.Contains(xy, "A"):
			st = "added"
		}
		out = append(out, statusEntry{path, st})
	}
	return out
}

type fileDiff struct {
	path   string
	hunks  string
	binary bool
}

// splitDiff cuts a `git diff` into its files: each one's path (the new
// one, the old one for a deleted file) and its hunks as Item.diff has them.
func splitDiff(b []byte) []fileDiff {
	var out []fileDiff
	var cur *fileDiff
	var body []string
	flush := func() {
		for len(body) > 0 && body[len(body)-1] == "" {
			body = body[:len(body)-1]
		}
		if cur != nil {
			cur.hunks = agent.UnifiedDiff(strings.Join(body, "\n"))
			out = append(out, *cur)
		}
		cur, body = nil, nil
	}
	for _, l := range strings.Split(string(b), "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			flush()
			cur = &fileDiff{}
			// "diff --git a/x b/x": the path until a header says better.
			if i := strings.Index(l, " b/"); i >= 0 {
				cur.path = l[i+3:]
			}
		case cur == nil:
		case strings.HasPrefix(l, "+++ b/"):
			// A name with a space ends in a tab.
			cur.path = strings.TrimSuffix(l[6:], "\t")
		case strings.HasPrefix(l, "rename to "):
			cur.path = l[10:]
		case strings.HasPrefix(l, "Binary files "):
			cur.binary = true
		default:
			body = append(body, l)
		}
	}
	flush()
	return out
}

// untrackedDiff shows a new file as all added, if it is text and small.
func untrackedDiff(path string) (diff string, binary bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxUntrackedText {
		return "", false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return "", true
	}
	return agent.AddedDiff(string(b)), false
}
