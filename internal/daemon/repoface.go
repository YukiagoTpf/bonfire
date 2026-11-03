package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/agent"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

// Repository faces (docs/layout.md §5): the picture of the project a
// session works in. In this order: an icon the work tree carries
// (JetBrains' .idea/icon.png, an app's icon, a site's icon, a logo), the
// project's own avatar on its forge (GitLab, Gitea), its owner's avatar
// there (GitHub, GitLab, Gitea). The daemon looks on this computer, which
// can read the work tree and reach the forge (a company's GitLab, say),
// and keeps the picture as a blob that the hub fetches like a transcript's
// images (docs/protocol.md §11.8): phones never ask a forge themselves.

const (
	// A directory's face, or the lack of one, is looked for again after
	// this; its blob is touched then, so the sweep keeps it.
	faceRefresh = 24 * time.Hour
	// Sooner when the forge could not be reached.
	faceRetry = time.Hour
	// How often directories waiting for a look are looked at.
	faceTick = 5 * time.Second
	// A directory no session has reported for this long is not wanted.
	faceForget = 2 * time.Minute
	// Directories remembered, the oldest look dropped first.
	faceKeep = 300
	// The longer side of a kept face, in pixels: the largest tile is 64
	// points, 192 pixels on a 3x screen.
	facePixels = 256
	// The smallest picture worth showing.
	faceMinPixels = 32
	// The most read of a picture, from the disk or a forge, and of a
	// forge's answer.
	faceMaxImage = 4 << 20
	faceMaxJSON  = 1 << 20
	// A WebP is kept as it is (Go reads no WebP): this big at most.
	faceMaxWebP     = 256 << 10
	faceLookTimeout = time.Minute
	faceGetTimeout  = 20 * time.Second
	// How deep, and through how many directories, the work tree is
	// searched for an app's icon.
	faceWalkDepth = 6
	faceWalkDirs  = 3000
)

// RepoFaces finds the face of each session directory's repository in the
// background (Run) and keeps what it found, across restarts too.
type RepoFaces struct {
	files  *Files
	file   string // what was found is kept here; "" keeps it in memory
	log    *slog.Logger
	now    func() time.Time
	tick   time.Duration
	git    func(ctx context.Context, dir string, args ...string) (string, error)
	client *http.Client
	github string // GitHub's address, but in tests
	wake   chan struct{}
	// Called after a directory's face changed, so the sessions are
	// reported with it.
	onFace func()

	mu    sync.Mutex
	found map[string]repoFace  // by session directory
	wants map[string]time.Time // directories to look at: when last reported
}

// repoFace is what a directory's look found.
type repoFace struct {
	// Where the repository is hosted: "github.com/owner/name"; "": not
	// in a repository, or no remote a forge could have.
	Repo string `json:"repo,omitempty"`
	// The face's blob id; "": none.
	Face string `json:"face,omitempty"`
	AtMs int64  `json:"at_ms"`
	// The forge could not be reached: look again sooner.
	Retry bool `json:"retry,omitempty"`
}

// NewRepoFaces keeps faces with files, and what was found in file.
func NewRepoFaces(files *Files, file string, log *slog.Logger) *RepoFaces {
	if log == nil {
		log = slog.Default()
	}
	r := &RepoFaces{
		files: files, file: file, log: log, now: time.Now, tick: faceTick,
		git: runGit, client: &http.Client{Timeout: faceGetTimeout}, github: "https://github.com",
		wake:  make(chan struct{}, 1),
		found: map[string]repoFace{}, wants: map[string]time.Time{},
	}
	if file != "" {
		if b, err := os.ReadFile(file); err == nil {
			json.Unmarshal(b, &r.found)
		}
	}
	return r
}

