package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YukiagoTpf/bonfire/internal/hubupdate"
)

// fakeDist serves a release of build 130, signed with a key of its own.
type fakeDist struct {
	files map[string][]byte
	pub   ed25519.PublicKey
	url   string
}

func newFakeDist(t *testing.T) *fakeDist {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := &fakeDist{files: map[string][]byte{}, pub: pub}
	bodies := map[string]string{
		"firelink-linux-amd64":      "new hub amd64",
		"firelink-linux-arm64":      "new hub arm64",
		"bonfire-darwin-arm64":      "mac",
		"bonfire-windows-amd64.exe": "win",
		"firelink.service":          "[Unit]",
		"config.example.toml":       "name = \"home\"",
		"dist.json":                 `{"version": "v130", "build": 130, "commit": "abc1234"}`,
	}
	var names []string
	for name, body := range bodies {
		d.files[name] = []byte(body)
		names = append(names, name)
	}
	slices.Sort(names)
	var sums strings.Builder
	for _, name := range names {
		sum := sha256.Sum256([]byte(bodies[name]))
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	d.files["SHA256SUMS"] = []byte(sums.String())
	d.files["SHA256SUMS.sig"] = ed25519.Sign(key, d.files["SHA256SUMS"])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := d.files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	d.url = srv.URL
	return d
}

func (d *fakeDist) source() *hubupdate.Source {
	return &hubupdate.Source{URL: d.url, Verify: func(sums, sig []byte) error {
		if !ed25519.Verify(d.pub, sums, sig) {
			return errors.New("bad signature")
		}
		return nil
	}}
}

// fakeHost is the server firelink update runs on: the installed program
// and the commands it runs.
type fakeHost struct {
	t    *testing.T
	bin  string
	ran  []updateCommand
	fail map[string]error // by the command's first argument
	// What the release directory held when firelink release ran.
	released []string
}

func (h *fakeHost) run(ctx context.Context, c updateCommand) ([]byte, error) {
	h.ran = append(h.ran, c)
	if err := h.fail[c.args[0]]; err != nil {
		return []byte("it went wrong\n"), err
	}
	switch c.args[0] {
	case "version":
		return []byte("firelink v130\n"), nil
	case "release":
		dir := c.args[len(c.args)-1]
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			h.released = append(h.released, e.Name())
		}
		return []byte("  bonfire-darwin-arm64: build 130 (v130)\n"), nil
	}
	return nil, nil
}

