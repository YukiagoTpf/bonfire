package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/dist"
)

// fakeReleases is a hub with one build per platform.
type fakeReleases struct {
	builds   map[string][]byte // platform → program
	build    int64
	damaged  bool
	requests atomic.Int32
}

func (f *fakeReleases) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	if r.Header.Get("Authorization") != "Bonfire tok" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/v1/app/latest" {
		b, ok := f.builds[r.URL.Query().Get("platform")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		sum := sha256.Sum256(b)
		json.NewEncoder(w).Encode(map[string]any{"build": f.build, "version": "v" + fmt.Sprint(f.build), "size": len(b), "sha256": hex.EncodeToString(sum[:])})
		return
	}
	for p, b := range f.builds {
		if r.URL.Path == fmt.Sprintf("/v1/app/%s/%d/package", p, f.build) {
			if f.damaged {
				b = append([]byte("x"), b[1:]...)
			}
			w.Write(b)
			return
		}
	}
	http.NotFound(w, r)
}

type updateRig struct {
	u       *Updater
	hub     *fakeReleases
	exe     string
	stopped chan struct{}
}

func newUpdateRig(t *testing.T, goos string) *updateRig {
	t.Helper()
	t.Cleanup(func() { updated.Store(false) })
	f := &fakeReleases{build: 11, builds: map[string][]byte{dist.Platform(goos, "amd64"): []byte("new bonfire")}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	exe := filepath.Join(dir, "bonfire")
	os.WriteFile(exe, []byte("old bonfire"), 0o755)
	r := &updateRig{hub: f, exe: exe, stopped: make(chan struct{})}
	r.u = &Updater{
		creds: &Credentials{HubURL: srv.URL, Token: "tok"}, log: slog.New(slog.DiscardHandler), http: srv.Client(),
		goos: goos, goarch: "amd64", build: 10, exe: exe,
		tryRun: func(context.Context, string) error { return nil },
		stop:   func() { close(r.stopped) },
	}
	return r
}

func (r *updateRig) program(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(r.exe)
	return string(b)
}

func TestUpdateReplacesTheProgram(t *testing.T) {
	r := newUpdateRig(t, "linux")
	msg, err := r.u.Check(context.Background())
	if err != nil || !strings.Contains(msg, "build 11") {
		t.Fatalf("%q %v", msg, err)
	}
	if r.program(t) != "new bonfire" {
		t.Fatalf("program is %q", r.program(t))
	}
	if b, _ := os.ReadFile(r.exe + ".old"); string(b) != "old bonfire" {
		t.Fatalf("old program kept as %q", b)
	}
	<-r.stopped
	if !Updated() {
		t.Fatal("the daemon must end for the new build")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(r.exe), "bonfire.new")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the download was left behind")
	}
}

func TestUpdateRefusesADamagedBuild(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.hub.damaged = true
	if _, err := r.u.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("damaged: %v", err)
	}
	if r.program(t) != "old bonfire" || Updated() {
		t.Fatal("a damaged build replaced the program")
	}
	// One that does not run is refused too.
	r.hub.damaged = false
	r.u.tryRun = func(context.Context, string) error { return errors.New("exec format error") }
	if _, err := r.u.Check(context.Background()); err == nil || r.program(t) != "old bonfire" {
		t.Fatalf("a build that does not run: %v", err)
	}
}

func TestUpdateLeavesAloneWhenItShould(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.u.build = 11
	if msg, err := r.u.Check(context.Background()); err != nil || !strings.Contains(msg, "up to date") {
		t.Fatalf("same build: %q %v", msg, err)
	}
	r.hub.requests.Store(0)
	r.u.build = 0
	if msg, _ := r.u.Check(context.Background()); !strings.Contains(msg, "local build") || r.hub.requests.Load() != 0 {
		t.Fatalf("a local build asked the hub: %q", msg)
	}
	r.u.build, r.u.exe = 10, ""
	if msg, _ := r.u.Check(context.Background()); !strings.Contains(msg, "not running the installed program") || r.hub.requests.Load() != 0 {
		t.Fatalf("not the installed program: %q", msg)
	}
	r.u.exe = r.exe
	delete(r.hub.builds, dist.Platform("linux", "amd64"))
	if msg, err := r.u.Check(context.Background()); err != nil || !strings.Contains(msg, "up to date") {
		t.Fatalf("no build for this platform: %q %v", msg, err)
	}
	if r.program(t) != "old bonfire" || Updated() {
		t.Fatal("updated anyway")
	}
}

func TestUpdateOnWindowsBringsTheLinuxBuild(t *testing.T) {
	r := newUpdateRig(t, "windows")
	r.hub.builds[dist.Platform("linux", "amd64")] = []byte("new linux bonfire")
	if _, err := r.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(r.exe), "bonfire-linux")); string(b) != "new linux bonfire" {
		t.Fatalf("Linux build %q", b)
	}
	if r.program(t) != "new bonfire" {
		t.Fatalf("program is %q", r.program(t))
	}
}

// minimalPE is just enough of a console program for the subsystem patch.
func minimalPE(tag string) []byte {
	b := make([]byte, 0x40+4+20+96)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x40)
	copy(b[0x40:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x40+4+20+68:], 3) // console
	return append(b, tag...)
}

func TestUpdateOnWindowsRefreshesTheWindowlessCopy(t *testing.T) {
	r := newUpdateRig(t, "windows")
	prog := minimalPE("new")
	r.hub.builds[dist.Platform("windows", "amd64")] = prog
	gui := filepath.Join(filepath.Dir(r.exe), "bonfirew.exe")
	os.WriteFile(gui, minimalPE("old"), 0o755)
	if _, err := r.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(gui)
	if !strings.HasSuffix(string(b), "new") || binary.LittleEndian.Uint16(b[0x40+4+20+68:]) != 2 {
		t.Fatalf("the windowless copy is not the new build: %q", b[len(b)-3:])
	}
	if p, _ := os.ReadFile(r.exe); !bytes.Equal(p, prog) {
		t.Fatal("bonfire.exe is not the new build")
	}
}

func TestUpdateAskedByTheHub(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.u.build = 11
	got, err := r.u.Start(context.Background())
	if err != nil || got.Build != 0 || got.Message != "up to date (build 11)" {
		t.Fatalf("up to date: %v %v", got, err)
	}

	// A newer build: the answer comes first, the update after it.
	r.u.build = 10
	got, err = r.u.Start(context.Background())
	if err != nil || got.Build != 11 {
		t.Fatalf("start %v %v", got, err)
	}
	select {
	case <-r.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("did not restart")
	}
	if r.program(t) != "new bonfire" {
		t.Fatalf("program %q", r.program(t))
	}

	r.u.exe = ""
	if _, err := r.u.Start(context.Background()); err == nil {
		t.Fatal("a daemon that does not update itself started an update")
	}
}
