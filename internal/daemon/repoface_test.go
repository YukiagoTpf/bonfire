package daemon

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

func TestParseRemote(t *testing.T) {
	cases := []struct {
		in, base, key string
		ok            bool
	}{
		{"git@github.com:me/bonfire.git", "https://github.com", "github.com/me/bonfire", true},
		{"https://github.com/me/bonfire", "https://github.com", "github.com/me/bonfire", true},
		{"https://me:ghp_secret@GitHub.com/me/bonfire.git/", "https://github.com", "github.com/me/bonfire", true},
		{"ssh://git@gitlab.example.com:2222/team/sub/app.git", "https://gitlab.example.com", "gitlab.example.com/team/sub/app", true},
		{"http://git.example.com:8080/team/app", "http://git.example.com:8080", "git.example.com/team/app", true},
		{"git://codeberg.org/me/x", "https://codeberg.org", "codeberg.org/me/x", true},
		{"my-alias:me/x.git", "https://my-alias", "my-alias/me/x", true},
		{"/srv/git/x.git", "", "", false},
		{"../x", "", "", false},
		{`C:\repos\x`, "", "", false},
		{"C:/repos/x", "", "", false},
		{"file:///srv/git/x.git", "", "", false},
		{"git@github.com:solo", "", "", false},
		{"https://github.com/me/../x", "", "", false},
		{"", "", "", false},
	}
	for _, c := range cases {
		f, ok := parseRemote(c.in)
		if ok != c.ok || ok && (f.base != c.base || f.key() != c.key) {
			t.Errorf("parseRemote(%q) = %+v, %v; want %s %s %v", c.in, f, ok, c.base, c.key, c.ok)
		}
	}
	if f, _ := parseRemote("git@gitlab.example.com:team/sub/app.git"); f.owner() != "team/sub" {
		t.Errorf("owner = %q", f.owner())
	}
}

func TestPickRemote(t *testing.T) {
	both := "remote.fork.url git@github.com:other/x.git\nremote.origin.url git@github.com:me/x.git\n"
	if got := pickRemote(both); got != "git@github.com:me/x.git" {
		t.Errorf("origin not taken: %q", got)
	}
	if got := pickRemote("remote.zed.url z:a/b\nremote.alpha.url a:a/b\n"); got != "a:a/b" {
		t.Errorf("first by name not taken: %q", got)
	}
	if got := pickRemote(""); got != "" {
		t.Errorf("no remote: %q", got)
	}
}