// For returns the repository a session directory is in and its face, as
// last found; a directory not looked at lately waits for a look. The
// caller may hold the Env's lock.
func (r *RepoFaces) For(dir string) (repo, face string) {
	if r == nil || dir == "" {
		return "", ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.found[dir]
	if now := r.now(); !ok || f.due(now) {
		r.wants[dir] = now
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
	return f.Repo, f.Face
}

func (f repoFace) due(now time.Time) bool {
	wait := faceRefresh
	if f.Retry {
		wait = faceRetry
	}
	return now.Sub(time.UnixMilli(f.AtMs)) >= wait
}

// Run looks at the directories waiting, one at a time, until ctx ends.
func (r *RepoFaces) Run(ctx context.Context) {
	t := time.NewTicker(r.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-t.C:
		}
		for ctx.Err() == nil {
			dir, ok := r.next()
			if !ok {
				break
			}
			r.look(ctx, dir)
		}
	}
}

// next takes a directory to look at.
func (r *RepoFaces) next() (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	for _, dir := range slices.Sorted(maps.Keys(r.wants)) {
		at := r.wants[dir]
		delete(r.wants, dir)
		if f, ok := r.found[dir]; (!ok || f.due(now)) && now.Sub(at) <= faceForget {
			return dir, true
		}
	}
	return "", false
}

func (r *RepoFaces) look(ctx context.Context, dir string) {
	lookCtx, cancel := context.WithTimeout(ctx, faceLookTimeout)
	defer cancel()
	f := r.find(lookCtx, dir)
	if ctx.Err() != nil {
		return // stopped halfway: what git said then says nothing
	}
	f.AtMs = r.now().UnixMilli()
	r.mu.Lock()
	old := r.found[dir]
	if f.Retry && f.Face == "" && old.Repo == f.Repo {
		f.Face = old.Face // the forge is away for now, not the face
	}
	r.found[dir] = f
	if len(r.found) > faceKeep {
		dirs := slices.Collect(maps.Keys(r.found))
		slices.SortFunc(dirs, func(a, b string) int { return cmp.Compare(r.found[a].AtMs, r.found[b].AtMs) })
		for _, d := range dirs[:len(dirs)-faceKeep] {
			delete(r.found, d)
		}
	}
	var kept []byte
	if r.file != "" {
		kept, _ = json.Marshal(r.found)
	}
	r.mu.Unlock()
	if kept != nil {
		if err := os.WriteFile(r.file, kept, 0o600); err != nil {
			r.log.Debug("repository faces not kept", "err", err)
		}
	}
	if old.Repo != f.Repo || old.Face != f.Face {
		r.log.Debug("repository face", "dir", dir, "repo", f.Repo, "face", f.Face)
		if r.onFace != nil {
			r.onFace()
		}
	}
}

// find looks for a directory's repository and its face.
func (r *RepoFaces) find(ctx context.Context, dir string) repoFace {
	out, err := r.git(ctx, dir, "rev-parse", "--show-toplevel")
	root := strings.TrimSpace(out)
	if err != nil || root == "" {
		return repoFace{}
	}
	var f repoFace
	// No remote at all is fine: the work tree may still carry an icon.
	remotes, _ := r.git(ctx, dir, "config", "--get-regexp", `^remote\..*\.url$`)
	fr, hosted := parseRemote(pickRemote(remotes))
	if hosted {
		f.Repo = fr.key()
	}
	data, mime := iconIn(filepath.FromSlash(root))
	if data == nil && hosted {
		data, mime, f.Retry = r.forgeFace(ctx, fr)
	}
	if data != nil {
		f.Face = r.keep(data, mime)
	}
	return f
}

// keep stores a face as a blob and marks it used; "" when files are off.
func (r *RepoFaces) keep(data []byte, mime string) string {
	if r.files == nil {
		return ""
	}
	id := agent.BlobID(data)
	r.files.Keep(map[string]agent.Blob{id: {Mime: mime, Data: data}})
	if p, _ := r.files.find(id); p != "" {
		now := r.files.now()
		os.Chtimes(p, now, now)
		return id
	}
	return ""
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	sysproc.HideWindow(cmd)
	out, err := cmd.Output()
	return string(out), err
}

// pickRemote takes origin's address from `git config --get-regexp`
// lines ("remote.origin.url git@github.com:me/x.git"), else the first
// remote's by name.
func pickRemote(lines string) string {
	urls := map[string]string{}
	for line := range strings.Lines(lines) {
		key, u, ok := strings.Cut(strings.TrimSpace(line), " ")
		name, isURL := strings.CutSuffix(strings.TrimPrefix(key, "remote."), ".url")
		if ok && isURL && name != "" {
			if _, seen := urls[name]; !seen {
				urls[name] = strings.TrimSpace(u)
			}
		}
	}
	if u, ok := urls["origin"]; ok {
		return u
	}
	if len(urls) == 0 {
		return ""
	}
	return urls[slices.Min(slices.Collect(maps.Keys(urls)))]
}

// forgeRepo is where a remote points: the forge's web address and the
// repository's path on it.
type forgeRepo struct {
	base string // "https://github.com"
	host string // "github.com": lower case, no port
	path string // "owner/name", "group/subgroup/name"
}

func (f forgeRepo) key() string { return f.host + "/" + f.path }

// owner is the path's namespace: "group/subgroup" for
// "group/subgroup/name".
func (f forgeRepo) owner() string { return path.Dir(f.path) }

// parseRemote reads a remote's address: scp-like ("git@host:owner/name"),
// ssh://, git://, http(s)://. Credentials in it are dropped. A local path
// is not a forge.
func parseRemote(u string) (forgeRepo, bool) {
	u = strings.TrimSpace(u)
	var scheme, hostport, p string
	if strings.Contains(u, "://") {
		pu, err := url.Parse(u)
		if err != nil {
			return forgeRepo{}, false
		}
		scheme, hostport, p = strings.ToLower(pu.Scheme), pu.Host, pu.Path
	} else {
		colon := strings.Index(u, ":")
		// A path: "/srv/x.git", "../x", "C:\x" or "C:/x".
		if colon <= 0 || strings.ContainsAny(u[:colon], `/\`) {
			return forgeRepo{}, false
		}
		hostport, p, scheme = u[:colon], u[colon+1:], "ssh"
		if i := strings.LastIndex(hostport, "@"); i >= 0 {
			hostport = hostport[i+1:]
		}
		if len(hostport) == 1 {
			return forgeRepo{}, false
		}
	}
	host := strings.ToLower((&url.URL{Host: hostport}).Hostname())
	if host == "" || strings.ContainsAny(host, "/\\@ ") {
		return forgeRepo{}, false
	}
	var base string
	switch scheme {
	case "https", "http":
		base = scheme + "://" + strings.ToLower(hostport)
	case "ssh", "git", "git+ssh", "ssh+git":
		base = "https://" + host
	default:
		return forgeRepo{}, false
	}
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	segs := strings.Split(p, "/")
	if len(segs) < 2 || slices.ContainsFunc(segs, func(s string) bool { return s == "" || s == "." || s == ".." }) {
		return forgeRepo{}, false
	}
	return forgeRepo{base: base, host: host, path: p}, true
}

// forgeFace asks the forge for the project's avatar, else its owner's.
// retry: the forge could not be reached.
func (r *RepoFaces) forgeFace(ctx context.Context, f forgeRepo) (data []byte, mime string, retry bool) {
	switch {
	case f.host == "github.com":
		return r.githubFace(ctx, f)
	case f.host == "gitlab.com" || strings.Contains(f.host, "gitlab"):
		return r.gitlabFace(ctx, f)
	case f.host == "codeberg.org" || strings.Contains(f.host, "gitea") || strings.Contains(f.host, "forgejo"):
		return r.giteaFace(ctx, f)
	}
	// A forge of some other name: GitLab and Gitea answer at their own
	// paths.
	if data, mime, retry = r.gitlabFace(ctx, f); data != nil || retry {
		return data, mime, retry
	}
	return r.giteaFace(ctx, f)
}

// githubFace: a GitHub repository has no picture of its own; its owner,
// a user or an organization, has.
func (r *RepoFaces) githubFace(ctx context.Context, f forgeRepo) ([]byte, string, bool) {
	owner, _, _ := strings.Cut(f.path, "/")
	return r.image(ctx, r.github+"/"+url.PathEscape(owner)+".png?size="+fmt.Sprint(facePixels))
}

func (r *RepoFaces) gitlabFace(ctx context.Context, f forgeRepo) ([]byte, string, bool) {
	api := f.base + "/api/v4/"
	var project struct {
		AvatarURL string `json:"avatar_url"`
		Namespace struct {
			AvatarURL string `json:"avatar_url"`
		} `json:"namespace"`
	}
	switch st := r.getJSON(ctx, api+"projects/"+url.PathEscape(f.path), &project); st {
	case http.StatusOK:
		return r.firstImage(ctx, f.base, project.AvatarURL, project.Namespace.AvatarURL)
	case 0:
		return nil, "", true
	}
	// A private project's owner may still show: a public group, a user.
	var group struct {
		AvatarURL string `json:"avatar_url"`
	}
	switch st := r.getJSON(ctx, api+"groups/"+url.PathEscape(f.owner()), &group); st {
	case http.StatusOK:
		return r.firstImage(ctx, f.base, group.AvatarURL)
	case 0:
		return nil, "", true
	}
	if strings.Contains(f.owner(), "/") {
		return nil, "", false
	}
	var users []struct {
		AvatarURL string `json:"avatar_url"`
	}
	switch st := r.getJSON(ctx, api+"users?username="+url.QueryEscape(f.owner()), &users); {
	case st == http.StatusOK && len(users) > 0:
		return r.firstImage(ctx, f.base, users[0].AvatarURL)
	case st == 0:
		return nil, "", true
	}
	return nil, "", false
}

// giteaFace: Gitea and Forgejo (Codeberg).
func (r *RepoFaces) giteaFace(ctx context.Context, f forgeRepo) ([]byte, string, bool) {
	owner, name, _ := strings.Cut(f.path, "/")
	if strings.Contains(name, "/") {
		return nil, "", false
	}
	api := f.base + "/api/v1/"
	var repo struct {
		AvatarURL string `json:"avatar_url"`
		Owner     struct {
			AvatarURL string `json:"avatar_url"`
		} `json:"owner"`
	}
	switch st := r.getJSON(ctx, api+"repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name), &repo); st {
	case http.StatusOK:
		return r.firstImage(ctx, f.base, repo.AvatarURL, repo.Owner.AvatarURL)
	case 0:
		return nil, "", true
	}
	for _, kind := range []string{"users/", "orgs/"} {
		var o struct {
			AvatarURL string `json:"avatar_url"`
		}
		switch st := r.getJSON(ctx, api+kind+url.PathEscape(owner), &o); st {
		case http.StatusOK:
			return r.firstImage(ctx, f.base, o.AvatarURL)
		case 0:
			return nil, "", true
		}
	}
	return nil, "", false
}

// firstImage fetches the first of the addresses there is a picture at;
// relative ones are on base.
func (r *RepoFaces) firstImage(ctx context.Context, base string, urls ...string) ([]byte, string, bool) {
	for _, u := range urls {
		if u == "" {
			continue
		}
		if strings.HasPrefix(u, "/") {
			u = base + u
		}
		if data, mime, retry := r.image(ctx, u); data != nil || retry {
			return data, mime, retry
		}
	}
	return nil, "", false
}

// image fetches a picture and makes a face of it.
func (r *RepoFaces) image(ctx context.Context, u string) ([]byte, string, bool) {
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return nil, "", false
	}
	body, st := r.get(ctx, u, faceMaxImage)
	if st != http.StatusOK {
		return nil, "", st == 0
	}
	data, mime := faceImage(body, false)
	return data, mime, false
}

func (r *RepoFaces) getJSON(ctx context.Context, u string, v any) int {
	body, st := r.get(ctx, u, faceMaxJSON)
	if st == http.StatusOK && json.Unmarshal(body, v) != nil {
		return http.StatusNotFound // not the forge we took it for
	}
	return st
}

// get fetches u. The status is 0 when the forge could not be reached or
// had trouble, worth another try later.
func (r *RepoFaces) get(ctx context.Context, u string, limit int64) ([]byte, int) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, http.StatusBadRequest
	}
	req.Header.Set("User-Agent", "bonfire")
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, 0
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
		return nil, 0
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, 0
	}
	if int64(len(body)) > limit {
		return nil, http.StatusRequestEntityTooLarge
	}
	return body, http.StatusOK
}

// Icons a work tree may carry, after JetBrains' and an app's, in the order
// they are looked for.
var treeIcons = []string{
	// Tauri, electron-builder, Next.js.
	"src-tauri/icons/icon.png", "build/icon.png",
	"app/icon.png", "src/app/icon.png", "app/apple-icon.png", "src/app/apple-icon.png",
	"public/apple-touch-icon.png", "static/apple-touch-icon.png",
	"public/icon.png", "public/logo.png", "static/icon.png", "static/logo.png",
	"icon.png", "logo.png", ".github/icon.png", ".github/logo.png",
	"assets/icon.png", "assets/logo.png", "docs/icon.png", "docs/logo.png",
	"images/logo.png", "img/logo.png", "resources/icon.png",
}

// iconIn looks for an icon the work tree at root carries: JetBrains'
// project icon, an app's icon, then the usual places for a site's or a
// project's.
func iconIn(root string) ([]byte, string) {
	if data, mime := iconFile(filepath.Join(root, ".idea", "icon.png")); data != nil {
		return data, mime
	}
	if data, mime := appIcon(root); data != nil {
		return data, mime
	}
	for _, p := range treeIcons {
		if data, mime := iconFile(filepath.Join(root, filepath.FromSlash(p))); data != nil {
			return data, mime
		}
	}
	return nil, ""
}

func iconFile(p string) ([]byte, string) {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() > faceMaxImage {
		return nil, ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, ""
	}
	return faceImage(b, true)
}

// Directories not searched for an app's icon: other people's code, build
// output.
var walkSkip = map[string]bool{
	"node_modules": true, "vendor": true, "Pods": true, "Carthage": true, "build": true, "dist": true,
	"out": true, "target": true, "DerivedData": true, "third_party": true, "external": true,
	"bin": true, "obj": true, "venv": true, "__pycache__": true,
}

// appIcon searches the top of the work tree for an app's icon: an asset
// catalog's AppIcon (Xcode), a launcher icon (Android). The shallowest
// wins; Xcode's before Android's.
func appIcon(root string) ([]byte, string) {
	type dir struct {
		path  string
		depth int
	}
	var apple, android []string
	queue := []dir{{root, 0}}
	for seen := 0; len(queue) > 0 && seen < faceWalkDirs; seen++ {
		d := queue[0]
		queue = queue[1:]
		entries, err := os.ReadDir(d.path)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || strings.HasPrefix(name, ".") || walkSkip[name] {
				continue
			}
			p := filepath.Join(d.path, name)
			switch {
			case name == "AppIcon.appiconset":
				apple = append(apple, p)
			case filepath.Base(d.path) == "res" && (name == "mipmap-xxxhdpi" || name == "mipmap-xxhdpi"):
				android = append(android, p)
			case d.depth+1 < faceWalkDepth:
				queue = append(queue, dir{p, d.depth + 1})
			}
		}
		if len(apple) > 0 {
			break
		}
	}
	for _, set := range apple {
		if data, mime := appleIcon(set); data != nil {
			return data, mime
		}
	}
	// The sharpest first.
	slices.SortStableFunc(android, func(a, b string) int {
		return strings.Compare(filepath.Base(b), filepath.Base(a)) // xxxhdpi before xxhdpi
	})
	for _, res := range android {
		for _, name := range []string{"ic_launcher.png", "ic_launcher.webp", "ic_launcher_round.png", "ic_launcher_round.webp"} {
			p := filepath.Join(res, name)
			if strings.HasSuffix(name, ".webp") {
				if data := webpFile(p); data != nil {
					return data, "image/webp"
				}
			} else if data, mime := iconFile(p); data != nil {
				return data, mime
			}
		}
	}
	return nil, ""
}

// appleIcon takes the largest light icon in an AppIcon set.
func appleIcon(set string) ([]byte, string) {
	entries, _ := os.ReadDir(set)
	best, area := "", 0
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if e.IsDir() || !strings.HasSuffix(name, ".png") || strings.Contains(name, "dark") || strings.Contains(name, "tinted") {
			continue
		}
		f, err := os.Open(filepath.Join(set, e.Name()))
		if err != nil {
			continue
		}
		c, _, err := image.DecodeConfig(f)
		f.Close()
		if err == nil && c.Width*c.Height > area {
			best, area = filepath.Join(set, e.Name()), c.Width*c.Height
		}
	}
	if best == "" {
		return nil, ""
	}
	return iconFile(best)
}

// webpFile reads a small WebP as it is.
func webpFile(p string) []byte {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() > faceMaxWebP {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil || len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return nil
	}
	return b
}

// faceImage makes a face of a picture's bytes: PNG, JPEG or GIF, at least
// faceMinPixels a side, shrunk to facePixels at most and kept as PNG (a
// small PNG or JPEG as it is). A file found in a work tree (strict) must be
// about square: a wide logo with its name in it makes no tile.
func faceImage(b []byte, strict bool) ([]byte, string) {
	c, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width < faceMinPixels || c.Height < faceMinPixels {
		return nil, ""
	}
	if ratio := float64(c.Width) / float64(c.Height); strict && (ratio < 0.8 || ratio > 1.25) {
		return nil, ""
	}
	if c.Width <= facePixels && c.Height <= facePixels {
		switch format {
		case "png":
			return b, "image/png"
		case "jpeg":
			return b, "image/jpeg"
		}
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, ""
	}
	var out bytes.Buffer
	if err := png.Encode(&out, shrink(img, facePixels)); err != nil {
		return nil, ""
	}
	return out.Bytes(), "image/png"
}

// shrink scales an image down so that its longer side is at most size
// pixels, each pixel the average of those it covers.
func shrink(src image.Image, size int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if w > size || h > size {
		if w >= h {
			dw, dh = size, h*size/w
		} else {
			dw, dh = w*size/h, size
		}
	}
	dw, dh = max(dw, 1), max(dh, 1)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		y0, y1 := b.Min.Y+y*h/dh, b.Min.Y+(y+1)*h/dh
		y1 = max(y1, y0+1)
		for x := range dw {
			x0, x1 := b.Min.X+x*w/dw, b.Min.X+(x+1)*w/dw
			x1 = max(x1, x0+1)
			var sr, sg, sb, sa, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := src.At(sx, sy).RGBA()
					sr, sg, sb, sa, n = sr+uint64(cr), sg+uint64(cg), sb+uint64(cb), sa+uint64(ca), n+1
				}
			}
			dst.SetRGBA(x, y, color.RGBA{R: uint8(sr / n >> 8), G: uint8(sg / n >> 8), B: uint8(sb / n >> 8), A: uint8(sa / n >> 8)})
		}
	}
	return dst
}