func newUpdate(t *testing.T, d *fakeDist, build int64) (*selfUpdate, *fakeHost, *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "firelink")
	if err := os.WriteFile(bin, []byte("old hub"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{t: t, bin: bin, fail: map[string]error{}}
	out := &bytes.Buffer{}
	tmp := filepath.Join(root, "tmp")
	os.Mkdir(tmp, 0o700)
	return &selfUpdate{
		src: d.source(), build: build, version: fmt.Sprintf("v%d", build), goos: "linux", goarch: "amd64",
		bin: bin, config: "/etc/firelink/config.toml", user: "firelink", unit: "firelink", run: h.run, out: out, tmp: tmp,
	}, h, out
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func (h *fakeHost) commands() []string {
	var out []string
	for _, c := range h.ran {
		s := c.String()
		if c.user != "" {
			s = c.user + ": " + s
		}
		out = append(out, strings.ReplaceAll(s, filepath.Dir(h.bin), "<bin>"))
	}
	return out
}

func leftovers(t *testing.T, u *selfUpdate) []string {
	entries, _ := os.ReadDir(u.tmp)
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestUpdate(t *testing.T) {
	d := newFakeDist(t)
	u, h, out := newUpdate(t, d, 120)
	if err := u.update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, u.bin); got != "new hub amd64" {
		t.Fatalf("installed %q", got)
	}
	if got := readFile(t, u.bin+".old"); got != "old hub" {
		t.Fatalf("kept %q", got)
	}
	if st, _ := os.Stat(u.bin); st.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", st.Mode())
	}
	if _, err := os.Stat(u.bin + ".new"); err == nil {
		t.Fatal("firelink.new left behind")
	}
	// The new program publishes the whole release, signature too, as the
	// service's user; then the service restarts.
	got := h.commands()
	if len(got) != 3 || got[0] != "<bin>/firelink.new version" ||
		!strings.HasPrefix(got[1], "firelink: <bin>/firelink.new release -config /etc/firelink/config.toml <bin>/tmp/firelink-update-") ||
		got[2] != "systemctl restart firelink" {
		t.Fatalf("ran %q", got)
	}
	slices.Sort(h.released)
	if want := []string{"SHA256SUMS", "SHA256SUMS.sig", "bonfire-darwin-arm64", "bonfire-windows-amd64.exe", "config.example.toml",
		"dist.json", "firelink-linux-amd64", "firelink-linux-arm64", "firelink.service"}; !slices.Equal(h.released, want) {
		t.Fatalf("released %v", h.released)
	}
	if l := leftovers(t, u); len(l) != 0 {
		t.Fatalf("left in the temporary directory: %v", l)
	}
	for _, s := range []string{"from build 120 (v120) to build 130 (v130)", "bonfire-darwin-arm64: build 130", "Restarted firelink"} {
		if !strings.Contains(out.String(), s) {
			t.Fatalf("output lacks %q:\n%s", s, out)
		}
	}
}

func TestUpdateRefuses(t *testing.T) {
	cases := []struct {
		name  string
		build int64
		edit  func(d *fakeDist, u *selfUpdate, h *fakeHost)
		want  string
		// The commands it got to.
		ran int
	}{
		{"up to date", 130, nil, "", 0},
		{"newer here", 140, nil, "", 0},
		{"local build", 0, nil, "local build", 0},
		{"not linux", 120, func(d *fakeDist, u *selfUpdate, h *fakeHost) { u.goos = "darwin" }, "Linux", 0},
		{"no release", 120, func(d *fakeDist, u *selfUpdate, h *fakeHost) { delete(d.files, "SHA256SUMS") }, "no firelink release at", 0},
		{"not signed", 120, func(d *fakeDist, u *selfUpdate, h *fakeHost) { delete(d.files, "SHA256SUMS.sig") }, "not signed", 0},
		{"bad signature", 120, func(d *fakeDist, u *selfUpdate, h *fakeHost) {
			d.files["SHA256SUMS.sig"] = bytes.Repeat([]byte{1}, ed25519.SignatureSize)
		}, "signature does not check out", 0},
		{"built-in keys", 120, func(d *fakeDist, u *selfUpdate, h *fakeHost) { u.src.Verify = nil }, "signature does not check out", 0},
		{"tampered file", 120, func(d *fakeDist, u *selfUpdate, h *fakeHost) { d.files["bonfire-darwin-arm64"] = []byte("evil") }, "does not match SHA256SUMS", 0},
		{"no build for this arch", 120, func(d *fakeDist, u *selfUpdate, h *fakeHost) { u.goarch = "riscv64" }, "no firelink-linux-riscv64", 0},
		{"does not run", 120, func(d *fakeDist, u *selfUpdate, h *fakeHost) { h.fail["version"] = errors.New("exec format error") }, "does not run here", 1},
		{"release fails", 120, func(d *fakeDist, u *selfUpdate, h *fakeHost) { h.fail["release"] = errors.New("exit status 1") }, "nothing is replaced", 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newFakeDist(t)
			u, h, out := newUpdate(t, d, c.build)
			if c.edit != nil {
				c.edit(d, u, h)
			}
			err := u.update(context.Background())
			switch {
			case c.want == "" && err != nil:
				t.Fatal(err)
			case c.want == "" && !strings.Contains(out.String(), "up to date"):
				t.Fatalf("output %q", out)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if got := readFile(t, u.bin); got != "old hub" {
				t.Fatalf("the program was replaced: %q", got)
			}
			if _, err := os.Stat(u.bin + ".new"); err == nil {
				t.Fatal("firelink.new left behind")
			}
			if len(h.ran) != c.ran {
				t.Fatalf("ran %v", h.commands())
			}
			// What failed to publish stays, to do it by hand.
			if l := leftovers(t, u); (c.name == "release fails") != (len(l) == 1) {
				t.Fatalf("left in the temporary directory: %v", l)
			}
		})
	}
}

func TestUpdateRestartFails(t *testing.T) {
	d := newFakeDist(t)
	u, h, _ := newUpdate(t, d, 120)
	h.fail["restart"] = errors.New("exit status 1")
	err := u.update(context.Background())
	if err == nil || !strings.Contains(err.Error(), "To go back: mv "+u.bin+".old "+u.bin) {
		t.Fatalf("got %v", err)
	}
	if got := readFile(t, u.bin); got != "new hub amd64" {
		t.Fatalf("installed %q", got)
	}
}

func TestUpdateCheck(t *testing.T) {
	for _, c := range []struct {
		build int64
		want  string
	}{
		{120, "A newer firelink is out: build 130 (v130); this is build 120 (v120).\nInstall it with: sudo firelink update\n"},
		{130, "firelink is up to date: build 130 (v130).\n"},
		{0, "This firelink (v0) is a local build with no build number. The newest release is build 130 (v130).\n"},
	} {
		d := newFakeDist(t)
		u, h, out := newUpdate(t, d, c.build)
		if err := u.check(context.Background()); err != nil {
			t.Fatal(err)
		}
		if out.String() != c.want || len(h.ran) != 0 {
			t.Fatalf("build %d: %q, ran %v", c.build, out, h.commands())
		}
	}
	d := newFakeDist(t)
	delete(d.files, "SHA256SUMS.sig")
	u, _, _ := newUpdate(t, d, 120)
	if err := u.check(context.Background()); err == nil || !strings.Contains(err.Error(), "not signed") {
		t.Fatalf("unsigned: %v", err)
	}
}

func TestUpdateConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "config.toml")
		os.WriteFile(p, []byte("url = \"https://hub.example.com:8443\"\n[tls]\nmode = \"self\"\n"+body), 0o600)
		return p
	}
	cfg, err := loadConfig(write(""))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Update.Check || cfg.Update.URL != "" {
		t.Fatalf("default %+v", cfg.Update)
	}
	cfg, err = loadConfig(write("[update]\ncheck = false\nurl = \"https://downloads.example.com/bonfire\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Update.Check || cfg.Update.URL != "https://downloads.example.com/bonfire" {
		t.Fatalf("set %+v", cfg.Update)
	}
}