// pngOf is a w×h PNG of one colour.
func pngOf(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func writeFile(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func sizeOf(t *testing.T, b []byte) (int, int) {
	t.Helper()
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return c.Width, c.Height
}

func TestFaceImage(t *testing.T) {
	red := color.RGBA{200, 30, 30, 255}
	small := pngOf(t, 64, 64, red)
	if got, mime := faceImage(small, true); !bytes.Equal(got, small) || mime != "image/png" {
		t.Error("a small PNG is not kept as it is")
	}
	got, mime := faceImage(pngOf(t, 1024, 1000, red), true)
	if mime != "image/png" {
		t.Fatalf("mime = %q", mime)
	}
	if w, h := sizeOf(t, got); w != facePixels || h != 250 {
		t.Errorf("shrunk to %d×%d", w, h)
	}
	img, _ := png.Decode(bytes.NewReader(got))
	if r, g, b, a := img.At(100, 100).RGBA(); r>>8 != 200 || g>>8 != 30 || b>>8 != 30 || a>>8 != 255 {
		t.Errorf("colour changed: %d %d %d %d", r>>8, g>>8, b>>8, a>>8)
	}
	if got, _ := faceImage(pngOf(t, 600, 150, red), true); got != nil {
		t.Error("a wide logo in a work tree makes a face")
	}
	if got, _ := faceImage(pngOf(t, 600, 150, red), false); got == nil {
		t.Error("a forge's wide picture makes no face")
	}
	if got, _ := faceImage(pngOf(t, 16, 16, red), false); got != nil {
		t.Error("a tiny picture makes a face")
	}
	if got, _ := faceImage([]byte("<svg/>"), false); got != nil {
		t.Error("not a picture makes a face")
	}
}

func TestIconIn(t *testing.T) {
	blue := color.RGBA{20, 40, 200, 255}
	t.Run("nothing", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "README.md"), []byte("hi"))
		if got, _ := iconIn(root); got != nil {
			t.Error("found an icon in a tree without one")
		}
	})
	t.Run("jetbrains first", func(t *testing.T) {
		root := t.TempDir()
		mine := pngOf(t, 40, 40, blue)
		writeFile(t, filepath.Join(root, ".idea", "icon.png"), mine)
		writeFile(t, filepath.Join(root, "logo.png"), pngOf(t, 50, 50, blue))
		if got, _ := iconIn(root); !bytes.Equal(got, mine) {
			t.Error(".idea/icon.png not taken first")
		}
	})
	t.Run("xcode app icon", func(t *testing.T) {
		root := t.TempDir()
		set := filepath.Join(root, "apps", "ios", "App", "Assets.xcassets", "AppIcon.appiconset")
		writeFile(t, filepath.Join(set, "AppIcon-dark.png"), pngOf(t, 1024, 1024, color.Black))
		writeFile(t, filepath.Join(set, "AppIcon-60.png"), pngOf(t, 60, 60, blue))
		writeFile(t, filepath.Join(set, "AppIcon.png"), pngOf(t, 512, 512, blue))
		writeFile(t, filepath.Join(root, "logo.png"), pngOf(t, 50, 50, color.White))
		// Not searched: someone else's app.
		writeFile(t, filepath.Join(root, "node_modules", "x", "Assets.xcassets", "AppIcon.appiconset", "a.png"), pngOf(t, 99, 99, color.White))
		got, _ := iconIn(root)
		if got == nil {
			t.Fatal("no icon")
		}
		if w, _ := sizeOf(t, got); w != facePixels {
			t.Errorf("not the largest light icon: %d wide", w)
		}
		img, _ := png.Decode(bytes.NewReader(got))
		if _, _, b, _ := img.At(10, 10).RGBA(); b>>8 != 200 {
			t.Error("took the dark icon")
		}
	})
	t.Run("android launcher webp", func(t *testing.T) {
		root := t.TempDir()
		webp := append([]byte("RIFF\x10\x00\x00\x00WEBPVP8 "), make([]byte, 20)...)
		writeFile(t, filepath.Join(root, "app", "src", "main", "res", "mipmap-xxhdpi", "ic_launcher.png"), pngOf(t, 144, 144, blue))
		writeFile(t, filepath.Join(root, "app", "src", "main", "res", "mipmap-xxxhdpi", "ic_launcher.webp"), webp)
		got, mime := iconIn(root)
		if !bytes.Equal(got, webp) || mime != "image/webp" {
			t.Errorf("xxxhdpi WebP not taken: %q", mime)
		}
	})
	t.Run("wide logo skipped", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "logo.png"), pngOf(t, 800, 200, blue))
		writeFile(t, filepath.Join(root, "docs", "logo.png"), pngOf(t, 128, 128, blue))
		got, _ := iconIn(root)
		if w, h := sizeOf(t, got); w != 128 || h != 128 {
			t.Errorf("took %d×%d", w, h)
		}
	})
}

// forge serves what a test puts at a path, and counts the asks.
type forge struct {
	srv   *httptest.Server
	asked atomic.Int32
	paths map[string]func(w http.ResponseWriter, base string)
}

func newForge(t *testing.T) *forge {
	f := &forge{paths: map[string]func(http.ResponseWriter, string){}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.asked.Add(1)
		if h := f.paths[r.URL.RequestURI()]; h != nil {
			h(w, f.srv.URL)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *forge) json(p, body string) {
	f.paths[p] = func(w http.ResponseWriter, base string) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(strings.ReplaceAll(body, "BASE", base)))
	}
}

func (f *forge) file(p string, b []byte) {
	f.paths[p] = func(w http.ResponseWriter, _ string) { w.Write(b) }
}

// repoRig is RepoFaces over a fake git: each directory is a work tree
// with the remote given.
type repoRig struct {
	*RepoFaces
	clock   *fakeClock
	remotes map[string]string // dir → origin's address
	files   *Files
}

func newRepoRig(t *testing.T) *repoRig {
	home := t.TempDir()
	c := &fakeClock{t: time.UnixMilli(1_800_000_000_000)}
	files := NewFiles(home)
	files.now = c.now
	r := NewRepoFaces(files, filepath.Join(home, "repo-faces.json"), nil)
	r.now = c.now
	rig := &repoRig{RepoFaces: r, clock: c, remotes: map[string]string{}, files: files}
	r.git = func(_ context.Context, dir string, args ...string) (string, error) {
		u, ok := rig.remotes[dir]
		if !ok {
			return "", errors.New("fatal: not a git repository")
		}
		switch args[0] {
		case "rev-parse":
			return filepath.ToSlash(dir) + "\n", nil
		case "config":
			if u == "" {
				return "", errors.New("exit status 1")
			}
			return "remote.origin.url " + u + "\n", nil
		}
		return "", errors.New("unexpected git " + args[0])
	}
	return rig
}

