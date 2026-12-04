package folders

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
	"github.com/YukiagoTpf/bonfire/internal/repogit"
)

func mkdir(t *testing.T, base, name string) string {
	t.Helper()
	dir := filepath.Join(base, filepath.FromSlash(name))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func folderHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func checkout(t *testing.T, dir, branch, remote string) string {
	t.Helper()
	if _, err := repogit.Run(t.Context(), dir, "init", "-b", branch); err != nil {
		t.Fatal(err)
	}
	if remote != "" {
		if _, err := repogit.Run(t.Context(), dir, "remote", "add", "origin", remote); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSuggestionOrderIdentityAndFilter(t *testing.T) {
	home := folderHome(t)
	const url = "https://me:secret@EXAMPLE.COM/team/app.git"
	running := checkout(t, mkdir(t, home, "code/active"), "feature/app", url)
	sub := mkdir(t, running, "some-dir")
	workspace := checkout(t, mkdir(t, home, "code/shell"), "main", "")
	recent := mkdir(t, home, "previous")
	older := mkdir(t, home, "older")
	scanned := checkout(t, mkdir(t, home, "src/other-copy"), "release", url)
	outside := t.TempDir()
	sources := func() ([]Session, []string) {
		return []Session{
			{Dir: older, UsedAt: 1}, {Dir: recent, UsedAt: 3}, {Dir: recent, UsedAt: 4},
			{Dir: sub, Agent: "claude", UsedAt: 5, Running: true}, {Dir: running, Agent: "pi", UsedAt: 2, Running: true},
			{Dir: outside, Agent: "codex", UsedAt: 9, Running: true},
		}, []string{running, workspace, outside}
	}
	var b Browser
	read := func(query string, limit uint32) *pb.FolderList {
		t.Helper()
		list, err := b.Browse(t.Context(), &pb.BrowseFolders{Query: query, Limit: limit}, []string{home}, sources)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	all := read("", 0)
	want := []struct{ dir, source, branch, remote string }{
		{running, "running", "feature/app", "example.com/team/app"},
		{workspace, "workspace", "main", ""},
		{sub, "recent", "feature/app", "example.com/team/app"},
		{recent, "recent", "", ""}, {older, "recent", "", ""},
		{scanned, "scan", "release", "example.com/team/app"},
	}
	if all.More || all.Dir != "" || all.Home != home || len(all.Folders) != len(want) {
		t.Fatalf("suggestions %v", all)
	}
	for i, w := range want {
		e := all.Folders[i]
		if e.Path != w.dir || e.Name != filepath.Base(w.dir) || e.Source != w.source || e.Git != (w.branch != "") || e.Branch != w.branch || e.Remote != w.remote {
			t.Errorf("entry %d = %v, want %+v", i, e, w)
		}
	}
	if all.Folders[0].Agent != "claude" || all.Folders[3].UsedAtMs != 4 {
		t.Errorf("agent or newest timestamp missing: %v", all.Folders)
	}
	if list := read("OtHeR-CoPy", 1); len(list.Folders) != 1 || list.Folders[0].Path != scanned || list.More {
		t.Errorf("filtered %v", list)
	}
	if list := read("", 2); len(list.Folders) != 2 || !list.More || list.Folders[1].Path != workspace {
		t.Errorf("limited %v", list)
	}
	if list := read("no-such-dir", 1); len(list.Folders) != 0 || list.More {
		t.Errorf("empty match %v", list)
	}
}

func TestTypedFolderCompletion(t *testing.T) {
	home := folderHome(t)
	code := mkdir(t, home, "Code")
	mkdir(t, code, "Alpha/.git")
	mkdir(t, code, "Alpine")
	mkdir(t, code, "Beta/inside")
	mkdir(t, code, ".hidden")
	if err := os.WriteFile(filepath.Join(code, "Al-file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	var b Browser
	typePath := func(path string, limit uint32) *pb.FolderList {
		t.Helper()
		l, err := b.Browse(t.Context(), &pb.BrowseFolders{Path: path, Query: "ignored", Limit: limit}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	for _, path := range []string{"~", "~/", home + string(filepath.Separator)} {
		l := typePath(path, 0)
		if l.Dir != home || l.Home != home || len(l.Folders) != 1 || l.Folders[0].Path != code {
			t.Fatalf("%q: %v", path, l)
		}
	}
	l := typePath("~/Code/", 3)
	if l.Dir != code || l.More || len(l.Folders) != 3 || !l.Folders[0].Git || l.Folders[0].Source != "child" || l.Folders[1].Git {
		t.Fatalf("complete directory: %v", l)
	}
	l = typePath(filepath.Join(code, "Al"), 2)
	if l.Dir != code || l.More || len(l.Folders) != 2 || l.Folders[0].Name != "Alpha" || l.Folders[1].Name != "Alpine" {
		t.Errorf("prefix: %v", l)
	}
	l = typePath("~/Code/Al", 1)
	if !l.More || len(l.Folders) != 1 {
		t.Errorf("limited prefix: %v", l)
	}
	l = typePath("~/Code/.h", 1)
	if l.More || len(l.Folders) != 1 || l.Folders[0].Name != ".hidden" {
		t.Errorf("hidden prefix: %v", l)
	}
	l = typePath("~/Code/al", 0)
	if len(l.Folders) != 0 && runtime.GOOS == "linux" || len(l.Folders) != 2 && (runtime.GOOS == "windows" || runtime.GOOS == "darwin") {
		t.Errorf("case on %s: %v", runtime.GOOS, l)
	}
	for _, osName := range []string{"linux", "darwin", "windows"} {
		if matchesPrefix("Alpha", "aL", osName) != (osName != "linux") {
			t.Errorf("prefix rule on %s", osName)
		}
	}
	for path, code := range map[string]string{"~/gone/": protocol.CodeNotFound, "relative": protocol.CodeInvalid, "~/Code/Al-file/": protocol.CodeInvalid} {
		_, err := b.Browse(t.Context(), &pb.BrowseFolders{Path: path}, nil, nil)
		if protocol.CodeOf(err) != code {
			t.Errorf("%q err = %v, want %s", path, err, code)
		}
	}
}

func TestFolderPageLimits(t *testing.T) {
	home := folderHome(t)
	for i := range 205 {
		mkdir(t, home, fmt.Sprintf("dir-%03d", i))
	}
	var b Browser
	for _, tc := range []struct {
		limit uint32
		want  int
	}{{0, 50}, {2, 2}, {201, 200}, {^uint32(0), 200}} {
		l, err := b.Browse(t.Context(), &pb.BrowseFolders{Path: "~/", Limit: tc.limit}, nil, nil)
		if err != nil || !l.More || len(l.Folders) != tc.want {
			t.Fatalf("limit %d: %d, more %t, err %v", tc.limit, len(l.GetFolders()), l.GetMore(), err)
		}
	}
}

func TestCheckFolderSelectionIdentityAndErrors(t *testing.T) {
	home := folderHome(t)
	root := checkout(t, mkdir(t, home, "project"), "topic", "")
	dir := mkdir(t, root, "packages/app")
	plain := mkdir(t, home, "empty")
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var b Browser
	check := func(path string, allowed ...string) (*pb.FolderCheck, error) {
		return b.Check(t.Context(), path, allowed, "machine")
	}
	got, err := check("~/project/packages/./app/", root)
	if err != nil || got.Dir != dir || got.RepoRoot != root || got.RepoKey != "local:machine:"+root || got.Branch != "topic" {
		t.Fatalf("subfolder: %v, %v", got, err)
	}
	if got, err := check(plain); err != nil || got.Dir != plain || got.RepoRoot != "" || got.RepoKey != "" || got.Branch != "" {
		t.Fatalf("empty folder: %v, %v", got, err)
	}
	remote := checkout(t, mkdir(t, home, "remote"), "next", "git@EXAMPLE.COM:org/repo.git")
	if got, err := check(remote, home); err != nil || got.RepoKey != "example.com/org/repo" || got.Branch != "next" {
		t.Fatalf("hosted checkout: %v, %v", got, err)
	}
	for path, want := range map[string]string{
		"": protocol.CodeInvalid, "~name": protocol.CodeInvalid, "relative": protocol.CodeInvalid,
		root + "/missing": protocol.CodeNotFound, file: protocol.CodeInvalid,
		plain: protocol.CodeForbidden, root + "-elsewhere": protocol.CodeForbidden,
	} {
		if _, err := check(path, root); protocol.CodeOf(err) != want {
			t.Errorf("check %q: %v, want %s", path, err, want)
		}
	}
	if runtime.GOOS != "windows" {
		unreadable := mkdir(t, root, "unreadable")
		if err := os.Chmod(unreadable, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(unreadable, 0o700) })
		if _, err := check(unreadable, root); protocol.CodeOf(err) != protocol.CodeInvalid {
			t.Errorf("unreadable: %v (run as a non-root user)", err)
		}
	}
}

func TestFolderPolicyLinksAndRoots(t *testing.T) {
	home := folderHome(t)
	allowed := mkdir(t, home, "allowed")
	inside := mkdir(t, allowed, "inside")
	outside := mkdir(t, home, "outside")
	bad := filepath.Join(allowed, "escape")
	good := filepath.Join(allowed, "link")
	if err := os.Symlink(outside, bad); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if err := os.Symlink(inside, good); err != nil {
		t.Fatal(err)
	}
	var b Browser
	for _, path := range []string{bad, outside, filepath.Join(allowed, "..", "outside")} {
		if _, err := b.Check(t.Context(), path, []string{allowed}, "m"); protocol.CodeOf(err) != protocol.CodeForbidden {
			t.Errorf("checked %q: %v", path, err)
		}
		if _, err := b.Browse(t.Context(), &pb.BrowseFolders{Path: path + "/"}, []string{allowed}, nil); protocol.CodeOf(err) != protocol.CodeForbidden {
			t.Errorf("listed %q: %v", path, err)
		}
	}
	if c, err := b.Check(t.Context(), good, []string{allowed}, "m"); err != nil || c.Dir != good {
		t.Fatalf("allowed alias: %v, %v", c, err)
	}
	if c, err := b.Check(t.Context(), bad, []string{allowed, outside}, "m"); err != nil || c.Dir != bad {
		t.Fatalf("link between two allowed roots: %v, %v", c, err)
	}
	l, err := b.Browse(t.Context(), &pb.BrowseFolders{Path: allowed + "/"}, []string{allowed}, nil)
	if err != nil || len(l.Folders) != 2 || l.More || slices.ContainsFunc(l.Folders, func(e *pb.FolderEntry) bool { return e.Path == bad }) {
		t.Errorf("children %v, %v", l, err)
	}
	volumeRoot := filepath.VolumeName(home) + string(filepath.Separator)
	if got, err := b.Check(t.Context(), inside, []string{volumeRoot}, "m"); err != nil || got.Dir != inside {
		t.Errorf("allowing filesystem root: %v, %v", got, err)
	}
	if runtime.GOOS == "windows" {
		if got, err := b.Check(t.Context(), filepath.ToSlash(inside), []string{strings.ToUpper(allowed)}, "m"); err != nil || got.Dir != inside {
			t.Errorf("Windows case and separators: %v, %v", got, err)
		}
	}
}
