package daemon

import (
	"bytes"
	"context"
	"crypto/ed25519"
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
	"github.com/YukiagoTpf/bonfire/internal/dist/disttest"
)

// fakeReleases is a hub with one build per platform, signed together.
type fakeReleases struct {
	builds  map[string][]byte // platform → program
	build   int64
	damaged bool
	key     ed25519.PrivateKey
	// sign changes what the hub says about the signature.
	sign     func(sums, sig []byte) ([]byte, []byte)
	requests atomic.Int32
}

func (f *fakeReleases) sums() (sums, sig []byte) {
	files := map[string][]byte{"dist.json": []byte("{}")}
	for p, b := range f.builds {
		files[dist.PlatformFile(p)] = b
	}
	sums, sig = disttest.Signed(f.key, files)
	if f.sign != nil {
		return f.sign(sums, sig)
	}
	return sums, sig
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
		sums, sig := f.sums()
		json.NewEncoder(w).Encode(map[string]any{"build": f.build, "version": "v" + fmt.Sprint(f.build), "size": len(b), "sha256": hex.EncodeToString(sum[:]),
			"sums": sums, "sums_sig": sig})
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
	f := &fakeReleases{build: 11, builds: map[string][]byte{
		dist.Platform(goos, "amd64"):       []byte("new bonfire"),
		dist.HolderPlatform(goos, "amd64"): []byte("new holder"),
	}, key: disttest.Key(t)}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	home := t.TempDir()
	dir := filepath.Join(home, "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "bonfire")
	os.WriteFile(exe, []byte("old bonfire"), 0o755)
	r := &updateRig{hub: f, exe: exe, stopped: make(chan struct{})}
	r.u = &Updater{
		creds: &Credentials{HubURL: srv.URL, Token: "tok"}, log: slog.New(slog.DiscardHandler), http: srv.Client(),
		goos: goos, goarch: "amd64", build: 10, exe: exe,
		tryRun:    func(context.Context, string) error { return nil },
		tryHolder: func(context.Context, string) error { return nil },
		stop:      func() { close(r.stopped) },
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
	holderName := "bonfire-holder-1"
	if r.u.goos == "windows" {
		holderName += ".exe"
	}
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(r.exe), holderName)); err != nil || string(data) != "new holder" {
		t.Fatalf("installed holder %q: %v", data, err)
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

func TestUpdateTakesSignedBuildsOnly(t *testing.T) {
	_, other, _ := dist.GenerateKey()
	for name, sign := range map[string]func(sums, sig []byte) ([]byte, []byte){
		// A hub from before signed releases.
		"no signature": func(sums, sig []byte) ([]byte, []byte) { return nil, nil },
		"no sums":      func(sums, sig []byte) ([]byte, []byte) { return nil, sig },
		"another key": func(sums, sig []byte) ([]byte, []byte) {
			return sums, ed25519.Sign(other, sums)
		},
		"changed sums": func(sums, sig []byte) ([]byte, []byte) {
			return append(sums, []byte(strings.Repeat("0", 64)+"  extra\n")...), sig
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newUpdateRig(t, "linux")
			r.hub.sign = sign
			_, err := r.u.Check(context.Background())
			if err == nil || !strings.Contains(err.Error(), "not updating to build 11") {
				t.Fatalf("check: %v", err)
			}
			if r.program(t) != "old bonfire" || Updated() {
				t.Fatal("an unsigned build replaced the program")
			}
			// Asked by the hub, it says why at once.
			if _, err := r.u.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "not updating") {
				t.Fatalf("start: %v", err)
			}
		})
	}

	// Signed sums that list another program than the one the hub gives.
	r := newUpdateRig(t, "linux")
	r.hub.sign = func(sums, sig []byte) ([]byte, []byte) {
		return disttest.Signed(r.hub.key, map[string][]byte{
			"bonfire-linux-amd64": []byte("the signed one"),
			"holder-linux-amd64":  r.hub.builds[dist.HolderPlatform("linux", "amd64")],
		})
	}
	if _, err := r.u.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "not the file the signed SHA256SUMS lists") {
		t.Fatalf("another program: %v", err)
	}
	if r.program(t) != "old bonfire" {
		t.Fatal("replaced")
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
	r.hub.builds[dist.HolderPlatform("linux", "amd64")] = []byte("new linux holder")
	r.u.tryHolder = func(_ context.Context, path string) error {
		if strings.Contains(path, "holder-linux") {
			return errors.New("a Windows daemon cannot execute a Linux holder")
		}
		return nil
	}
	if _, err := r.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	linux := filepath.Join(filepath.Dir(r.exe), "bonfire-linux")
	if b, _ := os.ReadFile(linux); string(b) != "new linux bonfire" {
		t.Fatalf("Linux build %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(r.exe), "holder-linux")); string(b) != "new linux holder" {
		t.Fatalf("Linux holder %q", b)
	}
	if r.program(t) != "new bonfire" {
		t.Fatalf("program is %q", r.program(t))
	}

	// The Linux build is checked the same way.
	os.WriteFile(linux, []byte("old linux bonfire"), 0o755)
	r.hub.sign = func(sums, sig []byte) ([]byte, []byte) {
		return disttest.Signed(r.hub.key, map[string][]byte{"bonfire-linux-amd64": []byte("another linux bonfire")})
	}
	if err := r.u.fetchLinux(context.Background(), filepath.Dir(r.exe)); err == nil {
		t.Fatal("an unsigned Linux build passed")
	}
	if b, _ := os.ReadFile(linux); string(b) != "old linux bonfire" {
		t.Fatalf("Linux build replaced with %q", b)
	}
}

func TestUpdateContinuesWhenHubHasNoHolder(t *testing.T) {
	r := newUpdateRig(t, "linux")
	delete(r.hub.builds, dist.HolderPlatform("linux", "amd64"))
	var logs bytes.Buffer
	r.u.log = slog.New(slog.NewTextHandler(&logs, nil))
	r.u.build = 11
	for range 2 {
		if _, err := r.u.Check(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	r.u.build = 10
	if _, err := r.u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.program(t) != "new bonfire" || strings.Count(logs.String(), "hub has no holder build") != 1 {
		t.Fatalf("program=%q logs=%q", r.program(t), logs.String())
	}
}

func TestUpdateInstallsHolderWhenBonfireIsCurrent(t *testing.T) {
	r := newUpdateRig(t, "linux")
	r.u.build = r.hub.build
	msg, err := r.u.Check(context.Background())
	if err != nil || !strings.Contains(msg, "up to date") {
		t.Fatalf("check = %q, %v", msg, err)
	}
	path := filepath.Join(filepath.Dir(r.exe), "bonfire-holder-1")
	if data, err := os.ReadFile(path); err != nil || string(data) != "new holder" {
		t.Fatalf("installed holder %q: %v", data, err)
	}
	if r.program(t) != "old bonfire" || Updated() {
		t.Fatal("the current bonfire was replaced")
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