func (r *repoRig) face(dir string) repoFace {
	r.look(context.Background(), dir)
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.found[dir]
}

// kept reads a face back as the hub would.
func (r *repoRig) kept(t *testing.T, id string) []byte {
	t.Helper()
	part, err := r.files.Read(&pb.ReadBlob{BlobId: id})
	if err != nil {
		t.Fatalf("face %s not kept: %v", id, err)
	}
	return part.Data
}

func TestRepoFacesGitHubOwner(t *testing.T) {
	rig := newRepoRig(t)
	gh := newForge(t)
	avatar := pngOf(t, 460, 460, color.RGBA{1, 2, 3, 255})
	gh.file("/me.png?size=256", avatar)
	rig.github = gh.srv.URL
	dir := t.TempDir()
	rig.remotes[dir] = "git@github.com:me/bonfire.git"

	f := rig.face(dir)
	if f.Repo != "github.com/me/bonfire" || f.Face == "" || f.Retry {
		t.Fatalf("found %+v", f)
	}
	if w, _ := sizeOf(t, rig.kept(t, f.Face)); w != facePixels {
		t.Errorf("kept %d wide", w)
	}
	// The work tree's own icon comes first, and needs no forge.
	writeFile(t, filepath.Join(dir, "icon.png"), pngOf(t, 64, 64, color.White))
	asked := gh.asked.Load()
	if f2 := rig.face(dir); f2.Face == f.Face || f2.Face == "" {
		t.Errorf("work tree icon not taken: %+v", f2)
	}
	if gh.asked.Load() != asked {
		t.Error("asked GitHub though the tree has an icon")
	}
}

func TestRepoFacesGitLab(t *testing.T) {
	gl := newForge(t)
	logo := pngOf(t, 100, 100, color.RGBA{9, 9, 9, 255})
	group := pngOf(t, 90, 90, color.RGBA{8, 8, 8, 255})
	gl.json("/api/v4/projects/team%2Fapp", `{"avatar_url":"BASE/uploads/p.png","namespace":{"avatar_url":"/uploads/g.png"}}`)
	gl.json("/api/v4/projects/team%2Fbare", `{"avatar_url":null,"namespace":{"avatar_url":"/uploads/g.png"}}`)
	// Private: only the group shows.
	gl.json("/api/v4/groups/team", `{"avatar_url":"BASE/uploads/g.png"}`)
	gl.json("/api/v4/users?username=solo", `[{"avatar_url":"BASE/uploads/u.png"}]`)
	gl.file("/uploads/p.png", logo)
	gl.file("/uploads/g.png", group)
	gl.file("/uploads/u.png", logo)

	rig := newRepoRig(t)
	for name, want := range map[string][]byte{"app": logo, "bare": group, "secret": group} {
		dir := t.TempDir()
		rig.remotes[dir] = gl.srv.URL + "/team/" + name + ".git"
		f := rig.face(dir)
		if f.Face == "" {
			t.Errorf("%s: no face", name)
			continue
		}
		if !bytes.Equal(rig.kept(t, f.Face), want) {
			t.Errorf("%s: wrong face", name)
		}
	}
	dir := t.TempDir()
	rig.remotes[dir] = gl.srv.URL + "/solo/private.git"
	if f := rig.face(dir); f.Face != agent.BlobID(logo) {
		t.Errorf("user's avatar not taken: %+v", f)
	}
}

func TestRepoFacesGitea(t *testing.T) {
	gt := newForge(t)
	pic := pngOf(t, 80, 80, color.RGBA{5, 5, 5, 255})
	gt.json("/api/v1/repos/me/x", `{"avatar_url":"","owner":{"avatar_url":"BASE/avatars/me"}}`)
	gt.file("/avatars/me", pic)
	rig := newRepoRig(t)
	dir := t.TempDir()
	rig.remotes[dir] = gt.srv.URL + "/me/x"
	if f := rig.face(dir); f.Face != agent.BlobID(pic) {
		t.Errorf("owner's avatar not taken: %+v", f)
	}
}

func TestRepoFacesNone(t *testing.T) {
	rig := newRepoRig(t)
	plain := t.TempDir()
	if f := rig.face(plain); f != (repoFace{AtMs: f.AtMs}) {
		t.Errorf("not a repository: %+v", f)
	}
	local := t.TempDir()
	rig.remotes[local] = ""
	if f := rig.face(local); f.Repo != "" || f.Face != "" {
		t.Errorf("no remote: %+v", f)
	}
	writeFile(t, filepath.Join(local, "logo.png"), pngOf(t, 64, 64, color.White))
	if f := rig.face(local); f.Face == "" {
		t.Error("a repository without a remote shows no icon of its own")
	}
}

func TestRepoFacesUnreachable(t *testing.T) {
	rig := newRepoRig(t)
	gh := newForge(t)
	gh.file("/me.png?size=256", pngOf(t, 64, 64, color.White))
	rig.github = gh.srv.URL
	dir := t.TempDir()
	rig.remotes[dir] = "https://github.com/me/x"
	first := rig.face(dir)
	if first.Face == "" {
		t.Fatal("no face")
	}
	gh.srv.Close()
	rig.clock.add(faceRefresh)
	f := rig.face(dir)
	if !f.Retry || f.Face != first.Face {
		t.Errorf("GitHub away: %+v", f)
	}
	if !f.due(rig.clock.now().Add(faceRetry)) || f.due(rig.clock.now().Add(faceRetry-time.Second)) {
		t.Error("not looked at again an hour later")
	}
}

func TestRepoFacePrivateForgeFallsBackQuietly(t *testing.T) {
	rig := newRepoRig(t)
	var logs bytes.Buffer
	rig.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer forge.Close()
	dir := t.TempDir()
	rig.remotes[dir] = forge.URL + "/team/private.git"
	f := rig.face(dir)
	if f.Repo == "" || f.Face != "" || f.Retry || logs.Len() != 0 {
		t.Fatalf("private repository: %+v, warnings %q", f, logs.String())
	}
	if repo, face := rig.For(dir); repo != f.Repo || face != "" {
		t.Errorf("cached folder fallback: %q, %q", repo, face)
	}
}

func TestRepoFacesForAndRun(t *testing.T) {
	rig := newRepoRig(t)
	gh := newForge(t)
	gh.file("/me.png?size=256", pngOf(t, 64, 64, color.White))
	rig.github = gh.srv.URL
	rig.tick = 10 * time.Millisecond
	dir := t.TempDir()
	rig.remotes[dir] = "git@github.com:me/x.git"
	kicked := make(chan struct{}, 4)
	rig.onFace = func() { kicked <- struct{}{} }
	// A look under way writes into the test's directory: wait for it.
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { rig.Run(ctx); close(stopped) }()
	defer func() { cancel(); <-stopped }()

	if repo, face := rig.For(dir); repo != "" || face != "" {
		t.Errorf("found before looking: %q %q", repo, face)
	}
	select {
	case <-kicked:
	case <-time.After(5 * time.Second):
		t.Fatal("no report after the look")
	}
	repo, face := rig.For(dir)
	if repo != "github.com/me/x" || face == "" {
		t.Fatalf("For = %q %q", repo, face)
	}
	// Kept across restarts.
	again := NewRepoFaces(rig.files, rig.file, nil)
	again.now = rig.clock.now
	if r2, f2 := again.For(dir); r2 != repo || f2 != face {
		t.Errorf("after a restart: %q %q", r2, f2)
	}
	asked := gh.asked.Load()
	rig.For(dir)
	time.Sleep(50 * time.Millisecond)
	if gh.asked.Load() != asked {
		t.Error("looked again within the day")
	}
}

func TestRepoFacesStopped(t *testing.T) {
	rig := newRepoRig(t)
	gh := newForge(t)
	gh.file("/me.png?size=256", pngOf(t, 64, 64, color.White))
	rig.github = gh.srv.URL
	dir := t.TempDir()
	rig.remotes[dir] = "https://github.com/me/x"
	first := rig.face(dir)
	// The daemon stops halfway through a look: git fails for that.
	ctx, cancel := context.WithCancel(context.Background())
	git := rig.git
	rig.git = func(c context.Context, d string, args ...string) (string, error) {
		cancel()
		return "", c.Err()
	}
	rig.clock.add(faceRefresh)
	rig.look(ctx, dir)
	rig.git = git
	rig.mu.Lock()
	got := rig.found[dir]
	rig.mu.Unlock()
	if got != first {
		t.Errorf("a stopped look changed the face: %+v, was %+v", got, first)
	}
}
